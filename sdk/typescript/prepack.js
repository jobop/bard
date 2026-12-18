import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'

// Release staging already contains the bundles from the original checkout.
if (existsSync('../../plugins/sdk-build.js')) await import('../../plugins/sdk-build.js')
else if (!existsSync('bundle/setup.js')) throw Error('Missing SDK plugin bundles')

writeFileSync('index.js', stripTypeScriptTypes(readFileSync('index.ts', 'utf8')))
