import { Bard } from '../../sdk/typescript/index.ts'
import { createInterface } from 'node:readline'
import assert from 'node:assert/strict'

const lines = createInterface({ input: process.stdin })[Symbol.asyncIterator]()
const { server, store, active, sid, outboxDir, resume } = JSON.parse((await lines.next()).value)
const common = { server, store, harness: 'x-load' }
const sender = new Bard({ ...common, publisher: 'ts', outboxDir })
if (resume) {
  assert.equal(await sender.flush(), 2)
  assert.equal(await sender.flush(), 0)
  await sender.append('events', 3, { index: 3 })
} else {
  const client = new Bard({ ...common, publisher: 'reader0', topologyCacheSeconds: 60 })
  assert.equal((await client.upstream(active)).sessions[sid].readable, true)
  console.log('ready')
  await lines.next()
  const hint = await client.upstream(active)
  assert.equal(hint.stale, true)
  assert.deepEqual(hint.sessions[sid], { readable: false })
  await assert.rejects(client.fetch(active, sid), /stale/)
  await assert.rejects(client.upstream({ ...active, invocation: active.invocation + '0' }))
  for (const index of [1, 2]) await assert.rejects(sender.append('events', index, { index }), /queued/)
  await assert.rejects(sender.append('events', 1, { index: 0 }), /conflict/)
  client.close()
}
sender.close()
process.stdin.destroy()
