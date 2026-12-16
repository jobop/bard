import { build } from 'esbuild'
import { readdirSync, readFileSync, writeFileSync } from 'node:fs'

// Share the source of installation paths with the Go daemon.
const root = '../internal/harness'
export const adapters = readdirSync(root).filter(file => file.endsWith('.json')).sort().map(file => {
  const manifest = JSON.parse(readFileSync(root + '/' + file, 'utf8'))
  if (file !== manifest.name + '.json' || !/^[a-z][a-z0-9-]*$/.test(manifest.name)) {
    throw new Error('Invalid harness manifest: ' + file)
  }
  return manifest
})
export const entries = adapters.map(a => a.name + '.js')

await build({
  entryPoints: [...entries, 'sdk.js'],
  bundle: true,
  platform: 'node',
  format: 'esm',
  outdir: 'dist',
  target: 'node20',
  banner: {
    js: "import {createRequire as bardRequire} from 'node:module'; const require=bardRequire(import.meta.url);",
  },
})
writeFileSync(
  'dist/package.json',
  JSON.stringify({
    name: 'bard-otel',
    version: '0.1.0',
    type: 'module',
    main: 'dsh.js',
    engines: { dsh: '*' },
  }),
)
