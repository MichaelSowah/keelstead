// The parts of a site that v0.4.4 connects: domains, routing, commands, cron
// jobs and workers. Each part keeps its own state while the site is read again.
import { reactive, watch } from 'vue'
import { request } from '../api'
import { may } from '../rights'
import { jobResult } from '../presentation'
import { commandResult, runsCommands } from '../commandResults'
import { finished } from '../backups'
import { reviewed } from '../update'
import { refusal } from './refusals.js'
import { siteCi } from './ci.js'
import { siteCommands } from './commands.js'
import { siteCron } from './cron.js'
import { siteDocker } from './docker.js'
import { siteDomains } from './domains.js'
import { sitePhpSettings } from './phpSettings.js'
import { siteStart } from './start.js'
import { siteStatic } from './staticSettings.js'
import { siteFolders, siteSource } from './siteFiles.js'
import { upgradeStep } from './inventory.js'
import { programs as programLookup } from './programs.js'
import { cloudflareNetworks, siteProtection } from './protection.js'
import { foundInfo, siteProxy } from './proxy.js'
import { siteRouting } from './routing.js'
import { siteSftp } from './sftp.js'
import { serverSchedule, siteSchedule } from './schedules.js'
import { siteCache } from './cache.js'
import { siteLogs } from './logs.js'
import { followJob, lost } from './updates.js'
import { siteWordPress } from './wordpress.js'
import { siteWorker } from './worker.js'

const states = reactive({})
// A read of the site replaces its record. The state of its forms must stay.
export const keepOps = (site, { version = '', newAddress } = site) => Object.defineProperties(site, {
  ops: { configurable: true, enumerable: false, get() { return states[site.id] } },
  // Only a site from files has a project.
  project: { configurable: true, enumerable: false, get() { return states[site.id]?.source?.project } },
  version: { configurable: true, get() { return states[site.id]?.source?.project?.version || version } },
  newerImage: { configurable: true, enumerable: false, get() { return states[site.id]?.source?.newerImage } },
  ci: { configurable: true, enumerable: false, get() { return states[site.id]?.ci } },
  // Where a reverse proxy sends its visitors, or only that DNS has another address.
  proxy: { configurable: true, enumerable: false, get() { return states[site.id]?.proxy?.info || foundInfo(newAddress) } },
  // Only a site that runs WordPress has this.
  wp: { configurable: true, enumerable: false, get() { return states[site.id]?.wordpress?.info } },
  // A deployment of CI that left commands out says so where their result would be.
  lastCommands: { configurable: true, enumerable: false, get() {
    const last = states[site.id]?.last.result
    return site.ciSkipped ? { commands: [], ...last, ci_skipped_commands: true } : last
  } }
})

export function siteOps({ s, c, curr }) {
  const open = {}
  const gone = new Set()
  const programs = programLookup({ c, still: (id) => !s.login && s.sid === id })
  // A form can be used again while its change still waits. Only the newest use
  // of a form writes its progress and result there.
  const uses = new WeakMap()
  const use = (state) => {
    const mine = {}
    uses.set(state, mine)
    return () => uses.get(state) === mine
  }
  // A change of the whole server has no site.
  const here = (site) => site.id ? s.sid === site.id : s.area === 'server'
  // One change of one part. It is reviewed, sent once and followed here. The
  // same form after a lost answer repeats that request, never a new one.
  async function change(site, state, { action, selection = {}, password = '', accept = () => true, body = () => ({}), done, failed, waits = done, send = c.applicationRequest }) {
    if (state.busy) return
    const name = site.id + '/' + action
    // Passwords of visitors are sent once and kept nowhere, so a change with
    // some of them is never the same as the one before.
    const input = selection.passwords ? crypto.randomUUID() : JSON.stringify(selection)
    if (!open[name]?.ask.uncertain || open[name].input !== input) {
      const asked = { id: site.id, action, selection, password, ...(site.confirmAt && { target: site.confirmAt }),
        accept: (plan) => plan.action === action && plan.domain === site.name && (site.rev === undefined || plan.revision === site.rev) && accept(plan),
        body: (plan) => ({ ...selection, ...body(plan), expectedRevision: plan.revision, planDigest: plan.planDigest }) }
      open[name] = { input, asked, ask: reviewed(send, asked) }
    }
    const { ask, asked } = open[name]
    const flight = new AbortController()
    gone.add(flight)
    Object.assign(state, { busy: true, error: '', done: '' })
    let accepted = false
    const mine = use(state)
    const fail = (code, text, e) => { if (mine()) state.error = failed ? failed(code, text, e) : text }
    try {
      const { jobId } = await programs.of(site.id).hold(() => ask.run(flight.signal))
      accepted = true
      delete open[name]
      const began = Date.now()
      const job = await followJob(jobId, flight.signal, (x) => x.environmentId === site.id && x.operation === action, (x) => x, (x) => {
        // Another change of the site can take minutes. Nobody has to wait here.
        if (!['queued', 'waiting'].includes(x.state) || Date.now() - began < 10000 || !state.busy || !mine()) return
        Object.assign(state, { busy: false, done: 'Accepted. It starts after the current change. See Recent activity.' })
      })
      if (flight.signal.aborted || !job) return
      if (mine()) state.done = job.state === 'succeeded' ? waits : ''
      if (job.state === 'failed') fail(job.resultCode, jobResult('failed', job.resultCode, action, job))
      else if (job.state === 'cancelled') fail('cancelled', 'Cancelled. Nothing was changed.')
      else if (job.state !== 'succeeded') fail('review', 'Keelstead could not confirm the result. Check this change in Activity before trying again.')
      if (here(site)) await c.refresh()
      return job.state === 'succeeded'
    } catch (e) {
      if (flight.signal.aborted) return
      if (accepted) { fail('unread', 'Could not read this change. It may still be running. Check Recent activity.'); c.lookupFailure(e) }
      else if (ask.uncertain) fail('lost', lost)
      else {
        fail(e.code, e.code === 'review_required' ? 'This change needs the operator password. Try again.' : refusal(e, action), e)
        if (e.code === 'stale_plan' && here(site)) await c.refresh()
      }
      return false
    } finally {
      // Only the password check needed it, and that has happened or never will.
      asked.password = ''
      if (selection.passwords) { asked.selection = {}; delete open[name] }
      gone.delete(flight)
      if (!flight.signal.aborted && mine()) state.busy = false
    }
  }
  // A read of one part. A later one replaces it.
  const reads = {}
  async function read(site, part, path) {
    const name = site.id + '/' + part
    reads[name]?.abort()
    const flight = reads[name] = new AbortController()
    gone.add(flight)
    try {
      const x = await upgradeStep(await request(path.startsWith('jobs/') ? path : 'environments/' + site.id + '/' + path, flight.signal), flight.signal)
      return flight.signal.aborted ? undefined : x
    } catch (e) {
      if (flight.signal.aborted) return
      c.lookupFailure(e)
      throw e
    } finally { gone.delete(flight) }
  }
  const tools = { s, c, curr, change, use, read, programs }
  const logs = siteLogs(tools)
  const parts = { cache: siteCache(tools), logs, ci: siteCi(tools), domains: siteDomains(tools), routing: siteRouting(tools), commands: siteCommands(tools), cron: siteCron(tools), worker: siteWorker(tools), source: siteSource(tools), folders: siteFolders(tools), php: sitePhpSettings(tools), start: siteStart(tools), staticSettings: siteStatic(tools), schedule: siteSchedule(tools), sftp: siteSftp(tools), docker: siteDocker(tools), proxy: siteProxy(tools), wordpress: siteWordPress(tools), ...siteProtection(tools) }
  serverSchedule(tools)
  cloudflareNetworks(tools)
  // A part that the role cannot read is not asked for. Its page says so.
  const needs = { logs: 'logs.read', ci: 'sites.configure', sftp: 'sites.configure', domains: 'sites.publish', routing: 'sites.publish', traffic: 'sites.publish', trafficRules: 'sites.publish',
    wordpress: 'wordpress.manage', cache: 'sites.operate', commands: 'sites.operate', cron: 'sites.operate', source: 'sites.operate', folders: 'sites.operate', docker: 'sites.operate' }
  const load = (name, site) => {
    const model = states[site.id][name]
    if (may(needs[name] || '')) return parts[name].load(site, model)
    model.loading = false
    // Both are one read.
    if (name === 'traffic' && states[site.id].trafficRules) states[site.id].trafficRules.loading = false
  }

  watch(() => s.login, (login) => {
    if (!login) return
    for (const flight of gone) flight.abort()
    for (const { wordpress, proxy } of Object.values(states)) { wordpress?.stop(); proxy?.stop() }
    gone.clear()
    programs.clear()
    for (const kept of [open, states, reads]) for (const id of Object.keys(kept)) delete kept[id]
  }, { flush: 'sync' })
  // The parts of the open site exist from the start, and say that they load.
  watch(() => [s.login, curr.value?.id], () => {
    const site = curr.value
    if (s.login || !site || states[site.id]) return
    states[site.id] = Object.fromEntries([['last', { job: '', result: null }], ...Object.entries(parts).flatMap(([name, part]) => {
      const model = part.create(site)
      return model ? [[name, model]] : []
    })])
  }, { immediate: true, flush: 'sync' })
  // What the server says about the site itself, again after each read.
  watch(() => [s.login, curr.value], () => {
    const site = curr.value
    if (s.login || !site?.detailLoaded || !states[site.id] || c.site.value?.id !== site.id) return
    for (const [name, part] of Object.entries(parts)) if (states[site.id][name]) part.follow?.(site, states[site.id][name])
  }, { immediate: true, flush: 'sync' })
  // Each page reads what it shows when it opens.
  watch([() => s.login, () => s.area, () => s.page, () => s.sid, () => curr.value?.detailLoaded], (now, old) => {
    const site = curr.value
    // What was done on a page is said there once.
    if (old && now.slice(1, 4).some((x, i) => x !== old[i + 1]))
      for (const model of Object.values(states[site?.id] || {})) if (model.done && !model.busy) model.done = ''
    if (s.login || !site?.detailLoaded || s.sid !== site.id) return
    for (const [name, part] of Object.entries(parts))
      if (states[site.id]?.[name] && part.on?.(s.area, s.page)) void load(name, site)
  }, { immediate: true })
  // The configuration under the domains names them.
  watch(() => states[curr.value?.id]?.domains?.done, (done) => {
    const site = curr.value, routing = states[site?.id]?.routing
    if (done && routing && !s.login && parts.routing.on(s.area, s.page)) void load('routing', site)
  })
  // A new version can have other files or another PHP version.
  watch([() => curr.value?.id, () => curr.value?.rev], ([id], [before]) => {
    const site = curr.value, source = states[id]?.source
    if (!s.login && id === before && source && site.detailLoaded && parts.source.on(s.area)) void load('source', site)
  })
  // The commands of the newest deployment, for Overview and Deployments.
  watch([() => s.login, () => s.area, () => s.page, () => s.sid, () => s.update?.recent], async () => {
    const site = curr.value, recent = s.update?.recent
    if (s.login || s.area !== 'site' || !['Overview', 'Deployments'].includes(s.page) || !site?.container || recent?.site !== site.id || !states[site.id]) return
    const { last } = states[site.id]
    const job = recent.items.find((j) => runsCommands.includes(j.operation) && finished(j))
    if (!job) return Object.assign(last, { job: '', result: null })
    if (last.job === job.id) return
    last.job = job.id
    try {
      const x = await read(site, 'last', 'jobs/' + job.id)
      if (x && last.job === job.id) last.result = x.id === job.id ? commandResult(x) : null
    } catch { last.job = '' }
  }, { immediate: true })
  return { change, olderLogs: () => logs.older() }
}
