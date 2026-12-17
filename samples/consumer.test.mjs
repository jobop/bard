import test from 'node:test'
import assert from 'node:assert/strict'
import { verifyRecall } from './consumer.mjs'

function record() {
  const version = 'd'.repeat(64)
  return {
    name: 'unit', strict: true, id: 'unit-model',
    needs: [{ id: 'a/design', code: '72ab', role: 'design' }],
    foreign: [{ id: 'a/another', code: '4edf' }],
    messages: [
      { role: 'assistant', model: 'unit-model', provider: 'bridge',
        content: [{ type: 'toolCall', name: 'read', arguments: { path: '/skills/bard/SKILL.md' } }] },
      { role: 'toolResult', content: [{ text: 'evidence 72ab' }] },
    ],
    ops: [
      { op: 'upstream', exit: 0, sessions: ['a/design'] },
      { op: 'fetch', exit: 0, session: 'a/design', version, digest: version, size: 53 },
    ],
    stdout: 'Approved 72ab. RESULT=23', task: { want: 23, kind: 'price' },
  }
}

test('a verified record can include explanatory prose', () => {
  assert.equal(verifyRecall(record()).length, 1)
})

for (const [label, damage] of Object.entries({
  'no discovery': r => r.ops.shift(),
  'no fetch': r => r.ops.pop(),
  'wrong bytes': r => { r.ops[1].digest = 'f'.repeat(64) },
  'wrong source': r => { r.ops[1].session = 'a/another' },
  'wrong trace visible': r => r.ops[0].sessions.push('a/another'),
  'foreign evidence': r => { r.messages[1].content[0].text += ' 4edf' },
  'foreign answer': r => { r.stdout += ' 4edf' },
  'guessed answer': r => { r.messages.pop() },
  'missing required code': r => { r.stdout = 'RESULT=23' },
  'wrong business result': r => { r.stdout = '72ab RESULT=24' },
  'model failure': r => { r.messages[0].stopReason = 'error' },
  'skill missing': r => { r.messages[0].content = [] },
})) {
  test('reject ' + label, () => {
    const r = record()
    damage(r)
    assert.throws(() => verifyRecall(r), assert.AssertionError)
  })
}
