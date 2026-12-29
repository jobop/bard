import { randomBytes } from 'node:crypto'

const id = bytes => randomBytes(bytes).toString('hex')

// All counter mutations happen synchronously before transport. A response
// arriving late must never rewind the clock of a concurrent dispatch.
export class Lifecycle {
  roots = new Map()
  owners = new Map()

  constructor(server, publisher, harness) {
    this.server = server
    this.publisher = publisher
    this.harness = harness
  }

  remember(alias, root, events) {
    const key = alias + '/' + root
    const current = this.roots.get(key)
    if (current && !events.length) return
    // Validate on a copy before updating a live clock.
    const state = { seq: current?.seq ?? 0, dispatch: new Map(current?.dispatch), fixed: new Map(current?.fixed) }
    const used = new Set(state.dispatch.values())
    for (const event of state.fixed.values()) used.add(event.sequence)
    for (const { kind, trace, parent, span, sequence = 0, recorded_at } of events) {
      if (kind === 'dispatch') {
        const handle = alias + '/' + trace + '/' + span
        const prev = state.dispatch.get(handle)
        if ((this.owners.get(handle) ?? key) !== key || (prev ? prev !== sequence : used.has(sequence))) {
          throw Error('conflicting recovered dispatch')
        }
        state.dispatch.set(handle, sequence)
      }
      if (kind === 'receive' || kind === 'finish') {
        const slot = kind + '/' + parent
        const prev = state.fixed.get(slot)
        if (prev) {
          if (prev.span !== span || prev.sequence !== sequence) throw Error('conflicting recovered receipt')
          continue
        }
        if (sequence && used.has(sequence)) throw Error('conflicting activation order')
        state.fixed.set(slot, { span, sequence, recorded_at })
      }
      used.add(sequence)
      state.seq = Math.max(state.seq, sequence)
    }
    let size = 1 + state.dispatch.size
    if (size > 16384) throw Error('caller history capacity reached')
    if (current) {
      this.roots.delete(key)
      size -= 1 + current.dispatch.size
    }
    while (this.owners.size + size > 16384) {
      const [old, dropped] = this.roots.entries().next().value
      this.roots.delete(old)
      this.owners.delete(old)
      for (const handle of dropped.dispatch.keys()) this.owners.delete(handle)
    }
    this.roots.set(key, state)
    this.owners.set(key, key)
    for (const handle of state.dispatch.keys()) this.owners.set(handle, key)
  }

  async send(op, params) {
    const { alias, headers, invocation } = params
    const harness = this.harness
    if (op === 'recover') {
      const session = this.publisher + '/' + alias
      const rows = await this.server.post('/sdk/recover', { session, harness, anchor: invocation })
      if (!rows.length || rows.length > 16384 || rows[0].kind !== 'open' ||
          rows.some(e => e.session !== session || e.harness !== harness || e.trace !== invocation.split('/')[0])) {
        throw Error('unexpected recovery scope')
      }
      this.remember(alias, rows[0].trace + '/' + rows[0].span, rows)
      return true
    }
    const [, trace = id(16), parent] = (headers.traceparent || '').split('-')
    let event = { span: id(8), recorded_at: Math.floor(Date.now() / 1000), sequence: 0 }
    if (op !== 'open') {
      const handle = alias + '/' + trace + '/' + parent
      const key = this.owners.get(handle)
      if (!key || (op === 'receive') !== (handle !== key)) {
        throw Error('unknown caller handle, recover the activation first')
      }
      const state = this.roots.get(key)
      this.roots.delete(key)
      this.roots.set(key, state)
      if (op === 'dispatch' && state.fixed.has('finish/' + parent)) throw Error('activation already finished')
      const replay = state.fixed.get(op + '/' + parent)
      if (replay) event = replay
      else {
        if (op === 'dispatch' && this.owners.size >= 16384) throw Error('caller history capacity reached')
        if (op === 'dispatch' || op === 'receive') event.sequence = ++state.seq
        if (op === 'dispatch') {
          const child = alias + '/' + trace + '/' + event.span
          state.dispatch.set(child, event.sequence)
          this.owners.set(child, key)
        } else state.fixed.set(op + '/' + parent, event)
      }
    }
    const result = await this.server.post('/sdk/lifecycle', { ...params, op, harness, trace, ...event })
    if (op === 'open') this.remember(alias, result.span, [])
    return result
  }
}
