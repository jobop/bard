import { setup } from './config.js'

export const Bard = async () => {
  const b = setup('opencode')
  if (!b) return {}
  const roles = new Map()
  const parts = new Map()
  return {
    async event({ event: { type, properties: p } }) {
      if (type === 'session.created' && !p.info.parentID) b.open(p.info.id)
      if (type === 'session.idle') b.archive(p.sessionID)
      if (type === 'session.deleted') {
        roles.delete(p.info.id)
        parts.delete(p.info.id)
        await b.finish(p.info.id)
      }
      if (type === 'message.updated') {
        const m = p.info
        if (!roles.has(m.sessionID)) roles.set(m.sessionID, new Map())
        roles.get(m.sessionID).set(m.id, m.role)
      }
      if (type !== 'message.part.updated') return
      const t = p.part
      if (t.type === 'tool' && t.tool === 'task' && t.state.status === 'running' && t.state.metadata?.sessionId)
        b.child(t.sessionID, t.callID, t.state.metadata.sessionId)
      if (t.type !== 'text' || t.synthetic || t.ignored || !t.text) return
      const role = roles.get(t.sessionID)?.get(t.messageID)
      if (!role || (role === 'assistant' && !t.time?.end)) return
      if (!parts.has(t.sessionID)) parts.set(t.sessionID, new Set())
      if (parts.get(t.sessionID).has(t.id)) return
      parts.get(t.sessionID).add(t.id)
      b.message(t.sessionID, role, t.text)
    },
    'chat.message': async i => { if (i.sessionID) b.open(i.sessionID) },
    'tool.execute.before': async i => {
      if (i.tool === 'task') void b.dispatch(i.sessionID, i.callID)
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
