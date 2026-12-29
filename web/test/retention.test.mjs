import { test } from 'node:test'
import assert from 'node:assert/strict'
import { estimate, passwordNeeded } from '../dashboard/retention.js'
const stats = { lastBytes: 10, freeBytes: 300, count: 4094, scheduled: 1, capacity: 4096 }
test('hourly thinning, weekly floor, manual growth and space before deletion', () => {
  const hourly = estimate({ frequency: 'Hourly', retention: 7 }, stats)
  assert.equal(hourly.copies, 30)
  assert.equal(hourly.bytes, 300)
  assert.equal(hourly.over, true)
  assert.equal(hourly.space, false)
  const weekly = estimate({ frequency: 'Weekly', retention: 14 }, stats)
  assert.equal(weekly.copies, 2)
  assert.equal(weekly.over, false)
  assert.equal(
    estimate({ frequency: 'Daily', retention: 0 }, { ...stats, scheduled: 5, lastBytes: null }).bytes,
    null
  )
  assert.equal(estimate({ frequency: 'Daily', retention: 0 }, { ...stats, scheduled: 5 }).copies, 6)
  assert.equal(estimate({ frequency: 'Daily', retention: 30 }, { ...stats, freeBytes: 299 }).space, true)
})
test('schedule passwords cover enabling or shortening retention and reductions in protection', () => {
  assert.ok(passwordNeeded({ retention: 7 }))
  assert.ok(passwordNeeded({ retention: 14 }, { retention: 30 }))
  assert.ok(!passwordNeeded({ retention: 30 }, { retention: 14 }))
  assert.ok(!passwordNeeded({ retention: 0 }, { retention: 14 }))
  assert.ok(passwordNeeded({ status: 'Disabled' }, { status: 'Enabled' }))
  assert.ok(passwordNeeded({ destination: 'Local' }, { destination: 'Local + S3' }))
})
