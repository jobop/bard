import { Lifecycle } from './lifecycle.js'
import { Hints, Outbox } from './resilience.js'
import { S3 } from './s3.js'
import http from 'node:http'
import https from 'node:https'
import { createHash, randomUUID } from 'node:crypto'
import { readFileSync, mkdtempSync, rmSync } from 'node:fs'
import { writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const validName = value => typeof value === 'string' && /^[a-z0-9][a-z0-9_-]{0,47}$/.test(value)
const digest = data => createHash('sha256').update(data).digest('hex')
const maxBytes = 64 << 20
const invalidReply = message => Object.assign(Error(message), { status: 200 })

// A discovered endpoint never inherits another endpoint’s credentials.
class Endpoint {
  constructor(url, publisher, namespace, timeout, tls, auth) {
    // Check raw segments before URL can silently collapse dot segments.
    const match = /^https?:\/\/([^/?#@%\\\s]+)((?:\/[a-zA-Z0-9._~-]+)*)\/?$/.exec(url)
    if (!match || match[1].endsWith(':') || match[2].split('/').some(s => s === '.' || s === '..'))
      throw Error('expected an HTTP(S) base URL')
    const u = new URL(url)
    if (u.port === '0') throw Error('invalid HTTP port')
    this.prefix = match[2]
    this.address = u.host + (u.port ? '' : (u.protocol === 'https:' ? ':443' : ':80')) + this.prefix
    this.url = u.protocol + '//' + this.address
    this.transport = u.protocol === 'https:' ? https : http
    this.headers = { 'Bard-Node': publisher, 'Bard-Namespace': namespace }
    this.timeout = timeout
    this.options = { hostname: u.hostname.replace(/^\[|\]$/g, ''), port: u.port || undefined }
    if (tls || auth) {
      if (tls && Object.keys(tls).some(k => !['ca', 'serverName'].includes(k))) throw Error('unsupported TLS option')
      if (this.transport !== https && (tls || !['127.0.0.1', '::1'].includes(this.options.hostname))) throw Error('TLS is required for credentials')
      if (tls?.ca) this.options.ca = readFileSync(tls.ca)
      if (tls?.serverName) this.options.servername = tls.serverName
      if (auth) {
        const [name, value] = auth
        if (!/^(authorization|x-[a-z0-9-]+)$/i.test(name)) throw Error('invalid Store auth header')
        this.headers[name] = value
      }
    }
  }

  async request(path, method, data, headers, size) {
    const res = await new Promise((resolve, reject) => {
      const req = this.transport.request({ ...this.options, method, path: this.prefix + path,
        headers: { ...this.headers, ...headers }, signal: AbortSignal.timeout(this.timeout)
      }, resolve)
      req.on('error', reject)
      req.end(data)
    })
    const chunks = []
    let length = 0
    if (res.statusCode !== 200) {
      // Preserve the rejection status even if a gateway sends a huge or truncated error page.
      let detail = ''
      try {
        for await (const part of res) {
          detail += part.toString().slice(0, 512 - detail.length)
          if (detail.length === 512) break
        }
      } catch { /* The status line is sufficient. */ }
      throw Object.assign(Error(path + ': HTTP ' + res.statusCode + ': ' + detail), { status: res.statusCode })
    }
    const limit = size ?? maxBytes
    for await (const part of res) {
      length += part.length
      if (length > limit) throw invalidReply('oversized Bard response')
      chunks.push(part)
    }
    const body = Buffer.concat(chunks)
    if (size === undefined) {
      try { return JSON.parse(body.toString()) }
      catch { throw invalidReply('invalid Bard response') }
    }
    if (body.length !== size || res.headers.etag !== '"' + digest(body) + '"') throw Error('invalid snapshot size or ETag')
    return body
  }

  post(path, obj) {
    return this.request(path, 'POST', JSON.stringify(obj), { 'Content-Type': 'application/json' })
  }
}

export class Direct {
  constructor(config) {
    const { publisher, namespace = 'default', server, store, timeout = 15000, tls, storeTLS = tls, storeAuth } = config
    if (!validName(publisher) || !validName(namespace)) throw Error('invalid publisher or namespace')
    if (store === undefined && (storeAuth || config.storeTLS || config.outboxDir))
      throw Error('Store credentials, TLS overrides and outbox require a Store')
    this.s3 = typeof store === 'object'
    if (this.s3 && (config.storeTLS || storeAuth)) throw Error('HTTP credentials cannot be used with S3')
    if (config.readers?.length && !storeAuth) {
      throw Error('reader restrictions require Store authentication')
    }
    this.config = { ...config, readers: config.readers?.length ? config.readers.slice() : (storeAuth ? [publisher] : []) }
    this.server = new Endpoint(server, publisher, namespace, timeout, tls)
    this.clock = new Lifecycle(this.server, publisher, config.harness)
    this.store = store === undefined ? undefined : this.s3 ? new S3(store, namespace, timeout) : new Endpoint(store, publisher, namespace, timeout, storeTLS, storeAuth)
    this.hints = new Hints(config.topologyCacheSeconds)
    if (config.outboxDir && config.publishSessions !== false) {
      this.outbox = new Outbox(config.outboxDir, [server, this.store.address, this.s3 ? 's3' : store,
        namespace, publisher, config.harness, this.config.readers ?? []])
    }
  }

  flush() {
    return this.outbox ? this.outbox.flush(this.send.bind(this)) : Promise.resolve(0)
  }

  lifecycle(op, params) {
    return this.clock.send(op, params)
  }

  async write(op, alias, revision, body, { description, metadata }) {
    if (!this.store || this.config.publishSessions === false) throw Error('session publication disabled')
    if (!validName(alias)) throw Error('invalid alias')
    const options = { description, metadata }
    if (this.outbox) return this.outbox.schedule(alias, () =>
      this.outbox.enqueue(this.send.bind(this), op, alias, revision, body, options))
    return this.send(op, alias, revision, body, options)
  }

  async send(op, alias, revision, body, { description, metadata }, cap, created) {
    const version = digest(body)
    const { harness, publisher, readers } = this.config
    const ticket = await this.server.post('/sdk/prepare', {
      alias, harness, revision, size: body.length, version, description, metadata, readers,
      queued_at: created, address: this.s3 ? undefined : this.store.url, s3: this.s3 ? this.store.address : undefined
    })
    const { session, meta } = ticket ?? {}
    if (ticket?.store !== (this.s3 ? 's3' : this.store.url) || session !== publisher + '/' + alias ||
        !validName(alias) || meta?.version !== version || meta.revision !== revision ||
        meta.size !== body.length || !Number.isSafeInteger(ticket.max_bytes) ||
        !Number.isSafeInteger(meta.started_at) || !Number.isSafeInteger(meta.expires_at) ||
        !(meta.started_at > 0 && meta.expires_at > meta.started_at)) {
      throw invalidReply('untrusted Store or invalid upload descriptor')
    }
    cap?.(meta.expires_at)
    const append = op === 'append'
    const receipt = this.s3 ? await this.store.write(ticket, body, append) : await this.store.request('/v2/sessions/' + session, append ? 'POST' : 'PUT', body, {
      'Content-Type': 'application/octet-stream', 'Bard-Max-Bytes': ticket.max_bytes,
      'Bard-Base-Version': ticket.base_version ?? '',
      'Bard-Base-Revision': String(ticket.base_revision ?? ''),
      'Bard-Meta': JSON.stringify(meta).replace(/[^\x00-\x7f]/g, c => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))
    })
    if (append) Object.assign(meta, { version: receipt?.version, count: revision, size: receipt?.size })
    if (!/^[0-9a-f]{64}$/.test(receipt?.version) || !Number.isSafeInteger(meta.size) ||
        meta.size < 1 || meta.size > ticket.max_bytes || receipt.version !== meta.version || receipt.revision !== revision ||
        !Number.isSafeInteger(receipt.started_at) || !Number.isSafeInteger(receipt.expires_at) ||
        !(receipt.started_at > 0 && receipt.started_at <= meta.started_at && receipt.expires_at > receipt.started_at)) {
      throw invalidReply('invalid Store receipt')
    }
    Object.assign(meta, { started_at: receipt.started_at, expires_at: Math.min(receipt.started_at + meta.expires_at - meta.started_at, receipt.expires_at),
      retrieval: this.s3 ? 's3' : 'http', address: this.s3 ? this.store.address : this.store.url })
    const pub = { session, meta }
    if (await this.server.post('/publish', pub) !== true) throw invalidReply('publication not acknowledged')
    return pub
  }

  async upstream(active) {
    if (this.config.loadUpstream === false) return { upstream_status: 'disabled' }
    if (!active.invocation) throw Error('expected a dispatched activation')
    const params = { harness: this.config.harness, session: active.session,
      invocation: active.invocation, baggage: active.headers.baggage }
    return this.hints.lookup(params, () => this.server.post('/sdk/upstream', params))
  }

  async fetch(active, session) {
    const view = await this.upstream(active)
    if (view.stale) throw Error('stale topology cannot authorize fetch')
    const meta = view.sessions?.[session]
    if (!meta?.readable) throw Error('session outside readable upstream')
    const { version, size } = meta
    const s3 = meta.retrieval === 's3'
    if ((s3 ? !this.s3 || meta.address !== this.store.address : meta.retrieval !== 'http') ||
        typeof meta.address !== 'string' || !meta.address ||
        !/^[0-9a-f]{64}$/.test(version) || !Number.isSafeInteger(size) || size < 1 || size > maxBytes ||
        session.split('/').length !== 2 || !session.split('/').every(validName)) throw Error('untrusted Store or invalid descriptor')
    let endpoint = this.store
    if (!s3 && (this.s3 || !endpoint || (meta.address !== endpoint.url && meta.address !== endpoint.address))) {
      const { publisher, namespace = 'default' } = this.config
      endpoint = new Endpoint(meta.address, publisher, namespace, this.server.timeout)
    }
    const body = s3 ? await endpoint.read(session, meta) : await endpoint.request('/v2/sessions/' + session + '?version=' + version, 'GET', null, {}, size)
    if (digest(body) !== version) throw Error('snapshot digest mismatch')
    this.cache ??= mkdtempSync(join(tmpdir(), 'bard-sdk-'))
    const path = join(this.cache, randomUUID() + '.json')
    await writeFile(path, body, { flag: 'wx', mode: 0o600 })
    return { path, session, version, size, cached: false, harness: meta.harness, format: meta.format }
  }

  close() {
    this.outbox?.close()
    if (this.s3) this.store.close()
    if (this.cache) rmSync(this.cache, { recursive: true, force: true })
    this.cache = undefined
  }
}
