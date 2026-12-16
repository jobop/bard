import { isolated } from './isolation.js'
import { setup } from './sdk.js'
export default function (pi) {
  attachPi(pi, setup('pi'))
}

// Embedders can isolate the carrier and exporter per AgentSession.
export function attachPi(pi, b) {
  if (!b) return
  const on = (name, fn) => isolated(() => pi.on(name, isolated(fn)))()
  on('session_start', (_, ctx) => {
    b.open(ctx.sessionManager.getSessionId())
  })
  on('tool_call', (e, ctx) => {
    if (e.toolName !== 'bash' || typeof e.input?.command !== 'string') return
    const env = b.shell(ctx.sessionManager.getSessionId(), e.toolCallId)
    // Never interpolate raw baggage or its metadata in a shell command.
    const baggage = /^bard\.load_upstream=(true|false)$/.test(env.BARD_BAGGAGE) ? env.BARD_BAGGAGE : ''
    e.input.command =
      'unset BARD_SOURCE_CONTEXTS BARD_SESSION DSH_BARD_TRACEPARENT DSH_BARD_INVOCATION DSH_BARD_BAGGAGE; export BARD_TRACEPARENT=' +
      env.BARD_TRACEPARENT +
      ' BARD_INVOCATION=' +
      env.BARD_INVOCATION +
      ' BARD_BAGGAGE=' + baggage +
      '; ' +
      e.input.command
  })
  on('tool_result', (e, ctx) => {
    if (e.toolName === 'bash')
      b.shellResult(ctx.sessionManager.getSessionId(), e.toolCallId, e.content, e.isError)
  })
  on('session_shutdown', () => { void isolated(() => b.flush())() })
}
