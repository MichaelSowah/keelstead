// Destinations, the space of each site and the details of the server. A
// password, a code and the access to a provider live only as long as the
// request that needs them.
import { reactive, watch } from 'vue'
import { Failure } from '../api'
import { digits } from '../../dashboard/access.js'
import { destinationForm, destinations, fileDestination, placeChoice, siteDisks, storageProblem, validTask } from '../storage'
import { refusal } from './refusals.js'
import { reviewed } from '../update'
import { lost, sleep } from './updates.js'

const steps = ['Write', 'Read back', 'Compare']
const details = (x) => ({ 'Display name': x.display || x.hostname || '', 'Server region': x.region || '', 'Time zone': x.timeZone || 'UTC', Hostname: x.hostname || 'Not a valid hostname' })
// What nobody saved yet is shown as missing, and not as if the server had none.
export const serverFacts = (x) => [['System', x.system || '—'], ['Address', x.addresses?.join(', ') || '—'], ['Region', x.region || 'Not recorded'], ['Hardware', x.hardware || '—']]

// One reviewed backup. An error has the sentence for the page.
async function send(c, { id, domain }, action, selection, signal) {
  const request = reviewed(c.applicationRequest, { id, action, selection, accept: (plan) => plan.action === action && plan.domain === domain,
    body: (plan) => ({ ...selection, expectedRevision: plan.revision, planDigest: plan.planDigest }) })
  try {
    return (await request.run(signal)).jobId
  } catch (e) {
    throw signal.aborted ? e : { text: request.uncertain ? lost : refusal(e, action) }
  }
}
// A backup of one site that also goes to a destination.
export function backupElsewhere(c, site, places, name) {
  const { mode: _, ...to } = placeChoice(places, name)
  return send(c, site, 'site-backup-offsite', to, new AbortController().signal)
}

export function serverStorage({ s, c, started }) {
  let session = new AbortController()
  const ask = (path, body, signal = session.signal) => c.storageRequest(path, signal, body)
  const blank = { loading: true, readError: '', busy: '', section: '', error: '', done: '' }
  const quiet = (m) => { m.error = m.done = '' }

  // One change of one form. work returns what the page says when it is done.
  async function change(m, section, action, work) {
    if (m.busy) return false
    const { signal } = session
    quiet(m)
    Object.assign(m, { busy: action, section })
    try {
      const done = await work(signal)
      if (signal.aborted) return false
      m.done = done
      return true
    } catch (e) {
      if (signal.aborted) return false
      // Another window turned two-factor login on. The form shows the field then.
      if (e.code === 'code_required') void c.readTwoFactor(signal).catch(() => {})
      m.error ||= e.text || storageProblem(e)
      return false
    } finally {
      if (!signal.aborted) m.busy = ''
    }
  }
  const confirmed = ({ password, code }) => ({ ...(password && { password }), ...(code && { code: digits(code) }) })

  const places = reactive({
    ...blank, rows: [], step: '', publicKey: '', fingerprint: null, upgrade: '',
    inUse(name) { return this.rows.find((r) => r.Name === name)?.schedules.join(', ') || '' },
    reset() { if (!this.busy) { quiet(this); this.step = ''; this.fingerprint = null } },
    lookupFingerprint({ server, port }) {
      this.reset()
      return change(this, 'Destinations', 'Test and save', async () => {
        const { fingerprint } = await ask('destinations/host-key', { form: { server, port } })
        if (!/^SHA256:[A-Za-z0-9+/]{20,64}=?$/.test(fingerprint)) throw new Failure()
        this.fingerprint = { server, port, value: fingerprint }
        return ''
      })
    },
    save(section, action, { destination, ...typed }) {
      const m = this
      m.step = ''
      return change(m, section, action, async (signal) => {
        if (m.upgrade) throw new Failure(409, 'upgrade_required', 0, '', '', { command: m.upgrade })
        const { id } = destination
        if (action === 'Back up now') return backUp(destination, signal)
        if (action === 'Remove') {
          await ask('destinations/remove', { ...confirmed(typed), form: { id } })
          await readPlaces()
          void c.refresh()
          return 'Removed. The copies there stay.'
        }
        const task = action === 'Test' ? await ask('destinations/test', { form: { id } })
          : await ask('destinations/save', { ...confirmed(typed), form: destinationForm(destination, typed) })
        typed = null
        const end = await follow(task, signal)
        if (action !== 'Test') void c.refresh()
        return (action === 'Test' ? 'It works.' : 'Saved.') + (end.left ? ' The small test file stays there, because this access cannot delete.' : '')
      })
    }
  })
  // The test goes on in the server. Its steps come with the list.
  async function follow(task, signal) {
    let misses = 0
    for (;;) {
      if (!validTask(task)) throw new Failure()
      if (task.state === 'done') return task
      if (steps.includes(task.step)) places.step = task.step
      if (task.state === 'failed') {
        const text = storageProblem({ status: 409, code: task.code, field: task.field })
        throw { text: task.code === 'invalid' || !task.step ? text : task.step + ' · ' + text }
      }
      await sleep(500, signal)
      signal.throwIfAborted()
      try {
        const { task: now } = await readPlaces(signal)
        misses = 0
        // The server was started again, or another test began.
        if (now?.id !== task.id) throw { text: 'The test was interrupted. Nothing was saved unless the list shows it.' }
        task = now
      } catch (e) {
        if (signal.aborted || e.text || ++misses === 5 || e.status >= 400 && e.status < 500 && e.status !== 429) throw e
      }
    }
  }
  async function backUp({ id }, signal) {
    started(await send(c, { id: '', domain: 'SERVER' }, 'host-backup', { mode: 'offsite', ...(id !== fileDestination && { destinationId: id }) }, signal))
    return 'The backup started. See Recent activity.'
  }
  async function readPlaces(signal = session.signal) {
    const x = destinations(await ask('destinations', undefined, signal))
    signal.throwIfAborted()
    Object.assign(places, { rows: x.rows, publicKey: x.publicKey, upgrade: x.upgrade || '', loading: false, readError: '' })
    s.destinations = x.rows
    return x
  }

  const disks = reactive({
    ...blank, storage: { rows: [] },
    reset() { if (!this.busy) quiet(this) },
    save(section, action, { code, site, limit }) {
      return change(disks, section, action, async () => {
        if (disks.upgrade) throw new Failure(409, 'upgrade_required', 0, '', '', { command: disks.upgrade })
        await ask('disk-limits', { ...confirmed({ code }), form: { siteId: site.id, limitGB: limit } })
        await readDisks()
        return 'Saved.'
      })
    }
  })
  async function readDisks(signal = session.signal) {
    const x = siteDisks(await ask('disk-limits', undefined, signal))
    signal.throwIfAborted()
    Object.assign(disks, { storage: { rows: x.rows }, upgrade: x.upgrade || '', loading: false, readError: '' })
    return x
  }

  const server = reactive({
    ...blank, settings: null, facts: [], upgrade: '',
    reset() { if (!this.busy) quiet(this) },
    save(section, action, { display, region, zone }) {
      return change(server, section, action, async () => {
        await ask('settings', { form: { display, region: region || '', timeZone: zone } })
        // The draft ends once the page follows what was saved.
        Object.assign(server.settings, { 'Display name': display, 'Server region': region || '', 'Time zone': zone })
        void c.refresh()
        return 'Saved.'
      })
    }
  })
  watch(c.serverSettings, (x) => {
    if (!x) return
    Object.assign(server, { settings: details(x), facts: serverFacts(x), loading: false })
  }, { immediate: true })

  // A page reads what it shows when it opens, and again while it is measured.
  let open
  async function load(m, read, again) {
    open?.abort()
    const { signal } = open = new AbortController()
    while (!signal.aborted) {
      let more = false
      try { more = again(await read(signal)) } catch (e) {
        if (signal.aborted) return
        // What is on the page stays there.
        if (m.loading) Object.assign(m, { loading: false, readError: 'Could not read this. ' + storageProblem(e) })
      }
      if (!more) return
      await sleep(3000, signal)
    }
  }
  const shown = () => s.login || s.area !== 'server' || s.page !== 'Storage & backups' ? '' : s.tab
  watch(shown, (tab, before) => {
    open?.abort()
    if (before === 'Destinations' && !places.busy) places.reset()
    if (before === 'Disk usage' && !disks.busy) disks.reset()
    if (tab === 'Destinations') void load(places, readPlaces, () => false)
    if (tab === 'Disk usage') void load(disks, readDisks, (x) => x.measuring)
  }, { immediate: true })

  watch(() => s.login, (login) => {
    if (!login) return
    session.abort()
    open?.abort()
    session = new AbortController()
    Object.assign(places, blank, { rows: [], step: '', fingerprint: null, publicKey: '', upgrade: '' })
    Object.assign(disks, blank, { storage: { rows: [] }, upgrade: '' })
    Object.assign(server, blank, { settings: null, facts: [] })
  }, { flush: 'sync' })
  s.storage = { places, disks, server }
  return s.storage
}
