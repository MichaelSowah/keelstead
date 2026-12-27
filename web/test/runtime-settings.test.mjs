import test from 'node:test'
import assert from 'node:assert/strict'
import { followRows, runtimeProblem, servingChanges } from '../dashboard/runtime.js'
import { validCode, waitMessage } from '../dashboard/access.js'
import { sampleAccess } from '../review/access.js'

test('runtime limits distinguish ports, PHP memory and drain seconds', () => {
  for (const [key, lo, hi] of [
    ['port', 1, 65535],
    ['memory', 128, 65536],
    ['grace', 1, 60]
  ]) {
    for (const v of [lo, hi]) assert.equal(runtimeProblem(key, v), '')
    for (const v of [lo - 1, hi + 1, 1.1, '']) assert.ok(runtimeProblem(key, v))
  }
  for (const port of [10000, 19999]) assert.match(runtimeProblem('port', port), /reserved/)
  assert.ok(runtimeProblem('memory', 255, true))
  assert.equal(runtimeProblem('memory', 256, true), '')
  assert.ok(runtimeProblem('healthPath', 'health'))
  assert.equal(runtimeProblem('healthPath', '/' + 'a'.repeat(1023)), '')
  assert.match(runtimeProblem('healthPath', '/' + 'a'.repeat(1024)), /1024/)
})
test('only rollback reports past limits', () => {
  const current = { port: 8080, healthPath: '/up', memory: 512, grace: 20 }
  const target = { port: 8000, healthPath: '/up', ranWith: { memory: 256, grace: 15 } }
  assert.deepEqual(servingChanges(current, target), [['Port', '8080 → 8000']])
  assert.equal(servingChanges(current, target, true).length, 3)
})
test('login code spacing and wait time', () => {
  assert.equal(validCode('123 456'), true)
  for (const value of ['6543', '1234567', '123 45a']) assert.equal(validCode(value), false)
  assert.match(waitMessage(900), /15 minutes/)
})
test('registry uses the longest matching path and locks when two-factor is off', () => {
  const a = sampleAccess({})
  a.rows = [
    { registry: 'ghcr.io', owner: 'a', lastCheck: 'ok' },
    { registry: 'ghcr.io', owner: 'a/b', lastCheck: 'refused' }
  ]
  assert.equal(a.image('ghcr.io/a/app').status, 'two_factor_required')
  a.enabled = true
  assert.equal(a.image('ghcr.io/a/b/app').status, 'credential_refused')
  assert.equal(a.allowed('ghcr.io/a/other'), true)
  assert.equal(a.image('ghcr.io/aa/app').status, 'image_private')
})
test('runtime fields that nobody changed follow the site while the form is open', () => {
  const row = (active, saved = null) => ({ active, saved, editable: true })
  const before = { port: row(8080), healthPath: row('/up'), memory: row(256), grace: row(10, 20) }
  const draft = { port: 8080, healthPath: '/up', memory: '512', grace: 20 }
  // A deployment that ended meanwhile brought a new port and used the saved limit.
  const now = { port: row(3000), healthPath: row('/up'), memory: row(384), grace: row(20) }
  assert.deepEqual(followRows(draft, before, now), { port: 3000, healthPath: '/up', memory: '512', grace: 20 })
  assert.deepEqual(followRows(draft, before, undefined), draft)
  assert.equal(followRows(null, before, now), null)
})
