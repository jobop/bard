// Exercise three SDK instances against two daemons without a model or credentials.
import { setup } from './sdk.js'
function client(port, harness, parent) {
  process.env.BARD_OTLP_PORT = port
  process.env.BARD_TRACEPARENT = parent?.BARD_TRACEPARENT || ''
  return setup(harness)
}
const root = client('19431', 'opencode')
const first = client('19431', 'dsh', root.shell('review', 'one'))
first.open('fix')
root.receive('review', 'one')
const last = client('19432', 'pi', root.shell('review', 'two'))
last.open('demo')
await Promise.all([root.flush(), first.flush(), last.flush()])
