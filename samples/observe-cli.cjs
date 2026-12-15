#!/usr/bin/env node
// Test-only observation of the real CLI before a shell pipeline filters stdout.
const { spawnSync } = require('node:child_process')
const { appendFileSync, readFileSync } = require('node:fs')
const { createHash } = require('node:crypto')
const args = process.argv.slice(2)
const child = spawnSync(process.env.SAMPLE_BARD, args, { stdio: ['inherit', 'pipe', 'inherit'], maxBuffer: 16 << 20 })
const record = { op: args[0], exit: child.status }
if (record.op === 'fetch' && /^[a-z0-9_-]{1,48}\/[a-z0-9_-]{1,48}$/.test(args[1])) record.requested = args[1]
if (child.status === 0 && ['fetch', 'upstream', 'topology', 'local'].includes(record.op)) {
  const result = JSON.parse(child.stdout)
  if (record.op === 'fetch') {
    const bytes = readFileSync(result.path)
    Object.assign(record, { session: result.session, version: result.version, size: bytes.length,
      digest: createHash('sha256').update(bytes).digest('hex'), cached: result.cached })
  } else record.sessions = Object.keys(record.op === 'local' ? result : result.sessions || {})
}
appendFileSync(process.env.SAMPLE_LOG, JSON.stringify(record) + '\n')
if (child.stdout) process.stdout.write(child.stdout)
process.exitCode = child.status ?? 1
