// The parts of a site that v0.4.4 connects: domains, routing, commands, cron
// jobs and workers. Each part keeps its own state while the site is read again.
import { reactive, watch } from 'vue'
import { request } from '../api'
import { jobResult } from '../presentation'
import { reviewed } from '../update'
import { refusal } from './refusals.js'
import { siteDomains } from './domains.js'
import { siteRouting } from './routing.js'
import { followJob, lost } from './updates.js'

const states = reactive({})
// A read of the site replaces its record. The state of its forms must stay.
export const keepOps = (site) => Object.defineProperty(site, 'ops', {
  configurable: true, enumerable: false, get() { return states[site.id] }
})

export function siteOps({ s, c, curr }) {
  const open = {}
  const gone = new Set()
  // One change of one part. It is reviewed, sent once and followed here. The
  // same form after a lost answer repeats that request, never a new one.
  async function change(site, state, { action, selection = {}, password = '', accept = () => true, body = () => ({}), done, failed, waits = done, send = c.applicationRequest }) {
    if (state.busy) return
    const name = site.id + '/' + action
    const input = JSON.stringify(selection)
    if (!open[name]?.ask.uncertain || open[name].input !== input) {
      const asked = { id: site.id, action, selection, password,
        accept: (plan) => plan.action === action && plan.domain === site.name && plan.revision === site.rev && accept(plan),
        body: (plan) => ({ ...selection, ...body(plan), expectedRevision: plan.revision, planDigest: plan.planDigest }) }
      open[name] = { input, asked, ask: reviewed(send, asked) }
    }
    const { ask, asked } = open[name]
    const flight = new AbortController()
    gone.add(flight)
    Object.assign(state, { busy: true, error: '', done: '' })
    let accepted = false
    const fail = (code, text) => { state.error = failed ? failed(code, text) : text }
    try {
      const { jobId } = await ask.run(flight.signal)
      accepted = true
      delete open[name]
      const began = Date.now()
      const job = await followJob(jobId, flight.signal, (x) => x.environmentId === site.id && x.operation === action, (x) => x, (x) => {
        // Another change of the site can take minutes. Nobody has to wait here.
        if (!['queued', 'waiting'].includes(x.state) || Date.now() - began < 10000 || !state.busy) return
        Object.assign(state, { busy: false, done: 'Accepted. It starts after the current change. See Recent activity.' })
      })
      if (flight.signal.aborted || !job) return
      state.done = ''
      if (job.state === 'succeeded') state.done = waits
      else if (job.state === 'failed') fail(job.resultCode, jobResult('failed', job.resultCode, action, job))
      else if (job.state === 'cancelled') fail('cancelled', 'Cancelled. Nothing was changed.')
      else fail('review', 'Keelstead could not confirm the result. Check this change in Activity before trying again.')
      if (s.sid === site.id) await c.refresh()
      return job.state === 'succeeded'
    } catch (e) {
      if (flight.signal.aborted) return
      if (accepted) { fail('unread', 'Could not read this change. It may still be running. Check Recent activity.'); c.lookupFailure(e) }
      else if (ask.uncertain) fail('lost', lost)
      else {
        fail(e.code, e.code === 'review_required' ? 'This change needs the operator password. Try again.' : refusal(e, action), e)
        if (e.code === 'stale_plan' && s.sid === site.id) await c.refresh()
      }
    } finally {
      // Only the password check needed it, and that has happened or never will.
      asked.password = ''
      gone.delete(flight)
      if (!flight.signal.aborted) state.busy = false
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
      const x = await request('environments/' + site.id + '/' + path, flight.signal)
      return flight.signal.aborted ? undefined : x
    } catch (e) {
      if (flight.signal.aborted) return
      c.lookupFailure(e)
      throw e
    } finally { gone.delete(flight) }
  }
  const tools = { s, c, curr, change, read }
  const parts = { domains: siteDomains(tools), routing: siteRouting(tools) }

  watch(() => s.login, (login) => {
    if (!login) return
    for (const flight of gone) flight.abort()
    gone.clear()
    for (const kept of [open, states, reads]) for (const id of Object.keys(kept)) delete kept[id]
  }, { flush: 'sync' })
  // The parts of the open site exist from the start, and say that they load.
  watch(() => [s.login, curr.value?.id], () => {
    const site = curr.value
    if (s.login || !site || states[site.id]) return
    states[site.id] = Object.fromEntries(Object.entries(parts).flatMap(([name, part]) => {
      const model = part.create(site)
      return model ? [[name, model]] : []
    }))
  }, { immediate: true, flush: 'sync' })
  // What the server says about the site itself, again after each read.
  watch(() => [s.login, curr.value], () => {
    const site = curr.value
    if (s.login || !site?.detailLoaded || !states[site.id] || c.site.value?.id !== site.id) return
    for (const [name, part] of Object.entries(parts)) if (states[site.id][name]) part.follow?.(site, states[site.id][name])
  }, { immediate: true, flush: 'sync' })
  // Each page reads what it shows when it opens.
  watch([() => s.login, () => s.area, () => s.page, () => s.sid, () => curr.value?.detailLoaded], () => {
    const site = curr.value
    if (s.login || !site?.detailLoaded || s.sid !== site.id) return
    for (const [name, part] of Object.entries(parts))
      if (states[site.id]?.[name] && part.on?.(s.area, s.page)) void part.load(site, states[site.id][name])
  }, { immediate: true })
}
