import { setup } from './config.js'

function* messages(rows) {
  for (const { info, parts } of rows) yield { role: info.role, content: parts }
}

export const Bard = async ({ client } = {}) => {
  const b = setup('opencode', ['read', 'write', 'edit', 'grep', 'glob', 'apply_patch'])
  if (!b) return {}
  // OpenCode can execute tools while streaming. Share a pre-tool read among
  // concurrent calls. Check the complete batch again at assistant completion.
  const preparing = new Map()
  // Keep one flag per streaming assistant message, never its arguments or text.
  const batches = new Map()
  const snapshot = id => b.snapshot(id, async () => {
    const result = await client.session.messages({ path: { id }, signal: AbortSignal.timeout(5000) })
    if (!Array.isArray(result.data)) throw Error('Session unavailable')
    return messages(result.data)
  })
  return {
    async event({ event: { type, properties: p } }) {
      if (type === 'session.created' && !p.info.parentID) b.open(p.info.id)
      if (type === 'session.deleted') {
        batches.delete(p.info.id)
        await b.finish(p.info.id)
      }
      if (type === 'message.updated' && p.info.role === 'assistant' && p.info.time?.completed) {
        const m = p.info
        const batch = batches.get(m.sessionID)
        if (batch && batch.id === m.id) {
          batches.delete(m.sessionID)
          if (batch.local) return
        }
        await snapshot(m.sessionID)
      }
      if (type !== 'message.part.updated') return
      const t = p.part
      if (t.type !== 'tool') return
      if (t.messageID) {
        const batch = batches.get(t.sessionID)
        const local = b.local(t.tool) && !t.metadata?.providerExecuted
        if (batch?.id === t.messageID) batch.local &&= local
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
        const pending = snapshot(id)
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
