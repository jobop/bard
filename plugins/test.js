import test from 'node:test'
import assert from 'node:assert/strict'
import { InMemorySpanExporter } from '@opentelemetry/sdk-trace-base'
import { instrumentation } from './sdk.js'

test('only a dispatch after receipt links to that result', async () => {
  const out = new InMemorySpanExporter()
  const a = instrumentation('opencode', out)
  const one = a.shell('a', 'one')
  a.shell('a', 'parallel')
  const b = instrumentation('pi', out, one.BARD_TRACEPARENT)
  b.open('b')
  a.receive('a', 'one')
  a.child('a', 'next', 'c')
  await Promise.all([a.flush(), b.flush()])
  const spans = out.getFinishedSpans()
  const [first, concurrent, next] = spans.filter(
    (s) => s.name === 'bard.dispatch',
  )
  const child = spans.find(
    (s) => s.attributes['gen_ai.conversation.id'] === 'b',
  )
  assert.equal(child.parentSpanContext.spanId, first.spanContext().spanId)
  assert.equal(child.spanContext().traceId, first.spanContext().traceId)
  assert.equal(concurrent.links.length, 0)
  assert.equal(
    next.links[0].context.spanId,
    spans.find((s) => s.name === 'bard.receive').spanContext().spanId,
  )
})
