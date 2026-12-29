// Use the same registry faults and SQLite visibility checks as Python.
import assert from 'node:assert/strict'
import { Bard } from '../sdk/typescript/index.ts'

const [, , server, store] = process.argv
const sender = () => new Bard({ publisher: 'queuets', server, store, outboxDir: 'queuets' })
let client = sender()
try {
  for (const alias of ['short', 'large', 'invalid']) {
    const queued = new RegExp('queued ' + alias + '@1')
    await assert.rejects(client.publish(alias, 1, {}), queued)
  }
  await assert.rejects(client.flush(), /queued short@1/)
  client.close()
  client = sender()
  assert.equal(await client.flush(), 3)
  assert.equal(await client.flush(), 0)
  await assert.rejects(client.publish('prior', 1, {}, { description: 'x'.repeat(257) }), /queued prior@1/)
  await assert.rejects(client.publish('prior', 2, {}), /queued prior@2, blocked by prior@1 \(rejected/)
  assert.equal(await client.flush(), 1)
  await assert.rejects(client.append('gap', 1, {}, { description: 'x'.repeat(257) }), /queued gap@1/)
  await assert.rejects(client.append('gap', 2, {}), /queued gap@2, blocked by gap@1 \(rejected/)
  assert.equal((await client.append('gap', 1, {})).meta.count, 1)
  assert.equal(await client.flush(), 1)
  assert.equal((await client.append('gap', 3, {})).meta.count, 3)
  const [first, second, other] = await Promise.all([
    client.append('slow', 1, {}), client.append('slow', 2, {}), client.publish('fast', 1, {}),
  ])
  assert.deepEqual([first.meta.count, second.meta.count, other.meta.revision], [1, 2, 1])
} finally {
  client.close()
}
