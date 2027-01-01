// Two-factor login and saved registry logins. A password, a code, a token and
// the authenticator key live only as long as the request or dialog that needs
// them. They never reach a URL, storage, a job or a message.
import { reactive, ref, watch } from 'vue'
import { Failure, codeWarning, refusalDetails } from '../api'
import { listCredentials } from '../console'
import { may } from '../rights'
import { codeMessage, waitMessage } from '../../dashboard/access.js'
import { entryProblem } from './accounts.js'
import { clock, secretDialog } from './secrets.js'

const writes = { add: 'credential-add', replace: 'credential-replace', remove: 'credential-remove' }
const saved = { add: 'Credential saved.', replace: 'Credential replaced.', remove: 'Credential removed.' }
const fields = {
  registry: 'Enter the registry host without https:// or a path.',
  owner: 'Check the owner or path.',
  username: 'Enter a user name of up to 255 characters without a colon.',
  token: 'Check the token. It must be one line of up to 4 KiB.'
}
// The answer never arrived, so the change may have been made.
const unanswered = (e) => !e.status || e.status >= 500

export function siteAccess({ s, c, changePassword }) {
  let work, reading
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
    work = undefined
    drop()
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
    const entry = (c.firstAccount.value || code.startsWith('setup_')) && entryProblem(code, c.refusedField.value)
    if (entry) return entry
    if (code === 'code_used') return c.cooldown.value ? code : ''
    if (code === 'clock_wrong') return codeMessage(code, 0, clock(Date.parse(c.serverTime.value) || Date.now()))
    // The page asks for the code by itself.
    if (code === 'code_required') return ''
    if (code === 'code_throttled') return codeWarning + (c.cooldown.value ? ' ' + waitMessage(c.cooldown.value) : '')
    if (code === 'login' && (c.twoFactor.value || c.emailLogin.value)) return code
    return notice
  }

  const tab = () => !s.login && s.area === 'server' && s.page === 'Settings' && s.tab === 'Integrations'
  watch(tab, (shown) => { if (shown) void load() }, { immediate: true })
  async function load() {
    if (!may('server.manage')) return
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
    // Turning it off says whether tokens are saved.
    if (['registry', 'disable'].includes(kind)) void load()
    if (kind === 'disable') void s.projects?.load()
  }
  function close() {
    shown++
    forget()
  }

  async function submit(kind, input) {
    const d = flow.dialog
    if (!d || d.busy) return
    const flight = work = new AbortController()
    d.busy = true
    d.error = ''
    try {
      if (kind === 'enable') await enroll(input, flight.signal)
      else if (kind === 'verify' || kind === 'disable') await switchTwoFactor(d, kind === 'verify', input, flight.signal)
      else if (writes[kind]) await write(d, kind, input, flight.signal)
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

  const texts = { ...fields, not_found: 'This credential no longer exists. Close this window and refresh.' }
  const { change, explain, setTime, forget: drop } = secretDialog({ c, s, dialog: () => flow.dialog, texts, errors: ['credential_refused'] })
  async function write(d, kind, { id, registry, owner, username, token, password, code }, signal) {
    const kept = kind === 'add' ? { registry, ...(owner && { owner }), username } : { credentialId: id, ...(kind === 'replace' && { username }) }
    if (!await change(d, { action: writes[kind], kept, token: kind === 'remove' ? undefined : token, password, code }, signal)) return
    if (kind === 'remove') flow.rows = flow.rows.filter((r) => r.id !== id)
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
