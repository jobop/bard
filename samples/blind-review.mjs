import assert from 'node:assert/strict'
import { execFile, execFileSync } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { promisify } from 'node:util'
import { createRequire } from 'node:module'
import { setup } from '../plugins/sdk.js'

const require = createRequire(new URL('../plugins/package.json', import.meta.url))
const { W3CTraceContextPropagator } = require('@opentelemetry/core')
const { defaultTextMapSetter } = require('@opentelemetry/api')
const propagator = new W3CTraceContextPropagator()
const control = process.argv.includes('--control')
assert.ok(process.argv.slice(2).every(x => x === '--control'))
const authorPrompt = process.env.BARD_TEST_AUTHOR_PROMPT || '写一个小程序，题目你定，直接在当前目录写好并试一下。'
const reviewPrompt = '程序写好了，你看下行不行'
const model = process.env.BARD_TEST_MODEL
const bard = resolve('../bard')
const cli = (node, ...args) => JSON.parse(execFileSync(bard, ['--socket', node + '.sock', ...args], { timeout: 10000 }))
const digest = bytes => createHash('sha256').update(bytes).digest('hex')
const key = carrier => carrier.split('-').slice(1, 3).join('/')
const lines = path => readFileSync(path, 'utf8').split('\n').filter(Boolean).map(JSON.parse)
async function waitFor(check) {
  for (let i = 0; i < 80; i++) {
    const value = check()
    if (value) return value
    await delay(250)
  }
  throw new Error('Directory did not converge')
}

async function agent(node, carrier, prompt) {
  const home = mkdtempSync(resolve(tmpdir(), 'pi-'))
  const work = home + '/work'
  const dir = home + '/.pi/agent'
  const log = home + '/cli.jsonl'
  const before = new Set(readdirSync(node))
  try {
    mkdirSync(work)
    mkdirSync(dir + '/skills/bard', { recursive: true })
    copyFileSync('../package/SKILL.md', dir + '/skills/bard/SKILL.md')
    copyFileSync('../package/pi.js', home + '/pi.js')
    copyFileSync(new URL('prompt-audit.mjs', import.meta.url), home + '/audit.mjs')
    mkdirSync(home + '/bin')
    copyFileSync(new URL('observe-cli.cjs', import.meta.url), home + '/bin/bard')
    chmodSync(home + '/bin/bard', 0o700)
    writeFileSync(log, '')
    writeFileSync(dir + '/models.json', JSON.stringify({ providers: { bridge: {
      api: 'openai-completions', apiKey: 'local', baseUrl: process.env.BARD_TEST_MODEL_URL,
      models: [{ id: model, name: 'live', contextWindow: 64000, maxTokens: 4096 }],
    } } }))
    assert.deepEqual(readdirSync(work), [])
    const request = promisify(execFile)('pi', ['--offline', '-nc', '--session-dir', resolve(node),
      ...(node === 'bob' ? ['--tools', 'read,bash'] : []),
      '-e', home + '/audit.mjs', '-e', home + '/pi.js', '--provider', 'bridge', '--model', model, '-p', prompt], {
      cwd: work, timeout: 360000, env: { HOME: home, PATH: home + '/bin:' + process.env.PATH,
        SAMPLE_REVIEW: node === 'bob' ? '1' : '', PI_CODING_AGENT_DIR: dir, SAMPLE_BARD: bard, SAMPLE_LOG: log,
        BARD_SOCKET: resolve(node + '.sock'), BARD_TRACEPARENT: carrier },
    })
    request.child.stdin.end()
    const { stdout } = await request
    const files = readdirSync(node).filter(f => f.endsWith('.jsonl') && !before.has(f))
    assert.equal(files.length, 1)
    const path = resolve(node, files[0])
    const records = lines(path)
    const messages = records.map(r => r.message).filter(Boolean)
    assert.ok(messages.some(m => m.role === 'assistant' && m.model === model && m.provider === 'bridge'))
    assert.deepEqual(messages.filter(m => m.role === 'user').map(m => m.content.map(p => p.text).join('')), [prompt])
    const tools = messages.filter(m => m.role === 'assistant').flatMap(m => m.content).filter(p => p.type === 'toolCall')
    const actions = tools.map(p => [p.name, (p.arguments.command || p.arguments.path || '').slice(0, 180)])
    const promptAudit = JSON.parse(readFileSync(home + '/first-request.json'))
    assert.ok(promptAudit.skillListed, 'Skill description missing from initial request')
    const toolText = messages.filter(m => m.role === 'toolResult' && !m.isError)
      .flatMap(m => m.content).map(part => part.text || '')
    const result = { promptAudit, id: node + '/otel-' + digest('pi\0' + records[0].id).slice(0, 32),
      version: digest(readFileSync(path)), files: readdirSync(work), calls: lines(log), actions, answer: stdout.trim() }
    assert.equal(promptAudit.userMessages, 1)
    assert.equal(promptAudit.fullSkillIncluded, false)
    return { ...result, toolText }
  } finally {
    // The next process never receives this workspace, HOME, or stdout.
    rmSync(home, { recursive: true, force: true })
  }
}

// The script owns a real OTel root. Its control flow supplies the order,
// never a hand-built session graph or a summary of the writer's response.
const controller = setup('script', { BARD_OTLP_PORT: '24631' })
const root = randomUUID()
controller.open(root)
function issue(name) {
  const carrier = {}
  propagator.inject(controller.dispatch(root, name), carrier, defaultTextMapSetter)
  return carrier.traceparent
}
const first = issue('write')
await controller.flush()
console.log('TRACE', key(first), 'author prompt', authorPrompt)
// In the control, queue the review before consuming the writer's result.
const queued = control ? issue('review') : undefined
const author = await agent('alice', first, authorPrompt)
assert.ok(author.files.length, 'No program in producer workspace')
await waitFor(() => cli('alice', 'topology').sessions?.[author.id]?.version === author.version)
controller.receive(root, 'write')
const second = queued ?? issue('review')
await controller.flush()
assert.equal(first.split('-')[1], second.split('-')[1])
assert.notEqual(key(first), key(second))
console.log('TRACE', key(second), 'receiptBeforeDispatch', !control, 'review prompt', reviewPrompt)
const review = await agent('bob', second, reviewPrompt)
for (const [label, { toolText, ...report }] of [['alice', author], ['bob', review]]) {
  console.log(label, JSON.stringify(report))
}
controller.receive(root, 'review')
await controller.flush()
const call = await waitFor(() => cli('bob', 'topology').calls?.[key(second)])
const directory = cli('alice', 'topology')
const script = directory.sessions[call.caller]
assert.equal(script.harness, 'script')
assert.equal(script.readable, false)
assert.equal(directory.calls[key(first)].caller, call.caller)
assert.equal(directory.calls[key(first)].callee, author.id)
const events = await waitFor(() => {
  const rows = JSON.parse(readFileSync('alice.sock.state')).Events.filter(e => e.session === call.caller)
  return rows.length === 5 && rows.sort((a, b) => (a.sequence || 0) - (b.sequence || 0))
})
const [open, write, early, late, done] = events
const [received, dispatch] = control ? [late, early] : [early, late]
assert.ok(events.every(e => e.trace === first.split('-')[1] && e.harness === 'script'))
assert.deepEqual(events.map(e => e.sequence || 0), [0, 1, 2, 3, 4])
assert.deepEqual([open.kind, write.kind, received.kind, dispatch.kind, done.kind],
  ['open', 'dispatch', 'receive', 'dispatch', 'receive'])
assert.equal(write.parent, open.span)
assert.equal(dispatch.parent, open.span)
assert.equal(write.span, first.split('-')[2])
assert.equal(dispatch.span, second.split('-')[2])
assert.equal(received.parent, write.span)
assert.equal(done.parent, dispatch.span)
console.log('SCRIPT', JSON.stringify(events))
assert.equal(call.callee, review.id)
assert.deepEqual(call.prior || [], control ? [] : [author.id])
const view = cli('bob', 'upstream', review.id, key(second))
const readable = Object.keys(view.sessions || {}).filter(id => view.sessions[id].readable)
assert.deepEqual(readable, control ? [] : [author.id])
const fetched = review.calls.filter(c => c.op === 'fetch' && c.exit === 0)
const discovery = review.calls.some(c => c.op === 'upstream' && c.sessions?.includes(author.id))
const evidence = review.toolText.some(text => author.files.some(file => text.includes(file)) &&
  (text.includes('"type":"message"') || text.includes('"type":"session"')))
console.log('AUDIT', JSON.stringify({ call, readable, discovery, evidence, fetches: fetched.length,
  skillRead: review.toolText.some(text => text.includes('bard fetch NODE/ALIAS')) }))
if (control) {
  assert.ok(!discovery && !fetched.length && !evidence)
} else {
  assert.ok(discovery, 'Reviewer did not discover the author via bard upstream')
  assert.ok(fetched.length && fetched.every(f => f.session === author.id && f.digest === author.version && f.version === author.version),
    'No verified author snapshot fetched')
  assert.ok(evidence, 'No native record containing the filename reached the reviewer tools')
}
