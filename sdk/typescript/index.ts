import { Direct, type DirectConfig } from './direct.js'
export type { DirectConfig, DirectTLS, S3Store } from './direct.js'
import { randomUUID } from 'node:crypto'
import { request as httpRequest } from 'node:http'
import { homedir } from 'node:os'
import type { Socket } from 'node:net'
import { join } from 'node:path'
import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'

export type Headers = Record<string, string>
export type Delivery = { max_session_upload_bytes?: number, session: string, span: string, invocation?: string, headers: Headers }
export type SessionSource = { get(alias: string): Promise<{ revision: number, snapshot: unknown }> }
export type SourcePage = { aliases: string[], next?: string | null }
export type PagedSource = SessionSource & {
  list(cursor?: string): Promise<SourcePage>
}
export type ObservableSource = SessionSource & {
  watch(onChange: (alias: string) => Promise<Publication>): () => void
}
export type Options = { description?: string, metadata?: Record<string, string> }
export type View = { stale?: boolean, upstream_status: string, sessions?: Record<string, unknown>, recall?: {session:string, depth:number}[] }
export type Snapshot = { session: string, version: string, path: string, cached: boolean }
export type Publication = { session: string, meta: { version: string, size: number, revision: number, started_at: number, expires_at: number, count: number } }

type HeaderPair = readonly [string, string | Uint8Array | null]
export type Carrier = Headers | Iterable<HeaderPair>
const contextNames = new Set(['traceparent', 'tracestate', 'baggage'])

// Only W3C headers reach Bard. Never forward cookies or broker credentials.
export function extractHeaders(carrier: Carrier): Headers {
  const entries: Iterable<HeaderPair> = Symbol.iterator in carrier
    ? carrier as Iterable<HeaderPair> : Object.entries(carrier)
  const headers: Headers = {}
  for (const [name, raw] of entries) {
    const key = name.toLowerCase()
    if (!contextNames.has(key)) continue
    const value = raw instanceof Uint8Array ? Buffer.from(raw).toString('latin1') : raw
    if (key in headers || typeof value !== 'string' || /[^\x20-\x7e]/.test(value)) {
      throw new Error('invalid or duplicate trace header')
    }
    headers[key] = value
  }
  return headers
}

export function httpHeaders(dispatch: Delivery, base: Headers = {}): Headers {
  const fields = Object.entries(base).filter(([k]) => !contextNames.has(k.toLowerCase()))
  return {...Object.fromEntries(fields), ...extractHeaders(dispatch.headers)}
}

export function grpcMetadata(dispatch: Delivery, base: Iterable<HeaderPair> = []): HeaderPair[] {
  return [...Array.from(base).filter(([k]) => !contextNames.has(k.toLowerCase())),
    ...Object.entries(extractHeaders(dispatch.headers))]
}

export function kafkaHeaders(dispatch: Delivery, base: Iterable<HeaderPair> = []): HeaderPair[] {
  const fields = Array.from(base).filter(([k]) => !contextNames.has(k.toLowerCase()))
  for (const [key, value] of Object.entries(extractHeaders(dispatch.headers))) {
    fields.push([key, Buffer.from(value, 'ascii')])
  }
  return fields
}

export type BardConfig = (DirectConfig | {
  harness?: string, socket?: string, binary?: string, timeout?: number, server?: never, store?: never
}) & { strict?: boolean, onError?: (operation: string, error: unknown) => void }

export type Session = Partial<Delivery> & {
  active?: Delivery, error?: unknown
  publish(snapshot: unknown, options?: Options & {revision?: number}): Promise<Publication | undefined>
  upstream(): Promise<View | undefined>
  fetch(session: string): Promise<Snapshot | undefined>
  dispatch(links?: {after?: string, resume?: string}): Promise<Delivery | undefined>
  receive(sent?: Delivery): Promise<Delivery | undefined>
}

export class Bard {
  private readonly config: BardConfig
  private readonly direct?: Direct

  static async create(config: BardConfig) {
    return new Bard(config)
  }

  constructor(config: BardConfig = {}) {
    config = { harness: 'x-app', ...config }
    this.config = config
    if ('server' in config || 'store' in config || 'publisher' in config) {
      if (!config.server || config.socket !== undefined || config.binary !== undefined) {
        throw new Error('direct mode requires server without socket or binary')
      }
      if (config.publisher === undefined) {
        if (config.outboxDir || config.storeAuth) throw Error('persistent outbox or Store credentials require an explicit publisher')
        config = { ...config, publisher: 'app-' + randomUUID().replaceAll('-', '') }
      }
      this.direct = new Direct(config)
    }
  }

  flush() { return this.direct?.flush() ?? Promise.resolve(0) }

  private bridge?: ChildProcessWithoutNullStreams
  private tail = Promise.resolve()
  close() {
    this.direct?.close()
    this.bridge?.kill()
    this.bridge = undefined
  }

  private exchange<T>(body: string, binary: string, socket: string | undefined, timeout: number) {
    const next = this.tail.then(() => new Promise<T>((resolve, reject) => {
      const args = socket ? ['--socket', socket] : []
      const proc = this.bridge ??= spawn(binary, [...args, 'sdk', '--stream'])
      const pipes = [proc.stdin, proc.stdout, proc.stderr] as Socket[]
      proc.ref()
      for (const pipe of pipes) pipe.ref()
      const timer = setTimeout(() => fail(Error('daemon timeout')), timeout)
      const chunks: Buffer[] = []
      let size = 0
      const cleanup = () => {
        clearTimeout(timer)
        proc.off('error', fail).off('close', exit).unref()
        proc.stdout.off('data', read)
        for (const pipe of pipes) { pipe.off('error', fail); pipe.unref() }
      }
      const fail = (err: Error) => {
        cleanup()
        if (this.bridge === proc) this.bridge = undefined
        proc.kill()
        reject(err)
      }
      const exit = () => fail(Error('daemon bridge stopped'))
      const read = (chunk: Buffer) => {
        size += chunk.length
        if (size > 8 << 20) return fail(Error('oversized daemon response'))
        chunks.push(chunk)
        if (chunk.at(-1) !== 10) return
        let reply
        try { reply = JSON.parse(Buffer.concat(chunks).toString()) }
        catch { return fail(Error('invalid daemon response')) }
        cleanup()
        if (reply.error) reject(Error(reply.error))
        else resolve(reply.result)
      }
      proc.on('error', fail).on('close', exit)
      for (const pipe of pipes) pipe.on('error', fail)
      proc.stdout.on('data', read)
      proc.stdin.write(body + '\n')
    }))
    this.tail = next.then(() => {}, () => {})
    return next
  }

  private request<T>(op: string, params: object): Promise<T> {
    if (this.direct) return this.direct.lifecycle<T>(op, params)
    const {binary = 'bard', socket, timeout = 15000, harness} = this.config
    return new Promise((resolve, reject) => {
      const body = JSON.stringify({...params, op, harness})
      if (['BARD_INVOCATION', 'BARD_TRACEPARENT', 'DSH_BARD_INVOCATION', 'DSH_BARD_TRACEPARENT']
          .some(key => process.env[key])) return reject(Error('SDK calls require a host integration'))
      if (process.platform !== 'win32') {
        const socketPath = socket || process.env.BARD_SOCKET || join(homedir(), '.bard', 'agent.sock')
        const req = httpRequest({ socketPath, path: '/v1/sdk', method: 'POST', agent: false,
          headers: { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) }
        }, res => {
          const parts: Buffer[] = []
          let size = 0
          res.on('error', reject)
          res.on('data', (part: Buffer) => {
            size += part.length
            if (size > 8 << 20) res.destroy(Error('oversized daemon response'))
            else parts.push(part)
          })
          res.on('end', () => {
            const text = Buffer.concat(parts).toString()
            if (res.statusCode !== 200) return reject(Error('daemon: ' + text.slice(0, 512).trim()))
            try { resolve(JSON.parse(text)) } catch (e) { reject(e) }
          })
        })
        const timer = setTimeout(() => req.destroy(Error('daemon timeout')), timeout)
        req.on('error', reject).on('close', () => clearTimeout(timer))
        req.end(body)
        return
      }
      resolve(this.exchange<T>(body, binary, socket, timeout))
    })
  }

  open(alias: string, headers: Carrier = {}) {
    return this.request<Delivery>('open', {alias, headers: extractHeaders(headers)})
  }

  private lastRevision = 0
  private pending = new Map<string, Promise<Publication>>()

  // One in-flight snapshot per alias. A failed write must not poison later snapshots.
  publishSnapshot(alias: string, snapshot: unknown, options: Options = {}) {
    const send = () => {
      this.lastRevision = Math.max(Date.now() * 1000, this.lastRevision + 1)
      return this.publish(alias, this.lastRevision, snapshot, options)
    }
    const next = (this.pending.get(alias) ?? Promise.resolve()).then(send, send)
    this.pending.set(alias, next)
    const clear = () => { if (this.pending.get(alias) === next) this.pending.delete(alias) }
    next.then(clear, clear)
    return next
  }

  async withSession<T>(alias: string, run: (scope: Session) => T | Promise<T>, headers: Carrier = {}): Promise<T> {
    const attempt = async <R>(op: string, action: () => Promise<R>) => {
      try { return await action() }
      catch (error) {
        if (this.config.strict) throw error
        scope.error = error
        try { await this.config.onError?.(op, error) } catch { /* Protect the host. */ }
        return undefined
      }
    }
    const scoped = async <R>(op: string, action: (a: Delivery) => Promise<R>) =>
      active ? attempt(op, () => action(active)) : undefined
    const scope: Session = {
      publish: (value, {revision, ...options} = {}) => scoped('publish', () => revision === undefined
        ? this.publishSnapshot(alias, value, options) : this.publish(alias, revision, value, options)),
      upstream: () => scoped('upstream', a => this.upstream(a)),
      fetch: id => scoped('fetch', a => this.fetch(a, id)),
      dispatch: links => scoped('dispatch', a => this.dispatch(alias, a, links)),
      receive: async sent => sent ? scoped('receive', () => this.receive(alias, sent)) : undefined,
    }
    const active = await attempt('open', () => this.open(alias, headers))
    if (active) Object.assign(scope, active, {active})
    let result: T
    try { result = await run(scope) }
    catch (error) {
      if (active) {
        try { await this.finish(alias, active) } catch { /* Preserve the application exception. */ }
      }
      throw error
    }
    if (active) await attempt('finish', () => this.finish(alias, active))
    return result
  }

  dispatch(alias: string, activation: Delivery, links: {after?: string, resume?: string} = {}) {
    return this.request<Delivery>('dispatch', {...links, alias, headers: activation.headers})
  }

  // Recover a registered caller activation after stopping its previous writer.
  recover(alias: string, delivery: Delivery) {
    return this.request<boolean>('recover', {alias, invocation: delivery.span})
  }

  receive(alias: string, dispatch: Delivery) {
    return this.request<Delivery>('receive', {alias, headers: dispatch.headers})
  }

  finish(alias: string, activation: Delivery) {
    return this.request<Delivery>('finish', {alias, headers: activation.headers})
  }

  publish(alias: string, revision: number, snapshot: unknown, options: Options = {}) {
    return this.write('snapshot', alias, revision, snapshot, options)
  }

  append(alias: string, sequence: number, event: unknown, options: Options = {}) {
    return this.write('append', alias, sequence, event, options)
  }

  private write(op: string, alias: string, revision: number, snapshot: unknown, options: Options) {
    if (!Number.isSafeInteger(revision) || revision < 1) throw new Error('expected a positive safe revision')
    const bytes = Buffer.from(JSON.stringify(snapshot))
    if (this.direct) return this.direct.write(op, alias, revision, bytes, options)
    const data = bytes.toString('base64')
    return this.request<Publication>(op, {...options, alias, revision, data})
  }

  async publishFrom(alias: string, source: SessionSource, options: Options = {}) {
    const {revision, snapshot} = await source.get(alias)
    return this.publish(alias, revision, snapshot, options)
  }

  // Return the cursor only after every publication was acknowledged.
  async publishPage(source: PagedSource, cursor?: string, options: Options = {}) {
    const {aliases, next} = await source.list(cursor)
    if (!Array.isArray(aliases) || aliases.some(alias => typeof alias !== 'string' || !alias) ||
        (next != null && (typeof next !== 'string' || !next || next === cursor))) {
      throw new Error('invalid source page')
    }
    const publications: Publication[] = []
    for (const alias of aliases) publications.push(await this.publishFrom(alias, source, options))
    return {publications, next: next ?? null}
  }

  watch(source: ObservableSource, options: Options = {}) {
    return source.watch(alias => this.publishFrom(alias, source, options))
  }

  upstream(activation: Delivery) {
    if (this.direct) return this.direct.upstream(activation)
    return this.request<View>('upstream', {invocation: activation.invocation, headers: activation.headers})
  }

  fetch(activation: Delivery, session: string) {
    if (this.direct) return this.direct.fetch(activation, session)
    return this.request<Snapshot>('fetch', {invocation: activation.invocation, headers: activation.headers, session})
  }

  async install(module: string, host: unknown) {
    // The host chooses a trusted module URL. Never use names from incoming traffic.
    return (await import(module)).install(host, this)
  }
}
