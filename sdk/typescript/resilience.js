import { createHash } from 'node:crypto'
import { mkdirSync, lstatSync } from 'node:fs'
import { join } from 'node:path'
import { createRequire } from 'node:module'

const hash = value => createHash('sha256').update(JSON.stringify(value)).digest('hex')
const now = () => Math.floor(Date.now() / 1000)
function transient(error) {
  const code = error.status ?? error.$metadata?.httpStatusCode
  return (code >= 200 && code < 300) || code === 408 || code === 429 || (code >= 500 && code < 600) ||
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

// Serialize replay per alias. Never hold a database transaction during network I/O.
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
    this.tails = new Map()
    this.slots = 4
    this.waiters = []
  }

  close() {
    if (this.closed) return
    this.closed = true
    Promise.allSettled(this.tails.values()).then(() => this.db.close())
  }

  schedule(alias, fn) {
    if (this.closed) throw Error('closed outbox')
    const run = (this.tails.get(alias) ?? Promise.resolve()).then(fn, fn)
    this.tails.set(alias, run)
    const clear = () => { if (this.tails.get(alias) === run) this.tails.delete(alias) }
    run.then(clear, clear)
    return run
  }

  async flush(send) {
    const aliases = new Set(this.tails.keys())
    for (const { alias } of this.db.prepare('SELECT alias FROM pending GROUP BY alias ORDER BY min(id)').all()) aliases.add(alias)
    const runs = await Promise.allSettled(Array.from(aliases, alias => this.schedule(alias, () => this.drain(send, alias))))
    const failures = runs.filter(run => run.status === 'rejected').map(run => run.reason)
    if (failures.length > 1) throw new AggregateError(failures, failures.map(error => error.message).join(', '))
    if (failures.length) throw failures[0]
    return runs.reduce((n, run) => n + run.value, 0)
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
    return this.drain(send, alias, target, rev)
  }

  async drain(send, alias, target = null, revision = null) {
    let count = 0
    for (;;) {
      // A repaired append must precede its already queued successor.
      const row = this.db.prepare('SELECT * FROM pending WHERE alias=? ORDER BY rev LIMIT 1').get(alias)
      if (!row) {
        if (target !== null) throw Error('outbox claimed by another writer')
        return count
      }
      const { id, rev, args, body, deadline } = row
      const [op, options] = JSON.parse(args)
      const cap = until => this.db.prepare('UPDATE pending SET deadline=min(deadline,?) WHERE id=?').run(until, id)
      let result
      if (this.slots) this.slots--
      else await new Promise(resolve => this.waiters.push(resolve))
      try {
        if (deadline <= now()) throw Error('outbox item expired')
        result = await send(op, alias, rev, Buffer.from(body), options, cap, row.created)
      } catch (error) {
        const retry = transient(error)
        if (!retry) this.db.prepare('DELETE FROM pending WHERE id=?').run(id)
        if (target !== null && id !== target) {
          const reason = retry ? 'pending' : 'rejected: ' + error.message
          throw Error(`queued ${alias}@${revision}, blocked by ${alias}@${rev} (${reason})`, { cause: error })
        }
        if (retry) throw Error(`queued ${alias}@${rev}, publication not confirmed, retry flush()`, { cause: error })
        throw Object.assign(Error(`rejected ${alias}@${rev}: ${error.message}`, { cause: error }), { status: error.status })
      } finally {
        if (this.waiters.length) this.waiters.shift()()
        else this.slots++
      }
      this.db.prepare('DELETE FROM pending WHERE id=?').run(id)
      count++
      if (id === target) return result
    }
  }
}
