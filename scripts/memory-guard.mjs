// Test-only tool boundary. Both branches have the same tools and prompt.
// The second branch may share a warm daemon cache, but may only open paths
// that its own successful CLI calls returned.
import { appendFileSync } from 'node:fs'
import { resolve } from 'node:path'

export default function guard(pi) {
  const files = new Set()
  const skill = resolve(process.env.HOME, '.pi/agent/skills/bard/SKILL.md')
  const audit = entry => appendFileSync(process.env.MEMORY_AUDIT, JSON.stringify(entry) + '\n')
  function allowed(command) {
    const part = command.trim().replace(/\s*\|\|\s*true$/, '')
      .replace(/\s*\|\s*(?:head(?: -n?\s*\d+)?|cat)$/, '')
      .replace(/\s+2>(?:&1|\/dev\/null)$/, '')
    if (part === 'cd ' + process.cwd()) return true
    if (/^(?:which bard|command -v bard|bard upstream|bard fetch alice\/s[0-4])$/.test(part)) return true
    const match = /^(?:rg|grep)(?: -[inFHh]+)* ['"]?ATLAS-731['"]? (.+)$/.exec(part)
    return !!match && match[1].split(/\s+/).every(path => files.has(path.replace(/^['"]|['"]$/g, '')))
  }
  pi.on('tool_call', e => {
    if (e.toolName === 'read' && (resolve(e.input.path) === skill || files.has(e.input.path))) return
    if (e.toolName === 'grep' && files.has(e.input.path) && e.input.pattern === 'ATLAS-731') return
    if (e.toolName === 'bash' && e.input.command.split(/&&|;|\n/).every(allowed)) return
    const operation = e.toolName === 'bash' ? e.input.command.trim().match(/^(bard (?:upstream|fetch)|grep|rg)\b/)?.[1] || 'other shell' : e.toolName
    audit({ blocked: true, operation })
    return { block: true, reason: 'Only read the Skill, use bard upstream, bard fetch NODE/ALIAS, or grep ATLAS-731 on an individually fetched path.' }
  })
  pi.on('tool_result', e => {
    if (e.toolName !== 'bash') return
    for (const item of e.content) {
      for (const line of (item.text || '').split('\n')) {
        let data
        try { data = JSON.parse(line) } catch { continue }
        if (data?.upstream_status) audit({ status: data.upstream_status })
        if (!data?.path || !/^alice\/s[0-4]$/.test(data.session)) continue
        const dir = process.env.BARD_SOCKET + '.cache/'
        if (!data.path.startsWith(dir) || !/^[0-9a-f]{64}(\.ttl)?\.snapshot$/.test(data.path.slice(dir.length))) continue
        files.add(data.path)
        audit({ session: data.session, version: data.version, cached: data.cached, size: data.size })
      }
    }
  })
}
