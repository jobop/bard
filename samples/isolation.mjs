import assert from 'node:assert/strict'
import { appendFileSync, readFileSync } from 'node:fs'
import { createHash, randomBytes, randomInt } from 'node:crypto'
import { setup } from '../plugins/sdk.js'
import { consume } from './consumer.mjs'

// Generate the private inputs in the test driver. Only the producer sees them.
function ticket(name) {
  const n = randomInt(150, 250)
  const k = randomInt(11, 45)
  switch (name) {
    case 'batch1': return { kind: 'inventory', facts: 'On hand ' + n + ' units, reserved ' + k + ' units. ',
      ask: 'Calculate the number of unreserved units.', want: n - k }
    case 'batch2': return { kind: 'payroll', facts: 'Hourly rate ' + n + ' cents for ' + k + ' hours. ',
      ask: 'Calculate gross pay in cents.', want: n * k }
    case 'batch3': return { kind: 'shipping', facts: n + ' items, capacity ' + k + ' items per carton. ',
      ask: 'Calculate the minimum number of cartons.', want: Math.ceil(n / k) }
    case 'batch4': return { kind: 'retry', facts: 'Backoff starts at ' + n + ' ms and doubles after each retry. ',
      ask: 'Calculate total sleep in ms before the third retry, including all three waits.', want: 7 * n }
    default: throw new Error(name)
  }
}

// Identical role names, tool call IDs, namespace, nodes and reader ACLs.
// Each root creates two independent calls before either child returns.
export async function isolate({ names, actors }, { ports, full }) {
  const pi = full && await import('./full/pi.mjs')
  const expected = []
  const shared = actors[names[0] + '-checker']
  async function activate(a, parent, operation) {
    a.used = true
    const env = { BARD_OTLP_PORT: ports[a.node], BARD_TRACEPARENT: parent }
    if (full) return pi.participate(a, env, operation)
    const sdk = setup(a.harness, env)
    sdk.open(a.native)
    try { return await operation(sdk) } finally { await sdk.flush() }
  }
  const jobs = await Promise.all(names.map(async name => {
    const root = actors[name + '-design']
    const sink = actors[name + '-consumer']
    const task = process.env.SAMPLE_BUSINESS === '1' ? ticket(name) : undefined
    root.facts = task?.facts
    return activate(root, '', sdk => {
      const issue = (target, call) => {
        const carrier = sdk.shell(root.native, call).BARD_TRACEPARENT
        const [, trace, span] = carrier.split('-')
        expected.push({ name, key: trace + '/' + span, target: target.id, caller: root.id, prior: [], sources: [] })
        return carrier
      }
      return { name, root, sink, task, child: issue(sink, 'implement'), check: issue(shared, 'verify') }
    })
  }))
  const reenter = async () => {
    // A native session has one writer at a time, even across traces.
    for (const job of [...jobs].reverse()) await activate(shared, job.check, () => {})
  }
  await Promise.all([reenter(), ...jobs.map(async ({ name, root, sink, child, task }) => {
    if (!full) return activate(sink, child, () => {})
    sink.used = true
    const files = await consume({ name, sink, task, needs: [root], strict: true,
      env: { BARD_OTLP_PORT: ports[sink.node], BARD_TRACEPARENT: child },
      foreign: jobs.filter(j => j.name !== name).map(j => j.root) })
    const hash = createHash('sha256').update(readFileSync(root.path)).digest('hex')
    assert.ok(files.length && files.every(f => f.session === root.id && f.digest === hash))
  })])
  return expected
}

// Reconstruct what the Server accepted independently from the Go merger.
export function auditReports(expected, actors) {
  const reports = readFileSync('reports.jsonl', 'utf8').trim().split('\n').map(JSON.parse)
  const state = {}, published = {}
  let deltas = 0
  for (const { node, path, data } of reports) {
    if (path === '/publish') {
      assert.ok(data.session.startsWith(node + '/'))
      published[data.session] = data.meta
      continue
    }
    const old = state[node]
    if (path === '/register') state[node] = data
    else {
      deltas++
      assert.equal(data.base, old.stamp)
      old.stamp = data.stamp
      for (const id of data.remove || []) delete old.sessions[id]
      Object.assign(old.sessions, data.upsert)
      old.observations = (old.observations || []).filter((_, i) => !data.drop?.includes(i)).concat(data.append || [])
    }
  }
  assert.ok(deltas > 0)
  const events = Object.values(state).flatMap(s => s.observations || [])
  for (const [node, r] of Object.entries(state)) {
    assert.deepEqual(Object.keys(published).filter(id => id.startsWith(node + '/')).sort(), Object.values(actors).filter(a => a.node === node).map(a => a.id).sort())
    for (const event of r.observations) assert.ok(event.session.startsWith(node + '/'))
  }
  const raw = JSON.stringify(reports)
  for (const a of Object.values(actors)) {
    const m = published[a.id]
    const bytes = readFileSync(a.path)
    assert.equal(m.version, createHash('sha256').update(bytes).digest('hex'), a.id)
    assert.equal(m.size, bytes.length)
    assert.equal(m.harness, a.harness)
    assert.ok(!raw.includes(a.code), 'body in registration')
  }
  const traces = new Set()
  for (const { key, caller, target } of expected) {
    const [trace, span] = key.split('/')
    traces.add(trace)
    const one = predicate => {
      const matches = events.filter(e => e.trace === trace && predicate(e))
      assert.equal(matches.length, 1, key)
      return matches[0]
    }
    const root = one(e => e.kind === 'open' && !e.parent)
    assert.equal(root.session, caller)
    const dispatch = one(e => e.kind === 'dispatch' && e.span === span)
    assert.equal(dispatch.session, caller)
    assert.equal(dispatch.parent, root.span)
    assert.equal(one(e => e.kind === 'open' && e.parent === span).session, target)
  }
  assert.equal(traces.size * 2, expected.length)
  assert.equal(events.length, traces.size + 2 * expected.length)
  console.log('WIRE', traces.size, 'traces,', events.length, 'observations,', reports.length, 'registrations including', deltas, 'deltas')
}

// Negative control for the SDK suite. Reuse a publisher, not just a reader.
// The invocation key scopes the relationship, not the native file's history.
export async function reusePublisher(expected, actors, { ports, cli, eventually }) {
  const root = actors['batch1-design']
  const sink = actors['batch1-consumer']
  const first = expected.find(e => e.target === sink.id)
  const old = cli(sink.node, 'upstream', sink.id, first.key).sessions[root.id].version
  const pinned = cli(sink.node, 'fetch', root.id, '--version', old)
  const next = randomBytes(8).toString('hex')
  const publisher = setup(root.harness, { BARD_OTLP_PORT: ports[root.node] })
  publisher.open(root.native)
  appendFileSync(root.path, JSON.stringify({ type: 'user/message', data: { role: 'user', content: next } }) + '\n')
  const carrier = publisher.shell(root.native, 'implement').BARD_TRACEPARENT
  const [, trace, span] = carrier.split('-')
  assert.ok(!expected.some(e => e.key.startsWith(trace + '/')))
  const consumer = setup(sink.harness, { BARD_OTLP_PORT: ports[sink.node], BARD_TRACEPARENT: carrier })
  consumer.open(sink.native)
  await Promise.all([publisher.flush(), consumer.flush()])
  const key = trace + '/' + span
  expected.push({ name: 'reuse', key, caller: root.id, target: sink.id, prior: [], sources: [] })
  const latest = createHash('sha256').update(readFileSync(root.path)).digest('hex')
  await eventually(() => {
    for (const call of [key, first.key]) {
      const view = cli(sink.node, 'upstream', sink.id, call)
      assert.deepEqual(Object.keys(view.sessions), [root.id])
      assert.equal(view.sessions[root.id].version, latest)
    }
  })
  assert.throws(() => cli(sink.node, 'fetch', root.id, '--version', old), e => e.stderr.includes('stale version'))
  const current = cli(sink.node, 'fetch', root.id)
  const data = readFileSync(current.path, 'utf8')
  assert.equal(current.version, latest)
  assert.ok(data.includes(root.code) && data.includes(next))
  assert.equal(createHash('sha256').update(readFileSync(pinned.path)).digest('hex'), old)
  console.log('BOUNDARY shared publisher: two traces in latest body, old digest rejected, pinned bytes unchanged')
}
