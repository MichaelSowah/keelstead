export const runtimeLabels = {
  port: 'HTTP port',
  healthPath: 'Health path',
  memory: 'Memory limit',
  grace: 'Grace period'
}
export const runtimeHelp = {
  port: 'The port your application listens on.',
  healthPath: 'Must answer 200 before visitors reach a new version.',
  memory: 'Memory for the whole site container.',
  grace:
    'Time to finish running requests before the old container stops. Other changes on this server wait during this time.'
}
export const savedValue = (row) => row.saved ?? row.active
// The site can change while its form is open. Fields that nobody changed follow
// it, or they would change it back.
export const followRows = (draft, before, now) =>
  draft && before && now
    ? Object.fromEntries(
        Object.entries(draft).map(([k, v]) => [k, before[k] && now[k] && String(v) === String(savedValue(before[k])) ? savedValue(now[k]) : v])
      )
    : draft
// Before the first version nothing is in use, only saved.
export const neverOnline = (rows) => {
  const all = Object.values(rows || {}).filter((r) => r.active != null || r.saved != null)
  return all.length > 0 && all.every((r) => r.active == null)
}
// What a health page did instead of answering well. An older server, and one
// that got no answer, names no status.
export const noAnswer = (f) => {
  const where = (f.port ? ' on port ' + f.port : '') + ' at ' + (f.healthPath || '/') + '.'
  return f.status ? 'The application answered HTTP ' + f.status + where + ' It must answer HTTP 200.' : 'The application did not answer HTTP 200' + where
}
export function runtimeProblem(k, v, php) {
  if (k === 'healthPath')
    return !/^\/[^\s]*$/.test(v) ? 'Start the health path with / and leave out spaces.'
      : v.length > 1024 ? 'Use at most 1024 characters.' : ''
  const [lo, hi] = k === 'port' ? [1, 65535] : k === 'memory' ? [php ? 256 : 128, 65536] : [1, 60]
  if (!Number.isInteger(+v) || +v < lo || +v > hi)
    return 'Enter a whole number from ' + lo + ' to ' + hi + '.'
  return k === 'port' && +v >= 10000 && +v <= 19999 ? 'Ports 10000 to 19999 are reserved.' : ''
}
export const showValue = (key, value) => value == null ? 'Unknown' : value + (key === 'memory' ? ' MiB' : key === 'grace' ? ' s' : '')
export function servingChanges(before, after, rollback = false) {
  const lines = []
  for (const [k, label] of [
    ['port', 'Port'],
    ['healthPath', 'Health path']
  ]) {
    if (after?.[k] != null && before?.[k] != null && String(before[k]) !== String(after[k]))
      lines.push([label, before[k] + ' → ' + after[k]])
  }
  if (rollback)
    for (const k of ['memory', 'grace']) {
      const was = after?.ranWith?.[k]
      if (was != null && was !== before[k])
        lines.push([
          runtimeLabels[k],
          'This version ran with ' +
            showValue(k, was) +
            '. It will start with ' +
            showValue(k, before[k]) +
            '.'
        ])
    }
  return lines
}
export function runtimeError(e) {
  if (!e) return ''
  if (e.code === 'capacity')
    return (
      'Needs ' +
      e.needed +
      ' MiB more while both containers run. ' +
      e.free +
      ' MiB are free. The site is unchanged.'
    )
  if (e.code === 'checks_failed')
    return noAnswer(e) + ' The site is unchanged.'
  return e.message || e
}
