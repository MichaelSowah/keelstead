// Two-factor login and saved registry logins. A password, a code, a token and
// the authenticator key live only as long as the request or dialog that needs
// them. They never reach a URL, storage, a job or a message.
import { reactive, ref, watch } from 'vue'
import { Failure, codeWarning, refusalDetails, validID } from '../api'
import { listCredentials } from '../console'
import { jobResult, pending } from '../presentation'
import { reviewed } from '../update'
import { codeMessage, waitMessage } from '../../dashboard/access.js'
import { errors } from './refusals.js'
import { followJob, lost, sleep } from './updates.js'

const writes = { add: 'credential-add', replace: 'credential-replace', remove: 'credential-remove' }
const saved = { add: 'Credential saved.', replace: 'Credential replaced.', remove: 'Credential removed.' }
const fields = {
  registry: 'Enter the registry host without https:// or a path.',
  owner: 'Check the owner or path.',
  username: 'Enter a user name of up to 255 characters without a colon.',
  token: 'Check the token. It must be one line of up to 4 KiB.'
}
const clock = (ms) => new Date(ms).toISOString().slice(11, 19)
// The answer never arrived, so the change may have been made.
const unanswered = (e) => !e.status || e.status >= 500

export function siteAccess({ s, c, changePassword }) {
  let open, work, reading
  const dismissedAt = ref('')
  const flow = reactive({
    get enabled() { return c.twoFactor.value },
    // The server does not say when it was turned on.
    since: '',
    rows: [], loading: false, busy: false, error: '', command: '', dialog: null,
    get warning() { return !!c.warning.value && c.warning.value.lastAt !== dismissedAt.value },
    set warning(on) { dismissedAt.value = on ? '' : c.warning.value?.lastAt || '' },
    // Only a pause that belongs to the sign-in form counts down there.
    get retryAfter() { return ['throttled', 'code_used'].includes(c.refused.value) ? c.cooldown.value : 0 },
    open: show, close, submit, image, allowed: () => true, load
  })
  s.access = flow

  function forget() {
    work?.abort()
    open = work = undefined
    if (flow.dialog) for (const key of ['key', 'otpauth']) delete flow.dialog[key]
    flow.dialog = null
  }
  watch(() => s.login, (login) => {
    if (!login) return
    reading?.abort()
    forget()
    Object.assign(flow, { rows: [], error: '', command: '', loading: false })
    dismissedAt.value = ''
  }, { flush: 'sync' })

  // The words for the sign-in form, or the console's own notice.
  function signInProblem() {
    const code = c.refused.value, notice = c.notice.value
    if (!notice) return ''
    if (code === 'code_used') return c.cooldown.value ? code : ''
    if (code === 'clock_wrong') return codeMessage(code, 0, clock(Date.parse(c.serverTime.value) || Date.now()))
    if (code === 'code_required') return 'Enter the code from your authenticator too.'
    if (code === 'code_throttled') return codeWarning + (c.cooldown.value ? ' ' + waitMessage(c.cooldown.value) : '')
    if (code === 'login' && c.twoFactor.value) return code
    return notice
  }

  const tab = () => !s.login && s.area === 'server' && s.page === 'Settings' && s.tab === 'Integrations'
  watch(tab, (shown) => { if (shown) void load() }, { immediate: true })
  async function load() {
    reading?.abort()
    const flight = reading = new AbortController()
    flow.loading = !flow.rows.length
    try {
      flow.rows = await listCredentials(flight.signal)
      flow.error = flow.command = ''
    } catch (e) {
      if (flight.signal.aborted) return
      flow.command = e.details?.command || ''
      flow.error = e.code === 'upgrade_required' ? 'Upgrade the server’s inventory first: ' + flow.command : 'Could not read the credentials. ' + (e.message || '')
      c.lookupFailure(e)
    } finally {
      if (reading === flight) flow.loading = false
    }
  }

  let shown = 0
  function show(kind, row) {
    if (kind === 'password') return changePassword()
    forget()
    const turn = ++shown
    // An image names its login by id only. The form needs the whole row.
    if (kind === 'replace' && !flow.rows.some((r) => r.id === row?.id))
      return void load().then(() => { if (turn === shown && !s.login) begin(kind, row) })
    begin(kind, row)
  }
  function begin(kind, row) {
    const known = row?.id && flow.rows.find((r) => r.id === row.id)
    flow.dialog = { kind, row: known || (row ? { sites: [], ...row } : row), error: '', busy: false, done: '', seconds: 0, serverTime: '' }
    if (['add', 'replace'].includes(kind) && !flow.enabled) flow.dialog.error = 'two_factor_required'
    if (kind === 'registry') void load()
  }
  function close() {
    shown++
    forget()
  }

  // Times count on while a dialog is open.
  let offset = 0, until = 0
  watch(c.now, (now) => {
    const d = flow.dialog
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
    if (e.code === 'invalid' && fields[e.field]) return Object.assign(d, { error: fields[e.field] })
    if (e.code === 'not_found') return Object.assign(d, { error: 'This credential no longer exists. Close this window and refresh.' })
    d.error = e.status === 429 && e.delay ? waitMessage(e.delay)
      : errors[e.code] || jobText(e.code) || e.message || lost
  }
  const jobText = (code) => ['credential_exists', 'registry_unreachable'].includes(code) ? jobResult('failed', code) : ''

  async function submit(kind, input) {
    const d = flow.dialog
    if (!d || d.busy) return
    const flight = work = new AbortController()
    d.busy = true
    d.error = ''
    try {
      if (kind === 'enable') await enroll(input, flight.signal)
      else if (kind === 'verify' || kind === 'disable') await switchTwoFactor(d, kind === 'verify', input, flight.signal)
      else if (writes[kind]) await change(d, kind, input, flight.signal)
    } catch (e) {
      if (!flight.signal.aborted && flow.dialog === d) explain(d, e)
    } finally {
      d.busy = false
    }
  }

  async function enroll({ password }, signal) {
    const x = await c.twoFactorRequest('enroll', signal, { password })
    // The key belongs to an enrollment that a closed dialog no longer needs.
    signal.throwIfAborted()
    if (!/^[A-Z2-7]{16,128}$/.test(x?.key) || typeof x.address !== 'string' || !x.address.startsWith('otpauth://totp/')) throw new Failure()
    const next = { kind: 'verify', error: '', busy: false, done: '', seconds: 0, key: x.key, otpauth: x.address }
    setTime(next, refusalDetails(x).serverTime)
    flow.dialog = next
  }
  async function switchTwoFactor(d, on, { password, code }, signal) {
    try {
      await c.twoFactorRequest(on ? 'confirm' : 'off', signal, on ? { code } : { password, code })
    } catch (e) {
      if (signal.aborted || !unanswered(e)) throw e
      // Ask instead of guessing. A code works only once.
      const now = await c.readTwoFactor(signal).catch(() => null)
      if (now === null) throw { message: 'The answer was lost. Reload this page to see whether two-factor login is ' + (on ? 'on.' : 'off.') }
      if (now !== on) throw { message: 'The request did not reach the server. Try again with a new code.' }
    }
    delete d.key
    delete d.otpauth
    d.serverTime = ''
    d.done = on ? 'Two-factor login is on. Other sessions were signed out.' : 'Two-factor login is off.'
    again()
  }

  function request(kind, input) {
    const { id, registry, owner, username, token, password, code } = input
    const action = writes[kind]
    const kept = kind === 'add' ? { registry, ...(owner && { owner }), username } : { credentialId: id, ...(kind === 'replace' && { username }) }
    const selection = { ...kept, ...(kind !== 'remove' && { token }) }
    const ask = {
      id: '', action, selection, password, code, target: (plan) => plan.serverId,
      accept: (plan) => plan.action === action && validID(plan.serverId) && (kind === 'remove' || validID(plan.draftId)),
      body: (plan) => ({ ...kept, ...(plan.draftId && { draftId: plan.draftId }), expectedRevision: 0, planDigest: plan.planDigest })
    }
    return { input: JSON.stringify([action, kept]), ask: reviewed((verb, target, signal, body, key) => {
      const sent = c.applicationRequest(verb, target, signal, body, key)
      // The body is on its way. Nothing here needs the secrets again.
      if (verb === 'reauth') ask.password = ask.code = ''
      delete selection.token
      return sent
    }, ask) }
  }
  async function change(d, kind, input, signal) {
    const next = request(kind, input)
    // The same form after a lost answer repeats that request, never a new one.
    if (!open?.ask.uncertain || open.input !== next.input) open = next
    const mine = open
    let answer
    for (let tries = 0; !answer; tries++) {
      try {
        answer = await mine.ask.run(signal)
      } catch (e) {
        if (signal.aborted || !mine.ask.uncertain || tries === 2) throw signal.aborted || !mine.ask.uncertain ? e : { message: lost }
        await sleep(1000, signal)
      }
    }
    open = undefined
    const begun = Date.now()
    // The dialog may close before a long queue ends. The result still counts.
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    const done = followJob(answer.jobId, flight.signal, (job) => job.operation === writes[kind], (job) => job, (job) => {
      if (flow.dialog === d && pending(job.state) && Date.now() - begun > 20000)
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
      d.error = job.resultCode === 'credential_refused' ? job.resultCode : jobResult(job.state, job.resultCode, writes[kind])
      return
    }
    if (kind === 'remove') flow.rows = flow.rows.filter((r) => r.id !== input.id)
    d.done = saved[kind]
    void load()
    again()
  }

  // What the registry said about the image that is typed now.
  const lookups = () => [s.setup?.image, s.update?.image].filter(Boolean)
  function image(text) {
    text = (text || '').trim()
    return text && lookups().find((l) => l.about === text)?.access || null
  }
  // A new login can open an image that was refused a moment ago.
  function again() {
    for (const l of lookups()) if (l.access) l.again()
  }
  return { signInProblem }
}
