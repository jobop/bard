import { createHash, randomUUID } from 'node:crypto'

// Only visible user / assistant text belongs in automatic snapshots.
function visible(content) {
  if (typeof content === 'string') return content
  if (!Array.isArray(content)) return ''
  return content.filter(p => p?.type === 'text' && !p.synthetic && !p.ignored && typeof p.text === 'string')
    .map(p => p.text).join('\n')
}

// Count bytes as JSON.stringify encodes them. Stop at the budget without
// allocating an escaped copy of a potentially much larger message.
function suffix(text, budget) {
  let start = text.length
  while (start > 0) {
    const c = text.charCodeAt(start - 1)
    let size, units = 1
    if (c >= 0xdc00 && c <= 0xdfff && text.codePointAt(start - 2) > 0xffff) {
      size = 4
      units = 2
    } else if (c >= 0xd800 && c <= 0xdfff) size = 6
    else if (c < 32) size = (c >= 8 && c <= 13 && c !== 11) ? 2 : 6
    else if (c === 34 || c === 92) size = 2
    else size = c < 128 ? 1 : c < 2048 ? 2 : 3
    if (size > budget) break
    budget -= size
    start -= units
  }
  return { start, budget }
}

const envelope = Buffer.byteLength(JSON.stringify({ messages: [] }))
const marker = Buffer.byteLength(',"truncated":true')
function uploadLimit(limit) {
  return Number.isSafeInteger(limit) && limit > 0 ? Math.min(limit, 64 << 20) : 1 << 20
}
function fit(messages, limit, truncated = false) {
  const cap = uploadLimit(limit)
  let budget = cap - envelope - (truncated ? marker : 0)
  let i = messages.length
  let lastBudget
  while (i > 0) {
    const { role, text } = messages[i - 1]
    const room = budget - Buffer.byteLength(JSON.stringify({ role, text: '' })) - (i < messages.length ? 1 : 0)
    if (i === messages.length) lastBudget = room
    const part = suffix(text, room)
    if (part.start) break
    budget = part.budget
    i--
  }
  if (i === 0 && budget >= 0) return truncated ? { messages, truncated } : { messages }
  // Make space for the marker, keeping the newest complete messages first.
  if (!truncated && budget < marker && i < messages.length) i++
  if (i < messages.length) return { messages: messages.slice(i), truncated: true }
  const last = messages.at(-1)
  if (last) {
    const { start } = suffix(last.text, lastBudget - (truncated ? 0 : marker))
    if (start < last.text.length) return { messages: [{ role: last.role, text: last.text.slice(start) }], truncated: true }
  }
  throw Error('server upload limit too small for a message')
}

// Serialize writes per activation. A sibling never inherits another child's carrier.
export function sessions(client, incoming = {}, publish = false, harness, archiveView = 'visible') {
  const effective = publish && archiveView === 'effective'
  const live = new Map()
  const calls = new Map()
  function connect(s) {
    s.failed = false
    s.ready = Promise.resolve(s.headers).then(h => client.open(s.alias, h))
      .then(active => s.active = active).catch(() => { s.failed = true })
    return s.ready
  }
  function open(id, headers, parent) {
    if (!id) return
    const previous = live.get(id)
    const carrier = headers ?? incoming
    const traceparent = carrier.get?.('traceparent') ?? carrier[Object.keys(carrier).find(k => k.toLowerCase() === 'traceparent')]
    // Native host callbacks without a new carrier stay on the current activation.
    if (previous && (headers === undefined || previous.traceparent === traceparent)) {
      if (previous.failed) previous.tail = Promise.all([previous.tail, connect(previous)])
      return previous
    }
    if (previous) void finish(id)
    const alias = 'agent-' + randomUUID()
    const state = { alias, parent, headers: carrier, traceparent, messages: [], bytes: 0,
      fresh: !!previous, previousUser: previous?.lastUser }
    state.tail = connect(state)
    live.set(id, state)
    return state
  }
  // Some hosts can only supply the current view. Pin it at the event,
  // before awaiting open or a previous upload. Never throw into the host.
  function capture(id, read, through) {
    if (!effective || !live.has(id)) return
    try {
      const messages = read()
      return snapshot(id, () => messages, through)
    } catch {
      console.warn('Bard effective snapshot unavailable. Continuing without this update.')
    }
  }
  // Coalesce the reader and its cutoff together, keeping one pending view.
  function snapshot(id, read, through) {
    const s = live.get(id)
    if (!publish || !s) return
    const queued = s.reader
    s.reader = { read, through }
    if (queued) return s.tail
    s.tail = s.tail.then(async () => {
      const source = s.reader
      s.reader = undefined
      if (s.failed) await connect(s)
      if (!s.active) return
      const result = await source.read()
      const messages = []
      const rows = effective ? result.messages ?? result : result
      for (const { role, content, summary } of rows) {
        if (role !== 'user' && role !== 'assistant') continue
        const text = visible(content)
        if (effective && summary === true && !text.trim()) throw Error('unavailable checkpoint')
        if (text) messages.push(effective && summary === true ? { role, text, summary: true } : { role, text })
      }
      // Keep a bounded marker, never the previous transcript. After a carrier
      // change wait for a new user turn, then keep later turns from that point.
      // Compaction can move the previous prompt. A checkpoint is never a new request.
      const user = messages.findLastIndex(m => m.role === 'user' && !m.summary)
      const marker = i => (effective ? '' : i + ':') + createHash('sha256').update(messages[i].text).digest('hex')
      if (user >= 0) s.lastUser = marker(user)
      if (s.fresh) {
        if (user < 0 || s.lastUser === s.previousUser) return
        if (messages[s.start]?.role !== 'user' || messages[s.start].summary || marker(s.start) !== s.anchor) {
          s.start = user
          s.anchor = s.lastUser
        }
        messages.splice(0, s.start)
      }
      const limit = uploadLimit(s.active.max_session_upload_bytes)
      if (!effective) return client.publishSnapshot(s.alias, fit(messages, limit)).then(() => undefined)
      const cutoff = result.through ?? source.through
      if (!messages.length || typeof cutoff !== 'string' || !cutoff || Buffer.byteLength(cutoff) > 256 || /\p{Cc}/u.test(cutoff))
        throw Error('missing effective messages or cutoff')
      const metadata = { view: 'effective', through: cutoff }
      const body = { ...metadata, messages }
      // Trimming this view again can silently discard the checkpoint.
      const size = Buffer.byteLength(JSON.stringify(body))
      if (size > limit) {
        console.warn(`Bard effective snapshot rejected: ${size} bytes exceeds limit of ${limit} bytes.`)
        return
      }
      await client.publishSnapshot(s.alias, body, { metadata })
    }).catch(error => {
      // Never log server bodies, credentials or messages in a model-facing process.
      const oversized = error?.status === 413 || /oversized SDK request|server upload limit/.test(error?.message)
      const name = effective ? 'effective snapshot' : 'snapshot'
      console.warn(oversized
        ? `Bard ${name} rejected. Check maxSessionUploadBytes.`
        : `Bard ${name} unavailable. Continuing without this update.`)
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
    const cap = 1 << 20
    const { start } = suffix(text, cap - 32)
    if (start) s.truncated = true
    const retained = start ? Buffer.from(text.slice(start)).toString() : text
    s.messages.push({ role, text: retained })
    s.bytes += Buffer.byteLength(retained) + 32
    while (s.bytes > cap) {
      s.bytes -= Buffer.byteLength(s.messages.shift().text) + 32
      s.truncated = true
    }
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
      if (s.failed) await connect(s)
      if (s.active) await client.publishSnapshot(s.alias, fit(s.messages.slice(), s.active.max_session_upload_bytes, s.truncated))
    }).catch(() => {})
  }
  function dispatch(id, key, links = {}) {
    const s = live.get(id)
    if (!s || !key) return
    let byKey = calls.get(id)
    if (!byKey) calls.set(id, byKey = new Map())
    if (!byKey.has(key)) {
      archive(id)
      const sent = s.tail.then(async () => {
        if (s.failed) await connect(s)
        return s.active && client.dispatch(s.alias, s.active, links)
      })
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
  return { open, effective, capture, snapshot, settled, message, archive, dispatch, child, receive, environment, finish, close }
}

export function install(host, client) {
  return host.registerBard(sessions(client, host.headers, host.publishSessions === true, host.harness))
}
