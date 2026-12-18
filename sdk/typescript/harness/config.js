import { readFileSync } from 'node:fs'
import { isAbsolute } from 'node:path'
import { Bard } from '../index.ts'
import { sessions } from './runtime.js'

export function config() {
  const file = process.env.BARD_SDK_CONFIG
  if (!file || !isAbsolute(file)) throw Error('Missing absolute SDK config path')
  const c = JSON.parse(readFileSync(file, 'utf8'))
  if (!c.server || typeof c.store !== 'string') throw Error('Expected direct HTTP configuration')
  return { timeout: 2500, ...c }
}

export function setup(harness) {
  try {
    const c = config()
    const { BARD_TRACEPARENT: traceparent, BARD_BAGGAGE: baggage } = process.env
    return sessions(new Bard({ ...c, harness }), traceparent ? { traceparent, baggage: baggage || '' } : {},
      c.publishSessions === true, harness)
  } catch {
    return undefined
  }
}
