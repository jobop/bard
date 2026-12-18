import { readFile } from 'node:fs/promises'
import { Bard } from '../index.ts'
import { config } from './config.js'

export async function run(download) {
  let client
  try {
    const args = process.argv.slice(2)
    if (args.length !== Number(download)) throw Error('invalid arguments')
    const encoded = process.env.DSH_BARD_SDK_ACTIVE ?? process.env.BARD_SDK_ACTIVE
    if (!encoded) return console.log(JSON.stringify({ status: 'no_upstream' }))
    const active = JSON.parse(Buffer.from(encoded, 'base64url'))
    client = new Bard({ ...config(), harness: active.harness, publishSessions: false })
    if (download) {
      const snapshot = await client.fetch(active, args[0])
      console.log(await readFile(snapshot.path, 'utf8'))
      return
    }
    const view = await client.upstream(active)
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
