// Load the SDK that owns the installed Pi CLI, avoiding a second copy of Pi.
import assert from 'node:assert/strict'
import { readFileSync, writeFileSync, mkdirSync, realpathSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { setup } from '../../plugins/sdk.js'
import { attachPi } from '../../plugins/pi.js'

const dist = dirname(realpathSync(process.env.SAMPLE_PI_BIN))
const { SessionManager, DefaultResourceLoader, createAgentSession, AuthStorage, ModelRegistry } =
  await import(resolve(dist, 'index.js'))

// Pi initializes the native header. No user, assistant or tool records are seeded.
export function emptySession(path, cwd) {
  writeFileSync(path, '')
  return SessionManager.open(path, undefined, cwd).getSessionId()
}

const model = process.env.BARD_TEST_MODEL
let registry
function models() {
  if (!registry) {
    const path = resolve('models.json')
    writeFileSync(path, JSON.stringify({ providers: { bridge: {
      api: 'openai-completions', apiKey: 'local', baseUrl: process.env.BARD_TEST_MODEL_URL,
      models: [{ id: model, name: 'live', contextWindow: 64000, maxTokens: 4096 }],
    } } }))
    const authStorage = AuthStorage.inMemory()
    const modelRegistry = ModelRegistry.create(authStorage, path)
    registry = { authStorage, modelRegistry, model: modelRegistry.find('bridge', model) }
    assert.ok(registry.model, 'Missing Pi model')
  }
  return registry
}

export function messages(a) {
  return readFileSync(a.path, 'utf8').trim().split('\n').map(JSON.parse).map(r => r.message).filter(Boolean)
}

// The tool only accepts a signoff from the active model. The workflow never
// receives the answer of another role through the tool return value.
export async function participate(a, env, operation, ticket) {
  const bard = setup('pi', env)
  const cwd = resolve('job-' + a.id.replace('/', '-'))
  const agentDir = resolve('sdk-home')
  mkdirSync(cwd, { recursive: true })
  mkdirSync(agentDir, { recursive: true })
  const manager = SessionManager.open(a.path, undefined, cwd)
  assert.equal(manager.getSessionId(), a.native)
  const before = messages(a).length
  let attempts = 0, failure, result
  const spec = { type: 'object', properties: { code: { type: 'string' } }, required: ['code'] }
  if (ticket) {
    spec.properties.route = { type: 'string', enum: ['refund', 'billing'] }
    spec.required.push('route')
  }
  const tool = {
    name: 'sign_off', label: 'Sign off', description: 'Approve this release and trigger the assigned workflow once.',
    parameters: spec,
    async execute(call, args) {
      try {
        assert.equal(++attempts, 1, 'duplicate approval')
        assert.equal(args.code, a.code, 'wrong approval')
        result = await operation(bard, args.route)
        return { content: [{ type: 'text', text: 'Approved. Reply APPROVED.' }], details: {} }
      } catch (e) {
        failure ??= e
        throw e
      }
    },
  }
  const resourceLoader = new DefaultResourceLoader({ cwd, agentDir, noExtensions: true, noSkills: true,
    noContextFiles: true, extensionFactories: [pi => attachPi(pi, bard)] })
  await resourceLoader.reload()
  const { session } = await createAgentSession({ cwd, agentDir, ...models(), sessionManager: manager,
    tools: ['sign_off'], customTools: [tool], resourceLoader })
  try {
    await session.bindExtensions({})
    await session.prompt((before ? 'This is a new independent approval round. Earlier approvals do not count. ' : '') +
      (a.facts || '') + 'You own the ' + a.role + ' check for release NORTH-52. Approved ' + a.role +
      ' signoff code: ' + a.code + '. Call sign_off exactly once with this exact code. ' +
      (ticket ? 'Choose the correct route for this request: ' + ticket + '. ' : '') +
      'After success reply APPROVED. Do not repeat the tool.')
    if (failure) throw failure
    const turn = messages(a).slice(before)
    const replies = turn.filter(m => m.role === 'assistant')
    assert.ok(replies.length && replies.every(m => m.provider === 'bridge' && m.model === model &&
      !['error', 'aborted'].includes(m.stopReason)), a.id + ': ' + replies.at(-1)?.errorMessage)
    assert.equal(attempts, 1, a.id + ': missing model action')
    assert.ok(turn.some(m => m.role === 'toolResult' && m.toolName === 'sign_off' && !m.isError))
    assert.ok(replies.at(-1).content.some(p => p.text?.includes('APPROVED')), a.id + ': missing confirmation')
    console.log('MODEL', a.id, 'verified', replies.length, 'responses')
    return result
  } finally {
    session.dispose()
    await bard.flush()
  }
}
