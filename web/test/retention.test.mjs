import { test } from 'node:test'
import assert from 'node:assert/strict'
import { estimate, nextRun, passwordNeeded } from '../dashboard/retention.js'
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
  // Fewer copies in the same or a longer time.
  assert.ok(passwordNeeded({ frequency: 'Weekly', retention: 14 }, { frequency: 'Daily', retention: 7 }))
  assert.ok(!passwordNeeded({ frequency: 'Hourly', retention: 7 }, { frequency: 'Daily', retention: 7 }))
  assert.ok(passwordNeeded({ status: 'Disabled' }, { status: 'Enabled' }))
  assert.ok(passwordNeeded({ destination: 'Local' }, { destination: 'Local + S3' }))
})
test('a time says when the next run is and how far away', () => {
  const now = Date.parse('2026-12-23T00:29:30Z') // a Wednesday
  const daily = (time, at = now) => nextRun({ frequency: 'Daily', time }, at)
  assert.equal(daily('00:35'), '2026-12-23 00:35 UTC · in 6 min')
  // The rehearsal saved this hour by mistake.
  assert.equal(daily('03:35'), '2026-12-23 03:35 UTC · in 3 h 6 min')
  assert.equal(daily('00:29'), '2026-12-24 00:29 UTC · in 1 d')
  assert.equal(daily('23:59', Date.parse('2026-12-31T23:59:00Z')), '2027-01-01 23:59 UTC · in 1 d')
  assert.equal(daily(''), '')
  assert.equal(nextRun({ frequency: 'Hourly', minute: 29 }, now), '2026-12-23 01:29 UTC · in 1 h')
  assert.equal(nextRun({ frequency: 'Hourly', minute: '' }, now), '')
  assert.equal(nextRun({ frequency: 'Weekly', time: '00:35', weekday: 'Wednesday' }, now), '2026-12-23 00:35 UTC · in 6 min')
  assert.equal(nextRun({ frequency: 'Weekly', time: '00:20', weekday: 'Wednesday' }, now), '2026-12-30 00:20 UTC · in 6 d 23 h 51 min')
})
