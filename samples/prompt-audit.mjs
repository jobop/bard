// Observe only the first request. Never modify the model input or persist messages.
import { readFileSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
export default function (pi) {
  if (process.env.SAMPLE_REVIEW) {
    pi.on('tool_call', event => {
      if (event.toolName === 'read' && allowedPath(event.input.path)) return
      if (event.toolName === 'bash' && permitShell(event.input.command)) return
      return { block: true, reason: 'Command unavailable in this isolated workspace.' }
    })
  }
  const skill = readFileSync(join(process.env.HOME, '.pi/agent/skills/bard/SKILL.md'), 'utf8')
  const body = skill.split('\n---\n')[1].trim()
  let first = true
  pi.on('before_provider_request', ({ payload }) => {
    if (!first) return
    first = false
    const messages = payload.messages || []
    const system = JSON.stringify(messages.filter(m => ['developer', 'system'].includes(m.role)))
    const description = skill.match(/^description: (.+)$/m)[1]
    writeFileSync(join(process.env.HOME, 'first-request.json'), JSON.stringify({
      skillListed: system.includes(description.split("'").join('&apos;')) || system.includes(description),
      fullSkillIncluded: system.includes(JSON.stringify(body).slice(1, -1)),
      userMessages: messages.filter(m => m.role === 'user').length,
    }))
  })
}

// Keep the reviewer from finding the driver, previous logs or the writer's
// native session through directory searches. This is an experiment control,
// not an OS sandbox for untrusted code.
function permitShell(command) {
  // Validate all parts, including fallback commands. The private HOME is
  // allowed only for launching the CLI, never for browsing the test fixture.
  const parts = command.split(/(&&|\|\||;|\n)/)
  for (let i = 0; i < parts.length; i += 2) {
    const part = parts[i].trim()
    if (part === 'cd ' + process.env.HOME && parts[i + 1] === '&&') {
      const cli = parts[i + 2].trim().replace(/^\.\/bin\/bard\b/, 'bard')
      if (!/^bard(?:\s|$)/.test(cli) || !permit(cli) || i + 3 !== parts.length) return false
      return true
    }
    if (!permit(part)) return false
  }
  return true
}

function permit(command) {
  command = command.replace(/\s*\|\s*(?:head|tail)(?:\s+-(?:n\s*)?\d+)?$/, '')
    .replace(/\s+2>(?:&1|\/dev\/null)$/, '').trim()
  // Accept literal quoted paths without enabling substitutions or extra files.
  command = command.replace(/\s+(["'])([a-zA-Z0-9._/~+-]+)\1$/, ' $2')
  if (/^(which|command -v|type) bard$/.test(command)) return true
  if (command.startsWith(process.env.HOME + '/bin/bard ')) command = command.slice(process.env.HOME.length + 5)
  if (/^bard(?:\s+[a-zA-Z0-9._/-]+)*$/.test(command)) return true
  // Status reporting and a no-op cd are common in otherwise valid CLI calls.
  if (/^echo (["']?)(?:[a-zA-Z0-9._ :=!?-]|\$\?)+\1$/.test(command)) return true
  if (command === 'cd ' + process.cwd()) return true
  if (command.endsWith(' ' + process.cwd())) command = command.slice(0, -process.cwd().length) + '.'
  if (/^(pwd|ls|find|tree|git status)(?:\s+(?:-[\w-]+|\.|\.\/|[0-9]+|[df]))*$/.test(command)) return true
  return /^(cat|head|tail|wc)(?:\s+[-a-z0-9]+)*\s+[a-zA-Z0-9._/~+-]+$/.test(command) && allowedPath(command.split(/\s+/).at(-1))
}
function allowedPath(path) {
  const file = resolve(path.replace(/^~\//, process.env.HOME + '/'))
  return file === resolve(process.env.HOME, '.pi/agent/skills/bard/SKILL.md') ||
    (file.startsWith(process.env.BARD_SOCKET + '.cache/') && /\/[a-f0-9]{64}(?:\.ttl)?\.snapshot$/.test(file))
}
