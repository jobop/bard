// Exercise three SDK instances against two daemons without a model or credentials.
import { setup } from './sdk.js'
function client(port, harness, parent) {
  if (process.argv[2] === '--local') delete process.env.BARD_OTLP_PORT
  else process.env.BARD_OTLP_PORT = port
  process.env.BARD_TRACEPARENT = parent?.BARD_TRACEPARENT || ''
  return setup(harness)
}
const [portA = '19431', portB = '19432'] = process.argv.slice(2)
const root = client(portA, 'opencode')
const first = client(portA, 'dsh', root.shell('review', 'one'))
first.open('fix')
const parallel = process.argv[4] === 'parallel'
if (!parallel) root.receive('review', 'one')
// A long shell burst must not displace the completed delegation.
for (let i = 0; i < 300; i++) {
  root.shell('review', 'shell' + i)
  root.receive('review', 'shell' + i)
  if (i % 5 === 0) await root.flush()
}
const second = root.shell('review', 'two')
const last = client(portB, 'pi', second)
last.open('demo')
// Simulate completion before the remote node synchronizes its open.
if (parallel) root.receive('review', 'one')
root.receive('review', 'two')
await Promise.all([root.flush(), first.flush(), last.flush()])
if (parallel) {
  const [, trace, span] = second.BARD_TRACEPARENT.split('-')
  console.log(trace + '/' + span)
}
