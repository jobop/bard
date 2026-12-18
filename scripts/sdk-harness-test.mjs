// Run in the clean npm consumer by sdk-direct-test.py. PATH contains no bard.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { Bard } from '@jobop/bard-sdk'

const home = mkdtempSync(join(tmpdir(), 'bard-plugins-'))
const config = { server: process.argv[2], store: process.argv[3], publisher: 'plugins', publishSessions: true }
const env = process.env
for (const key of ['BARD_TRACEPARENT', 'BARD_BAGGAGE', 'BARD_SDK_ACTIVE', 'DSH_BARD_SDK_ACTIVE']) delete env[key]
env.BARD_SDK_CONFIG = join(home, 'config.json')
writeFileSync(env.BARD_SDK_CONFIG, JSON.stringify(config))
env.DSH_HOME = join(home, 'dsh')
env.PI_CODING_AGENT_DIR = join(home, 'pi')
env.XDG_CONFIG_HOME = home
const setup = fileURLToPath(new URL('./bundle/setup.js', import.meta.resolve('@jobop/bard-sdk')))
const load = path => import(pathToFileURL(join(home, path)))
function run(args, extra = {}, success = true) {
  const r = spawnSync(process.execPath, args, { env: { ...env, ...extra }, encoding: 'utf8', timeout: 10000 })
  assert.equal(r.status, success ? 0 : 1, r.stderr + r.stdout)
  return r.stdout
}
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
async function ready(fn) {
  for (let i = 0; i < 200; i++) {
    const value = fn()
    if (value) return value
    await sleep(10)
  }
  assert.fail('missing active delivery')
}

try {
  for (const target of ['dsh', 'pi', 'opencode']) {
    for (let i = 0; i < 2; i++) run([setup, 'install', target])
    const dir = join(home, target, 'skills/bard')
    assert.match(readFileSync(join(dir, 'SKILL.md'), 'utf8'), /scripts\/upstream.mjs/)
    assert.deepEqual(JSON.parse(run([join(dir, 'scripts/upstream.mjs')], {
      DSH_BARD_SDK_ACTIVE: '', BARD_SDK_ACTIVE: '',
    })), { status: 'no_upstream' })
  }
  run([setup, 'install', 'dsh', '../outside'], {}, false)
  const hooks = {}
  let resolver
  const dsh = await load('dsh/profiles/headless/node_modules/bard-otel/dsh.js')
  dsh.apply({ on: (name, fn) => hooks[name] = fn, shellEnv: { register: p => resolver = p.resolve } })
  const send = (id, type, data) => hooks['session/event']({ id, header: { parentSession: id !== 'a' } }, { type, data })
  send('a', 'user/message', { content: 'root evidence' })
  send('a', 'subagent/catalog', { childId: 'b' })
  send('b', 'assistant/message', { message: { content: [
    { type: 'text', text: 'child evidence' }, { type: 'thinking', text: 'secret' },
  ] } })
  send('b', 'subagent/catalog', { childId: 'c' })
  send('a', 'subagent/catalog', { childId: 'sibling' })
  const context = id => ready(() => resolver({ agent: { session: { id } } }).DSH_BARD_SDK_ACTIVE)
  const script = (active, op, ...args) => JSON.parse(run([
    join(home, 'dsh/skills/bard/scripts', op + '.mjs'), ...args,
  ], { DSH_BARD_SDK_ACTIVE: active }))
  const active = await context('c')
  const { sources } = script(active, 'upstream')
  assert.deepEqual(sources.map(s => [s.depth, s.readable]), [[1, true], [2, true]])
  const source = sources[0].session
  assert.deepEqual(script(active, 'fetch', source), { messages: [{ role: 'assistant', text: 'child evidence' }] })
  assert.equal(JSON.parse(run([join(home, 'dsh/skills/bard/scripts/fetch.mjs'), source],
    { DSH_BARD_SDK_ACTIVE: await context('sibling') }, false)).status, 'unavailable')
  await hooks.dispose()

  const client = new Bard({ ...config, harness: 'x-demo' })
  const api = await client.install('@jobop/bard-sdk/harness', { harness: 'x-demo', registerBard: api => api })
  await api.open('host').ready
  const job = await api.dispatch('host', 'task')
  env.BARD_TRACEPARENT = job.headers.traceparent
  const pi = await load('pi/extensions/bard.js')
  pi.default({ on: (name, fn) => hooks[name] = fn })
  const ctx = { sessionManager: { getSessionId: () => 'pi' } }
  hooks.session_start({}, ctx)
  const bash = { toolName: 'bash', input: { command: 'echo test' } }
  await hooks.tool_call(bash, ctx)
  assert.match(bash.input.command, /export BARD_SDK_ACTIVE=[\w-]+; echo test/)
  await hooks.session_shutdown()
  assert.ok(await api.receive('host', 'task'))
  assert.equal(await api.receive('host', 'task'), undefined)
  env.BARD_TRACEPARENT = (await api.dispatch('host', 'other')).headers.traceparent
  const oc = await (await load('opencode/plugins/bard.js')).Bard()
  const output = { env: {} }
  await oc['shell.env']({ sessionID: 'oc' }, output)
  assert.ok(output.env.BARD_SDK_ACTIVE)
  await oc.event({ event: { type: 'session.deleted', properties: { info: { id: 'oc' } } } })
  assert.ok(await api.receive('host', 'other'))
  await api.close()
  writeFileSync(env.BARD_SDK_CONFIG, '{}')
  assert.deepEqual(await (await load('opencode/plugins/bard.js')).Bard(), {})
  assert.equal(JSON.parse(run([join(home, 'pi/skills/bard/scripts/upstream.mjs')],
    { BARD_SDK_ACTIVE: active }, false)).status, 'unavailable')
  const file = join(home, 'pi/skills/bard/scripts/fetch.mjs')
  writeFileSync(file, 'custom')
  run([setup, 'install', 'pi'], {}, false)
  assert.equal(readFileSync(file, 'utf8'), 'custom')
  console.log('SDK plugin installation, direct recall and sibling isolation passed')
} finally {
  rmSync(home, { recursive: true, force: true })
}
