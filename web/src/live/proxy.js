// Where a reverse proxy sends its visitors. Keelstead asks a service before
// anybody approves its address, and only the address that was shown is used.
import { reactive } from 'vue'
import { upstreamMessages } from '../appMessages'
import { upgradeNote } from '../siteMessages'
import { upstreamCheck } from './upstream.js'

export const checkAgain = 'This site changed. Nothing was done. Check your settings and try again.'
export const nothingNew = 'Nothing changed. Enter another address or health path.'

export function proxyInfo(x) {
  return { upstream: x.upstream, address: x.address, health: x.healthPath, host: x.host, follow: x.follow, canFollow: x.canFollow, local: x.local, private: x.private,
    next: x.found?.address || '', problem: x.found?.problem ? upstreamMessages[x.found.problem] || '' : '', previous: x.previousAddress || '', changed: x.changedAt || '' }
}
// The list of the sites knows only that there is another address.
export const foundInfo = (x) => x ? { host: x.host, address: x.current, next: x.address } : undefined

export function siteProxy({ s, c, change, use }) {
  function create(site) {
    if (site.type !== 4) return
    const checks = upstreamCheck(c)
    const m = reactive({
      info: undefined, locked: '', busy: false, error: '', done: '',
      reset() { if (!m.busy) use(m); m.error = m.done = ''; checks.stop() },
      stop: () => checks.stop(), again: () => checks.again(),
      // The address in use stays, unless somebody enters another service.
      check({ upstream = m.info?.upstream || '', health = m.info?.health || '', address } = {}) {
        const same = upstream === m.info?.upstream
        return checks.check(upstream, health, { ...((address || same && m.info) && { address: address || m.info.address }), environmentId: site.id })
      },
      // Label names a version that comes from Deploy update.
      async save({ upstream, address, health, follow, label, password, approvedAddress }) {
        if (m.locked) return
        const off = follow === false
        const moved = upstream !== undefined && upstream !== m.info?.upstream
        const proxy = { ...(moved && { upstream }), ...((moved || address) && { address: approvedAddress }), ...(health && health !== m.info?.health && { healthPath: health }), ...(follow !== undefined && { follow }), ...(label && { label }) }
        const ok = await change({ id: site.id, ...m.site }, m, {
          action: m.staging ? 'stage-runtime' : 'runtime', selection: { proxy }, password, done: follow === undefined ? 'The new version is online.' : 'Saved.',
          accept: (plan) => !!plan.proxy && (off || plan.proxy.next.address === approvedAddress && (!moved || plan.proxy.next.upstream === upstream)),
          failed: (code, text) => ({ stale_plan: checkAgain, same_release: nothingNew })[code] || text
        })
        if (!s.login) checks.again()
        return ok
      }
    })
    return m
  }
  function follow(site, m) {
    const x = site.stored?.runtime?.proxy
    Object.assign(m, { site: { name: site.name, rev: site.rev }, staging: !!site.staging, info: x && proxyInfo(x),
      locked: site.privateRecovery ? 'Not available for this copy.' : !x ? 'You can change this after the first deployment.' : x.editable ? '' : upgradeNote('39') })
  }
  return { create, follow }
}
