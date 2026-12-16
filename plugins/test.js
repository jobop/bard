import { execFileSync } from 'node:child_process'
import { attachPi } from './pi.js'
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
  assert.deepEqual(
    out.getFinishedSpans().map((s) => s.name),
    ['bard.open'],
  )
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
  assert.deepEqual(
    native.map((s) => s.name),
    ['bard.dispatch', 'bard.receive'],
  )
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
  const entries = spans.filter(
    (s) => s.name === 'bard.open' && s.attributes['gen_ai.conversation.id'] === 'worker',
  )
  assert.equal(entries.length, 2)
  assert.notEqual(entries[0].parentSpanContext.spanId, entries[1].parentSpanContext.spanId)
})

test('a publication continues its trace and links exactly one activation', async () => {
  const out = new InMemorySpanExporter()
  const source = instrumentation('dsh', out)
  const ref = source.publish('a')
  const other = instrumentation('dsh', out).publish('foreign')
  const b = instrumentation('pi', out, ref, undefined, [ref, ref, other])
  b.open('b')
  b.open('other')
  const env = b.shell('b', 'query')
  await Promise.all([source.flush(), b.flush()])
  const linked = out.getFinishedSpans().filter((s) => s.links.length)
  assert.equal(env.BARD_SOURCE_CONTEXTS, '')
  assert.equal(linked.length, 1)
  assert.equal(linked[0].links.length, 1)
  assert.equal(linked[0].links[0].context.spanId, ref.split('-')[2])
  assert.equal(linked[0].parentSpanContext.spanId, ref.split('-')[2])
  const { traceId, spanId } = linked[0].spanContext()
  assert.equal(env.BARD_INVOCATION, traceId + '/' + spanId)
  assert.throws(() => instrumentation('pi', out, undefined, undefined, ['invalid']))
})

test('concurrent embedded sessions keep separate exporters and parent contexts', async (t) => {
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
  await Promise.all(
    pair.map(async ({ sdk, label, key }) => {
      sdk.open(label)
      assert.equal(sdk.shell(label, 'job').BARD_INVOCATION, key)
      await sdk.flush()
    }),
  )
  for (const { received, label } of pair) {
    assert.equal(received.length, 1)
    assert.ok(received[0].includes(label))
  }
})

test('a launcher returning a job ID does not deliver the worker result', () => {
  const notes = []
  const sdk = instrumentation('pi', new InMemorySpanExporter(), undefined, {
    note: (entry, end) => notes.push({ ...entry, end }),
  })
  const hooks = {}
  attachPi(
    {
      on: (name, handler) => {
        hooks[name] = handler
      },
    },
    sdk,
  )
  const ctx = { sessionManager: { getSessionId: () => 'root' } }
  const finish = (id, text, isError = false) => {
    hooks.tool_result(
      { toolName: 'bash', toolCallId: id, isError, content: [{ type: 'text', text }] },
      ctx,
    )
  }
  const start = (id) => {
    const e = { toolName: 'bash', toolCallId: id, input: { command: 'env -0' } }
    hooks.tool_call(e, ctx)
    const env = execFileSync('/bin/bash', ['-c', e.input.command], {
      encoding: 'utf8',
      env: {
        PATH: process.env.PATH,
        DSH_BARD_TRACEPARENT: 'old',
        DSH_BARD_INVOCATION: 'old',
        BARD_SESSION: 'old',
        BARD_SOURCE_CONTEXTS: 'old',
      },
    })
    return Object.fromEntries(env.split('\0').map((item) => item.split('=')))
  }
  const job = start('job')
  finish('job', 'submitted')
  assert.equal(notes.length, 1)
  assert.ok(
    !job.DSH_BARD_TRACEPARENT &&
      !job.DSH_BARD_INVOCATION &&
      !job.BARD_SOURCE_CONTEXTS &&
      !job.BARD_SESSION,
  )
  const token = (env) => '[bard:delivered:' + env.BARD_TRACEPARENT + ']'
  start('replay')
  finish('replay', token(job))
  finish('error', token(start('error')), true)
  assert.equal(notes.length, 3)
  const current = start('sync')
  finish('sync', 'result\n' + token(current) + '\n')
  finish('sync', token(current))
  assert.equal(notes.length, 5)
  assert.equal(notes[4].spanId, notes[3].spanId)
  assert.ok(notes[4].end > notes[3].sequence)
})

test('Pi ignores a broken observer and never waits for shutdown delivery', () => {
  const hooks = {}
  const fail = () => { throw new Error('observer unavailable') }
  attachPi({ on(name, handler) { hooks[name] = handler } }, {
    open: fail, shell: fail, shellResult: fail, flush: () => new Promise(() => {}),
  })
  const ctx = { sessionManager: { getSessionId: () => 'test' } }
  const e = { toolName: 'bash', input: { command: 'echo intact' }, content: 'original' }
  hooks.session_start({}, ctx)
  hooks.tool_call(e, ctx)
  hooks.tool_result(e, ctx)
  assert.equal(e.input.command, 'echo intact')
  assert.equal(e.content, 'original')
  assert.equal(hooks.session_shutdown(), undefined)
  assert.equal(setup('pi', { BARD_OTLP_PORT: '1234', BARD_SOURCE_CONTEXTS: 'bad' }), undefined)
})

test('slow loopback telemetry is bounded even under overload', {timeout: 3000}, async (t) => {
  let requests = 0
  const server = createServer((req, res) => {
    requests++
    const tick = setInterval(() => res.write('x'), 50)
    res.on('close', () => clearInterval(tick))
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => { server.closeAllConnections(); server.close() })
  const b = setup('pi', { BARD_OTLP_PORT: String(server.address().port) })
  // Let one request reach the slow server before saturating the JS event
  // loop. Otherwise on a loaded runner all 16 timers can fire before accept.
  const started = once(server, 'request')
  b.shell('s0', 'tool')
  await started
  for (let i = 1; i < 500; i++) b.shell('s' + i, 'tool')
  await b.flush()
  assert.ok(requests > 0 && requests <= 16)
})

test('dsh and OpenCode callbacks preserve business results when the receiver is down', async () => {
  const { apply } = await import('./dsh.js')
  const { Bard } = await import('./opencode.js')
  const server = createServer()
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  const port = String(server.address().port)
  server.close()
  await once(server, 'close')
  const old = process.env.BARD_OTLP_PORT
  process.env.BARD_OTLP_PORT = port
  try {
    let observe, env
    apply({ shellEnv: { register(hook) { env = hook } }, on(name, hook) { observe = hook } })
    observe({ id: 'a' }, { type: 'session/start' })
    assert.deepEqual(env.resolve(null), {})
    const result = { type: 'tool/result', data: { content: 'approved' } }
    observe({ id: 'a' }, result)
    assert.equal(result.data.content, 'approved')
    const oc = await Bard()
    await oc.event({ event: { type: 'session.created' } })
    const call = { sessionID: 'oc', callID: 'job', tool: 'task' }
    const output = { metadata: { sessionId: 'worker' }, output: 'approved' }
    await oc['tool.execute.before'](call)
    await oc['tool.execute.after'](call, output)
    assert.deepEqual(output, { metadata: { sessionId: 'worker' }, output: 'approved' })
  } finally {
    if (old == null) delete process.env.BARD_OTLP_PORT
    else process.env.BARD_OTLP_PORT = old
  }
})

test('baggage follows just one branch and is cleared on native child re-entry', async () => {
  const out = new InMemorySpanExporter()
  const a = instrumentation('opencode', out)
  const b = a.headers('a', 'one', { loadUpstream: false })
  const c = a.headers('a', 'two')
  assert.equal(b.traceparent.split('-')[1], c.traceparent.split('-')[1])
  assert.equal(c.baggage, undefined)
  assert.equal(b.baggage, 'bard.load_upstream=false')
  assert.deepEqual(a.headers('a', 'one'), b)
  const receiver = instrumentation('pi', out, new Headers(b))
  assert.equal(receiver.headers('b', 'nested', { loadUpstream: true }).baggage, b.baggage)
  assert.equal(receiver.shell('b', 'tool').BARD_BAGGAGE, b.baggage)
  a.child('a', 'first', 'reused', { loadUpstream: false })
  assert.equal(a.shell('reused', 'read').BARD_BAGGAGE, b.baggage)
  a.receive('a', 'first')
  a.child('a', 'second', 'reused')
  assert.equal(a.shell('reused', 'read').BARD_BAGGAGE, '')
  assert.throws(() => a.headers('a', 'invalid', { loadUpstream: 'false' }), TypeError)
  await Promise.all([a.flush(), receiver.flush()])
  const entries = out.getFinishedSpans().filter(s => s.name === 'bard.open' && s.attributes['gen_ai.conversation.id'] === 'reused')
  assert.deepEqual(entries.map(s => s.attributes['bard.load_upstream']), [false, undefined])
})

test('only the boolean crosses Pi shell and OTLP boundaries', async () => {
  const out = new InMemorySpanExporter()
  const sdk = instrumentation('pi', out, {
    baggage: 'other=private,bard.load_upstream=false;private,bard.load_upstream=true',
  })
  const hooks = {}
  attachPi({ on(name, fn) { hooks[name] = fn } }, sdk)
  const e = { toolName: 'bash', toolCallId: 'job', input: { command: 'printenv BARD_BAGGAGE' } }
  hooks.tool_call(e, { sessionManager: { getSessionId: () => 'worker' } })
  assert.ok(!e.input.command.includes('private'))
  assert.equal(execFileSync('/bin/bash', ['-c', e.input.command], { encoding: 'utf8' }).trim(), 'bard.load_upstream=false')
  await sdk.flush()
  const [open] = out.getFinishedSpans()
  assert.equal(open.attributes['bard.load_upstream'], false)
  assert.ok(!JSON.stringify(open.attributes).includes('private'))
  for (const baggage of ['bard.load_upstream=0', 'bard.load_upstream=false%3Bother', 'bard.load_upstream=false,' + 'x'.repeat(8192)]) {
    const bad = instrumentation('pi', out, { baggage })
    assert.equal(bad.shell('other', 'job').BARD_BAGGAGE, '')
    await bad.flush()
  }
})

test('dsh and OpenCode forward the active carrier without changing process defaults', async (t) => {
  const { apply } = await import('./dsh.js')
  const { Bard } = await import('./opencode.js')
  const server = createServer((req, res) => {
    req.resume()
    res.end()
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const initial = {
    BARD_OTLP_PORT: String(server.address().port),
    DSH_BARD_TRACEPARENT: '00-' + 'a'.repeat(32) + '-' + 'b'.repeat(16) + '-01',
    DSH_BARD_INVOCATION: '',
    DSH_BARD_BAGGAGE: 'other=private,bard.load_upstream=false',
    BARD_BAGGAGE: 'bard.load_upstream=true',
  }
  for (const [name, value] of Object.entries(initial)) {
    const old = process.env[name]
    t.after(() => {
      if (old === undefined) delete process.env[name]
      else process.env[name] = old
    })
    process.env[name] = value
  }
  let hook
  apply({ shellEnv: { register(h) { hook = h } }, on() {} })
  const dsh = hook.resolve({ agent: { session: { id: 'worker' } }, callId: 'tool' })
  assert.equal(dsh.DSH_BARD_BAGGAGE, 'bard.load_upstream=false')
  const sdk = await Bard()
  const out = { env: {} }
  await sdk['shell.env']({ sessionID: 's', callID: 'job' }, out)
  assert.equal(out.env.BARD_BAGGAGE, dsh.DSH_BARD_BAGGAGE)
  assert.equal(out.env.DSH_BARD_BAGGAGE, '')
  assert.equal(out.env.BARD_INVOCATION, dsh.DSH_BARD_INVOCATION)
  assert.equal(process.env.BARD_BAGGAGE, initial.BARD_BAGGAGE)
  const next = setup('pi', initial, {})
  assert.equal(next.shell('root', 'clean').BARD_BAGGAGE, '')
  await next.flush()
})

test('OpenCode resumes in a new process without session.created or a shell call', async (t) => {
  const { Bard } = await import('./opencode.js')
  const old = process.env.BARD_OTLP_PORT
  const received = []
  const server = createServer((req, res) => {
    const chunks = []
    req.on('data', chunk => chunks.push(chunk))
    req.on('end', () => {
      received.push(Buffer.concat(chunks))
      res.end()
    })
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => {
    if (old === undefined) delete process.env.BARD_OTLP_PORT
    else process.env.BARD_OTLP_PORT = old
    server.close()
  })
  process.env.BARD_OTLP_PORT = String(server.address().port)
  const hooks = await Bard()
  const waiting = once(server, 'request', { signal: AbortSignal.timeout(3000) })
  await hooks['chat.message']({ sessionID: 'resumed-conversation' })
  await hooks['chat.message']({ sessionID: 'resumed-conversation' })
  const [request] = await waiting
  if (!request.readableEnded) await once(request, 'end')
  assert.equal(received.length, 1)
  assert.ok(received[0].includes('resumed-conversation'))
  assert.ok(received[0].includes('bard.open'))
})

test('cross-trace reentry links the selected completion and a separate handoff', async () => {
  const out = new InMemorySpanExporter()
  const previous = instrumentation('script', out)
  previous.headers('ui', 'dev')
  const resumeFrom = previous.receive('ui', 'dev')
  previous.headers('ui', 'product')
  const after = previous.receive('ui', 'product')
  const next = instrumentation('script', out)
  next.headers('ui', 'continue', { resumeFrom, after })
  next.headers('ui', 'independent')
  await Promise.all([previous.flush(),next.flush()])
  const turns = out.getFinishedSpans().filter(s => s.name === 'bard.dispatch')
  assert.notEqual(turns[0].spanContext().traceId, turns[2].spanContext().traceId)
  assert.deepEqual(turns[2].links.map(l => l.attributes['bard.link']), ['resume','after'])
  assert.deepEqual(turns[2].links.map(l => l.context.spanId), [resumeFrom,after].map(h => h.split('-')[2]))
  assert.equal(turns[3].links.length,0)
  assert.throws(() => next.headers('ui', 'broken', { after: 'invalid' }))
})

test('HITL uses only the selected message receipt in a new trace', async () => {
  const out = new InMemorySpanExporter()
  const send = instrumentation('script', out)
  send.headers('ui', 'answer')
  const after = send.receive('ui', 'answer')
  const reply = instrumentation('script', out)
  const carrier = reply.headers('ui', 'reply', { after })
  const agent = instrumentation('pi', out, carrier)
  agent.open('brand-new')
  reply.headers('ui', 'unrelated')
  await Promise.all([send.flush(), reply.flush(), agent.flush()])
  const spans = out.getFinishedSpans()
  const [, turn, unrelated] = spans.filter(s => s.name === 'bard.dispatch')
  assert.notEqual(turn.spanContext().traceId, after.split('-')[1])
  assert.equal(turn.links.length, 1)
  assert.equal(turn.links[0].attributes['bard.link'], 'after')
  assert.equal(turn.links[0].context.traceId, after.split('-')[1])
  assert.equal(turn.links[0].context.spanId, after.split('-')[2])
  assert.equal(spans.findLast(s => s.name === 'bard.open').parentSpanContext.spanId, turn.spanContext().spanId)
  assert.equal(unrelated.links.length, 0)
  assert.throws(() => reply.headers('ui', 'invalid', { after: '' }))
  assert.throws(() => reply.headers('ui', 'same', { resumeFrom: after, after }))
})
