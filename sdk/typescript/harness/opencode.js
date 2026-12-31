import { setup } from './config.js'

function* messages(rows) {
  for (const { info, parts } of rows) yield { role: info.role, content: parts }
}

// session.messages is chronological. Apply OpenCode's MessageV2.filterCompacted
// boundary to the triggering turn, even if a later turn is already persisted.
function effective(rows, id, messageID, callID) {
  const end = rows.findLastIndex(({ info, parts }) => info.role === 'assistant' &&
    (messageID ? info.id === messageID : callID && parts.some(p =>
      p.type === 'tool' && (p.callID === callID || p.id === callID))))
  if (end < 0 || !rows[end].info.id) throw Error('OpenCode turn unavailable')
  let start = 0, summary = -1
  for (let i = end; i >= 0; i--) {
    const { info, parts } = rows[i]
    if (info.sessionID && info.sessionID !== id) throw Error('OpenCode session mismatch')
    if (summary < 0 && info.role === 'assistant' && info.summary && info.finish && !info.error) {
      summary = i
      start = -1
    }
    if (summary >= 0 && info.role === 'user' && info.id && info.id === rows[summary].info.parentID &&
        parts.some(p => p.type === 'compaction')) {
      start = i
      break
    }
  }
  if (start < 0) throw Error('OpenCode compaction boundary unavailable')
  const result = []
  for (let i = start; i <= end; i++) {
    const { info, parts } = rows[i]
    if (i === summary) result.push({ role: 'user', content: parts, summary: true })
    else if (info.role !== 'assistant' || !info.summary) result.push({ role: info.role, content: parts })
  }
  return { through: rows[end].info.id, messages: result }
}

export const Bard = async ({ client } = {}) => {
  const b = setup('opencode', ['read', 'write', 'edit', 'grep', 'glob', 'apply_patch'])
  if (!b) return {}
  // OpenCode can execute tools while streaming. Share a pre-tool read among
  // concurrent calls. Check the complete batch again at assistant completion.
  const preparing = new Map()
  // Keep only the current assistant's ID and flags, never its arguments or text.
  const batches = new Map()
  const snapshot = (id, messageID, callID) => b.snapshot(id, async () => {
    const result = await client.session.messages({ path: { id }, signal: AbortSignal.timeout(5000) })
    if (!Array.isArray(result.data)) throw Error('Session unavailable')
    return b.effective ? effective(result.data, id, messageID, callID) : messages(result.data)
  })
  return {
    async event({ event: { type, properties: p } }) {
      if (type === 'session.created' && !p.info.parentID) b.open(p.info.id)
      if (type === 'session.deleted') {
        batches.delete(p.info.id)
        await b.finish(p.info.id)
      }
      if (type === 'message.updated' && p.info.role === 'assistant') {
        const m = p.info
        const batch = batches.get(m.sessionID)
        // OpenCode emits stop before stamping time.completed. Start the read
        // immediately: the one-shot CLI does not await event handlers on exit.
        const stop = b.effective && m.finish === 'stop' && !m.error
        if (!m.time?.completed && !stop) {
          // A tool can run before its part is visible in session.messages.
          if (b.effective && m.id && batch?.id !== m.id) batches.set(m.sessionID, { id: m.id })
          return
        }
        if (batch && batch.id === m.id) {
          if (m.time?.completed) batches.delete(m.sessionID)
          if (batch.local || batch.finishing) return
        }
        if (b.effective) {
          if (m.summary && (!m.finish || m.error)) return
          if (!m.time?.completed) batches.set(m.sessionID, { id: m.id, finishing: true })
          b.open(m.sessionID)
        }
        await snapshot(m.sessionID, m.id)
      }
      if (type !== 'message.part.updated') return
      const t = p.part
      if (t.type !== 'tool') return
      if (t.messageID) {
        const batch = batches.get(t.sessionID)
        const local = b.local(t.tool) && !t.metadata?.providerExecuted
        if (batch?.id === t.messageID) batch.local = batch.local !== false && local
        else batches.set(t.sessionID, { id: t.messageID, local })
      }
      if (t.tool === 'task' && t.state.status === 'running' && t.state.metadata?.sessionId)
        b.child(t.sessionID, t.callID, t.state.metadata.sessionId)
    },
    'chat.message': async i => { if (i.sessionID) b.open(i.sessionID) },
    'tool.execute.before': async i => {
      const id = i.sessionID
      if (!id || b.local(i.tool)) return
      b.open(id)
      if (!preparing.has(id)) {
        const pending = snapshot(id, i.messageID ?? batches.get(id)?.id, i.callID)
        if (pending) preparing.set(id, pending.finally(() => preparing.delete(id)))
      }
      await preparing.get(id)
      if (i.tool === 'task') void b.dispatch(id, i.callID)
    },
    'shell.env': async (i, o) => {
      if (!i.sessionID) return
      await b.open(i.sessionID).ready
      Object.assign(o.env, b.environment(i.sessionID))
      delete o.env.DSH_BARD_SDK_ACTIVE
    },
    'tool.execute.after': async (i, o) => {
      if (i.tool === 'task' && o.metadata?.sessionId) {
        b.child(i.sessionID, i.callID, o.metadata.sessionId)
        await b.receive(i.sessionID, i.callID)
      }
    },
  }
}
