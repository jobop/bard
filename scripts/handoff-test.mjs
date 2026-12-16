// Run by samples/trusted.sh --local against an isolated daemon and a real CLI.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { setTimeout as wait } from 'node:timers/promises'
import { apply } from '../plugins/dsh.js'
import { attachPi } from '../plugins/pi.js'
import { Bard } from '../plugins/opencode.js'
import { setup } from '../plugins/sdk.js'

const command = (env, ...args) => execFileSync('./bard', args, { env, encoding: 'utf8' })
const query = (env, ...args) => JSON.parse(command(env, ...args))
const env = { HOME: process.env.HOME, PATH: process.env.PATH }
const handlers = {}
let dshShell
apply({
  shellEnv: {
    register: (hook) => {
      dshShell = hook.resolve
    },
  },
  on: (name, fn) => {
    handlers[name] = fn
  },
})
const outer = { id: 'dsh-coordinator' }
const inherited = dshShell({ agent: { session: outer }, callId: 'delegate' })
const hooks = {}
const pi = setup('pi', { ...env, ...inherited })
attachPi(
  {
    on: (name, fn) => {
      hooks[name] = fn
    },
  },
  pi,
)
const ctx = { sessionManager: { getSessionId: () => 'pi-coordinator' } }
function launch(id) {
  const e = { toolName: 'bash', toolCallId: id, input: { command: 'env -0' } }
  hooks.tool_call(e, ctx)
  const raw = execFileSync('bash', ['-c', e.input.command], {
    env: { ...env, ...inherited },
    encoding: 'utf8',
  })
  const child = Object.fromEntries(
    raw
      .split('\0')
      .filter((x) => x.startsWith('BARD_') || x.startsWith('DSH_BARD_'))
      .map((x) => x.split('=')),
  )
  assert.ok(!child.DSH_BARD_TRACEPARENT)
  return { ...env, ...child }
}
function finish(id, text) {
  hooks.tool_result({ toolName: 'bash', toolCallId: id, content: [{ type: 'text', text }] }, ctx)
}
const pending = launch('background')
const background = setup('dsh', pending)
background.open('unfinished')
finish('background', 'job accepted')
const sync = launch('foreground')
const worker = setup('dsh', sync)
worker.open('fix')
await worker.flush()
finish('foreground', 'delivered' + command(sync, 'receipt'))
const last = launch('consumer')
Object.assign(process.env, last)
const oc = await Bard()
await oc.event({ event: { type: 'session.created', properties: { info: { id: 'reviewer' } } } })
const output = { env: { ...env, ...inherited } }
await oc['shell.env']({ sessionID: 'reviewer', callID: 'lookup' }, output)
assert.ok(!output.env.DSH_BARD_TRACEPARENT)
assert.equal(output.env.BARD_INVOCATION, last.BARD_TRACEPARENT.split('-').slice(1, 3).join('/'))
await Promise.all([pi.flush(), background.flush()])
const key = output.env.BARD_INVOCATION
for (let i = 0; i < 80; i++) {
  const graph = query(env, 'topology')
  if (graph.calls?.[key]?.prior?.length) break
  await wait(150)
}
const graph = query(env, 'topology')
const call = graph.calls[key]
const first = inherited.DSH_BARD_TRACEPARENT.split('-').slice(1, 3).join('/')
assert.equal(graph.calls[first].callee, call.caller)
assert.equal(graph.sessions[call.caller].harness, 'pi')
assert.equal(graph.sessions[call.callee].harness, 'opencode')
const upstream = query(output.env, 'upstream')
// Both the completed worker and the indirect coordinator use dsh.
// Match their actual invocations instead of relying on metadata map order.
const id = graph.calls[sync.BARD_TRACEPARENT.split('-').slice(1, 3).join('/')].callee
const coordinator = graph.calls[first].caller
assert.deepEqual(call.prior, [id])
assert.deepEqual(upstream.recall, [
  { session: call.caller, depth: 1 },
  { session: id, depth: 1 },
  { session: coordinator, depth: 2, via: call.caller },
])
assert.deepEqual(Object.keys(upstream.sessions).sort(), [call.caller, id, coordinator].sort())
assert.equal(upstream.sessions[id].harness, 'dsh')
assert.equal(upstream.sessions[coordinator].harness, 'dsh')
const result = query(output.env, 'fetch', id)
assert.equal(result.format, 'evidence-json')
const rows = JSON.parse(readFileSync(result.path, 'utf8'))
assert.ok(rows.some((r) => r.role === 'tool' && r.text === 'Evidence in tool output'))
assert.ok(!JSON.stringify(rows).includes('omitted-value'))
console.log('Mixed dsh → Pi → OpenCode, launch ACK, matching result and filtered evidence passed')

// Native dsh logs carry the tool call ID inside data.message.
const design = { ...env, ...dshShell({ agent: { session: outer }, callId: 'design' }) }
const designer = setup('pi', design)
designer.open('design')
await designer.flush()
handlers['session/event'](outer, {
  type: 'tool/result',
  data: {
    message: {
      role: 'tool',
      toolCallId: 'design',
      content: [{ type: 'text', text: command(design, 'receipt') }],
    },
  },
})
const handoff = { ...env, ...dshShell({ agent: { session: outer }, callId: 'after-design' }) }
const peer = setup('opencode', handoff)
peer.open('after-design')
await peer.flush()

// OpenCode may merge shell.env into an environment with old dsh values.
async function shell(callID) {
  const out = { env: { ...env, ...inherited } }
  await oc['shell.env']({ sessionID: 'reviewer', callID }, out)
  return out.env
}
const verified = await shell('verified')
const sub = setup('pi', verified)
sub.open('verified')
await sub.flush()
await oc['tool.execute.after'](
  { tool: 'bash', sessionID: 'reviewer', callID: 'verified' },
  { output: command(verified, 'receipt'), metadata: { exit: 0 } },
)
const next = await shell('next')
const recipient = setup('pi', next)
recipient.open('next')
await recipient.flush()
const callKey = (trace) => trace.split('-').slice(1, 3).join('/')
for (const [src, dst] of [
  [design.DSH_BARD_TRACEPARENT, handoff.DSH_BARD_TRACEPARENT],
  [verified.BARD_TRACEPARENT, next.BARD_TRACEPARENT],
]) {
  let calls
  for (let i = 0; i < 80; i++) {
    calls = query(env, 'topology').calls
    if (calls?.[callKey(dst)]?.prior?.length) break
    await wait(150)
  }
  assert.deepEqual(calls[callKey(dst)].prior, [calls[callKey(src)].callee])
}
console.log('dsh native tool event and OpenCode shell result delivery passed')
