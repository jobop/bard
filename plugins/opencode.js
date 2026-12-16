import { isolated } from './isolation.js'
import { setup } from './sdk.js'
export const Bard = async () => {
  const b = setup('opencode')
  if (!b) return {}
  return {
    event: isolated(async ({ event }) => {
      const p = event.properties
      if (event.type === 'session.created' && !p.info.parentID)
        b.open(p.info.id)
      const t = p?.part
      if (
        event.type === 'message.part.updated' &&
        t.type === 'tool' &&
        t.tool === 'task' &&
        t.state.status === 'running' &&
        t.state.metadata?.sessionId
      )
        b.child(t.sessionID, t.callID, t.state.metadata.sessionId)
    }),
    // A resumed CLI process gets a new carrier but no session.created event.
    // open is idempotent within this process, including the first message.
    'chat.message': isolated(async (i) => {
      if (i.sessionID) b.open(i.sessionID)
    }),
    'tool.execute.before': isolated(async (i) => {
      if (i.tool === 'task') b.dispatch(i.sessionID, i.callID)
    }),
    'shell.env': isolated(async (i, o) => {
      if (i.sessionID && i.callID)
        Object.assign(o.env, b.shell(i.sessionID, i.callID))
    }),
    'tool.execute.after': isolated(async (i, o) => {
      if (i.tool === 'task' && o.metadata?.sessionId) {
        b.child(i.sessionID, i.callID, o.metadata.sessionId)
        b.receive(i.sessionID, i.callID)
      }
      if (i.tool === 'bash')
        b.shellResult(i.sessionID, i.callID, o.output, o.metadata?.exit != null && o.metadata.exit !== 0)
    }),
  }
}
