import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { readFileSync, writeFileSync, mkdirSync, copyFileSync } from 'node:fs'
import assert from 'node:assert/strict'

const run = promisify(execFile)

export async function consume({ name, sink, needs, env, strict = false }) {
  const cwd = resolve('work-' + name)
  const home = resolve('home-' + name)
  const dir = home + '/.pi/agent'
  mkdirSync(cwd)
  mkdirSync(dir + '/skills/bard', { recursive: true })
  const root = fileURLToPath(new URL('../', import.meta.url))
  copyFileSync(root + 'skills/bard/SKILL.md', dir + '/skills/bard/SKILL.md')
  copyFileSync(root + 'plugins/dist/pi.js', home + '/pi.js')
  const id = process.env.BARD_TEST_MODEL
  writeFileSync(dir + '/models.json', JSON.stringify({ providers: { bridge: {
    api: 'openai-completions', apiKey: 'local', baseUrl: process.env.BARD_TEST_MODEL_URL,
    models: [{ id, name: 'live', contextWindow: 64000, maxTokens: 4096 }],
  } } }))
  const roles = needs.map((a) => a.role).join(' and ')
  const prompt = 'Take over release NORTH-52. The handoff omitted the approved signoff codes for ' + roles +
    '. Report only those codes, with evidence. Never guess. Do not browse unrelated directories.'
  const request = run('pi', ['--offline', '-nc', '--session', sink.path, '-e', home + '/pi.js',
    '--provider', 'bridge', '--model', id, '-p', prompt], {
    cwd, timeout: 180000, env: { PATH: process.env.PATH, HOME: home, PI_CODING_AGENT_DIR: dir,
      NODE_COMPILE_CACHE: resolve('node-cache'),
      BARD_SOCKET: resolve('bob.sock'), ...env },
  })
  request.child.stdin.end()
  const { stdout } = await request
  const messages = readFileSync(sink.path, 'utf8').trim().split('\n').map(JSON.parse).map((r) => r.message).filter(Boolean)
  const calls = messages.filter((m) => m.role === 'assistant').flatMap((m) => m.content).filter((p) => p.type === 'toolCall')
  const tools = messages.filter((m) => m.role === 'toolResult').flatMap((m) => m.content).map((p) => p.text || '').join('\n')
  const used = (command) => calls.some((c) => c.arguments.command?.includes(command))
  assert.ok(used('bard upstream') && used('bard fetch'), name + ': discovery and fetch required')
  if (strict) {
    assert.ok(calls.some(c => c.name === 'read' && c.arguments.path?.endsWith('bard/SKILL.md')), name + ': Skill missing')
    assert.ok(messages.some(m => m.role === 'assistant' && m.provider === 'bridge' && m.model === id))
    for (const a of needs) {
      assert.ok(messages.some(m => m.role === 'toolResult' && !m.isError && m.content.some(p =>
        p.text?.includes(a.id) && p.text.includes('.snapshot'))), name + ': no fetch result for ' + a.id)
    }
  }
  for (const a of needs) {
    assert.ok(tools.includes(a.code) && stdout.includes(a.code), name + ': missing ' + a.role)
  }
  console.log('LIVE', name, 'verified', roles)
}
