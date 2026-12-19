import assert from 'node:assert/strict'
import { sessions } from '../sdk/typescript/harness/runtime.js'
import { Bard } from '../sdk/typescript/index.ts'
import { setup } from '../sdk/typescript/harness/config.js'
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

let attempts = 0
const writes = [], finished = []
const host = sessions({
  async open(alias, h) {
    if (++attempts === 1) throw Error('offline')
    return { session: alias, invocation: h.traceparent }
  },
  async publish(alias, rev, value) { writes.push({alias, rev, value}) },
  async finish(alias) { finished.push(alias) },
  close() {}
}, {}, true)
const first = { traceparent: '00-' + '1'.repeat(32) + '-' + '2'.repeat(16) + '-01' }
const second = { traceparent: first.traceparent.replace('111', '555') }
const old = [{role:'user',content:'previous'}]
await host.open('same', first).ready
await host.snapshot('same', () => old)
assert.equal(attempts, 2)
assert.equal(writes.length, 1)
const fresh = await host.open('same', second).ready
assert.equal(fresh.invocation, second.traceparent)
assert.equal(host.open('same').active, fresh)
await host.snapshot('same', () => old)
assert.equal(writes.length, 1)
const current = [...old, {role:'user',content:'current'}]
await host.snapshot('same', () => current)
await host.snapshot('same', () => [...current, {role:'user',content:'follow-up'}])
assert.deepEqual(writes[2].value.messages.map(m => m.text), ['current','follow-up'])
assert.deepEqual(writes[1].value.messages, [{role:'user',text:'current'}])
assert.notEqual(writes[0].alias, writes[1].alias)
await host.close()
assert.equal(finished.length, 2)
const b = new Bard({server:'http://localhost'})
b.open = async () => ({})
b.finish = async () => { throw Error('cleanup') }
await assert.rejects(b.withSession('test', () => {throw Error('primary')}), /primary/)
const dir = mkdtempSync(join(tmpdir(), 'bard-plugin-'))
try {
  process.env.BARD_SDK_CONFIG = join(dir, 'plugin.json')
  writeFileSync(process.env.BARD_SDK_CONFIG, JSON.stringify({server:'http://localhost',
    store:{type:'s3',endpoint:'s3.example.org',bucket:'app-sessions'},localTools:[]}))
  const plugin = setup('pi', ['read'])
  assert.equal(plugin.local('read'), false)
  await plugin.close()
} finally { rmSync(dir, {recursive:true,force:true}) }
console.log('SDK retry, trace change, local tool override and S3 plugin settings passed')
