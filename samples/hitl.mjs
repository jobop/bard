// The UI owns message selection. Bard only sees an opaque dispatcher and spans.
import assert from 'node:assert/strict'
import { setup } from 'bard-otel/sdk.js'

const controller = 'ui-42'
const replies = new Map()
const calls = {}
async function turn(message, port, harness, session, replyTo) {
  const ui = setup('script', { BARD_OTLP_PORT: 25431 }, {})
  const after = replies.get(replyTo)
  if (replyTo) assert.ok(after)
  const headers = ui.headers(controller, message, after ? { after } : {})
  // Stand in for an application transporting headers to an instrumented worker.
  const worker = setup(harness, { BARD_OTLP_PORT: port }, headers)
  worker.open(session)
  await worker.flush()
  // The fixture delivers a synchronous answer. A real UI awaits the result.
  const receipt = ui.receive(controller, message)
  assert.ok(receipt)
  replies.set(message, receipt)
  await ui.flush()
  const [, trace, span] = headers.traceparent.split('-')
  calls[message] = trace + '/' + span
}

await turn('design', 25431, 'dsh', 'fix')
await turn('implementation', 25432, 'pi', 'demo', 'design')
await turn('unrelated', 25432, 'pi', 'other')
// The user selects an older message, not the most recent one in this thread.
await turn('review', 25433, 'opencode', 'reviewer', 'implementation')
await turn('independent', 25433, 'opencode', 'reviewer')
assert.equal(new Set(Object.values(calls).map(k => k.split('/')[0])).size, 5)
console.log(JSON.stringify(calls))
