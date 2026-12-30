import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { ownComputer, readEnv } from '../dashboard/dotenv.js'

const cases = JSON.parse(readFileSync(new URL('../../internal/dotenv/testdata/cases.json', import.meta.url), 'utf8'))

test('a .env file is read like PHP and the terminal read it', () => {
  assert(cases.files.length > 25)
  for (const c of cases.files) assert.deepEqual(readEnv(c.text), { entries: c.entries, notes: c.notes }, c.name)
})

test('values of the own computer are recognised', () => {
  assert(cases.local.length > 30)
  for (const c of cases.local) assert.equal(ownComputer(c.value), c.own, c.value)
})
