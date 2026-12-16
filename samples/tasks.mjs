// Offline business fixtures. Only the bytes returned by fetch feed the consumer.
import assert from 'node:assert/strict'

export const tasks = {
  chain: {
    input: { order: { quotedSubtotal: 25500 }, pricing: { subtotal: 24000 }, tax: { taxBps: 750 } },
    complete: ({ tax, pricing }) => tax?.taxBps != null && pricing?.subtotal != null,
    run: ({ tax, pricing }) => pricing.subtotal + Math.round(pricing.subtotal * tax.taxBps / 10000),
    want: 25800,
  },
  serial: {
    input: { design: { retryOnce: [502, 504], suspended: 503 } },
    run: ({ design }) => [502, design.suspended, 504, 429].map(status => design.retryOnce.includes(status) ? 2 : 1),
    want: [2, 1, 2, 1],
  },
  star: {
    input: { hub: { release: 'rc7', gate: 'pending' }, security: { gate: 'approved' }, quality: { gate: 'approved' } },
    run: ({ hub, security, quality }) => [hub.release, !!(security && quality), hub.gate],
    want: ['rc7', false, 'pending'],
  },
  tree: {
    input: { east: { region: 'east' }, search: { shard: 17 }, catalog: { shard: 65 } },
    run: ({ east, search, catalog }) => [east.region, search.shard, !!catalog],
    want: ['east', 17, false],
  },
  join: {
    input: { cost: { quote: 840 }, risk: { reserve: 120 }, lead: { budget: 950 } },
    run: ({ cost, risk, lead }) => Math.max(0, cost.quote + risk.reserve - lead.budget),
    want: 10,
  },
  feedback: {
    input: { author: { revision: 2, fixed: ['missing-timeout'] }, review: { requires: ['missing-timeout', 'retry-budget'] } },
    run: ({ author, review }) => [author.revision, ...review.requires.filter(x => !author.fixed.includes(x))],
    want: [2, 'retry-budget'],
  },
  swarm: {
    input: { triage: { ticket: 82 }, refund: { queue: 'returns' }, billing: { queue: 'accounts' } },
    run: ({ triage, refund, billing }) => [triage.ticket, refund?.queue ?? billing.queue, Number(!!refund) + Number(!!billing)],
    want: refs => [82, refs.some(id => id.endsWith('-refund')) ? 'returns' : 'accounts', 1],
  },
  mesh: {
    input: { rates: { unit: 230 }, shipping: { fee: 40, units: 3 } },
    run: ({ rates, shipping }) => rates.unit * shipping.units + shipping.fee,
    want: 730,
  },
  pubsub: {
    input: { release: { version: '2.4.0' }, unrelated: { version: '9.9.9' }, private: { version: 'restricted' } },
    run: rows => Object.values(rows).map(x => x.version),
    want: ['2.4.0'],
  },
  blackboard: {
    input: { schema: { columns: ['id', 'alias'] }, migration: { rename: { alias: 'handle' } } },
    run: ({ schema, migration }) => schema.columns.map(k => migration.rename[k] ?? k),
    want: ['id', 'handle'],
  },
  debate: {
    input: { arbiter: { sla: 100 }, con: { observedP99: 155 } },
    run: ({ arbiter, con }) => con.observedP99 > arbiter.sla ? 'hold' : 'ship',
    want: 'hold',
  },
}

export function verifyTask(name, rows, sources) {
  const { run, want } = tasks[name]
  const expected = typeof want === 'function' ? want(sources) : want
  const actual = run(rows)
  assert.deepEqual(actual, expected, name + ': incorrect business result')
  console.log('task', name, JSON.stringify(actual))
}
