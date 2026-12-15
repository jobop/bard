import { setup } from './sdk.js'
export default function (pi) {
  attachPi(pi, setup('pi'))
}

// Embedders can isolate the carrier and exporter per AgentSession.
export function attachPi(pi, b) {
  if (!b) return
  pi.on('session_start', (_, ctx) => {
    b.open(ctx.sessionManager.getSessionId())
  })
  pi.on('tool_call', (e, ctx) => {
    if (e.toolName !== 'bash') return
    const env = b.shell(ctx.sessionManager.getSessionId(), e.toolCallId)
    // Only SDK-generated hex identifiers are inserted into the shell.
    e.input.command =
      'unset BARD_SOURCE_CONTEXTS BARD_SESSION DSH_BARD_TRACEPARENT DSH_BARD_INVOCATION; export BARD_TRACEPARENT=' +
      env.BARD_TRACEPARENT +
      ' BARD_INVOCATION=' +
      env.BARD_INVOCATION +
      '; ' +
      e.input.command
  })
  pi.on('tool_result', (e, ctx) => {
    if (e.toolName === 'bash')
      b.shellResult(ctx.sessionManager.getSessionId(), e.toolCallId, e.content, e.isError)
  })
  pi.on('session_shutdown', () => b.flush())
}
