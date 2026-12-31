import assert from 'node:assert/strict'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { Bard } from '../sdk/typescript/index.ts'
import { Bard as plugin } from '../sdk/typescript/harness/opencode.js'

const text = (text, extra = {}) => ({ type: 'text', text, ...extra })
const row = (id, role, parts, info = {}) => ({ info: { id, sessionID: 'oc', role, ...info }, parts })
const checkpoint = (id, body, extra) => [
  row('parent-' + id, 'user', [{ type: 'compaction' }]),
  row(id, 'assistant', [text(body)], { summary: true, parentID: 'parent-' + id, finish: 'stop', ...extra }),
]

for (const transport of ['direct', 'daemon']) test('OpenCode effective context with mocked ' + transport + ' publisher', async t => {
  const home = mkdtempSync(join(tmpdir(), 'bard-opencode-'))
  const original = process.env.BARD_SDK_CONFIG
  t.after(() => {
    if (original === undefined) delete process.env.BARD_SDK_CONFIG
    else process.env.BARD_SDK_CONFIG = original
    rmSync(home, { recursive: true, force: true })
  })
  process.env.BARD_SDK_CONFIG = join(home, 'plugin.json')
  const config = transport === 'daemon' ? { transport } : { server: 'http://localhost', store: 'http://localhost' }
  writeFileSync(process.env.BARD_SDK_CONFIG, JSON.stringify({ ...config, publishSessions: true }))
  const writes = []
  t.mock.method(Bard.prototype, 'open', async () => ({}))
  t.mock.method(Bard.prototype, 'publishSnapshot', async (_, body) => writes.push(body))
  t.mock.method(Bard.prototype, 'finish', async () => {})
  const rows = [
    row('old', 'user', [text('x'.repeat(2 << 20))]),
    ...checkpoint('first', 'old checkpoint'),
    ...checkpoint('second', 'keep the constraint'),
    row('question', 'user', [text('next'), text('private', { synthetic: true }), text('skip', { ignored: true })]),
    ...checkpoint('failed', 'failed checkpoint', { error: {} }),
    ...checkpoint('pending', 'partial checkpoint', { finish: undefined }),
    row('reply', 'assistant', [text('answer'), { type: 'reasoning', text: 'hidden' }]),
    row('future', 'user', [text('later turn')]),
    ...checkpoint('later', 'newer checkpoint'),
  ]
  let reads = 0
  const hooks = await plugin({ client: { session: { messages: async () => { reads++; return { data: rows } } } } })
  const emit = (type, properties) => hooks.event({ event: { type, properties } })
  const assistant = (id, completed = 1) => emit('message.updated', {
    info: { id, role: 'assistant', sessionID: 'oc', time: { completed } },
  })
  // The CLI can exit before the second completion event's write finishes.
  // A resumed session need not have delivered a session.created event.
  await emit('message.updated', { info: { sessionID: 'oc', role: 'assistant', id: 'reply', finish: 'stop' } })
  assert.equal(writes.length, 1)
  await assistant('reply')
  assert.equal(writes.length, 1)
  const expected = [
    { role: 'user', summary: true, text: 'keep the constraint' },
    { role: 'user', text: 'next' },
    { role: 'assistant', text: 'answer' },
  ]
  assert.equal(writes[0].view, 'effective')
  assert.equal(writes[0].through, 'reply')
  assert.deepEqual(writes[0].messages, expected)

  // A pre-tool read can race persistence of the part. Pin the in-flight message.
  await assistant('reply', 0)
  const before = () => hooks['tool.execute.before']({ sessionID: 'oc', tool: 'bash', callID: 'call' })
  await Promise.all([before(), before()])
  assert.equal(reads, 2)
  assert.deepEqual(writes[1], writes[0])
  await emit('message.part.updated', { part: { type: 'tool', messageID: 'reply', sessionID: 'oc', tool: 'read' } })
  await assistant('reply')
  assert.equal(reads, 2)

  // Without an observed streaming event, resolve the call from the stored part.
  rows.find(r => r.info.id === 'reply').parts.push({ type: 'tool', callID: 'call', text: 'private' })
  await before()
  assert.deepEqual(writes[2], writes[0])

  const warn = t.mock.method(console, 'warn', () => {})
  await assistant('missing')
  rows.find(r => r.info.id === 'second').parts[0].ignored = true
  await assistant('reply')
  rows.splice(rows.findIndex(r => r.info.id === 'parent-second'), 1)
  await assistant('reply')
  rows.length = 1
  rows.push(row('plain', 'assistant', [text('response')]))
  await assistant('plain')
  assert.equal(writes.length, 3)
  assert.equal(warn.mock.callCount(), 4)
  assert.match(warn.mock.calls[3].arguments.join(' '), /effective.*\d+ bytes.*1048576/)
  rows[0].parts = [text('short prompt')]
  await assistant('plain')
  assert.deepEqual(writes[3], { view: 'effective', through: 'plain', messages: [
    { role: 'user', text: 'short prompt' }, { role: 'assistant', text: 'response' },
  ] })
  await emit('session.deleted', { info: { id: 'oc' } })
})
