// The port, health path and limits of a live site. The server says which of
// them can change. A change is reviewed, sent once and followed here.
import { reactive, watch } from 'vue'
import { jobResult } from '../presentation'
import { reviewed } from '../update'
import { may } from '../rights'
import { runtimeProblem } from '../../dashboard/runtime.js'
import { errors } from './refusals.js'
import { followJob, lost } from './updates.js'

const names = { port: 'port', healthPath: 'healthPath', memory: 'memoryMiB', grace: 'graceSeconds' }
const keys = Object.keys(names)
const fixed = (type) => type === 2 ? 'Static files have no port' : 'Set by the upstream'
const upgrade = 'Run keelstead inventory upgrade --to=31 on the server to change this here.'

// The rows of the Runtime panel. One that this type of site has not is fixed.
export function runtimeRows(site) {
  const x = site.stored?.runtime
  if (!x) return undefined
  const own = !site.privateRecovery && (!site.staging || !!site.stagingOf)
  return Object.fromEntries(keys.map((key) => {
    const row = x[key]
    if (!row) return [key, { active: null, saved: null, editable: false, reason: 'fixed', hint: fixed(site.type) }]
    const hint = row.reason === 'upgrade_required' ? upgrade + (key === 'memory' ? ' Until then, use Change memory on Deployments.' : '')
      : !own ? 'Not available for this copy' : fixed(site.type)
    return [key, { active: row.active, saved: row.saved, editable: row.editable && own, reason: row.reason, hint }]
  }))
}
// What a new version uses unless its form says something else, or why that
// form cannot say it.
export function servingNow(stored) {
  const x = stored?.runtime, path = x?.healthPath
  if (!path) return { note: 'Could not read the current settings. This version keeps them.' }
  if (!path.editable) return { note: path.reason === 'upgrade_required' ? upgrade : 'Not available for this site.' }
  return { active: { ...(x.port && { port: x.port.active ?? x.port.saved }), healthPath: path.active ?? path.saved }, note: '' }
}
// The changed values of the port and health path fields, or what is wrong.
export function servingChoice(changes = {}) {
  for (const [key, value] of Object.entries(changes)) {
    const error = runtimeProblem(key, value)
    if (error) return { error, values: {} }
  }
  return { error: '', values: { ...(changes.port !== undefined && { port: Number(changes.port) }), ...(changes.healthPath !== undefined && { healthPath: changes.healthPath }) } }
}

// A value that only the server could refuse.
export const servingRefusal = (e) => e.code !== 'invalid' ? ''
  : e.field === 'healthPath' ? 'Check the health path. Use only letters, digits and . _ ~ / -'
    : e.field === 'port' ? 'Check the port. It must be from 1 to 65535 and not from 10000 to 19999.' : ''

const states = reactive({})
// A read of the site replaces its record. What its form shows must stay.
export const keepRuntimeState = (site) => Object.defineProperty(site, 'runtimeState', {
  configurable: true, enumerable: false,
  get() { return states[site.id] || (this.stored || !may('sites.configure') ? {} : { loading: true }) },
  set(value) { states[site.id] = value }
})

export function siteRuntime({ s, c, curr }) {
  const open = {}
  s.runtime = { rows: runtimeRows, get free() { return curr.value?.stored?.runtime?.free ?? undefined }, save }
  watch(() => s.login, (login) => {
    if (login) for (const kept of [open, states]) for (const id of Object.keys(kept)) delete kept[id]
  }, { flush: 'sync' })

  const reason = (e) => servingRefusal(e) || (e.code === 'invalid' && ['memoryMiB', 'graceSeconds'].includes(e.field) ? 'Check the memory limit and the grace period.' : '')
    || errors[e.code] || (e.status === 429 && e.delay ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message)
  function failure(job) {
    const f = job.failure
    if (job.resultCode === 'checks_failed' && f?.port && f.healthPath) return { code: 'checks_failed', ...f }
    if (job.resultCode === 'capacity' && f?.needed && f.free !== undefined) return { code: 'capacity', ...f }
    return jobResult(job.state, job.resultCode, job.operation, job) + (job.resultCode === 'checks_failed' ? ' The site is unchanged.' : '')
  }

  async function save(site, { restart, ...changes }) {
    if (states[site.id]?.busy) return
    const action = site.staging ? 'stage-runtime' : 'runtime'
    const selection = { ...Object.fromEntries(Object.entries(changes).map(([key, value]) => [names[key], value])), ...(restart && { restart: true }) }
    const input = JSON.stringify(selection)
    // The same form after a lost answer repeats that request, never a new one.
    if (!open[site.id]?.ask.uncertain || open[site.id].input !== input) open[site.id] = { input, ask: reviewed(c.applicationRequest, {
      id: site.id, action, selection,
      accept: (plan) => plan.action === action && plan.domain === site.name && plan.revision === site.rev && !!plan.restarts === !!restart,
      body: (plan) => ({ ...selection, expectedRevision: plan.revision, planDigest: plan.planDigest })
    }) }
    const { ask } = open[site.id]
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    states[site.id] = { busy: true }
    let accepted = false
    try {
      const { jobId } = await ask.run(flight.signal)
      accepted = true
      delete open[site.id]
      const job = await followJob(jobId, flight.signal, (x) => x.environmentId === site.id && x.operation === action, (x) => x, () => {})
      if (flight.signal.aborted || !job) return
      if (job.state === 'succeeded') states[site.id] = { done: restart ? 'Runtime settings applied.' : site.rev ? 'Saved · applies at the next restart' : 'Saved · used by the first version' }
      else if (job.state === 'failed') states[site.id] = { error: failure(job) }
      else if (job.state === 'cancelled') states[site.id] = { error: 'Cancelled. Nothing was changed.' }
      else states[site.id] = { error: job.state === 'switched' ? 'The new settings are online. Check workers, the scheduler and cleanup before acknowledging this job.'
        : 'Keelstead could not confirm the result. Check this change in Activity before trying again.' }
      if (s.sid === site.id) await c.refresh()
    } catch (e) {
      if (flight.signal.aborted) return
      states[site.id] = { error: accepted ? 'Could not read this change. It may still be running. Check Recent activity.' : ask.uncertain ? lost : reason(e) }
      if (accepted) c.lookupFailure(e)
      else if (e.code === 'stale_plan' && s.sid === site.id) await c.refresh()
    } finally { stop() }
  }
}
