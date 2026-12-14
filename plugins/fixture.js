// Exercise three SDK instances against two daemons without a model or credentials.
import { setup } from './sdk.js'
function client(port, harness, parent) {
  process.env.BARD_OTLP_PORT = port
  process.env.BARD_TRACEPARENT = parent?.BARD_TRACEPARENT || ''
  return setup(harness)
}
const [portA = '19431', portB = '19432'] = process.argv.slice(2)
const root = client(portA, 'opencode')
const first = client(portA, 'dsh', root.shell('review', 'one'))
first.open('fix')
root.receive('review', 'one')
// A long shell burst must not displace the completed delegation.
for (let i = 0; i < 300; i++) {
  root.shell('review', 'shell' + i)
  root.receive('review', 'shell' + i)
  if (i % 5 === 0) await root.flush()
}
const last = client(portB, 'pi', root.shell('review', 'two'))
last.open('demo')
await Promise.all([root.flush(), first.flush(), last.flush()])
