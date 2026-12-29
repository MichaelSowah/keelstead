// Who may open a site: Traffic restrictions and IP and bot rules. Both screens
// come from one read, and each saves its own half over what was read.
import { reactive, watch } from 'vue'
import { Failure, request, validID } from '../api'
import { upgradeNote } from '../siteMessages'

const needs = 35
const unread = 'Could not read this. Refresh to try again.'
const idOf = (r) => r.type + ' ' + r.match

export function siteProtection({ c, change, read }) {
  const facts = { loading: true, readError: '', locked: '', lockCommand: '', private: false, staging: false, busy: false, error: '', done: '', asks: [] }
  // The review of the server decides. Its reasons ask for the password.
  const save = async (site, m, protection, passwords, password, done) => {
    if (m.busy || m.loading || m.locked) return
    const model = site.ops.traffic
    m.asks = []
    const ok = await change({ id: site.id, ...model.site }, m, {
      action: 'protection-save', password, done,
      selection: { protection: { state: model.state, ...protection }, ...(passwords?.length && { passwords }) },
      body: (plan) => ({ passwords: undefined, draftId: plan.draftId }),
      failed: (code, text, e) => { m.asks = e?.plan?.loosens || []; return text }
    })
    if (ok !== undefined) await load(site, model, true)
    // The answer of a change that is saved must not wait for its new state.
    return ok
  }
  const traffic = {
    create: (site) => reactive({
      ...facts, state: '', saved: undefined, https: false, domains: [], bots: [],
      save({ password, passwords, replace, ...settings }) {
        const { basic, names, paths, cloudflare, filter, exceptions } = settings
        return save(site, this, { traffic: { basic, names, paths, cloudflare, filter, exceptions } }, passwords, password, 'Traffic restrictions saved.')
      }
    }),
    follow(site, m) { m.site = { name: site.name, rev: site.rev } },
    load: (site, m) => load(site, m),
    on: (area, page) => area === 'site' && page === 'Settings'
  }
  const rules = {
    create(site) {
      const change = (m, { id, type, match, action, password }, remove) => {
        const row = { type, match, action }
        const at = m.rows.findIndex((r) => r.id === id)
        const rows = m.rows.map(({ id, ...r }) => r)
        if (at >= 0) rows.splice(at, 1, ...(remove ? [] : [row]))
        else if (!remove) rows.push(row)
        return save(site, m, { rules: rows }, undefined, password, remove ? 'Rule removed.' : 'Rule saved.')
      }
      return reactive({ ...facts, rows: [], save(row) { return change(this, row) }, remove(row) { return change(this, row, true) } })
    }
  }
  // Reasons of a refused save stay with its form.
  async function load(site, m, asked = false) {
    const both = [m, site.ops?.trafficRules].filter(Boolean)
    if (!asked) for (const model of both) model.asks = []
    const all = (x) => { for (const model of both) Object.assign(model, x) }
    if (site.privateRecovery) return all({ loading: false, readError: 'Not available for this copy.' })
    try {
      const x = await read(site, 'protection', 'protection')
      if (!x) return
      if (!x.saved || !Array.isArray(x.rules) || !/^[a-f0-9]{64}$/.test(x.state)) throw new Failure()
      all({ loading: false, readError: '', locked: upgradeNote(x.upgrade, needs), lockCommand: x.upgrade || '', private: x.private, staging: x.staging })
      Object.assign(m, { state: x.state, saved: x.saved, https: x.https, domains: x.domains, bots: x.bots })
      if (both[1]) both[1].rows = x.rules.map((r) => ({ id: idOf(r), ...r }))
    } catch { all({ loading: false, readError: unread }) }
  }
  return { traffic, trafficRules: rules }
}

// The networks of Cloudflare changed. Nothing is used before a person says so.
export function cloudflareNetworks({ s, c, change }) {
  let flight
  const create = () => reactive({
    loading: false, readError: '', changed: false, added: [], removed: [], busy: false, error: '', done: '',
    async apply({ password } = {}) {
      const key = (x) => JSON.stringify(x || [])
      const { added, removed } = this
      const ok = await change({ id: '', name: 'SERVER', confirmAt: (plan) => validID(plan.serverId) ? plan.serverId : '' }, this, {
        action: 'cloudflare-accept', password, done: 'Cloudflare networks updated.',
        // Another comparison can come in between. The page shows it first.
        accept: (plan) => key(plan.addedNetworks) === key(added) && key(plan.removedNetworks) === key(removed)
      })
      if (ok !== undefined) await load(this)
    }
  })
  async function load(m) {
    flight?.abort()
    const mine = flight = new AbortController()
    try {
      const x = await request('server/cloudflare', mine.signal)
      if (mine.signal.aborted) return
      if (typeof x?.changed !== 'boolean') throw new Failure()
      Object.assign(m, { readError: '', changed: x.changed, added: x.added || [], removed: x.removed || [] })
    } catch (e) {
      if (mine.signal.aborted) return
      m.readError = unread
      c.lookupFailure(e)
    }
  }
  watch(() => s.login, (login) => { flight?.abort(); s.cloudflare = login ? undefined : create() }, { immediate: true, flush: 'sync' })
  watch(() => !s.login && s.area === 'server' && s.page === 'Security', (open) => {
    if (!open) return
    s.cloudflare.done = ''
    void load(s.cloudflare)
  }, { immediate: true })
}
