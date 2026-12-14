import { request } from 'node:http'
import { randomBytes } from 'node:crypto'
import { trace } from '@opentelemetry/api'

// Propagate a valid W3C parent without creating or exporting a recording span.
export function candidate(root, sequence) {
  const parent = trace.getSpanContext(root)
  const spanId = randomBytes(8).toString('hex')
  const context = trace.setSpanContext(root, { ...parent, spanId })
  return { context, traceId: parent.traceId, spanId, root: parent.spanId, sequence }
}

// Only opaque identifiers and logical positions reach the loopback receiver.
// Repeat the start on completion so batches may arrive in either order.
export function journal(port) {
  const queued = new Map()
  const sending = new Set()
  let scheduled
  function send() {
    clearImmediate(scheduled)
    scheduled = undefined
    if (!queued.size) return
    const logRecords = [...queued.values()]
    queued.clear()
    const payload = JSON.stringify({
      resourceLogs: [{ scopeLogs: [{ scope: { name: 'bard.shell' }, logRecords }] }],
    })
    const done = new Promise((resolve) => {
      const req = request({
        hostname: '127.0.0.1', port, path: '/v1/logs', method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      }, (res) => {
        res.on('error', resolve)
        res.on('end', resolve)
        res.resume()
      })
      req.on('error', resolve)
      req.setTimeout(800, () => req.destroy())
      req.end(payload)
    }).catch(() => {})
    sending.add(done)
    done.then(() => sending.delete(done))
  }
  return {
    note({ traceId, spanId, root, sequence }, received = 0) {
      queued.set(spanId, {
        traceId, spanId,
        attributes: [
          { key: 'bard.root', value: { stringValue: root } },
          { key: 'bard.dispatch', value: { intValue: String(sequence) } },
          { key: 'bard.receive', value: { intValue: String(received) } },
        ],
      })
      if (queued.size >= 256) send()
      else if (!scheduled) scheduled = setImmediate(send)
    },
    flush() {
      send()
      return Promise.all([...sending])
    },
  }
}
