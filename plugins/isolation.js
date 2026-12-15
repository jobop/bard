import { request } from 'node:http'

// Never return a failed telemetry callback to a harness.
export function isolated(fn, fallback) {
  return (...args) => {
    try {
      const result = fn(...args)
      return result?.then ? Promise.resolve(result).catch(() => fallback) : result
    } catch {
      return fallback
    }
  }
}

// A stalled local receiver must not build up work inside the harness.
// Both OTLP signals share the same in-flight limit and short cooldown.
export function receiver(port) {
  let active = 0
  let retryAt = 0
  return (path, type, bytes) => {
    if (active >= 16 || Date.now() < retryAt) return Promise.resolve(false)
    active++
    return new Promise((resolve) => {
      let req, timer, finished = false
      const done = (ok) => {
        if (finished) return
        finished = true
        clearTimeout(timer)
        active--
        if (!ok) retryAt = Date.now() + 1000
        resolve(ok)
      }
      try {
        req = request({
          hostname: '127.0.0.1', port, path, method: 'POST',
          headers: { 'Content-Type': type },
        }, (res) => {
          res.on('error', () => done(false))
          res.on('end', () => done(res.statusCode === 200))
          res.resume()
        })
        req.on('error', () => done(false))
        req.on('close', () => done(false))
        // An absolute deadline also covers a receiver that drips response bytes.
        timer = setTimeout(() => { done(false); req.destroy() }, 800)
        req.end(bytes)
      } catch {
        done(false)
        req?.destroy()
      }
    })
  }
}
