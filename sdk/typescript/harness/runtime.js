import { randomUUID } from 'node:crypto'

// Only visible user / assistant text belongs in automatic snapshots.
function visible(content) {
  if (typeof content === 'string') return content
  if (!Array.isArray(content)) return ''
  return content.filter(p => p?.type === 'text' && !p.synthetic && !p.ignored && typeof p.text === 'string')
    .map(p => p.text).join('\n')
}

// Serialize writes per activation. A sibling never inherits another child's carrier.
export function sessions(client, incoming = {}, publish = false, harness) {
  const live = new Map()
  const calls = new Map()
  function open(id, headers = incoming, parent) {
    if (!id || live.has(id)) return live.get(id)
    const alias = 'agent-' + randomUUID()
    const state = { alias, parent, messages: [], revision: 0, bytes: 0 }
    state.ready = Promise.resolve(headers).then(h => client.open(alias, h))
      .then(active => state.active = active).catch(() => undefined)
    state.tail = state.ready
    live.set(id, state)
    return state
  }
  // Hold at most one pending reader, never a queue of materialized histories.
  // The host owns the log. A restored session includes its pre-plugin history.
  function snapshot(id, read) {
    const s = live.get(id)
    if (!publish || !s) return
    if (s.reader) {
      s.reader = read
      return s.tail
    }
    s.reader = read
    s.tail = s.tail.then(async () => {
      const source = s.reader
      s.reader = undefined
      if (!s.active) return
      const messages = []
      for (const { role, content } of await source()) {
        if (role !== 'user' && role !== 'assistant') continue
        const text = visible(content)
        if (text) messages.push({ role, text })
      }
      return client.publish(s.alias, ++s.revision, { messages }).then(() => undefined)
    }).catch(error => {
      // Never log server bodies, credentials or messages in a model-facing process.
      const oversized = error?.status === 413 || /oversized SDK request|server upload limit/.test(error?.message)
      console.warn(oversized
        ? 'Bard snapshot rejected. Check maxSessionUploadBytes. No history was truncated.'
        : 'Bard snapshot unavailable. Continuing without this update.')
    })
    return s.tail
  }
  // Compatibility for custom hosts using the original incremental event API.
  function message(id, role, content) {
    if (!publish || !['user', 'assistant'].includes(role)) return
    const text = visible(content)
    const s = live.get(id)
    if (!text || !s) return
    // Bound the retained transcript even when the Store is offline.
    const bytes = Buffer.byteLength(text) + 32
    if (bytes > 1024 * 1024) return
    s.messages.push({ role, text })
    s.bytes += bytes
    while (s.bytes > 1024 * 1024) s.bytes -= Buffer.byteLength(s.messages.shift().text) + 32
    s.dirty = true
  }
  function archive(id) {
    const s = live.get(id)
    if (!s?.dirty) return
    if (s.pending) return
    s.pending = true
    s.tail = s.tail.then(async () => {
      s.pending = false
      s.dirty = false
      if (s.active) await client.publish(s.alias, ++s.revision, { messages: s.messages.slice() })
    }).catch(() => {})
  }
  function dispatch(id, key, links = {}) {
    const s = live.get(id)
    if (!s || !key) return
    let byKey = calls.get(id)
    if (!byKey) calls.set(id, byKey = new Map())
    if (!byKey.has(key)) {
      archive(id)
      const sent = s.tail.then(() => s.active && client.dispatch(s.alias, s.active, links))
        .catch(() => undefined)
      byKey.set(key, sent)
    }
    return byKey.get(key)
  }
  function child(id, key, childId) {
    if (!childId || childId === id) return
    const sent = dispatch(id, key)
    if (!sent || live.get(childId)?.parent === sent) return
    // A resumed native session belongs to a new activation.
    if (live.has(childId)) void finish(childId)
    open(childId, sent.then(d => {
      if (!d) throw Error('dispatch unavailable')
      return d.headers
    }), sent)
  }
  async function receive(id, key) {
    const s = live.get(id)
    const pending = calls.get(id)?.get(key)
    if (!s || !pending) return
    calls.get(id).delete(key)
    const sent = await pending
    if (sent) return client.receive(s.alias, sent).catch(() => undefined)
  }
  function environment(id) {
    const a = live.get(id)?.active
    const context = a?.invocation && {
      harness, session: a.session, invocation: a.invocation,
      // The registry records the read policy on open. Never export raw baggage.
      headers: {},
    }
    return { BARD_SDK_ACTIVE: context ? Buffer.from(JSON.stringify(context)).toString('base64url') : '' }
  }
  async function finish(id) {
    const s = live.get(id)
    if (!s) return
    archive(id)
    live.delete(id)
    calls.delete(id)
    await s.tail
    if (s.active) await client.finish(s.alias, s.active).catch(() => {})
  }
  async function close() {
    await Promise.all([...live.keys()].map(finish))
    client.close()
  }
  const settled = id => publish ? live.get(id)?.tail : undefined
  return { open, snapshot, settled, message, archive, dispatch, child, receive, environment, finish, close }
}

export function install(host, client) {
  return host.registerBard(sessions(client, host.headers, host.publishSessions === true, host.harness))
}
