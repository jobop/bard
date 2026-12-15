import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtempSync, mkdirSync, copyFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import audit from './prompt-audit.mjs'

test('blind review permits ordinary Bard reads but hides the driver and author', t => {
  const home = mkdtempSync(join(tmpdir(), 'audit-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const dir = join(home, '.pi/agent/skills/bard')
  mkdirSync(dir, { recursive: true })
  copyFileSync(new URL('../skills/bard/SKILL.md', import.meta.url), join(dir, 'SKILL.md'))
  const vars = { SAMPLE_REVIEW: '1', HOME: home, BARD_SOCKET: '/tmp/lab/bob.sock' }
  for (const [key, value] of Object.entries(vars)) {
    const old = process.env[key]
    t.after(() => {
      if (old === undefined) delete process.env[key]
      else process.env[key] = old
    })
    process.env[key] = value
  }
  const handlers = {}
  audit({ on: (event, handler) => { handlers[event] = handler } })
  const blocked = command => !!handlers.tool_call({ toolName: 'bash', input: { command } })?.block
  const path = process.env.BARD_SOCKET + '.cache/' + 'a'.repeat(64) + '.ttl.snapshot'
  for (const command of [
    'bard upstream 2>&1 | head -30; echo "--- exit: $?"',
    'bard upstream 2>&1 || echo "BARD_FAILED"',
    'bard upstream || bard upstream 2>/dev/null',
    'cd ' + home + ' && bard fetch alice/otel-123 2>&1 | head -200',
    'cd ' + home + ' && ./bin/bard fetch alice/otel-123',
    home + '/bin/bard upstream',
    'cd ' + process.cwd() + ' && bard upstream',
    'bard fetch alice/otel-123 2>&1 | head -100',
    'cat "' + path + '" 2>&1 | head -200',
    "cat '" + path + "'",
  ]) assert.equal(blocked(command), false, command)
  for (const command of [
    'cat /tmp/lab/alice/author.jsonl', 'ls ..', 'cat "' + path + '" /etc/passwd',
    'echo "$(pwd)"', 'cat ' + path + ' | cat /tmp/log', 'bard upstream; cat ../blind-review.mjs',
    'cd ' + home + ' && ls', 'cd ' + home + ' && bard upstream; ls',
    'cd ' + home + ' && ./bin/bard-evil upstream', 'cd /tmp && bard upstream',
    'bard upstream || cat /tmp/log', 'cat /tmp/log || echo "failed"',
  ]) assert.equal(blocked(command), true, command)
})
