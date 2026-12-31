import { setup } from './config.js'

function* effective(view, current) {
  for (const message of view) {
    if (message.role === 'compactionSummary' || message.role === 'branchSummary')
      yield { role: 'user', content: message.summary, summary: true }
    else if (message.role === 'user' || message.role === 'assistant')
      yield { role: message.role, content: message.content }
  }
  yield { role: 'assistant', content: current.content }
}

export default function (pi) {
  const b = setup('pi', ['read', 'write', 'edit', 'grep', 'find', 'ls'])
  if (!b) return
  const id = ctx => ctx.sessionManager.getSessionId()
  pi.on('session_start', (_, ctx) => { b.open(id(ctx)) })
  pi.on('message_end', async (e, ctx) => {
    if (e.message.role !== 'assistant' || b.onlyLocal(e.message.content, 'toolCall')) return
    // Pi persists the current message after awaiting message_end listeners.
    if (b.effective) {
      const time = e.message.timestamp
      const through = Number.isSafeInteger(time) && time >= 0 ? String(time) : undefined
      return b.capture(id(ctx), () => effective(ctx.sessionManager.buildSessionContext().messages, e.message), through)
    }
    await b.snapshot(id(ctx), function* () {
      for (const entry of ctx.sessionManager.getBranch()) {
        if (entry.type === 'message') yield entry.message
      }
      yield e.message
    })
  })
  pi.on('tool_call', async (e, ctx) => {
    if (e.toolName !== 'bash' || typeof e.input?.command !== 'string') return
    await b.open(id(ctx)).ready
    const { BARD_SDK_ACTIVE } = b.environment(id(ctx))
    // Only base64url characters enter the shell prefix.
    e.input.command = 'unset DSH_BARD_SDK_ACTIVE; export BARD_SDK_ACTIVE=' + BARD_SDK_ACTIVE + '; ' + e.input.command
  })
  pi.on('session_shutdown', () => b.close())
}
