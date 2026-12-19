// Build self-contained plugins and Skill scripts. npx's cache can disappear after install.
import { build } from 'esbuild'
import { copyFileSync, readdirSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'

const root = fileURLToPath(new URL('../', import.meta.url))
const dir = join(root, 'internal/harness')
const adapters = readdirSync(dir).filter(f => f.endsWith('.json'))
  .map(f => JSON.parse(readFileSync(join(dir, f))))
const outdir = join(root, 'sdk/typescript/bundle')
const options = {
  nodePaths: [join(root, "plugins/node_modules")], absWorkingDir: root, outdir, platform: 'node', target: 'node22', format: 'esm',
  bundle: true, external: ['@aws-sdk/client-s3'],
  banner: { js: "import { createRequire as makeRequire } from 'node:module'; const require = makeRequire(import.meta.url);" },
}
await build({
  ...options, entryPoints: ['sdk/typescript/harness/setup.js'],
  define: { BARD_ADAPTERS: JSON.stringify(adapters) },
})
await build({
  ...options,
  entryPoints: adapters.map(a => 'sdk/typescript/harness/' + a.name + '.js'),
})
await build({
  ...options, entryPoints: ['sdk/typescript/harness/upstream.js', 'sdk/typescript/harness/fetch.js'],
  outdir: join(outdir, 'scripts'), outExtension: { '.js': '.mjs' },
})
copyFileSync(join(root, 'sdk/typescript/harness/SKILL.md'), join(outdir, 'SKILL.md'))
copyFileSync(join(root, 'plugins/node_modules/yaml/LICENSE'), join(outdir, 'yaml-LICENSE'))
