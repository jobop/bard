// Read the task from stdin. The host has no Bard CLI or daemon.
import { readFileSync, existsSync } from 'node:fs'
import assert from 'node:assert/strict'

const { Bard } = await import(process.argv[2] || '../../sdk/typescript/index.ts')
const { server, store, headers } = JSON.parse(readFileSync(0, 'utf8'))
const client = await Bard.create({ server, store, publisher: 'team', harness: 'x-worker' })
let file
try {
  const job = await client.open('job', headers)
  assert.deepEqual(await client.open('job', headers), job)
  const view = await client.upstream(job)
  assert.deepEqual(Object.keys(view.sessions), ['host/root'])
  assert.equal(view.sessions['host/root'].description, '需求')
  file = (await client.fetch(job, 'host/root')).path
  const { value } = JSON.parse(readFileSync(file))
  await client.append('log', 1, { value })
  await client.append('log', 2, { done: true })
  if (store.type === 's3') {
    await assert.rejects(client.append('log', 2, { done: false }), /409/)
    await assert.rejects(client.append('log', 4, { gap: true }), /409/)
    assert.throws(() => new Bard({ server, store: { ...store, endpoint: '192.0.2.1' },
      publisher: 'team', harness: 'x-worker' }), /loopback/)
    const wrong = new Bard({ server, store: { ...store, bucket: 'wrong-test' },
      publisher: 'team', harness: 'x-worker' })
    await assert.rejects(wrong.fetch(job, 'host/root'), /untrusted/)
    wrong.close()
  }
  const pub = await client.publish('job', 1, { answer: value * 2 }, { description: '结果' })
  await client.finish('job', job)
  process.stdout.write(JSON.stringify(pub))
} finally {
  client.close()
}
assert.ok(!existsSync(file))
