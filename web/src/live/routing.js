// The Routing tab. The server owns the document, its draft and the lines that
// Caddy reads. The page saves the draft while someone types, one save at a time.
import { reactive } from 'vue'
import { Failure } from '../api'
import { copy } from '../../dashboard/rules.js'
import { routeMessages, upgradeNote } from '../siteMessages'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const when = (time) => time ? time.slice(0, 16).replace('T', ' ') + ' UTC' : ''
// The same settings, whatever the order of their names.
const sorted = (x) => Array.isArray(x) ? x.map(sorted) : x && typeof x === 'object' ? Object.fromEntries(Object.keys(x).sort().map((k) => [k, sorted(x[k])])) : x
const equal = (a, b) => JSON.stringify(sorted(a)) === JSON.stringify(sorted(b))
const place = (x) => ({ code: x.code, ...(x.area && Number.isSafeInteger(x.row) && { area: x.area, row: x.row, field: x.field || '' }) })

export function siteRouting({ s, c, change, read }) {
  function create(site) {
    let known = '', wanted = '', timer, sending = false, blocked = '', body
    // Counts edits and saves. An answer that began before one of them is old.
    let turn = 0, again
    const flight = new AbortController()
    const r = reactive({
      loading: true, unread: '', locked: '', managed: null, number: 0, draft: null, history: [], refresh: 0,
      savedLines: [], activeLines: [], saving: false, busy: false, error: null, done: '', errorLogs: true, cachePolicy: true, settingsNote: '', loosens: [],
      lines(doc) { return JSON.stringify(doc) === JSON.stringify(r.history[0]?.data) ? r.activeLines : r.savedLines },
      save, load, reload: () => reload(), apply, version,
      // The name that the service of a proxy sees belongs to its version, so it
      // is no part of the draft.
      keepHost: undefined, saveHost, closeHost() { if (!r.busy && r.error?.code === 'host') r.error = null }
    })
    Object.defineProperty(r, 'unsaved', { get: () => sending || known !== wanted })
    function show(x) {
      clearTimeout(timer)
      const kept = x.draft?.document
      const active = x.history.find((v) => v.active)
      const versions = active ? [active, ...x.history.filter((v) => v !== active)] : [{ number: x.active || 0, appliedAt: '', label: 'Settings in use' }, ...x.history]
      const doc = kept || x.document
      // The page keeps what is open on it if nothing changed.
      const same = r.draft && known === wanted && equal(doc, JSON.parse(known))
      if (!same) known = wanted = JSON.stringify(doc)
      blocked = ''
      body = again = undefined
      Object.assign(r, {
        loading: false, unread: '', managed: x.managed, keepHost: site.type === 4 ? x.managed?.keepHost : undefined, number: x.draft?.number || 0, draft: same ? r.draft : copy(doc), activeLines: x.lines || [],
        savedLines: x.draft?.lines || x.lines || [], saving: false, error: x.draft?.error ? place(x.draft.error) : null,
        locked: upgradeNote(x.upgrade) || (site.privateRecovery ? 'Not available for this copy.' : ''),
        history: versions.map((v, i) => ({ id: v.number, when: when(v.appliedAt), label: v.label, ...(!i && { data: x.document }) })),
        errorLogs: !x.settingsUpgrade, cachePolicy: !x.settingsUpgrade, settingsNote: upgradeNote(x.settingsUpgrade, 35),
        refresh: r.refresh + (same ? 0 : 1)
      })
    }
    // The person asks for what the server has, so an unsaved draft is given up.
    function load() {
      clearTimeout(timer)
      if (!sending) { wanted = known; body = undefined; r.saving = false }
      r.done = ''
      return reload()
    }
    // With mine, the draft on screen stays, also if another window saved one.
    async function reload(mine = false) {
      const began = turn
      try {
        const x = await read(site, 'routing', 'routing')
        if (!x) return
        if (!x.document || !Array.isArray(x.history)) throw new Failure()
        // Read once more when the save has ended, or the edit was undone.
        if (r.unsaved) { again = { mine }; return }
        if (began !== turn) return reload(mine)
        if (mine && !equal(x.draft?.document || x.document, JSON.parse(known))) {
          r.error = { code: 'draft_changed', message: routeMessages.draft_changed }
          return
        }
        show(x)
      } catch {
        if (mine) return
        const text = 'Could not read the routing settings. Try again.'
        if (r.loading) r.unread = text
        else r.error = { message: text }
      }
    }
    function readAgain() {
      if (!again) return
      const { mine } = again
      again = undefined
      void reload(mine)
    }
    // Every edit saves the whole document over the draft with this number.
    function save(doc) {
      if (r.locked || r.error?.code === 'draft_changed') return
      wanted = JSON.stringify(doc)
      if (wanted !== known) { turn++; r.done = ''; r.loosens = [] }
      if (wanted !== blocked) r.error = null
      clearTimeout(timer)
      r.saving = sending || wanted !== known
      if (r.saving) timer = setTimeout(push, 400)
      else readAgain()
    }
    async function push() {
      if (sending) return
      sending = true
      let failure, misses = 0
      while (!s.login && wanted !== known && !failure) {
        // After a lost answer the same save goes first. The server knows it.
        body ??= { number: r.number, document: JSON.parse(wanted) }
        try {
          const x = await c.applicationRequest('routing/draft', site.id, flight.signal, body)
          if (!Number.isSafeInteger(x.number)) throw new Failure()
          known = JSON.stringify(body.document)
          turn++
          body = undefined
          misses = 0
          Object.assign(r, { error: null, number: x.number, draft: JSON.parse(known), savedLines: x.lines || r.activeLines })
        } catch (e) {
          if (s.login) return
          if (!e.status || e.status >= 500 || e.status === 429) {
            if (++misses < 3) { await sleep(misses * 1500, flight.signal); continue }
            failure = { code: 'unsaved', message: 'Your last changes are not saved. Check the connection and save again.' }
          } else failure = { ...place({ code: e.code, ...e.details, field: e.field }), message: refusal(e, 'routing-apply') }
          blocked = JSON.stringify(body.document)
          if (failure.code !== 'unsaved') body = undefined
        }
      }
      sending = false
      r.saving = false
      if (!failure) return readAgain()
      // Somebody corrected the refused document while it was on its way.
      if (wanted !== blocked && !['draft_changed', 'unsaved'].includes(failure.code)) { r.saving = true; return push() }
      r.error = failure
    }
    // A draft that opens the site to more visitors needs the password. Only the
    // review knows that, so the form asks for it then.
    async function apply(number, password = '') {
      if (r.busy || r.saving || r.locked) return
      const lines = JSON.stringify(r.savedLines)
      const target = { id: site.id, name: r.site?.name ?? site.name, rev: r.site?.rev ?? site.rev }
      const ok = await change(target, r, {
        action: 'routing-apply', selection: { draft: number }, password, done: 'Routing changes applied.',
        accept: (plan) => plan.draft === number && JSON.stringify(plan.lines || []) === lines,
        failed: (code, text, e) => {
          if (code === 'review_required' && e.plan?.loosens?.length) { r.loosens = e.plan.loosens; return { code: 'other', message: 'This opens the site to more visitors. Enter the operator password.' } }
          return { code: Object.hasOwn(routeMessages, code) ? code : 'other', message: text }
        }
      })
      if (ok) { r.loosens = []; return reload() }
      if (r.error?.code !== 'stale_plan') return
      // The next review needs what the server has now.
      const said = r.error
      await reload(true)
      r.error ||= said
    }
    async function saveHost(keepHost, password) {
      if (r.busy || r.locked) return
      const ok = await change({ id: site.id, name: r.site?.name ?? site.name, rev: r.site?.rev ?? site.rev }, r, {
        action: site.staging ? 'stage-runtime' : 'runtime', selection: { proxy: { keepHost } }, password, done: 'The new version is online.',
        accept: (plan) => plan.proxy?.next?.keepHost === keepHost, failed: (_, message) => ({ code: 'host', message })
      })
      if (ok) await reload()
    }
    // An older version becomes the draft, which the page then saves as usual.
    async function version(id) {
      if (r.locked) return
      try {
        const x = await read(site, 'version', 'routing/versions/' + id)
        if (!x) return
        if (x.number !== id || !x.document) throw new Failure()
        r.draft = copy(x.document)
        r.refresh++
      } catch { r.error = { message: 'Could not read this version. Try again.' } }
    }
    return r
  }
  return {
    create,
    follow(site, r) { r.site = { name: site.name, rev: site.rev } },
    // What is still on its way is newer than anything the server could answer.
    load: (site, r) => r.unsaved ? undefined : r.reload(),
    on: (area, page) => area === 'site' && page === 'Domains'
  }
}
