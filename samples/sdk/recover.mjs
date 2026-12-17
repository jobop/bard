import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {Bard} from '../../sdk/typescript/index.ts'

const {binary, socket, job} = JSON.parse(readFileSync(0, 'utf8'))
const client = new Bard({binary, socket, harness: 'x-coordinator'})
assert.equal(await client.recover('order', job), true)
