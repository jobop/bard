import { build } from 'esbuild'
import { writeFileSync } from 'node:fs'
await build({
  entryPoints: ['opencode.js', 'pi.js', 'dsh.js'],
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
