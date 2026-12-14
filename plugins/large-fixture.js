// Synthetic producers; the final dispatch is consumed by a real Pi process.
import { setup } from './sdk.js'
process.env.BARD_OTLP_PORT = '23431'
delete process.env.BARD_TRACEPARENT
const root = setup('opencode')
for (let i = 0; i < Number(process.argv[2]); i++) {
  const id = 's' + i
  process.env.BARD_TRACEPARENT = root.shell('review', id).BARD_TRACEPARENT
  const child = setup('dsh')
  child.open(id)
  root.receive('review', id)
  await child.flush()
}
for (let i = 0; i < 60; i++) {
  root.shell('review', 'shell' + i)
  root.receive('review', 'shell' + i)
  if (i % 5 === 0) await root.flush()
}
const final = root.shell('review', 'consumer')
await root.flush()
console.log(final.BARD_TRACEPARENT)
