import { readFileSync } from 'node:fs'
import { isAbsolute } from 'node:path'
import { Bard } from '../index.ts'
import { sessions } from './runtime.js'

export function config() {
  const file = process.env.BARD_SDK_CONFIG
  if (!file || !isAbsolute(file)) throw Error('Missing absolute SDK config path')
  const c = JSON.parse(readFileSync(file, 'utf8'))
  if (c.archiveView === undefined) c.archiveView = 'effective'
  if (!['visible', 'effective'].includes(c.archiveView))
    throw Error('Expected archiveView to be visible or effective')
  if (c.localTools !== undefined && (!Array.isArray(c.localTools) || c.localTools.some(v => typeof v !== 'string')))
    throw Error('Expected localTools to be a list of names')
  if (c.transport === 'daemon') {
    if (c.server || c.store || c.publisher || c.binary || (c.socket && !isAbsolute(c.socket)))
      throw Error('Expected local daemon configuration')
    return { transport: 'daemon', socket: c.socket, timeout: c.timeout ?? 2500,
      archiveView: c.archiveView,
      publishSessions: c.publishSessions, skipLocalTools: c.skipLocalTools, localTools: c.localTools }
  }
  if (!c.server || (c.store !== undefined && typeof c.store !== 'string' && c.store?.type !== 's3') || (c.publishSessions && !c.store)) throw Error('Expected a server and an optional HTTP or S3 Store')
  return { timeout: 2500, ...c }
}

export function setup(harness, localTools) {
  try {
    const c = config()
    // BARD_TRACEPARENT marks a scoped tool shell for the Daemon CLI.
    // External Daemon hosts must carry inbound dispatches separately.
    const traceparent = c.transport === 'daemon' ? process.env.BARD_SDK_TRACEPARENT : process.env.BARD_TRACEPARENT
    const baggage = process.env.BARD_BAGGAGE
    const hooks = sessions(new Bard({ ...c, harness }), traceparent ? { traceparent, baggage: baggage || '' } : {},
      c.publishSessions === true, harness, c.archiveView)
    const local = name => c.skipLocalTools !== false && (c.localTools ?? localTools).includes(name)
    function onlyLocal(content, type) {
      const calls = Array.isArray(content) ? content.filter(block => block?.type === type) : []
      return calls.length > 0 && calls.every(call => local(call.name))
    }
    return { ...hooks, local, onlyLocal }
  } catch {
    return undefined
  }
}
