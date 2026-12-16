import { isolated } from './isolation.js'
import { setup } from './sdk.js'
export const inject = ['shellEnv']
export const apply = isolated(function apply(ctx) {
  const b = setup('dsh')
  if (!b) return
  ctx.shellEnv.register({
    name: 'bard-otel',
    variables: {
      DSH_BARD_TRACEPARENT: { description: 'Bard W3C trace context' },
      DSH_BARD_BAGGAGE: { description: 'Bard W3C baggage' },
      DSH_BARD_INVOCATION: { description: 'Bard invocation' },
    },
    resolve: isolated((e) => {
      const id = e.agent?.session?.id
      if (!id || !e.callId) return {}
      const env = b.shell(id, e.callId)
      return {
        DSH_BARD_TRACEPARENT: env.BARD_TRACEPARENT,
        DSH_BARD_INVOCATION: env.BARD_INVOCATION,
        DSH_BARD_BAGGAGE: env.BARD_BAGGAGE,
      }
    }, {}),
  })
  ctx.on('session/event', isolated((s, e) => {
    const d = e.data || {}
    // Resumed sessions can start at any sequence. open is idempotent.
    if (!s.header?.parentSession) b.open(s.id)
    if (e.type === 'subagent/catalog' && d.childId)
      b.child(s.id, d.childId, d.childId)
    if (e.type === 'tool/result')
      b.shellResult(
        s.id,
        d.message?.toolCallId ?? d.callId,
        d.message?.content ?? d.content ?? d.text,
        d.message?.isError || d.isError || d.error,
      )
    if (e.type === 'agent/inbox/spliced') {
      for (const item of d.inserted || []) {
        if (item.source?.kind === 'subagent-settled')
          b.receive(s.id, item.source.senderSessionId)
      }
    }
  }))
})
