import test from 'node:test'
import assert from 'node:assert/strict'
import { InMemorySpanExporter } from '@opentelemetry/sdk-trace-base'
import { instrumentation } from './sdk.js'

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
