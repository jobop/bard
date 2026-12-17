import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { readFileSync, writeFileSync, mkdirSync, copyFileSync, chmodSync } from 'node:fs'
import assert from 'node:assert/strict'

const run = promisify(execFile)

export async function consume({ name, sink, needs, env, strict = false, task, foreign = [] }) {
  const home = resolve('home-' + name)
  const cwd = resolve(home, 'work')
  const dir = home + '/.pi/agent'
  mkdirSync(cwd, { recursive: true })
  mkdirSync(dir + '/skills/bard', { recursive: true })
  const root = fileURLToPath(new URL('../', import.meta.url))
  copyFileSync(root + 'skills/bard/SKILL.md', dir + '/skills/bard/SKILL.md')
  copyFileSync(root + 'plugins/dist/pi.js', home + '/pi.js')
  const audit = home + '/cli.jsonl'
  mkdirSync(home + '/bin')
  copyFileSync(root + 'samples/observe-cli.cjs', home + '/bin/bard')
  chmodSync(home + '/bin/bard', 0o700)
  writeFileSync(audit, '')
  const id = process.env.BARD_TEST_MODEL
  writeFileSync(dir + '/models.json', JSON.stringify({ providers: { bridge: {
    api: 'openai-completions', apiKey: 'local', baseUrl: process.env.BARD_TEST_MODEL_URL,
    models: [{ id, name: 'live', contextWindow: 64000, maxTokens: 4096 }],
  } } }))
  const roles = needs.map((a) => a.role).join(' and ')
  const prompt = 'Take over release NORTH-52. The handoff omitted the approved signoff codes for ' + roles +
    (task ? '. ' + task.ask + ' Report the approval code and the result as RESULT=<integer>, with evidence.'
      : '. Report only those codes, with evidence.') + ' Never guess. Do not browse unrelated directories.'
  const request = run('pi', ['--offline', '-nc', '--session', sink.path, '-e', home + '/pi.js',
    '--provider', 'bridge', '--model', id, '-p', prompt], {
    cwd, timeout: 360000, env: { PATH: home + '/bin:' + process.env.PATH, HOME: home,
      SAMPLE_BARD: resolve('../bin/bard'), SAMPLE_LOG: audit, PI_CODING_AGENT_DIR: dir,
      NODE_COMPILE_CACHE: resolve('node-cache'),
      BARD_SOCKET: resolve('bob.sock'), ...env },
  })
  request.child.stdin.end()
  const { stdout } = await request
  const messages = readFileSync(sink.path, 'utf8').trim().split('\n').map(JSON.parse).map((r) => r.message).filter(Boolean)
  const ops = readFileSync(audit, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  console.log('CLI', name, JSON.stringify(ops))
  const files = verifyRecall({ name, needs, foreign, strict, task, id, messages, ops, stdout })
  console.log('LIVE', name, 'verified', roles)
  return files
}

// Check recorded operations and evidence separately from the final answer.
export function verifyRecall({ name, needs, foreign = [], strict, task, id, messages, ops, stdout }) {
  const calls = messages.filter((m) => m.role === 'assistant').flatMap((m) => m.content).filter((p) => p.type === 'toolCall')
  const tools = messages.filter((m) => m.role === 'toolResult').flatMap((m) => m.content).map((p) => p.text || '').join('\n')
  const found = ops.filter(o => o.op === 'upstream' && o.exit === 0).flatMap(o => o.sessions)
  const files = ops.filter(o => o.op === 'fetch' && o.exit === 0)
  assert.ok(found.length && files.length, name + ': discovery and fetch required')
  for (const file of files) {
    assert.ok(found.includes(file.session) && !foreign.some(a => a.id === file.session), name + ': outside upstream')
    assert.match(file.version, /^[a-f0-9]{64}$/)
    assert.equal(file.digest, file.version)
    assert.ok(file.size > 0)
  }
  if (strict) {
    assert.ok(calls.some(c => c.name === 'read' && c.arguments.path?.endsWith('bard/SKILL.md')), name + ': Skill missing')
    const replies = messages.filter(m => m.role === 'assistant')
    assert.ok(replies.length && replies.every(m => m.provider === 'bridge' && m.model === id &&
      !['error', 'aborted'].includes(m.stopReason)), name + ': invalid model response')
    for (const a of needs) {
      assert.ok(files.some(file => file.session === a.id), name + ': no fetch result for ' + a.id)
    }
  }
  for (const a of needs) {
    assert.ok(tools.includes(a.code) && stdout.includes(a.code), name + ': missing ' + a.role)
  }
  for (const a of foreign) {
    const context = name + ' foreign task ' + a.id
    assert.ok(!ops.some(o => o.sessions?.includes(a.id)), context + ' in CLI directory')
    assert.ok(!tools.includes(a.code), context + ' code in tool output')
    assert.ok(!tools.includes(a.id), context + ' ID in tool output')
    assert.ok(!stdout.includes(a.code), context + ' code in final answer')
    assert.ok(!stdout.includes(a.id), context + ' ID in final answer')
  }
  if (task) {
    const answers = [...stdout.matchAll(/\bRESULT\s*=\s*([0-9]+)\b/g)].map(m => Number(m[1]))
    assert.deepEqual(answers, [task.want], task.kind)
    console.log('BUSINESS', name, task.kind, answers[0], 'verified')
  }
  return files
}
