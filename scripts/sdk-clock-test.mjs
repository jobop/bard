// Take over a Python caller without its process state, then return it to Python.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const { Bard } = await import(process.argv[2] || '../sdk/typescript/index.ts')
const { config, root, incoming, job, receipt } = JSON.parse(readFileSync(0, 'utf8'))
for (const suffix of ['/../other', '/%2e%2e', '//store', '/store?x', '/store#token']) {
  const url = 'https://gateway.example/base' + suffix
  assert.throws(() => new Bard({ ...config, store: url }), /base URL/)
  assert.throws(() => new Bard({ ...config, server: url }), /base URL/)
}
const client = new Bard(config)
try {
  await assert.rejects(client.dispatch('root', root), /recover/)
  assert.deepEqual(await client.open('root', incoming), root)
  await client.recover('root', receipt)
  await client.recover('root', job)
  assert.deepEqual(await client.receive('root', job), receipt)
  const jobs = await Promise.all(Array.from({ length: 12 }, () => client.dispatch('root', root)))
  assert.equal(new Set(jobs.map(item => item.span)).size, jobs.length)
  const results = await Promise.all(jobs.map(item => client.receive('root', item)))
  const finish = await client.finish('root', root)
  assert.deepEqual(await client.finish('root', root), finish)
  await assert.rejects(client.dispatch('root', root), /finished/)
  process.stdout.write(JSON.stringify({ job: jobs[0], receipt: results[0], finish }))
} finally {
  client.close()
}
