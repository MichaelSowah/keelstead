// Count occupied slots, excluding existing copies already counted in the free space.
export function estimate({ frequency, retention }, { lastBytes, freeBytes, count, scheduled, capacity }) {
  const days = Number(retention)
  const manual = !days
  const copies = manual
    ? scheduled + 1
    : frequency === 'Hourly'
      ? 24 + days - 1
      : frequency === 'Weekly'
        ? Math.max(2, Math.ceil(days / 7))
        : days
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
export function passwordNeeded(next, old) {
  return !!(
    (next.retention && (!old?.retention || next.retention < old.retention)) ||
    (old?.status === 'Enabled' && next.status === 'Disabled') ||
    (old?.destination?.startsWith('Local + ') && next.destination === 'Local')
  )
}
export function formatSize(bytes) {
  const gb = bytes >= 1e9
  return Number((bytes / (gb ? 1e9 : 1e6)).toFixed(2)) + (gb ? ' GB' : ' MB')
}
