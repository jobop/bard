// One HTTP delivery to a TypeScript worker, with at-least-once transport.
import {createServer} from 'node:http'
import {readFileSync} from 'node:fs'
import assert from 'node:assert/strict'
import {Bard, extractHeaders, kafkaHeaders, grpcMetadata} from '../../sdk/typescript/index.ts'

const {binary, socket} = JSON.parse(readFileSync(0, 'utf8'))
const sdk = new Bard({binary, socket, harness: 'x-orders'})
const server = createServer(async (req, res) => {
  try {
    const headers = extractHeaders(req.headers)
    assert(!('authorization' in headers))
    const active = await sdk.open('orders', headers)
    const retry = await sdk.open('orders', kafkaHeaders({headers}, [['tenant', Buffer.from('sample')]]))
    assert.deepEqual(active, retry)
    assert.deepEqual(extractHeaders(grpcMetadata(active)), active.headers)
    assert.throws(() => extractHeaders([['traceparent','a'], ['TraceParent','b']]))
    const snapshot = await sdk.append('orders', 1, {type: 'created'})
    await sdk.finish('orders', active)
    await assert.rejects(sdk.dispatch('orders', active), /already finished/)
    res.end(JSON.stringify({active, snapshot}))
  } catch (error) {
    console.error(error)
    res.writeHead(500).end()
    process.exitCode = 1
  } finally {
    server.close()
  }
})
server.listen(0, '127.0.0.1', () => console.log(server.address().port))
