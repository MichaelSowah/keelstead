// Domains and certificates. The server says for each name whether it can be
// used. A private key goes out once, for the check, and is never kept.
import { reactive } from 'vue'
import { Failure } from '../api'
import { validName } from '../../dashboard/domainReview.js'
import { upgradeNote } from '../siteMessages'
import { refusal } from './refusals.js'

const issuers = { letsencrypt: 'Let’s Encrypt', zerossl: 'ZeroSSL', local: 'Keelstead local', other: 'Other', '': '' }
const actions = { add: 'domain-add', edit: 'domain-edit', remove: 'domain-remove', main: 'domain-main', automatic: 'certificate-automatic' }
const saved = { add: 'Domains added.', edit: 'Domain saved.', remove: 'Domain removed.', main: 'The site restarted on its new main domain.', automatic: 'Automatic HTTPS is on.' }
const day = (time) => time ? time.slice(0, 10) : ''

export const domainRow = (d, site) => ({
  // The server leaves main out when it is false. An older one has no name.
  name: d.domain, main: d.name ? !!d.main : d.domain === site.name, mode: d.mode || 'serve', source: d.source || 'automatic',
  issuer: d.source === 'imported' ? d.issuer : issuers[d.issuer], expiresAt: day(d.expiresAt), status: d.status, fingerprint: d.fingerprint || '', dns: d.dns || ''
})
// What a review says that the person must know before confirming.
const factsOf = (plan) => ({ together: plan.together || [], reload: !!plan.reload, reloads: plan.reloads || 0, movesAddress: !!plan.movesAddress,
  stagingOutdated: !!plan.stagingOutdated, keyInBackups: !!plan.keyInBackups })
const refused = (plan) => plan.names?.find((n) => n.refused)

export function siteDomains({ c, change, use, read }) {
  function create(site) {
    // The checked certificate: only its review, never what was entered.
    let checked, looking, timer
    const d = reactive({
      loading: true, rows: [], dns: {}, review: null, facts: null, checking: false, changesURL: false,
      busy: false, error: '', done: '', locked: '', open, close, lookup, action
    })
    const now = () => ({ id: site.id, name: d.site?.name ?? site.name, rev: d.site?.rev ?? site.rev })
    const stop = () => { clearTimeout(timer); looking?.abort(); d.checking = false }
    function close() {
      stop()
      if (!d.busy) use(d)
      checked = undefined
      Object.assign(d, { review: null, facts: null, error: '', done: '', dns: {} })
    }
    async function preview(action, selection) {
      looking?.abort()
      const flight = looking = new AbortController()
      d.checking = true
      try {
        const plan = await c.applicationRequest(action, site.id, flight.signal, selection)
        return flight.signal.aborted ? undefined : plan
      } catch (e) {
        if (!flight.signal.aborted) d.error = refusal(e, action)
      } finally { if (looking === flight) d.checking = false }
    }
    // Remove, Make main and Return to automatic say first what they do.
    async function open(kind, row) {
      if (!['remove', 'main', 'automatic'].includes(kind) || d.locked) return
      const plan = await preview(actions[kind], { names: [row.name] })
      if (!plan) return
      d.facts = factsOf(plan)
      d.changesURL = d.facts.movesAddress
      const wrong = refused(plan)
      // Names that share the certificate go together, so that is no refusal.
      if (wrong && !(wrong.refused === 'still_listed' && d.facts.together.length)) d.error = wrong.refused
    }
    function lookup(names) {
      clearTimeout(timer)
      d.error = ''
      const wanted = names.filter((n) => validName(n) && !d.rows.some((r) => r.name === n))
      if (!wanted.length || wanted.length > 20 || wanted.every((n) => ['ready', 'other'].includes(d.dns[n]))) return
      timer = setTimeout(async () => {
        const plan = await preview('domain-add', { names: wanted, mode: 'redirect' })
        for (const n of plan?.names || []) d.dns[n.name] = n.refused || (n.dns === 'elsewhere' ? 'other' : 'ready')
      }, 400)
    }
    // Every answer about names counts only if no name is refused.
    const usable = (shown) => (plan) => {
      const wrong = refused(plan)
      if (wrong) throw new Failure(409, wrong.refused)
      return !shown || JSON.stringify(factsOf(plan)) === shown
    }
    async function check({ names, all, ...entered }) {
      const wanted = all ? { all: true } : { names }
      if (!entered.chain?.trim()) delete entered.chain
      use(d)
      d.busy = true
      d.error = ''
      const plan = await preview('certificate-install', { ...wanted, ...entered })
      for (const key of Object.keys(entered)) delete entered[key]
      d.busy = false
      if (!plan) return
      const x = plan.certificate
      if (!x || plan.action !== 'certificate-install' || !plan.draftId) { d.error = 'stale_plan'; return }
      checked = { plan, wanted }
      d.review = { ...x, validFrom: day(x.validFrom), expiresAt: day(x.expiresAt), covered: x.covered || [], missing: x.missing || [], planDigest: plan.planDigest }
      if (d.review.missing.length) d.error = 'The certificate does not cover ' + d.review.missing.join(', ') + '.'
    }
    async function install(password) {
      if (!checked) { d.error = 'draft_expired'; return }
      const { plan, wanted } = checked
      let first = true
      const ok = await change(now(), d, {
        action: 'certificate-install', selection: { ...wanted, draftId: plan.draftId }, password, done: 'Certificate installed.',
        // The review that is on screen is the one to confirm. It is never made again.
        send: (action, id, signal, body, key) => !key && first ? (first = false, Promise.resolve(plan)) : c.applicationRequest(action, id, signal, body, key),
        failed: (code, text) => {
          if (['draft_expired', 'stale_plan'].includes(code)) { checked = undefined; d.review = null }
          return text
        }
      })
      if (ok && checked?.plan === plan) checked = undefined
    }
    function action(kind, { names, mode, password, ...entered }) {
      if (d.busy || d.locked) return
      if (kind === 'check') return check({ names, ...entered })
      if (kind === 'install') return install(password)
      stop()
      const shown = d.facts && JSON.stringify(d.facts)
      const all = kind === 'automatic' ? [...new Set([...names, ...(d.facts?.together || [])])] : names
      return change(now(), d, {
        action: actions[kind], selection: { names: all, ...(['add', 'edit'].includes(kind) && { mode }) }, password, done: saved[kind],
        // With the other names chosen too, nothing is left to name.
        accept: usable(kind === 'automatic' ? '' : shown)
      })
    }
    return d
  }
  function follow(site, d) {
    d.site = { name: site.name, rev: site.rev }
    d.rows = (c.domains.value || []).map((x) => domainRow(x, site)).sort((a, b) => Number(b.main) - Number(a.main))
    d.loading = false
    d.readAt = Date.now()
  }
  // This read knows whether the inventory has room for names and certificates.
  async function load(site, d) {
    try {
      const x = await read(site, 'domains', 'routing')
      if (x) d.locked = upgradeNote(x.upgrade) || (site.staging || site.privateRecovery ? 'Domains of a private copy cannot be changed.' : '')
    } catch { d.error = 'Could not check whether domains can be changed. Refresh to try again.' }
  }
  return { create, follow, load, on: (area, page) => area === 'site' && page === 'Domains & SSL' }
}
