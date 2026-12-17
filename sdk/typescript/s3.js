import { createHash } from 'node:crypto'
import { isIP } from 'node:net'

const sha = data => createHash('sha256').update(data).digest('hex')

function appendEvent(meta, bytes, previous, prefix) {
  const start = '{"schema":"bard.events.v1","harness":' + JSON.stringify(meta.harness) + ',"events":['
  const event = bytes.toString().replace(/[<>&\u2028\u2029]/g, c => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))
  if (meta.revision === 1) return Buffer.from(start + event + ']}')
  const text = prefix.toString()
  if (!text.startsWith(start) || !text.endsWith(']}')) throw Error('409: invalid event prefix')
  const { events } = JSON.parse(text)
  if (!Array.isArray(events) || events.length !== previous.revision) throw Error('409: invalid sequence')
  if (previous.revision === meta.revision) {
    if (!text.endsWith(',' + event + ']}')) throw Error('409: conflicting event retry')
    return prefix
  }
  // Never stringify earlier events again. JSON.parse may round large integers.
  return Buffer.from(text.slice(0, -2) + ',' + event + ']}')
}

export class S3 {
  constructor(config, namespace, publisher, timeout) {
    const { type, endpoint, bucket, region = 'us-east-1', insecure = false, ...rest } = config
    if (type !== 's3' || typeof insecure !== 'boolean' || Object.keys(rest).length ||
        typeof bucket !== 'string' || !/^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(bucket) ||
        bucket.includes('..') || typeof endpoint !== 'string' || !endpoint ||
        /[/@?#%\\\s]/.test(endpoint) || endpoint.endsWith(':')) throw Error('invalid S3 configuration')
    const origin = new URL((insecure ? 'http://' : 'https://') + endpoint)
    const host = origin.hostname.replace(/^\[|\]$/g, '')
    if (origin.port === '0') throw Error('invalid S3 port')
    if (insecure && !(host === '::1' || (isIP(host) === 4 && host.startsWith('127.')))) {
      throw Error('plaintext S3 only allowed on loopback')
    }
    this.address = 's3:' + sha(String(insecure) + '\0' + endpoint.toLowerCase() + '\0' + bucket)
    this.options = { endpoint: origin.origin, region, forcePathStyle: true, maxAttempts: 1,
      requestChecksumCalculation: 'WHEN_REQUIRED', followRegionRedirects: false }
    this.namespace = namespace
    this.publisher = publisher
    this.bucket = bucket
    this.timeout = timeout
  }

  async request(op, key, data) {
    const { S3Client, PutObjectCommand, GetObjectCommand } = await import('@aws-sdk/client-s3')
    this.client ??= new S3Client(this.options)
    const target = { Bucket: this.bucket, Key: key }
    const cmd = op === 'get' ? new GetObjectCommand(target) :
      new PutObjectCommand({ ...target, Body: data, ContentType: 'application/json' })
    return this.client.send(cmd, { abortSignal: AbortSignal.timeout(this.timeout) })
  }

  close() {
    this.client?.destroy()
    this.client = undefined
  }

  key(session, meta, opened) {
    if (typeof opened !== 'boolean' || meta.retrieval !== 's3' || meta.address !== this.address ||
        !(meta.expires_at > Date.now() / 1000) || !/^[0-9a-f]{64}$/.test(meta.version) ||
        !Number.isSafeInteger(meta.size) || meta.size < 1 || meta.size > (64 << 20)) {
      throw Error('untrusted or expired S3 descriptor')
    }
    const root = opened ? 'bard/none/' : 'bard/'
    if (!meta.s3_blob) return root + 'v1/' + this.namespace + '/' + session + '.json'
    if (!Number.isSafeInteger(meta.revision) || meta.revision < 1) throw Error('invalid S3 revision')
    return root + 'v2/' + this.namespace + '/' + session + '/' + meta.revision + '-' + meta.version + '.json'
  }

  async read(session, meta, opened) {
    const key = this.key(session, meta, opened)
    const { Body } = await this.request('get', key)
    const limit = meta.s3_blob ? meta.size : 96 << 20
    let size = 0
    const chunks = []
    for await (const part of Body) {
      size += part.length
      if (size > limit) throw Error('oversized S3 response')
      chunks.push(part)
    }
    let data = Buffer.concat(chunks)
    if (!meta.s3_blob) {
      const doc = JSON.parse(data.toString())
      const m = doc.meta
      if (doc.session !== session || m.version !== meta.version || !(m.expires_at > Date.now() / 1000) ||
          (!opened && !session.startsWith(this.publisher + '/') && !m.readers?.includes(this.publisher))) {
        throw Error('stale or denied S3 snapshot')
      }
      data = Buffer.from(doc.data, 'base64')
    }
    if (data.length !== meta.size || sha(data) !== meta.version) throw Error('S3 snapshot digest or size mismatch')
    return data
  }

  async write(ticket, data, append) {
    const { session, meta, previous, s3_open: opened } = ticket
    if (!meta.s3_blob) throw Error('invalid S3 upload descriptor')
    if (append) {
      let prefix
      if (meta.revision > 1) {
        if (![meta.revision - 1, meta.revision].includes(previous?.revision)) {
          throw Error('409: event sequence mismatch')
        }
        prefix = await this.read(session, previous, opened)
      }
      data = appendEvent(meta, data, previous, prefix)
      Object.assign(meta, { size: data.length, count: meta.revision, version: sha(data) })
    }
    if (!data.length || data.length !== meta.size || !(data.length <= ticket.max_bytes)) {
      throw Error('413: snapshot exceeds upload limit')
    }
    const key = this.key(session, meta, opened)
    if (previous?.revision === meta.revision && previous.version !== meta.version) throw Error('409: conflicting revision')
    await this.request('put', key, data)
    return meta
  }
}
