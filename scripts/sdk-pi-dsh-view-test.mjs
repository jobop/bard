import assert from 'node:assert/strict'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { Bard } from '../sdk/typescript/index.ts'
import { apply } from '../sdk/typescript/harness/dsh.js'
import pi from '../sdk/typescript/harness/pi.js'

const user = { role: 'user', content: 'continue' }
const answer = { role: 'assistant', timestamp: 1720000000000, content: [
  { type: 'thinking', text: 'private' }, { type: 'text', text: 'done' },
] }
const expected = [
  { role: 'user', text: 'no retries', summary: true },
  { role: 'user', text: 'continue' },
  { role: 'assistant', text: 'done' },
]

for (const config of [{ transport: 'daemon' }, { server: 'http://localhost', store: 'http://localhost' }]) {
  test('Pi and DSH effective views with mocked ' + (config.transport ?? 'direct') + ' publisher', async t => {
    const dir = mkdtempSync(join(tmpdir(), 'bard-view-'))
    const old = process.env.BARD_SDK_CONFIG
    t.after(() => {
      if (old === undefined) delete process.env.BARD_SDK_CONFIG
      else process.env.BARD_SDK_CONFIG = old
      rmSync(dir, { recursive: true, force: true })
    })
    process.env.BARD_SDK_CONFIG = join(dir, 'config.json')
    writeFileSync(process.env.BARD_SDK_CONFIG, JSON.stringify({ ...config, publishSessions: true }))
    const writes = []
    t.mock.method(Bard.prototype, 'open', async () => ({ max_session_upload_bytes: 1024 }))
    t.mock.method(Bard.prototype, 'publishSnapshot', async (_, snapshot) => writes.push(snapshot))
    t.mock.method(Bard.prototype, 'finish', async () => {})
    const warn = t.mock.method(console, 'warn', () => {})
    const events = {}
    const on = (name, fn) => { events[name] = fn }
    apply({ on, shellEnv: { register() {} } })
    let history = [
      { role: 'user', source: { kind: 'compact-checkpoint' }, content: [{ type: 'text', text: 'no retries' }] },
      { role: 'user', source: { kind: 'runtime-context' }, content: 'private' },
      { role: 'system', content: 'private' }, { role: 'tool', content: 'private' },
      { ...user, source: { kind: 'user' } }, answer,
    ]
    let reads = 0
    const session = {
      id: 'dsh',
      deriveMessages() { reads++; return history },
      readEvents() { throw Error('must not read replaced history') },
    }
    const send = (seq, message) => events['session/event'](session, { type: 'assistant/message', seq, data: { message } })
    const settled = () => events['tools/pre-execute']({ agent: { session } }, () => {})
    send(10, { content: [{ type: 'tool-call', name: 'read' }] })
    assert.equal(reads, 0)
    send(11, answer)
    history = [...history, { role: 'user', content: 'next turn' }]
    await settled()
    assert.equal(reads, 1)
    assert.deepEqual(writes, [{ view: 'effective', through: '11', messages: expected }])
    send(undefined, answer)
    await settled()
    session.deriveMessages = () => { throw Error('private') }
    send(12, answer)
    await settled()
    await events.dispose()

    pi({ on })
    const manager = {
      getSessionId: () => 'pi',
      getBranch() { throw Error('must not read replaced history') },
      buildSessionContext: () => ({ messages: [
        { role: 'compactionSummary', summary: 'no retries' },
        { role: 'branchSummary', summary: 'branch' },
        { role: 'toolResult', content: 'private' }, { role: 'custom', content: 'private' }, { ...user, summary: true },
      ] }),
    }
    const ctx = { sessionManager: manager }
    events.session_start({}, ctx)
    await events.message_end({ message: { role: 'assistant', content: [{ type: 'toolCall', name: 'read' }] } }, ctx)
    await events.message_end({ message: { ...answer, timestamp: 'private' } }, ctx)
    // Pi commits the assistant after the extension hook returns.
    const pending = events.message_end({ message: answer }, ctx)
    delete manager.buildSessionContext
    await pending
    await events.message_end({ message: answer }, ctx)
    await events.session_shutdown()
    assert.equal(writes.length, 2)
    assert.deepEqual(writes[1], { view: 'effective', through: String(answer.timestamp), messages: [
      expected[0], { role: 'user', text: 'branch', summary: true }, ...expected.slice(1),
    ] })
    assert.equal(warn.mock.callCount(), 4)
    assert.doesNotMatch(JSON.stringify(warn.mock.calls.map(c => c.arguments)), /private/)
  })
}
