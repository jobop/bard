// End-to-end fixture for scripts/discovery-test.sh. All consumers use one trace.
import assert from 'node:assert/strict'
import { once } from 'node:events'
import { createServer } from 'node:http'
import { setup } from './sdk.js'

const alice = { BARD_OTLP_PORT: '19431' }
const bob = { BARD_OTLP_PORT: '19432' }
const a = setup('opencode', alice)
const first = setup('dsh', alice, a.headers('review', 'first'))
first.open('fix')
a.receive('review', 'first')

const ids = {}
const key = parent => parent.split('-').slice(1, 3).join('/')
const server = createServer(async (req, res) => {
  const branch = req.url.slice(1)
  const b = setup('pi', bob, req.headers)
  const session = branch === 'c' ? 'sibling' : 'demo'
  b.open(session)
  ids[branch] = key(req.headers.traceparent)
  if (branch === 'b') {
    const child = b.shell(session, 'nested', { loadUpstream: true })
    assert.equal(child.BARD_BAGGAGE, 'bard.load_upstream=false')
    const d = setup('dsh', { ...alice, ...child })
    d.open('fix')
    ids.d = key(child.BARD_TRACEPARENT)
    await d.flush()
  }
  await b.flush()
  res.end()
})
server.listen(0, '127.0.0.1')
await once(server, 'listening')
async function issue(branch, options) {
  const headers = a.headers('review', branch, options)
  const res = await fetch('http://127.0.0.1:' + server.address().port + '/' + branch, { headers })
  assert.ok(res.ok)
  await res.text()
}
try {
  await Promise.all([issue('b', { loadUpstream: false }), issue('c')])
  a.receive('review', 'b')
  await issue('again', { loadUpstream: true })
  await Promise.all([a.flush(), first.flush()])
  assert.equal(new Set(Object.values(ids).map(id => id.split('/')[0])).size, 1)
  assert.equal(new Set(Object.values(ids)).size, 4)
  console.log(JSON.stringify(ids))
} finally {
  server.close()
}
