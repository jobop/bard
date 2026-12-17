import { Bard } from '../../sdk/typescript/index.ts'
import { readFileSync } from 'node:fs'

const { binary, socket, headers } = JSON.parse(readFileSync(0, 'utf8'))
const bard = new Bard({binary, socket, harness: 'x-worker'})
const source = { get: async alias => ({revision: 2, snapshot: {alias, answer: 42}}) }
const result = await bard.install(new URL('./worker.mjs', import.meta.url).href,
  {alias: 'job', headers, source})
console.log(JSON.stringify(result))
