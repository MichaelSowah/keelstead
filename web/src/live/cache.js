// How long browsers keep the files of a site, and the command that clears its
// own cache. A purge is a run like one of a cron job.
import { reactive } from 'vue'
import { Failure } from '../api'
import { line } from '../../dashboard/commands.js'
import { reasonText, runLabel } from '../../dashboard/cron.js'
import { upgradeNote } from '../siteMessages'
import { refusal } from './refusals.js'
import { lost, sleep } from './updates.js'

const needs = 35
const ended = (run) => !!run && !['running', 'waiting'].includes(run.state)

export function siteCache({ s, c, change, use, read }) {
  function create(site) {
    // The key of a purge whose answer was lost, so that it never runs twice.
    let key = ''
    const flight = new AbortController()
    const m = reactive({
      loading: true, readError: '', saved: undefined, container: false, staging: false, approved: true, known: null, locked: '', lockCommand: '', asks: false,
      busy: false, error: '', done: '', output: '',
      reset() { if (!m.busy) use(m); m.error = m.done = m.output = ''; m.asks = false },
      async save({ engine, lifetime, excluded, command, password }) {
        if (m.locked || m.busy) return
        m.asks = false
        const ok = await change({ id: site.id, ...m.site }, m, {
          action: 'cache-save', password, done: 'Cache policy saved.',
          selection: { cache: { state: m.state, engine, lifetime, excluded, ...(engine === 'Application' && { command: { text: command.text, limit: command.limit } }) } },
          failed: (code, text, e) => {
            if (code === 'review_required') m.asks = !!e.plan?.requires?.includes('password')
            return m.asks ? 'The command is new or changed. Enter the operator password.' : text
          }
        })
        if (ok !== undefined) await load(site, m)
      },
      async purge() {
        if (m.locked || m.busy) return
        const mine = use(m)
        Object.assign(m, { busy: true, error: '', done: '', output: '' })
        key ||= crypto.randomUUID()
        try {
          let run = await c.applicationRequest('cache/purge', site.id, flight.signal, {}, key)
          key = ''
          const { id } = run
          // The command can take 30 minutes. Closing the window does not stop it.
          for (let wait = 1000; !ended(run); wait = Math.min(wait + 1000, 5000)) {
            await sleep(wait, flight.signal)
            if (s.login) return
            const x = await read(site, 'cache', 'cache')
            if (x?.run?.id === id) run = x.run
            else if (x?.run && ended(x.run)) throw new Failure(409, 'purge_unread')
          }
          if (!mine()) return
          m.output = run.output || ''
          if (run.state === 'ok') m.done = 'Cache purged.'
          else m.error = [runLabel[run.state] || 'The result is unknown', run.exitCode ? 'Exit status ' + run.exitCode : '', reasonText(run.reason)]
            .filter(Boolean).map((x) => x.replace(/\.$/, '') + '.').join(' ')
        } catch (e) {
          if (s.login || !mine()) return
          if (key && (!e.status || e.status >= 500)) m.error = lost
          else if (!key) m.error = 'Could not read the result. The command may still be running.'
          else { key = ''; m.error = refusal(e, 'cache-save') }
        } finally { if (mine()) m.busy = false }
      }
    })
    return m
  }
  async function load(site, m) {
    if (site.privateRecovery) return Object.assign(m, { loading: false, readError: 'Not available for this copy.' })
    try {
      const x = await read(site, 'cache', 'cache')
      if (!x) return
      if (!x.saved || !Array.isArray(x.saved.excluded) || !/^[a-f0-9]{64}$/.test(x.state)) throw new Failure()
      const { command } = x.saved
      Object.assign(m, {
        loading: false, readError: '', state: x.state, container: x.container, staging: x.staging, locked: upgradeNote(x.upgrade, needs), lockCommand: x.upgrade || '',
        approved: x.approved || !command, known: command,
        saved: { ...x.saved, command: line(command?.text || x.suggested || '', command?.limit || 5) }
      })
    } catch { Object.assign(m, { loading: false, readError: 'Could not read the cache policy. Refresh to try again.' }) }
  }
  return {
    create, load,
    follow(site, m) { m.site = { name: site.name, rev: site.rev } },
    on: (area, page) => area === 'site' && page === 'Settings'
  }
}
