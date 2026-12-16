import assert from 'node:assert/strict'
import { randomInt, randomUUID, createHash } from 'node:crypto'
import { EventEmitter } from 'node:events'
import { appendFileSync, readFileSync, writeFileSync } from 'node:fs'
import { cases, workflowContext } from '../cases.mjs'
import { consume } from '../consumer.mjs'
import { messages, participate } from './pi.mjs'

// Use the original cases as a separate oracle. Never pass this graph to Bard.
function oracle(name, role, dispatches, choice) {
  const expected = []
  const ids = names => [...new Set(names.map(r => role(r).id))]
  function expect(parent, target, prior = [], sources = []) {
    const id = role(target).id
    const key = parent && dispatches.get(id)?.shift()
    if (parent) assert.ok(key, name + ': missing dispatch to ' + target)
    expected.push({ name, target: id, caller: parent ? role(parent).id : undefined,
      key, prior: ids(prior), sources: ids(sources) })
    return target
  }
  cases[name]({
    root: r => r,
    call: expect,
    finish() {},
    publish: r => r,
    source: (r, refs) => expect(null, r, [], refs),
    task: (p, _, prior, refs) => expect(p, 'consumer', prior, refs),
  }, choice)
  for (const pending of dispatches.values()) assert.equal(pending.length, 0)
  return expected
}

async function scenario(name, actors, ports) {
  const role = r => actors[name + '-' + r]
  const dispatches = new Map()
  const workflow = workflowContext()
  const active = new Set()
  let route
  function spawn(parent, target, options = {}) {
    const a = role(target)
    const call = randomUUID()
    const env = { BARD_OTLP_PORT: ports[a.node], BARD_SOURCE_CONTEXTS: (options.refs || []).join(',') }
    if (parent) {
      env.BARD_TRACEPARENT = parent.sdk.shell(parent.native, call).BARD_TRACEPARENT
      const [, trace, span] = env.BARD_TRACEPARENT.split('-')
      if (!dispatches.has(a.id)) dispatches.set(a.id, [])
      dispatches.get(a.id).push(trace + '/' + span)
    } else {
      env.BARD_TRACEPARENT = options.refs?.[0] || workflow()
    }
    async function start() {
      assert.ok(!active.has(a.id), 'concurrent writers for ' + a.id)
      active.add(a.id)
      a.used = true
      try {
        if (target === 'consumer') {
          await parent?.sdk.flush()
          await consume({ name, sink: a, needs: options.needs.map(role), env, strict: true,
            foreign: Object.entries(actors).filter(([alias]) => !alias.startsWith(name + '-')).map(([, a]) => a) })
          return
        }
        return await participate(a, env, async (sdk, choice) => {
          const self = { sdk, native: a.native }
          return options.run?.(self, choice)
        }, options.ticket)
      } finally {
        active.delete(a.id)
      }
    }
    // Delivery happens when the parent takes the result from its inbox.
    // A finished worker alone does not create a happens-before edge.
    const done = start()
    done.catch(() => {}) // A later join owns the rejection.
    return async () => {
      const result = await done
      parent?.sdk.receive(parent.native, call)
      return result
    }
  }
  const agent = (role, run, refs) => spawn(null, role, { run, refs })()
  const send = (p, role, run) => spawn(p, role, { run })()
  const deliver = (p, needs, refs) => spawn(p, 'consumer', { needs, refs })()
  const publish = self => self.sdk.publish(self.native)
  switch (name) {
    case 'chain':
      await agent('order', order => send(order, 'pricing', pricing =>
        send(pricing, 'tax', tax => deliver(tax, ['tax']))))
      break
    case 'serial':
      await agent('lead', async lead => {
        await send(lead, 'design')
        await deliver(lead, ['design'])
      })
      break
    case 'star':
      await agent('hub', hub => Promise.all([
        send(hub, 'security'), send(hub, 'quality'), deliver(hub, ['hub']),
      ]))
      break
    case 'tree':
      await agent('director', director => Promise.all([
        send(director, 'east', async east => {
          await send(east, 'search')
          await deliver(east, ['search'])
        }),
        send(director, 'west', west => send(west, 'catalog')),
      ]))
      break
    case 'join':
      await agent('lead', async lead => {
        const cost = spawn(lead, 'cost')
        await send(lead, 'risk')
        const preview = spawn(lead, 'preview')
        await cost()
        await deliver(lead, ['cost', 'risk'])
        await preview()
      })
      break
    case 'feedback':
      await agent('lead', async lead => {
        await send(lead, 'author')
        await send(lead, 'review')
        await send(lead, 'author')
        await deliver(lead, ['author', 'review'])
      })
      break
    case 'swarm': {
      const refund = randomInt(2)
      const ticket = refund ? 'Return the money for a cancelled purchase' : 'Correct the tax address on a monthly invoice'
      // Transfer control after closing triage, then reopen that same native file.
      const desk = await spawn(null, 'triage', { ticket, run: (self, choice) => {
        assert.equal(choice, refund ? 'refund' : 'billing')
        route = choice
        return self
      } })()
      await send(desk, route, specialist => {
        const ref = publish(specialist)
        return send(specialist, 'audit', audit =>
          send(audit, 'triage', back => deliver(back, ['triage', route], [ref])))
      })
      await desk.sdk.flush()
      break
    }
    case 'mesh': {
      const inputs = await Promise.all([agent('rates', publish), agent('inventory', publish)])
      const shipping = await agent('shipping', publish, inputs)
      const revised = await agent('rates', publish, [shipping])
      await deliver(null, ['rates', 'shipping'], [revised, shipping, revised])
      break
    }
    case 'pubsub': {
      const bus = new EventEmitter()
      const retained = new Map()
      const inbox = []
      async function post(channel, publisher) {
        const ref = await agent(publisher, publish)
        retained.set(channel, ref)
        bus.emit(channel, ref)
      }
      await post('release', 'release')
      await post('other', 'unrelated')
      bus.on('release', ref => inbox.push(ref))
      bus.emit('release', retained.get('release'))
      await post('release', 'private')
      await deliver(null, ['release'], inbox)
      break
    }
    case 'blackboard': {
      const hash = data => createHash('sha256').update(data).digest('hex')
      for (const owner of ['schema', 'migration']) {
        await agent(owner, self => {
          const old = owner === 'schema' ? '' : readFileSync('board', 'utf8')
          const body = old + owner + '\n'
          writeFileSync('board', body)
          appendFileSync('journal', JSON.stringify({ previous: hash(old), version: hash(body), source: publish(self) }) + '\n')
        })
      }
      const history = readFileSync('journal', 'utf8').trim().split('\n').map(JSON.parse)
      assert.equal(history[1].previous, history[0].version)
      assert.equal(history[1].version, hash(readFileSync('board')))
      await deliver(null, ['schema', 'migration'], history.map(r => r.source))
      break
    }
    case 'debate':
      await agent('moderator', async moderator => {
        const [, dissent] = await Promise.all([send(moderator, 'pro'), send(moderator, 'con', publish)])
        await send(moderator, 'arbiter', arbiter => deliver(arbiter, ['arbiter', 'con'], [dissent]))
      })
      break
    default: throw new Error(name)
  }
  const expected = oracle(name, role, dispatches, route)
  const approvals = Object.entries(actors).filter(([alias, a]) => alias.startsWith(name + '-') && a.used)
    .flatMap(([, a]) => messages(a)).filter(m => m.role === 'toolResult' && m.toolName === 'sign_off' && !m.isError)
  assert.equal(approvals.length, expected.length + ({ mesh: 2, pubsub: 3, blackboard: 2 }[name] ?? 1) - 1)
  console.log('FULL', name, approvals.length, 'upstream approvals and one consumer', route || '')
  return expected
}

export async function run({ names, actors }, { ports }) {
  const queue = [...names]
  const results = []
  await Promise.all([0, 1, 2].map(async () => {
    while (queue.length) results.push(...await scenario(queue.shift(), actors, ports))
  }))
  return results
}
