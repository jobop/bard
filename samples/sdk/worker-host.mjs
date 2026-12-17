import { Bard } from '../../sdk/typescript/index.ts'
import { readFileSync } from 'node:fs'

const { binary, socket, headers } = JSON.parse(readFileSync(0, 'utf8'))
const bard = new Bard({binary, socket, harness: 'x-worker'})
const source = {
  revision: 1,
  async get(alias) { return {revision: this.revision, snapshot: {alias, answer: 40 + this.revision}} },
  async list() { return {aliases: ['job'], next: null} },
  watch(callback) { this.changed = callback; return () => { delete this.changed } }
}
const result = await bard.install(new URL('./worker.mjs', import.meta.url).href,
  {alias: 'job', headers, source})
console.log(JSON.stringify(result))
