import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { readFile } from 'node:fs/promises'
import { Bard } from '../index.ts'
import { config } from './config.js'

// Use the scoped agent commands rather than the host-only SDK endpoint.
async function local(c, active, args) {
  if (!/^[a-f0-9]{32}\/[a-f0-9]{16}$/.test(active.invocation)) throw Error('Invalid invocation')
  const socket = c.socket ? ['--socket', c.socket] : []
  const { stdout } = await promisify(execFile)('bard', [...socket, ...args], {
    timeout: c.timeout, maxBuffer: 8 << 20, env: { ...process.env, BARD_INVOCATION: active.invocation },
  })
  return JSON.parse(stdout)
}

export async function run(download) {
  let client
  try {
    const args = process.argv.slice(2)
    if (args.length !== Number(download)) throw Error('invalid arguments')
    const encoded = process.env.DSH_BARD_SDK_ACTIVE ?? process.env.BARD_SDK_ACTIVE
    if (!encoded) return console.log(JSON.stringify({ status: 'no_upstream' }))
    const active = JSON.parse(Buffer.from(encoded, 'base64url'))
    const c = config()
    if (c.transport !== 'daemon') client = new Bard({ ...c, publisher: c.publisher ?? active.session.split('/')[0], harness: active.harness, publishSessions: false })
    if (download) {
      const snapshot = client ? await client.fetch(active, args[0]) : await local(c, active, ['fetch', args[0]])
      console.log(await readFile(snapshot.path, 'utf8'))
      return
    }
    const view = client ? await client.upstream(active) : await local(c, active, ['upstream'])
    const sources = (view.recall || []).map(({ session, depth }) => ({
      session, depth, readable: !view.stale && view.sessions?.[session]?.readable === true,
    }))
    console.log(JSON.stringify({ status: view.stale ? 'stale' : view.upstream_status, sources }))
  } catch {
    console.log(JSON.stringify({ status: 'unavailable' }))
    process.exitCode = 1
  } finally {
    client?.close()
  }
}
