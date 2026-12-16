import { adapters, entries } from './build.js'
import { build } from 'esbuild'
import { execFileSync } from 'node:child_process'
import { chmodSync, copyFileSync, readFileSync, writeFileSync } from 'node:fs'

await build({
  entryPoints: ['setup.js'],
  define: { BARD_ADAPTERS: JSON.stringify(adapters) },
  bundle: true,
  platform: 'node',
  format: 'esm',
  target: 'node22',
  banner: { js: "import { createRequire } from 'node:module'; const require = createRequire(import.meta.url);" },
  outfile: 'dist/setup.js',
})
chmodSync('dist/setup.js', 0o755)
copyFileSync('../skills/bard/SKILL.md', 'dist/SKILL.md')
const lock = JSON.parse(readFileSync('package-lock.json', 'utf8'))
const notices = Object.entries(lock.packages)
  .filter(([path, pkg]) => path && (!pkg.dev || path === 'node_modules/yaml'))
  .map(([path, pkg]) => path.slice(13) + ' ' + pkg.version + '\n' + readFileSync(path + '/LICENSE', 'utf8'))
writeFileSync('dist/THIRD_PARTY.txt', notices.join('\n\n'))
const pkg = JSON.parse(readFileSync('dist/package.json', 'utf8'))
pkg.bin = { 'bard-setup': 'setup.js' }
pkg.files = [...entries, 'sdk.js', 'setup.js', 'SKILL.md', 'THIRD_PARTY.txt']
pkg.engines.node = '>=22'
writeFileSync('dist/package.json', JSON.stringify(pkg, null, 2) + '\n')
execFileSync('npm', ['pack', './dist', '--ignore-scripts'], { stdio: 'inherit' })
