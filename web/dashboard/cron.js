export const schedules = {
  'Every minute': '* * * * *',
  'Every 5 minutes': '*/5 * * * *',
  'Every 15 minutes': '*/15 * * * *',
  Hourly: '0 * * * *',
  'Every 6 hours': '0 */6 * * *',
  Daily: '0 0 * * *',
  Weekly: '0 0 * * 1',
  Monthly: '0 0 1 * *'
}
const names = ['', '', '', 'jan feb mar apr may jun jul aug sep oct nov dec', 'sun mon tue wed thu fri sat']
export const fields = ['Minute', 'Hour', 'Day of month', 'Month', 'Day of week']
export const runLabel = {
  ok: 'OK',
  failed: 'Failed',
  timed_out: 'Time limit reached',
  stopped: 'Stopped',
  interrupted: 'Interrupted',
  skipped: 'Skipped',
  running: 'Running',
  waiting: 'Waiting'
}
export const reasons = {
  overlap: 'The previous run was still going.',
  busy: 'The server was busy.',
  offline: 'Keelstead was not running.',
  clock_back: 'The clock of the server went back.',
  deployment: 'The site was being deployed.',
  operator: 'It was stopped by hand.',
  rollback: 'A rollback stopped it.',
  start_failed: 'The command could not start.',
  program_missing: 'The program is not in this version.'
}
// A newer server can have more reasons than this page knows.
export const reasonText = (code) =>
  !code ? '' : Object.hasOwn(reasons, code) ? reasons[code] : 'The server gave no known reason. Check the Keelstead logs.'
// The names of the jobs that keep failing. The list of sites and the opened page
// each know them, and the answer that was read last counts.
export function failingJobs(a) {
  const page = a.ops?.cron
  if (a.cronFailing && (!page || page.loading || page.locked || a.cronFailingAt > page.readAt)) return a.cronFailing
  return (page?.rows || [])
    .filter((j) => j.failing ?? (j.runs.length >= 3 && j.runs.slice(0, 3).every((r) => ['failed', 'timed_out', 'interrupted'].includes(r.state))))
    .map((j) => j.name)
}
function parse(part, i) {
  const min = i === 2 || i === 3 ? 1 : 0,
    max = [59, 23, 31, 12, 7][i]
  const values = new Set()
  function num(x) {
    const index = names[i].split(' ').indexOf(x)
    if (names[i] && index >= 0) return min + index
    if (!/^\d{1,4}$/.test(x)) return NaN
    return Number(x)
  }
  for (const item of part.toLowerCase().split(',')) {
    const pair = item.split('/')
    if (pair.length > 2 || (pair.length === 2 && !/^\d{1,4}$/.test(pair[1]))) return
    const step = Number(pair[1] ?? 1)
    const range = pair[0].split('-')
    // Programs disagree about what 5/15 means, so the server refuses it.
    if (pair.length === 2 && pair[0] !== '*' && range.length === 1) return
    const first = pair[0] === '*' ? min : num(range[0])
    const last = pair[0] === '*' ? max : range.length === 1 ? first : num(range[1])
    if (
      range.length > 2 ||
      step < 1 ||
      !Number.isFinite(step) ||
      !(min <= first && first <= last && last <= max)
    )
      return
    // A larger step would run once, which nobody means. Sunday is 0 and 7.
    if (step > Math.min(last - first + 1, i === 4 ? 7 : Infinity)) return
    for (let n = first; n <= last; n += step) values.add(i === 4 ? n % 7 : n)
  }
  return [...values].sort((x, y) => x - y)
}
export function nextRuns(expression, now = Date.now()) {
  const parts = expression.trim().split(/\s+/)
  if (parts.length !== 5) return { error: 'Enter all five schedule fields.' }
  const sets = parts.map(parse)
  const bad = sets.findIndex((s) => !s)
  if (bad >= 0) return { field: bad, error: 'Check the ' + fields[bad].toLowerCase() + ' field.' }
  const [minutes, hours, days, months, week] = sets
  const times = []
  // Scan days instead of minutes so an impossible date stays inexpensive.
  for (let day = now - (now % 86400000); day < now + 366 * 16 * 86400000; day += 86400000) {
    const d = new Date(day)
    if (!months.includes(d.getUTCMonth() + 1)) continue
    const dom = days.includes(d.getUTCDate()),
      dow = week.includes(d.getUTCDay())
    if (!(parts[2].startsWith('*') || parts[4].startsWith('*') ? dom && dow : dom || dow)) continue
    for (const h of hours)
      for (const m of minutes) {
        const t = day + h * 3600000 + m * 60000
        if (t > now) times.push(new Date(t).toISOString().slice(0, 16).replace('T', ' '))
        if (times.length === 3) return { times }
      }
  }
  return { error: 'This schedule has no matching date.' }
}
