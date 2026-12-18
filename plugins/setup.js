#!/usr/bin/env node
import { existsSync, lstatSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { dirname, isAbsolute, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { isSeq, parseDocument } from 'yaml'

const direct = typeof BARD_DIRECT !== 'undefined' && BARD_DIRECT
const dist = dirname(fileURLToPath(import.meta.url))
const read = name => readFileSync(join(dist, name), 'utf8')
const yamlEntry = '- insert:\n    - id: bard-otel\n      name: bard-otel\n'
const usage = 'Usage: ' + (direct ? 'bard-sdk install ' : 'bard-setup ') + BARD_ADAPTERS.map(a => a.name + (a.profile ? ' [profile]' : '')).join(' | ')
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
  const a = BARD_ADAPTERS.find(item => item.name === target)
  const base = env[a.config.env]
  const root = join(base && isAbsolute(base) ? base : join(home, a.config.base), a.config.path || '')
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/.test(profile)) throw new Error('Invalid profile')
  const resolve = path => join(root, path.replace('profiles/headless/', 'profiles/' + profile + '/'))
  const plugin = resolve(a.plugin)
  const patch = a.profile && resolve(a.profile)
  const files = new Map()
  if (a.package) {
    const { name, version, type, main, engines } = direct
      ? { name: 'bard-otel', version: JSON.parse(read('../package.json')).version,
          type: 'module', main: 'dsh.js', engines: { dsh: '*' } }
      : JSON.parse(read('package.json'))
    delete engines.node
    files.set(resolve(a.package), JSON.stringify({ name, version, type, main, engines }))
  }
  files.set(plugin, read(target + '.js'))
  files.set(resolve(a.skill), read('SKILL.md'))
  if (direct) {
    for (const script of ['upstream', 'fetch']) {
      files.set(join(dirname(resolve(a.skill)), 'scripts', script + '.mjs'), read('scripts/' + script + '.mjs'))
    }
  }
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
  console.log('Bard skill: ' + resolve(a.skill))
  if (patch) console.log('Bard profile: ' + patch)
  if (direct) console.log('Set BARD_SDK_CONFIG to the absolute configuration path and restart ' + target + '.')
  else console.log('Start the Bard daemon before starting or restarting ' + target + '.')
}

try {
  const args = process.argv.slice(2)
  if (direct && args.shift() !== 'install') throw new Error(usage)
  const [target, profile, ...rest] = args
  const adapter = BARD_ADAPTERS.find(a => a.name === target)
  if (!adapter || rest.length || (profile !== undefined && !adapter.profile)) throw new Error(usage)
  install(target, profile)
} catch (err) {
  console.error(err.message)
  process.exitCode = 1
}
