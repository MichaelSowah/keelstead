// Cron jobs: their list, their runs and what a person does with them.
import { reactive, watch } from 'vue'
import { Failure } from '../api'
import { seconds } from '../commandResults'
import { upgradeNote } from '../siteMessages'
import { refusal } from './refusals.js'
import { lost } from './updates.js'

const unread = 'Could not read the cron jobs. Refresh to try again.'
const time = (at, length = 19) => at ? at.slice(0, length).replace('T', ' ') : ''
const run = (r) => ({ ...r, start: time(r.start), duration: seconds(r.duration) ?? '—' })
const saved = { add: 'Cron job saved.', edit: 'Cron job saved.', remove: 'Cron job removed.', pause: 'Cron job turned off.', resume: 'Cron job turned on.' }
const queued = { add: 'cron-save', edit: 'cron-save', remove: 'cron-remove', pause: 'cron-pause', resume: 'cron-resume' }

export function siteCron({ s, c, change, use, read, programs }) {
  function create(site) {
    if (!site.container) return
    // The key of a Run now whose answer was lost, for each job.
    const keys = {}
    const m = reactive({
      loading: true, rows: [], max: 20, scheduler: false, paused: false, clockBackUntil: '', locked: '', busy: false, error: '', done: '', shown: '', reading: false,
      inspect: (program) => !m.locked && programs.of(site.id).inspect(program),
      close() { if (!m.busy) use(m); m.error = m.done = m.shown = '' },
      async action(kind, { id, password, ...entered }) {
        if (m.locked || m.busy) return
        if (kind === 'runs') { m.shown = id; return runs(site, m) }
        if (kind === 'run' || kind === 'stop') return direct(site, m, keys, kind, id)
        const { name, expression, on, command } = entered
        const selection = ['add', 'edit'].includes(kind)
          ? { cron: { ...(id && { id }), name, schedule: expression, command: { text: command.text, limit: command.limit }, on } } : { jobId: id }
        const ok = await change({ id: site.id, ...m.site }, m, { action: queued[kind], selection, password, done: saved[kind] })
        if (ok !== undefined) await load(site, m)
      }
    })
    return m
  }
  // Run now and Stop act at once. A repeat after a lost answer has the same key,
  // so the job never runs twice.
  async function direct(site, m, keys, kind, id) {
    use(m)
    Object.assign(m, { busy: true, error: '', done: '' })
    const flight = new AbortController()
    const row = m.rows.find((r) => r.id === id)
    if (kind === 'run') keys[id] ||= crypto.randomUUID()
    try {
      const x = await c.applicationRequest('cron/' + kind, site.id, flight.signal, { jobId: id }, kind === 'run' ? keys[id] : undefined)
      if (kind === 'run') {
        delete keys[id]
        if (row && x?.state === 'waiting') row.waiting = x.id
      }
    } catch (e) {
      if (!e.status || e.status >= 500) m.error = lost
      else { delete keys[id]; m.error = refusal(e, 'cron-' + kind) }
    } finally { m.busy = false }
    await load(site, m)
  }
  async function runs(site, m) {
    const id = m.shown
    m.reading = true
    try {
      const x = await read(site, 'runs', 'cron/' + id + '/runs')
      const row = m.rows.find((r) => r.id === id)
      if (!x || !row) return
      if (!Array.isArray(x.runs)) throw new Failure()
      row.runs = x.runs.map(run)
    } catch { if (m.shown === id) m.error = 'Could not read the runs. Close this window and try again.' } finally { m.reading = false }
  }
  // The read that was due while nobody was there.
  let timer, missed
  const visible = (site) => !s.login && s.sid === site.id && s.area === 'site' && s.page === 'Workers & Cron'
  // A run ends and a schedule starts one without anybody asking. The open list
  // follows a run every 2 seconds, and otherwise reads every 15. Each read keeps
  // the session alive. In a hidden tab, or one that nobody used for a minute, no
  // read is sent, also not during a run. The next use of the tab reads at once.
  function again(site, m) {
    clearTimeout(timer)
    if (!visible(site) || m.locked) return
    const busy = m.rows.some((r) => r.running || r.waiting)
    timer = setTimeout(() => {
      if (!visible(site)) return
      if (!c.idle?.()) return void load(site, m, true)
      missed = () => visible(site) && load(site, m, true)
      again(site, m)
    }, busy ? 2000 : 15000)
  }
  watch(() => c.used?.value, () => missed?.())
  async function load(site, m, quiet) {
    clearTimeout(timer)
    missed = undefined
    if (site.privateRecovery) return Object.assign(m, { loading: false, locked: 'Not available for this copy.' })
    try {
      const x = await read(site, 'cron', 'cron')
      if (!x) return
      if (!Array.isArray(x.jobs)) throw new Failure()
      programs.of(site.id).learn(x.jobs.map((j) => j.command))
      const before = Object.fromEntries(m.rows.map((r) => [r.id, r]))
      Object.assign(m, {
        readAt: Date.now(), loading: false, locked: upgradeNote(x.upgrade), max: x.max || 20, scheduler: x.scheduler, paused: x.paused, clockBackUntil: time(x.clockBackUntil, 16),
        rows: x.jobs.map((j) => {
          const old = before[j.id], last = j.last && run(j.last)
          // Runs that were read stay until there is a newer one.
          const same = old?.runs[0] && last && old.runs[0].id === last.id && old.runs[0].state === last.state
          return { id: j.id, name: j.name, template: j.template, expression: j.schedule, command: j.command, on: j.on, approved: j.approved, failing: !!j.failing,
            next: j.next.map((t) => time(t, 16)), running: j.running, waiting: old?.waiting && old.runs[0]?.id === last?.id ? old.waiting : '',
            runs: same ? old.runs : last ? [last] : [] }
        })
      })
      const open = m.rows.find((r) => r.id === m.shown)
      if (open && open.runs.length < 2 && open.runs !== before[open.id]?.runs) await runs(site, m)
    } catch {
      if (m.loading) Object.assign(m, { loading: false, locked: unread })
      else if (!quiet) m.error ||= unread
    }
    again(site, m)
  }
  return {
    create, load,
    follow(site, m) { m.site = { name: site.name, rev: site.rev } },
    // Logs has these jobs as a source, so it needs to know whether they exist.
    on: (area, page) => area === 'site' && ['Workers & Cron', 'Logs'].includes(page)
  }
}
