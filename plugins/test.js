import test from 'node:test'
import assert from 'node:assert/strict'
import { InMemorySpanExporter } from '@opentelemetry/sdk-trace-base'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { setup, instrumentation } from './sdk.js'

test('ordinary shells propagate a non-recording context only', async () => {
  const out = new InMemorySpanExporter()
  const a = instrumentation('opencode', out)
  const parents = new Set()
  for (let i = 0; i < 300; i++) {
    const env = a.shell('a', 'cmd' + i)
    assert.match(env.BARD_TRACEPARENT, /^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/)
    assert.equal(a.shell('a', 'cmd' + i).BARD_TRACEPARENT, env.BARD_TRACEPARENT)
    parents.add(env.BARD_TRACEPARENT)
    a.receive('a', 'cmd' + i)
  }
  await a.flush()
  assert.equal(parents.size, 300)
  assert.deepEqual(out.getFinishedSpans().map((s) => s.name), ['bard.open'])
})

test('local logical order survives delayed child confirmation', async () => {
  const out = new InMemorySpanExporter()
  const notes = []
  const local = {
    note: ({ spanId, sequence }, end) => notes.push({ spanId, sequence, end }),
    flush: () => {},
  }
  const a = instrumentation('opencode', out, undefined, local)
  const one = a.shell('a', 'one')
  a.shell('a', 'parallel')
  const b = instrumentation('pi', out, one.BARD_TRACEPARENT)
  b.open('b')
  a.receive('a', 'one')
  a.child('a', 'next', 'c')
  a.receive('a', 'next')
  await Promise.all([a.flush(), b.flush()])
  const spans = out.getFinishedSpans()
  const child = spans.find((s) => s.attributes['gen_ai.conversation.id'] === 'b')
  assert.equal(child.parentSpanContext.spanId, notes[0].spanId)
  assert.equal(child.spanContext().traceId, spans[0].spanContext().traceId)
  assert.equal(notes[2].spanId, notes[0].spanId)
  assert.ok(notes[0].sequence < notes[1].sequence)
  assert.ok(notes[1].sequence < notes[2].end)
  const native = spans.filter((s) => s.name !== 'bard.open')
  assert.deepEqual(native.map((s) => s.name), ['bard.dispatch', 'bard.receive'])
  assert.ok(notes[2].end < native[0].attributes['bard.sequence'])
})

test('reused native child gets one entry per dispatch, duplicate hooks are idempotent', async () => {
  const out = new InMemorySpanExporter()
  const a = instrumentation('opencode', out)
  for (const call of ['round-1', 'round-2']) {
    a.child('parent', call, 'worker')
    a.child('parent', call, 'worker')
    a.receive('parent', call)
  }
  await a.flush()
  const spans = out.getFinishedSpans()
  const entries = spans.filter((s) => s.name === 'bard.open' && s.attributes['gen_ai.conversation.id'] === 'worker')
  assert.equal(entries.length, 2)
  assert.notEqual(entries[0].parentSpanContext.spanId, entries[1].parentSpanContext.spanId)
})

test('a delivered publication links exactly one activation without a parent', async () => {
  const out = new InMemorySpanExporter()
  const source = instrumentation('dsh', out)
  const ref = source.publish('a')
  const b = instrumentation('pi', out, undefined, undefined, [ref, ref])
  b.open('b')
  b.open('other')
  const env = b.shell('b', 'query')
  await Promise.all([source.flush(), b.flush()])
  const linked = out.getFinishedSpans().filter((s) => s.links.length)
  assert.equal(env.BARD_SOURCE_CONTEXTS, '')
  assert.equal(linked.length, 1)
  assert.equal(linked[0].links.length, 1)
  assert.equal(linked[0].links[0].context.spanId, ref.split('-')[2])
  assert.equal(linked[0].parentSpanContext, undefined)
  const { traceId, spanId } = linked[0].spanContext()
  assert.equal(env.BARD_INVOCATION, traceId + '/' + spanId)
  assert.throws(() => instrumentation('pi', out, undefined, undefined, ['invalid']))
})

test('concurrent embedded sessions keep separate exporters and parent contexts', async t => {
  async function start(label, hex) {
    const received = []
    const server = createServer(async (req, res) => {
      const chunks = []
      for await (const chunk of req) chunks.push(chunk)
      if (req.url === '/v1/traces') received.push(Buffer.concat(chunks))
      res.writeHead(200, { 'content-type': 'application/x-protobuf' })
      res.end()
    })
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    t.after(() => server.close())
    const trace = hex.repeat(32)
    const span = hex.repeat(16)
    const sdk = setup('pi', {
      BARD_OTLP_PORT: String(server.address().port),
      BARD_TRACEPARENT: '00-' + trace + '-' + span + '-01',
    })
    return { sdk, label, received, key: trace + '/' + span }
  }
  const pair = await Promise.all([start('left-session', 'a'), start('right-session', 'b')])
  await Promise.all(pair.map(async ({ sdk, label, key }) => {
    sdk.open(label)
    assert.equal(sdk.shell(label, 'job').BARD_INVOCATION, key)
    await sdk.flush()
  }))
  for (const { received, label } of pair) {
    assert.equal(received.length, 1)
    assert.ok(received[0].includes(label))
  }
})
