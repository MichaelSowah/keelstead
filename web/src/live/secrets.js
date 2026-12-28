// What the dialogs for saved logins, tokens and access secrets share: one
// request behind the password and a code, and the words for a refusal. A token,
// password or code lives only as long as the request that needs it.
import { watch } from 'vue'
import { codeWarning, validID } from '../api'
import { jobResult, pending } from '../presentation'
import { reviewed } from '../update'
import { waitMessage } from '../../dashboard/access.js'
import { errors } from './refusals.js'
import { followJob, lost, sleep } from './updates.js'

export const clock = (ms) => new Date(ms).toISOString().slice(11, 19)

// dialog returns the open one. texts are its own sentences by field or code.
// shown are codes that its component words itself.
export function secretDialog({ c, s, dialog, texts, errors: shown = [] }) {
  let open
  // Times count on while a dialog is open.
  let offset = 0, until = 0
  watch(c.now, (now) => {
    const d = dialog()
    if (!d) return
    if (d.serverTime) d.serverTime = clock(now + offset)
    if (d.error === 'code_used') {
      d.seconds = Math.max(0, Math.ceil((until - now) / 1000))
      if (!d.seconds) d.error = ''
    }
  })
  const setTime = (d, text) => {
    offset = (Date.parse(text) || Date.now()) - Date.now()
    d.serverTime = clock(Date.now() + offset)
  }

  function explain(d, e) {
    const details = e.details || {}
    if (e.code === 'invalid' && Object.hasOwn(texts, e.field)) return Object.assign(d, { error: texts[e.field] })
    if (Object.hasOwn(texts, e.code)) return Object.assign(d, { error: texts[e.code] })
    if (e.code === 'credentials_stored') return Object.assign(d, { error: e.code, names: details.credentials || [] })
    if (e.code === 'upgrade_required') return Object.assign(d, { error: details.command ? e.code : errors.upgrade_required, command: details.command })
    if (e.code === 'two_factor_required') return Object.assign(d, { error: e.code })
    if (e.code === 'reauth_denied') return Object.assign(d, { error: 'login' })
    if (e.code === 'code_used') {
      until = Date.now() + (e.delay || 30) * 1000
      return Object.assign(d, { error: e.code, seconds: e.delay || 30 })
    }
    if (e.code === 'clock_wrong') {
      setTime(d, details.serverTime)
      return Object.assign(d, { error: e.code })
    }
    if (e.code === 'code_wrong') return Object.assign(d, { error: 'The code is not correct. Wait for the next one and enter it.' })
    if (e.code === 'code_required') return Object.assign(d, { error: 'Enter the code from your authenticator too.' })
    if (e.code === 'enrollment_expired') return Object.assign(d, { error: 'This key expired. Close this window and turn on two-factor login again.' })
    if (e.code === 'two_factor_on') return Object.assign(d, { error: 'Two-factor login is already on. Reload this page.' })
    if (e.code === 'two_factor_off') return Object.assign(d, { error: 'Two-factor login is already off. Reload this page.' })
    if (e.code === 'code_throttled') return Object.assign(d, { error: codeWarning + (e.delay ? ' ' + waitMessage(e.delay) : '') })
    d.error = e.status === 429 && e.delay ? waitMessage(e.delay)
      : errors[e.code] || jobText(e.code) || e.message || lost
  }
  const jobText = (code) => ['credential_exists', 'registry_unreachable'].includes(code) ? jobResult('failed', code) : ''

  function request({ action, kept, token, password, code }) {
    const selection = { ...kept, ...(token && { token }) }
    const ask = {
      id: '', action, selection, password, code, target: (plan) => plan.serverId,
      accept: (plan) => plan.action === action && validID(plan.serverId) && (action.endsWith('-remove') || validID(plan.draftId)),
      body: (plan) => ({ ...kept, ...(plan.draftId && { draftId: plan.draftId }), expectedRevision: 0, planDigest: plan.planDigest })
    }
    const forget = () => {
      ask.password = ask.code = ''
      delete selection.token
    }
    return { input: JSON.stringify([action, kept]), forget, ask: reviewed((verb, target, signal, body, key) => {
      const sent = c.applicationRequest(verb, target, signal, body, key)
      // The body is on its way. Nothing here needs the secrets again.
      if (verb === 'reauth') ask.password = ask.code = ''
      delete selection.token
      return sent
    }, ask) }
  }
  // Tells whether the server saved it. Otherwise the dialog says why not.
  async function change(d, what, signal) {
    const next = request(what)
    // The same form after a lost answer repeats that request, never a new one.
    if (!open?.ask.uncertain || open.input !== next.input) open = next
    const mine = open
    let answer
    for (let tries = 0; !answer; tries++) {
      try {
        answer = await mine.ask.run(signal)
      } catch (e) {
        if (signal.aborted || !mine.ask.uncertain || tries === 2) {
          // To send the same request again needs none of them.
          mine.forget()
          throw signal.aborted || !mine.ask.uncertain ? e : { message: lost }
        }
        await sleep(1000, signal)
      }
    }
    open = undefined
    const begun = Date.now()
    // The dialog may close before a long queue ends. The result still counts.
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    const done = followJob(answer.jobId, flight.signal, (job) => job.operation === what.action, (job) => job, (job) => {
      if (dialog() === d && pending(job.state) && Date.now() - begun > 20000)
        Object.assign(d, { busy: false, done: 'The server accepted this change. It is still waiting or running. Follow it in Activity.' })
    }).finally(stop)
    let job
    try {
      job = await done
    } catch {
      throw { message: 'Could not read this change. It may still be running. Check it in Activity.' }
    }
    if (flight.signal.aborted || !job) return
    if (job.state !== 'succeeded') {
      if (job.state !== 'failed') throw { message: job.state === 'cancelled' ? 'Cancelled. Nothing was changed.' : 'Keelstead could not confirm the result. Check this change in Activity.' }
      d.error = shown.includes(job.resultCode) ? job.resultCode : Object.hasOwn(texts, job.resultCode) ? texts[job.resultCode] : jobResult(job.state, job.resultCode, what.action)
      return false
    }
    return true
  }
  return { change, explain, setTime, forget: () => (open = undefined) }
}
