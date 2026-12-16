// Headless OpenCode and dsh reopen their own persisted session on each
// dispatch. Local instructions stay separate from the user's message.
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { mkdirSync, writeFileSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const run = promisify(execFile)
const url = 'http://127.0.0.1:18801/v1'
let sessionID, sampler, startup

function guest() {
  const info = readFileSync('/proc/meminfo', 'utf8')
  return (+info.match(/MemTotal:\s+(\d+)/)[1] - +info.match(/MemAvailable:\s+(\d+)/)[1]) / 1024
}
export function firstRequest() {
  if (!sampler) return
  clearInterval(sampler)
  sampler = undefined
  startup.ms = Date.now() - startup.start
  delete startup.start
}

export async function invoke(base, cwd, harness, { prompt, traceparent }) {
  const home = join(base, 'home')
  const env = {
    ...process.env,
    HOME: home,
    BARD_TRACEPARENT: traceparent,
    BRIDGE_API_KEY: 'local',
    XDG_DATA_HOME: join(home, 'data'),
    XDG_CONFIG_HOME: join(home, 'config'),
    XDG_CACHE_HOME: join(home, 'cache'),
    DSH_HOME: join(home, '.dsh'),
    OPENCODE_DISABLE_MODELS_FETCH: 'true',
    OPENCODE_DISABLE_AUTOUPDATE: 'true',
    OPENCODE_DISABLE_DEFAULT_PLUGINS: 'true',
  }
  const oc = harness === 'opencode'
  if (oc) {
    // Reduce JIT overhead and encourage earlier GC. This is not a hard limit.
    env.BUN_JSC_useJIT = 'false'
    env.BUN_JSC_forceRAMSize = '268435456'
    const dir = join(env.XDG_CONFIG_HOME, 'opencode')
    mkdirSync(dir, { recursive: true })
    writeFileSync(
      join(dir, 'opencode.json'),
      JSON.stringify({
        provider: {
          bridge: {
            npm: '@ai-sdk/openai-compatible',
            name: 'bridge',
            options: { baseURL: url, apiKey: 'local' },
            models: { live: { name: 'live', limit: { context: 64000, output: 8192 } } },
          },
        },
        instructions: [join(base, 'instructions.md')],
        model: 'bridge/live',
        lsp: false,
        permission: { external_directory: { [join(base, 'bard.sock.cache', '*')]: 'allow' } },
      }),
    )
  } else {
    const profile = join(env.DSH_HOME, 'profiles/headless')
    mkdirSync(profile, { recursive: true })
    writeFileSync(
      join(profile, 'cordis.patch.yml'),
      JSON.stringify([
        { id: 'system-prompt', config: { personaPrefix: readFileSync(join(base, 'instructions.md'), 'utf8').trim() } },
        { id: 'agent-default-model', config: { provider: 'bridge', model: 'live' } },
        {
          id: 'llm-pi-ai',
          config: {
            providers: {
              bridge: {
                apiKeyEnv: 'BRIDGE_API_KEY',
                api: 'openai-completions',
                baseURL: url,
                models: [{ id: 'live' }],
              },
            },
          },
        },
        { insert: [{ id: 'bard-otel', name: 'bard-otel' }] },
      ]),
    )
    env.DSH_BARD_TRACEPARENT = traceparent
  }
  const argv = oc
    ? [join(base, 'bin/opencode'), 'run', '--format', 'json', '-m', 'bridge/live']
    : [join(base, 'bin/node'), join(base, 'dsh/node_modules/@deepseek-ai/dsh/lib/bin.js'), 'headless', '--json']
  if (sessionID) argv.push(oc ? '--session' : '--session-id', sessionID)
  if (oc) startup = { start: Date.now(), baseline: guest(), guest: 0, rss: 0 }
  const started = Date.now()
  const execution = run(argv[0], [...argv.slice(1), prompt], { cwd, env, timeout: 900000, maxBuffer: 32 << 20 })
  // Both CLIs must see EOF when the prompt is supplied on argv.
  execution.child.stdin.end()
  if (oc)
    sampler = setInterval(() => {
      try {
        const info = readFileSync('/proc/' + execution.child.pid + '/status', 'utf8')
        startup.rss = Math.max(startup.rss, +info.match(/VmHWM:\s+(\d+)/)[1] / 1024)
        startup.guest = Math.max(startup.guest, guest())
      } catch {
        /* The process may already have exited. */
      }
    }, 20)
  // A headless run has no operator. Preserve the actual question as an
  // incomplete turn. Never choose an answer or send a follow-up message.
  let pending,
    checking = false
  const watcher =
    oc &&
    setInterval(async () => {
      if (sampler || checking || pending || execution.child.exitCode !== null) return
      checking = true
      try {
        const { stdout } = await run(
          'python3',
          [
            join(base, 'pending.py'),
            join(env.XDG_DATA_HOME, 'opencode/opencode.db'),
            String(started),
            sessionID || '',
          ],
          { cwd, env, timeout: 2000 },
        )
        const found = JSON.parse(stdout)
        if (found && execution.child.kill('SIGINT')) pending = found
      } catch {
        /* The read-only probe must not change an active turn. */
      } finally {
        checking = false
      }
    }, 3000)
  const { stdout } = await execution
    .catch((err) => {
      if (pending && err.signal === 'SIGINT') return { stdout: err.stdout }
      throw err
    })
    .finally(() => {
      clearInterval(watcher)
      firstRequest()
    })
  if (pending) {
    sessionID = pending.native
    return { ...pending, raw: stdout, startup }
  }
  const events = stdout
    .split('\n')
    .filter((s) => s.startsWith('{'))
    .map(JSON.parse)
  const id = events.find((e) => e.sessionID || e.sessionId)
  const native = id?.sessionID ?? id?.sessionId
  if (!native || (sessionID && sessionID !== native)) throw Error('invalid session on resume')
  sessionID = native
  if (events.some((e) => e.type === 'error')) throw Error('provider or harness error')
  const answer = oc
    ? events
        .filter((e) => e.type === 'text')
        .map((e) => e.part.text)
        .join('\n')
    : events.findLast((e) => e.type === 'final')?.text
  if (!answer?.trim()) throw Error('harness returned no final answer')
  return { native, raw: stdout, answer, startup }
}
