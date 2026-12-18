import { setup } from './config.js'

export const inject = ['shellEnv']
export function apply(ctx) {
  const b = setup('dsh')
  if (!b) return
  ctx.shellEnv.register({
    name: 'bard-sdk',
    variables: { DSH_BARD_SDK_ACTIVE: { description: 'Bard SDK call context' } },
    resolve: e => ({ DSH_BARD_SDK_ACTIVE: b.environment(e.agent?.session?.id).BARD_SDK_ACTIVE }),
  })
  ctx.on('session/event', (s, e) => {
    const d = e.data || {}
    if (!s.header?.parentSession) b.open(s.id)
    if (e.type === 'subagent/catalog' && d.childId) b.child(s.id, d.childId, d.childId)
    if (e.type === 'turn/end') b.archive(s.id)
    if (e.type === 'user/message') b.message(s.id, 'user', d.content)
    if (e.type === 'assistant/message') b.message(s.id, 'assistant', d.message?.content)
    if (e.type === 'agent/inbox/spliced') {
      for (const item of d.inserted || []) {
        if (item.source?.kind === 'user') b.message(s.id, 'user', item.content)
        if (item.source?.kind === 'subagent-settled') {
          const child = item.source.senderSessionId
          void b.finish(child)
          void b.receive(s.id, child)
        }
      }
    }
  })
  ctx.on('dispose', () => b.close())
}
