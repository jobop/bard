import { setup } from './config.js'

export default function (pi) {
  const b = setup('pi')
  if (!b) return
  const id = ctx => ctx.sessionManager.getSessionId()
  pi.on('session_start', (_, ctx) => { b.open(id(ctx)) })
  pi.on('message_end', (e, ctx) => b.message(id(ctx), e.message.role, e.message.content))
  pi.on('turn_end', (_, ctx) => b.archive(id(ctx)))
  pi.on('tool_call', async (e, ctx) => {
    if (e.toolName !== 'bash' || typeof e.input?.command !== 'string') return
    await b.open(id(ctx)).ready
    const { BARD_SDK_ACTIVE } = b.environment(id(ctx))
    // Only base64url characters enter the shell prefix.
    e.input.command = 'unset DSH_BARD_SDK_ACTIVE; export BARD_SDK_ACTIVE=' + BARD_SDK_ACTIVE + '; ' + e.input.command
  })
  pi.on('session_shutdown', () => b.close())
}
