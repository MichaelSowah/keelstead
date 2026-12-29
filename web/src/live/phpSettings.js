// The settings of PHP of the version online. Saving always starts a new version
// of the same files, so nothing waits for a later deployment.
import { reactive } from 'vue'
import { phpFields } from '../phpSettings'
import { upgradeStep } from './inventory.js'

const upgrade = 'Upgrade the inventory of the server to change the settings of PHP.'
const notes = { image: 'Set by the image', deployment_required: 'You can change these after the first deployment.' }
// A form gives its numbers as text.
const typed = (row, value) => row?.kind === 'number' ? Number(value) : value

export function sitePhpSettings({ curr, change }) {
  function create(site) {
    if (site.type !== 0) return
    return reactive({
      loading: true, busy: false, error: '', done: '', locked: '', lockCommand: '', note: '', rows: undefined, allowed: [],
      serverMemory: 0, opcacheMemory: 0, tmpMemory: 0, siteMemory: 0, routePath: '/', routeLimitBytes: null,
      edit() { this.error = this.done = '' },
      save(values) { return save(this, values) }
    })
  }
  // They come with every read of the site.
  function follow(site, m) {
    const x = site.stored?.runtime?.php
    if (!x) return Object.assign(m, { loading: false, rows: undefined, note: 'Could not read the settings of PHP. Refresh to try again.' })
    const { rows, allowed = [], reason = '', upgradeCommand, ...facts } = x
    const copy = site.privateRecovery || site.staging && !site.stagingOf
    Object.assign(m, facts, { loading: false, allowed, note: notes[reason] || '',
      // The page says once why all of them are closed.
      rows: rows && Object.fromEntries(phpFields.map((k) => [k, { ...rows[k], reason: '' }])),
      locked: reason === 'upgrade_required' ? upgrade : copy && rows ? 'Not available for this copy' : '' })
    if (reason !== 'upgrade_required') m.lockCommand = ''
    else if (!m.lockCommand) void upgradeStep({ upgrade: upgradeCommand }, new AbortController().signal)
      .then(({ upgrade: step }) => { if (m.locked === upgrade && step !== 'unknown') m.lockCommand = step }, () => {})
  }
  async function save(m, values) {
    const site = curr.value
    if (!site || m !== site.ops?.php || m.locked || !m.rows) return
    const php = Object.fromEntries(phpFields.map((k) => [k, k === 'directives'
      ? values.directives.map(({ name, value }) => ({ name, value: typed(m.allowed.find((row) => row.name === name), value) })) : typed(m.rows[k], values[k])]))
    const ok = await change(site, m, {
      action: site.staging ? 'stage-runtime' : 'runtime', selection: { php, restart: true }, accept: (plan) => plan.restarts === true, done: 'PHP settings applied.',
      failed: (code, text) => text + (code === 'checks_failed' ? ' The site is unchanged.' : '')
    })
    if (ok && m.done && curr.value?.id === site.id) m.done = 'PHP settings applied to r' + curr.value.rev + '.'
  }
  return { create, follow }
}
