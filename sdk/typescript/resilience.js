import { createHash } from 'node:crypto'
import { mkdirSync, lstatSync } from 'node:fs'
import { join } from 'node:path'
import { createRequire } from 'node:module'

const hash = value => createHash('sha256').update(JSON.stringify(value)).digest('hex')
const now = () => Math.floor(Date.now() / 1000)
function transient(error) {
  const code = error.status ?? error.$metadata?.httpStatusCode
  return code === 202 || code === 408 || code === 429 || (code >= 500 && code < 600) ||
    ['ECONNREFUSED', 'ECONNRESET', 'EPIPE', 'EHOSTUNREACH', 'ENETUNREACH', 'EAI_AGAIN',
      'ENOTFOUND', 'ETIMEDOUT', 'ABORT_ERR'].includes(error.code) || error.name === 'TimeoutError'
}

export class Hints {
  constructor(seconds = 0) {
    if (!Number.isInteger(seconds) || seconds < 0 || seconds > 3600) throw Error('topologyCacheSeconds must be 0..3600')
    this.seconds = seconds
    this.views = new Map()
  }

  async lookup(params, request) {
    if (!this.seconds) return request()
    const key = hash(params)
    let view
    try {
      view = await request()
    } catch (error) {
      const cached = this.views.get(key)
      if (transient(error) && cached?.until > Date.now() / 1000) return JSON.parse(cached.raw)
      this.views.delete(key)
      throw error
    }
    this.views.delete(key)
    const until = Math.min(Date.now() / 1000 + this.seconds, view.cache_until ?? 0)
    if (until > Date.now() / 1000 && view.upstream_status !== 'disabled') {
      const sessions = Object.fromEntries(Object.keys(view.sessions ?? {}).map(id => [id, { readable: false }]))
      const raw = JSON.stringify({ stale: true, upstream_status: 'stale', recall: view.recall ?? [], sessions })
      if (Buffer.byteLength(raw) <= 65536) {
        this.views.set(key, { raw, until })
        if (this.views.size > 128) this.views.delete(this.views.keys().next().value)
      }
    }
    return view
  }
}

// Serialize replay per client. Never hold a database transaction during network I/O.
export class Outbox {
  constructor(dir, scope) {
    const { DatabaseSync } = createRequire(import.meta.url)('node:sqlite')
    mkdirSync(dir, { recursive: true, mode: 0o700 })
    const stat = lstatSync(dir)
    if (!stat.isDirectory() || (process.platform !== 'win32' && (stat.mode & 0o077))) {
      throw Error('use a private outbox directory')
    }
    this.db = new DatabaseSync(join(dir, 'node-' + hash(scope) + '.sqlite'))
    this.db.exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
      PRAGMA secure_delete=ON;
      CREATE TABLE IF NOT EXISTS pending(id INTEGER PRIMARY KEY AUTOINCREMENT, alias TEXT, rev INTEGER,
        args TEXT, body BLOB, created INTEGER, deadline INTEGER, UNIQUE(alias,rev));`)
    this.tail = Promise.resolve()
  }

  close() {
    this.closed = true
    this.tail.then(() => this.db.close())
  }

  schedule(fn) {
    if (this.closed) throw Error('closed outbox')
    const run = this.tail.then(fn)
    this.tail = run.catch(() => {})
    return run
  }

  enqueue(send, op, alias, rev, body, options) {
    const args = JSON.stringify([op, options])
    this.db.exec('BEGIN IMMEDIATE')
    let target
    try {
      const prev = this.db.prepare('SELECT id,args,body FROM pending WHERE alias=? AND rev=?').get(alias, rev)
      if (prev) {
        if (prev.args !== args || !body.equals(prev.body)) throw Error('409: pending revision conflict')
        target = prev.id
      } else {
        const { count, size } = this.db.prepare('SELECT count(*) count, coalesce(sum(length(body)+length(cast(args as blob))),0) size FROM pending').get()
        if (count >= 256 || size + body.length + Buffer.byteLength(args) > (64 << 20)) throw Error('outbox full')
        target = this.db.prepare('INSERT INTO pending(alias,rev,args,body,created,deadline) VALUES(?,?,?,?,?,?)')
          .run(alias, rev, args, body, now(), now() + 86400).lastInsertRowid
      }
      this.db.exec('COMMIT')
    } catch (error) {
      this.db.exec('ROLLBACK')
      throw error
    }
    return this.drain(send, alias, target)
  }

  async drain(send, only = null, target = null) {
    let count = 0
    for (;;) {
      const row = this.db.prepare('SELECT * FROM pending WHERE (? IS NULL OR alias=?) ORDER BY id LIMIT 1').get(only, only)
      if (!row) {
        if (target !== null) throw Error('outbox claimed by another writer')
        return count
      }
      const { id, alias, rev, args, body, deadline } = row
      const [op, options] = JSON.parse(args)
      const cap = until => this.db.prepare('UPDATE pending SET deadline=min(deadline,?) WHERE id=?').run(until, id)
      let result
      try {
        if (deadline <= now()) throw Error('outbox item expired')
        result = await send(op, alias, rev, Buffer.from(body), options, cap, row.created)
      } catch (error) {
        if (transient(error)) throw Error(`queued ${alias}@${rev}, publication not confirmed, retry flush()`, { cause: error })
        this.db.prepare('DELETE FROM pending WHERE id=?').run(id)
        throw error
      }
      this.db.prepare('DELETE FROM pending WHERE id=?').run(id)
      count++
      if (id === target) return result
    }
  }
}
