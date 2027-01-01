// Scheduled backups of one site or of the whole server. The server checks the
// space, the number of backups and the password again.
import { reactive, watch } from 'vue'
import { validID } from '../api'
import { upgradeNote } from '../siteMessages'
import { fileDestination, placeChoice } from '../storage'

const needs = 35
const local = 'Local'
const states = { active: 'Active', attention: 'Needs attention', failed: 'Last run failed', disabled: 'Off' }

// What the list of backups says about the schedule, for the form and the page.
export function scheduleView({ schedule: x, scheduleStats: stats, scheduleUpgrade: command, destinations = [] }) {
  const known = !!x?.settings?.frequency
  const to = destinations.find((d) => d.id === (x?.destinationId || fileDestination))?.name || 'Off-site'
  return {
    // A schedule can still name a place that is not there any more.
    places: destinations, destinations: [...new Set([local, ...destinations.map((d) => d.name), ...(x?.offsite ? [to] : [])])],
    loading: false, readError: '', stats, locked: upgradeNote(command, needs), lockCommand: command || '',
    saved: known ? { frequency: x.settings.frequency, time: x.settings.time, minute: x.settings.minute, weekday: x.settings.weekday || 'Monday',
      retention: x.settings.retention, destination: x.offsite ? to : local, status: x.settings.enabled ? 'Enabled' : 'Disabled' } : null,
    state: x ? states[x.health] : '', note: x?.healthText || '',
    next: x?.next || '', last: x?.last ? x.last.slice(0, 16).replace('T', ' ') + ' UTC' : ''
  }
}
export function scheduleChoice(form, places) {
  const { frequency, time, minute, weekday, retention, destination, status } = form
  return { schedule: { frequency, ...(frequency === 'Hourly' ? { minute } : { time }), ...(frequency === 'Weekly' && { weekday }), retention, enabled: status === 'Enabled' },
    ...placeChoice(places, destination) }
}

function model({ change, use, scope, target, prefix }) {
  const m = reactive({
    loading: true, readError: '', scope, destinations: [local], places: [], saved: null, stats: null, locked: '', lockCommand: '',
    state: '', note: '', next: '', last: '', busy: false, error: '', done: '',
    reset() { if (!m.busy) use(m); m.error = m.done = '' },
    async save({ remove, password, ...form }) {
      if (m.busy) return
      await change(target(), m, { action: prefix + (remove ? 'unschedule' : 'schedule'), selection: remove ? {} : scheduleChoice(form, m.places), password,
        done: remove ? 'Schedule removed.' : 'Schedule saved.' })
    }
  })
  return m
}

export const siteSchedule = ({ c, change, use }) => ({
  create: (site) => model({ change, use, scope: site.name, prefix: 'site-', target: () => ({ id: site.id, name: site.name }) }),
  follow(site, m) {
    if (site.privateRecovery) Object.assign(m, { loading: false, readError: 'Not available for this copy.' })
    else if (c.backupList.value) Object.assign(m, scheduleView(c.backupList.value))
  }
})

export function serverSchedule({ s, c, change, use }) {
  watch(() => s.login, (login) => {
    s.schedule = login ? undefined : model({ change, use, scope: 'Full server', prefix: 'host-',
      target: () => ({ id: '', name: 'SERVER', confirmAt: (plan) => validID(plan.serverId) ? plan.serverId : '' }) })
  }, { immediate: true, flush: 'sync' })
  watch([c.serverBackups, () => s.schedule], ([x, m]) => { if (x && m) Object.assign(m, scheduleView(x)) }, { immediate: true, flush: 'sync' })
}
