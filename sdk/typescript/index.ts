import { execFile } from 'node:child_process'

export type Headers = Record<string, string>
export type Delivery = { session: string, span: string, invocation?: string, headers: Headers }
export type SessionSource = { get(alias: string): Promise<{ revision: number, snapshot: unknown }> }
export type Options = { description?: string, metadata?: Record<string, string> }
export type View = { upstream_status: string, sessions?: Record<string, unknown>, recall?: {session:string, depth:number}[] }
export type Snapshot = { session: string, version: string, path: string, cached: boolean }
export type Publication = { session: string, meta: { version: string, size: number } }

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

  open(alias: string, headers: Headers = {}) {
    return this.request<Delivery>('open', {alias, headers})
  }

  dispatch(alias: string, activation: Delivery, links: {after?: string, resume?: string} = {}) {
    return this.request<Delivery>('dispatch', {...links, alias, headers: activation.headers})
  }

  receive(alias: string, dispatch: Delivery) {
    return this.request<Delivery>('receive', {alias, headers: dispatch.headers})
  }

  finish(alias: string, activation: Delivery) {
    return this.request<Delivery>('finish', {alias, headers: activation.headers})
  }

  publish(alias: string, revision: number, snapshot: unknown, options: Options = {}) {
    const data = Buffer.from(JSON.stringify(snapshot)).toString('base64')
    return this.request<Publication>('snapshot', {...options, alias, revision, data})
  }

  async publishFrom(alias: string, source: SessionSource, options: Options = {}) {
    const {revision, snapshot} = await source.get(alias)
    return this.publish(alias, revision, snapshot, options)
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
