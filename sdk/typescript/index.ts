import { execFile } from 'node:child_process'

export type Headers = Record<string, string>
export type Delivery = { session: string, span: string, invocation?: string, headers: Headers }
export type SessionSource = { get(alias: string): Promise<{ revision: number, snapshot: unknown }> }
export type SourcePage = { aliases: string[], next?: string | null }
export type PagedSource = SessionSource & {
  list(cursor?: string): Promise<SourcePage>
}
export type ObservableSource = SessionSource & {
  watch(onChange: (alias: string) => Promise<Publication>): () => void
}
export type Options = { description?: string, metadata?: Record<string, string> }
export type View = { upstream_status: string, sessions?: Record<string, unknown>, recall?: {session:string, depth:number}[] }
export type Snapshot = { session: string, version: string, path: string, cached: boolean }
export type Publication = { session: string, meta: { version: string, size: number, revision: number, started_at: number, expires_at: number, count: number } }

type HeaderPair = readonly [string, string | Uint8Array | null]
export type Carrier = Headers | Iterable<HeaderPair>
const contextNames = new Set(['traceparent', 'tracestate', 'baggage'])

// Only W3C headers reach the daemon. Never forward cookies or broker credentials.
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

export class Bard {
  private readonly config: { harness: string, socket?: string, binary?: string, timeout?: number }

  constructor(config: { harness: string, socket?: string, binary?: string, timeout?: number }) {
    this.config = config
  }

  private request<T>(op: string, params: object): Promise<T> {
    const {binary = 'bard', socket, timeout = 15000, harness} = this.config
    return new Promise((resolve, reject) => {
      const body = JSON.stringify({...params, op, harness})
      const child = execFile(binary, socket ? ['--socket', socket, 'sdk'] : ['sdk'],
        {timeout, maxBuffer: 8 << 20, encoding: 'utf8'}, (error, stdout, stderr) => {
          if (error) return reject(new Error(stderr || error.message))
          try { resolve(JSON.parse(stdout)) } catch (e) { reject(e) }
        })
      child.stdin!.on('error', reject).end(body)
    })
  }

  open(alias: string, headers: Carrier = {}) {
    return this.request<Delivery>('open', {alias, headers: extractHeaders(headers)})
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
    const data = Buffer.from(JSON.stringify(snapshot)).toString('base64')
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
    return this.request<View>('upstream', {invocation: activation.invocation, headers: activation.headers})
  }

  fetch(activation: Delivery, session: string) {
    return this.request<Snapshot>('fetch', {invocation: activation.invocation, headers: activation.headers, session})
  }

  async install(module: string, host: unknown) {
    // The host chooses a trusted module URL. Never use names from incoming traffic.
    return (await import(module)).install(host, this)
  }
}
