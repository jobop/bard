import type { Delivery, Options, Publication, Snapshot, View } from './index.js'

export type DirectTLS = { ca?: string, cert?: string, key?: string, serverName?: string }
export type S3Store = { type: 's3', endpoint: string, bucket: string, region?: string, insecure?: boolean }
export type DirectConfig = {
  server: string, store: string | S3Store, publisher: string, namespace?: string, harness: string,
  readers?: string[], timeout?: number, tls?: DirectTLS, storeTLS?: DirectTLS,
  storeAuth?: [string, string], publishSessions?: boolean, loadUpstream?: boolean,
  topologyCacheSeconds?: number, outboxDir?: string,
  socket?: never, binary?: never
}
export class Direct {
  constructor(config: DirectConfig)
  lifecycle<T>(op: string, params: object): Promise<T>
  write(op: string, alias: string, revision: number, data: Buffer, options: Options): Promise<Publication>
  upstream(active: Delivery): Promise<View>
  fetch(active: Delivery, session: string): Promise<Snapshot>
  flush(): Promise<number>
  close(): void
}
