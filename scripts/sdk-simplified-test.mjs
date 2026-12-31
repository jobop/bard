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
  async publishSnapshot(alias, value) { writes.push({alias, value}) },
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

// A queued update must retain its own cutoff. Count UTF-8 and JSON escapes
// exactly and keep the last successful view after a one-byte overflow.
const checkpoint = { role:'user', content:'约束😀\n"\\', summary:true }
const body = { view:'effective', through:'3', messages:[
  {role:'user', text:checkpoint.content, summary:true}, {role:'user', text:'prior'},
] }
const limit = Buffer.byteLength(JSON.stringify(body))
const captured = []
const effective = sessions({
  open: async () => ({max_session_upload_bytes:limit}),
  publishSnapshot: async (_, view, {metadata}) => captured.push({view, metadata}),
  finish: async () => {}, close() {},
}, {}, true, 'dsh', 'effective')
const prompt = {role:'user',content:'prior'}
await effective.open('session', first).ready
effective.capture('session', () => old, '2')
await effective.capture('session', () => [checkpoint, prompt], '3')
assert.deepEqual(captured, [{view:body, metadata:{view:'effective', through:'3'}}])
await effective.capture('session', () => [{...checkpoint, content:checkpoint.content + '!'}, prompt], '4')
assert.equal(captured.length, 1)
await effective.open('session', second).ready
await effective.capture('session', () => [prompt], '5')
await effective.capture('session', () => [checkpoint], '6')
assert.equal(captured.length, 1)
await effective.capture('session', () => [checkpoint, {role:'user',content:'new'}], '7')
assert.deepEqual(captured[1].view.messages, [{role:'user',text:'new'}])
await effective.close()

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

const failures = []
const safe = new Bard({socket:join(tmpdir(),'missing-bard.sock'), onError:op=>failures.push(op)})
let ran = 0
assert.equal(await safe.withSession('down', async scope => {
  ran++
  assert.ok(scope.error)
  assert.equal(scope.active, undefined)
  assert.equal(await scope.publish({}), undefined)
  assert.equal(await scope.dispatch(), undefined)
  return 42
}), 42)
assert.equal(ran, 1)
assert.deepEqual(failures, ['open'])
const strict = new Bard({strict:true, socket:join(tmpdir(),'missing-bard.sock')})
await assert.rejects(strict.withSession('down', () => ran++))
assert.equal(ran, 1)
assert.equal(await b.withSession('test', () => 17), 17)
safe.open = async () => ({session:'p/test'})
safe.finish = async () => { throw Error('finish') }
safe.publish = async () => { throw Error('offline') }
await safe.withSession('test', async scope => {
  assert.equal(await scope.publish({}), undefined)
  assert.match(scope.error.message, /offline/)
})
assert.deepEqual(failures, ['open','publish','finish'])
console.log('SDK fail-open, strict mode and application errors passed')
