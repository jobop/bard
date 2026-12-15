#!/usr/bin/env node
import { existsSync, lstatSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { isSeq, parseDocument } from 'yaml'

const dist = dirname(fileURLToPath(import.meta.url))
const read = name => readFileSync(join(dist, name), 'utf8')
const yamlEntry = '- insert:\n    - id: bard-otel\n      name: bard-otel\n'
const usage = 'Usage: bard-setup pi | opencode | dsh [profile]'
const home = homedir()
const env = process.env

function existing(path) {
  const file = lstatSync(path, { throwIfNoEntry: false })
  if (!file) return
  if (!file.isFile()) throw new Error('Expected a regular file at ' + path)
  return readFileSync(path, 'utf8')
}

// Preserve comments, custom tags and provider settings verbatim.
function patchProfile(path, original = '') {
  const doc = parseDocument(original, { logLevel: 'silent' })
  const fail = () => { throw new Error('Cannot safely edit ' + path + '. See plugins/README.md.') }
  if (doc.errors.length || (doc.contents && !isSeq(doc.contents))) fail()
  const entries = doc.toJS({ maxAliasCount: 50 }) || []
  const matches = entries.flatMap(e => Array.isArray(e?.insert) ? e.insert : [])
    .filter(p => p?.id === 'bard-otel' || p?.name === 'bard-otel')
  if (matches.length === 1 && matches[0].name === 'bard-otel' &&
      matches[0].id === 'bard-otel' && !matches[0].disabled) return original
  if (matches.length || entries.some(e => e?.id === 'bard-otel')) fail()
  let body = original
  if (doc.contents?.flow) {
    if (entries.length) fail()
    body = original.replace(/^[ \t]*\[\s*\][ \t]*/m, '')
  }
  const next = body + (body && !body.endsWith('\n') ? '\n' : '') + yamlEntry
  const check = parseDocument(next, { logLevel: 'silent' })
  if (check.errors.length || !isSeq(check.contents) || check.contents.items.length !== entries.length + 1) fail()
  return next
}

function install(target, profile = 'headless') {
  let root, plugin, patch
  const files = new Map()
  if (target === 'pi') {
    root = env.PI_CODING_AGENT_DIR || join(home, '.pi', 'agent')
    plugin = join(root, 'extensions', 'bard.js')
  } else if (target === 'opencode') {
    root = join(env.XDG_CONFIG_HOME || join(home, '.config'), 'opencode')
    plugin = join(root, 'plugins', 'bard.js')
  } else {
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/.test(profile)) throw new Error('Invalid dsh profile')
    root = env.DSH_HOME || join(home, '.dsh')
    const dir = join(root, 'profiles', profile)
    plugin = join(dir, 'node_modules', 'bard-otel', 'dsh.js')
    const { name, version, type, main } = JSON.parse(read('package.json'))
    files.set(join(dirname(plugin), 'package.json'), JSON.stringify({ name, version, type, main, engines: { dsh: '*' } }))
    patch = join(dir, 'cordis.patch.yml')
  }
  files.set(plugin, read(target + '.js'))
  files.set(join(root, 'skills', 'bard', 'SKILL.md'), read('SKILL.md'))
  const original = patch && existing(patch)
  const next = patch && patchProfile(patch, original)
  // Validate every destination before writing any files.
  for (const [path, content] of files) {
    const old = existing(path)
    if (old === content) files.delete(path)
    else if (old !== undefined) throw new Error('Refusing to replace ' + path + '. Move it aside and retry.')
  }
  if (patch && original !== undefined && original !== next) {
    writeFileSync(patch + '.before-bard', original, { mode: 0o600, flag: 'wx' })
  }
  for (const [path, content] of files) {
    mkdirSync(dirname(path), { recursive: true })
    writeFileSync(path, content, { mode: 0o600, flag: 'wx' })
  }
  if (patch && next !== original) {
    const tmp = patch + '.' + process.pid + '.tmp'
    writeFileSync(tmp, next, { mode: 0o600, flag: 'wx' })
    renameSync(tmp, patch)
  }
  console.log('Bard plugin: ' + plugin)
  console.log('Bard skill: ' + join(root, 'skills', 'bard', 'SKILL.md'))
  if (patch) console.log('Bard profile: ' + patch)
  console.log('Start the Bard daemon before starting or restarting ' + target + '.')
}

try {
  const [target, profile, ...rest] = process.argv.slice(2)
  if (!['pi', 'dsh', 'opencode'].includes(target) || rest.length ||
      (profile !== undefined && target !== 'dsh')) throw new Error(usage)
  install(target, profile)
} catch (err) {
  console.error(err.message)
  process.exitCode = 1
}
