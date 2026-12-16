// Each scenario creates real SDK events. Expected parents are assertions only.
// A call starts work; finish records receipt. A link carries delivered evidence.
import { EventEmitter } from 'node:events'
import { randomInt, randomBytes, createHash } from 'node:crypto'
import { appendFileSync, readFileSync, writeFileSync } from 'node:fs'
import assert from 'node:assert/strict'

// Independent producers receive the same workflow trace from the driver.
// Each operation has a distinct parent span. These spans are not delegations.
export function workflowContext() {
  const trace = randomBytes(16).toString('hex')
  return () => '00-' + trace + '-' + randomBytes(8).toString('hex') + '-01'
}

export const cases = {
  chain(s) {
    const order = s.root('order')
    const pricing = s.call(order, 'pricing')
    const tax = s.call(pricing, 'tax')
    s.task(tax, ['tax'])
  },

  serial(s) {
    const lead = s.root('lead')
    s.finish(s.call(lead, 'design'))
    s.task(lead, ['design'], ['design'])
  },

  star(s) {
    const hub = s.root('hub')
    s.call(hub, 'security')
    s.call(hub, 'quality')
    // Neither sibling has returned at the third dispatch.
    s.task(hub, ['hub'])
  },

  tree(s) {
    const director = s.root('director')
    const east = s.call(director, 'east')
    const west = s.call(director, 'west')
    s.finish(s.call(east, 'search'))
    s.finish(s.call(west, 'catalog'))
    s.task(east, ['search'], ['search'])
  },

  join(s) {
    const lead = s.root('lead')
    const cost = s.call(lead, 'cost')
    const risk = s.call(lead, 'risk')
    s.finish(risk)
    s.call(lead, 'preview', ['risk'])
    s.finish(cost)
    // The unfinished preview cannot be a source at the join.
    s.task(lead, ['cost', 'risk'], ['cost', 'risk'])
  },

  feedback(s) {
    const lead = s.root('lead')
    s.finish(s.call(lead, 'author'))
    s.finish(s.call(lead, 'review', ['author']))
    s.finish(s.call(lead, 'author', ['review']))
    s.task(lead, ['author', 'review'], ['author', 'review'])
  },

  swarm(s, choice) {
    const desk = s.root('triage')
    const route = choice ?? (randomInt(2) ? 'refund' : 'billing')
    const specialist = s.call(desk, route)
    const audit = s.call(specialist, 'audit')
    // Return control to a new activation of the same triage session.
    const back = s.call(audit, 'triage')
    s.task(back, ['triage', route], [], [s.publish(specialist)])
  },

  mesh(s) {
    const rate = s.root('rates')
    const stock = s.root('inventory')
    const logistics = s.source('shipping', [s.publish(rate), s.publish(stock)])
    const revised = s.source('rates', [s.publish(logistics)])
    // A directed cycle in the session graph must not force recursive reads.
    const ref = s.publish(revised)
    s.task(null, ['rates', 'shipping'], [], [ref, s.publish(logistics), ref])
  },

  pubsub(s) {
    const bus = new EventEmitter()
    const retained = new Map()
    function send(channel, actor) {
      const message = { channel, source: s.publish(actor) }
      retained.set(channel, message)
      bus.emit(channel, message)
    }
    send('release', s.root('release'))
    send('other', s.root('unrelated'))
    const inbox = []
    bus.on('release', (msg) => inbox.push(msg.source))
    bus.emit('release', retained.get('release'))
    // A subscriber can receive a notification without history access.
    send('release', s.root('private'))
    s.task(null, ['release'], [], inbox)
  },

  blackboard(s) {
    const board = 'changes.jsonl'
    const file = 'manifest.txt'
    const hash = (data) => createHash('sha256').update(data).digest('hex')
    let previous = null
    for (const role of ['schema', 'migration']) {
      const body = (previous ? readFileSync(file, 'utf8') : '') + role + '\n'
      writeFileSync(file, body)
      const version = hash(body)
      appendFileSync(board, JSON.stringify({ previous, version, source: s.publish(s.root(role)) }) + '\n')
      previous = version
    }
    const entries = readFileSync(board, 'utf8').trim().split('\n').map(JSON.parse)
    assert.equal(hash(readFileSync(file)), entries.at(-1).version)
    assert.equal(entries[1].previous, entries[0].version)
    s.task(null, ['schema', 'migration'], [], entries.map((entry) => entry.source))
  },

  debate(s) {
    const moderator = s.root('moderator')
    const pro = s.call(moderator, 'pro')
    const con = s.call(moderator, 'con')
    s.finish(pro)
    s.finish(con)
    const arbiter = s.call(moderator, 'arbiter', ['pro', 'con'])
    s.task(arbiter, ['arbiter', 'con'], [], [s.publish(con)])
  },
}
