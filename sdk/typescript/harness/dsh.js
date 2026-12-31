import { setup } from './config.js'

function* messages(events) {
  for (const { type, data } of events) {
    // Inbox entries are already represented by user/message. Skip injected context.
    if (type === 'user/message' && (!data.source || data.source.kind === 'user'))
      yield { role: 'user', content: data.content }
    if (type === 'assistant/message') yield { role: 'assistant', content: data.message.content }
  }
}

function* effective(view) {
  for (const { role, source, content } of view) {
    if (role === 'user' && source?.kind === 'compact-checkpoint')
      yield { role, content, summary: true }
    else if (role === 'assistant' || (role === 'user' && (!source || source.kind === 'user')))
      yield { role, content }
  }
}

export const inject = ['shellEnv']
export function apply(ctx) {
  const b = setup('dsh', ['read', 'write', 'edit', 'grep', 'glob', 'apply_patch', 'read_image'])
  if (!b) return
  ctx.shellEnv.register({
    name: 'bard-sdk',
    variables: { DSH_BARD_SDK_ACTIVE: { description: 'Bard SDK call context' } },
    resolve: e => ({ DSH_BARD_SDK_ACTIVE: b.environment(e.agent?.session?.id).BARD_SDK_ACTIVE }),
  })
  // Session observers are synchronous. All tools in a batch share this barrier.
  ctx.on('tools/pre-execute', async (exec, next) => {
    await b.settled(exec.agent?.session?.id)
    return next()
  })
  ctx.on('session/event', (s, e) => {
    const d = e.data || {}
    if (!s.header?.parentSession) b.open(s.id)
    if (e.type === 'subagent/catalog' && d.childId) b.child(s.id, d.childId, d.childId)
    if (e.type === 'assistant/message' && !b.onlyLocal(d.message?.content, 'tool-call')) {
      // DSH derives the current surface only. Capture it before tools or later turns append.
      if (b.effective) {
        const through = Number.isSafeInteger(e.seq) && e.seq >= 0 ? String(e.seq) : undefined
        void b.capture(s.id, () => effective(s.deriveMessages()), through)
        return
      }
      const end = e.seq + 1
      void b.snapshot(s.id, async () => messages(await s.readEvents(0, end)))
    }
    if (e.type === 'agent/inbox/spliced') {
      for (const item of d.inserted || []) {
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
