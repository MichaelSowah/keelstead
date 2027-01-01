// Count occupied slots, excluding existing copies already counted in the free space.
export function estimate({ frequency, retention }, { lastBytes, freeBytes, count, scheduled, capacity }) {
  const days = Number(retention)
  const manual = !days
  const copies = manual
    ? scheduled + 1
    : copiesOf({ frequency, retention: days })
  // Automated retention needs space for a complete new copy before pruning.
  // Manual already includes exactly the next run.
  const extra = manual ? 1 : Math.max(1, copies + 1 - scheduled)
  return {
    manual,
    copies,
    bytes: lastBytes == null ? null : lastBytes * copies,
    space: lastBytes != null && extra * lastBytes > freeBytes,
    total: count + extra,
    over: count + extra > capacity
  }
}
const copiesOf = ({ frequency, retention: days }) =>
  frequency === 'Hourly' ? 24 + days - 1 : frequency === 'Weekly' ? Math.max(2, Math.ceil(days / 7)) : days
// Another frequency can keep fewer copies in the same time.
export function passwordNeeded(next, old) {
  return !!(
    (next.retention && (!old?.retention || next.retention < old.retention || copiesOf(next) < copiesOf(old))) ||
    (old?.status === 'Enabled' && next.status === 'Disabled') ||
    (old?.destination && old.destination!=='Local' && next.destination === 'Local')
  )
}
export function formatSize(bytes) {
  const gb = bytes >= 1e9
  return Number((bytes / (gb ? 1e9 : 1e6)).toFixed(2)) + (gb ? ' GB' : ' MB')
}
const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
// An hour is easily mistyped, so say when the next run is and how far away.
export function nextRun({ frequency, time, minute, weekday }, now = Date.now()) {
  const next = new Date(now)
  if (frequency === 'Hourly') {
    if (!Number.isInteger(minute) || minute < 0 || minute > 59) return ''
    next.setUTCMinutes(minute, 0, 0)
    if (next.getTime() <= now) next.setUTCHours(next.getUTCHours() + 1)
  } else {
    if (!time) return ''
    const [hour, min] = time.split(':').map(Number)
    next.setUTCHours(hour, min, 0, 0)
    while (next.getTime() <= now || (frequency === 'Weekly' && weekdays[next.getUTCDay()] !== weekday))
      next.setUTCDate(next.getUTCDate() + 1)
  }
  const mins = Math.ceil((next.getTime() - now) / 60000)
  const parts = [
    [Math.floor(mins / 1440), ' d'],
    [Math.floor(mins / 60) % 24, ' h'],
    [mins % 60, ' min']
  ]
  const wait = parts.filter(([n]) => n).map(([n, unit]) => n + unit)
  return next.toISOString().slice(0, 16).replace('T', ' ') + ' UTC · in ' + wait.join(' ')
}
