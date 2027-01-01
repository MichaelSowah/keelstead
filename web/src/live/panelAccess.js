// The public address of the dashboard. Turning it on takes longer than one request,
// so the server goes on by itself and this page asks how far it is. It may also be
// open at the address that is being turned off.
import { reactive, ref, watch } from 'vue'
import { codeWarning, Failure } from '../api'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const steps = { points: 'Domain points here', certificate: 'Certificate', answers: 'Address answers' }
const lost = 'The answer did not arrive. The page shows how it is now.'
const gone = 'This address is off now. Open the dashboard through the tunnel.'
const messages = {
  invalid: 'Check what you entered.',
  reauth_denied: 'The password or code is not correct.',
  domain_taken: 'A site on this server uses this domain. Choose another one.',
  dns_missing: 'The domain has no DNS record yet. Add one that points to this server, wait a few minutes and try again.',
  dns_elsewhere: 'The domain points to another server. Change its DNS record, wait a few minutes and try again.',
  dns_unavailable: 'The server could not look up the domain. Try again in a moment.',
  certificate_failed: 'No certificate could be made. Check that ports 80 and 443 are open from the internet, then try again.',
  panel_silent: 'The address did not answer from this server. Nothing was turned on. Try again in a moment.',
  panel_busy: 'The address is being turned on or off right now. Try again in a moment.',
  panel_on: 'The public address is on already.',
  panel_off: 'The public address is off already.',
  panel_password_short: 'The password for basic authentication needs 12 to 72 characters.',
  panel_password_missing: 'Enter a password for basic authentication.',
  panel_network: 'Your address is not in the allowed networks. Open the dashboard through the tunnel.',
  busy: 'Another change is running. Try again when it finishes.',
  unavailable: 'The server could not finish this. Run keelstead doctor on the server.'
}
const said = (e) => e.code === 'code_throttled' ? codeWarning : Object.hasOwn(messages, e.code) ? messages[e.code] : refusal(e, 'panel')
const reason = (code) => messages[code] || messages.unavailable
// Without an answer, or with one from a server in trouble, only a new read says
// what happened.
const unanswered = (e) => !e.status || e.status >= 500

const text = (x) => typeof x === 'string'
export function panelView(x) {
  const w = x?.work
  if (typeof x?.on !== 'boolean' || typeof x.basic !== 'boolean' || typeof x.previews !== 'boolean' || !text(x.domain) || !text(x.user) ||
    !Array.isArray(x.networks) || !x.networks.every(text) || ![15, 30, 60].includes(x.idleMinutes) ||
    w && (typeof w.running !== 'boolean' || typeof w.on !== 'boolean' || !text(w.domain))) throw new Failure()
  return {
    // A name that did not work stays in the field.
    on: x.on, domain: x.domain || w?.domain || '', expires: x.expiresAt || '', wildcard: x.previews,
    basic: x.basic, user: x.user, networks: x.networks, myAddress: x.myAddress || '', timeout: x.idleMinutes
  }
}

const unread = { on: false, domain: '', expires: '', wildcard: false, basic: false, user: '', networks: [], myAddress: '', timeout: 30 }
const idle = { busy: false, section: '', step: '', error: '', done: '' }
const times = { poll: 1500, work: 420000, again: 10000 }

// This browser remembers that nobody wants the suggestion.
const later = 'keelstead:panel-domain-later'
const storage = () => { try { return globalThis.localStorage } catch { return undefined } }

// place is the address that this page was opened at.
export function panelAccess({ s, c, t = times, place = globalThis.location, store = storage() }) {
  let life = new AbortController(), asked = 0
  const dismissed = ref(false)
  try { dismissed.value = !!store?.getItem(later) } catch { /* It is suggested again. */ }
  // In the tunnel the name says nothing about the server.
  const outside = () => !!place && place.port !== '9443' && m.on && place.hostname === m.domain
  const m = reactive({
    loading: true, readError: '', ...unread, ...idle,
    get command() {
      const port = s.tools?.ssh?.split(', ')[0], known = s.settings?.Hostname
      const name = m.on && m.domain || (/^[\w.-]+$/.test(known || '') ? known : 'server.example')
      return 'ssh -N -L 9443:127.0.0.1:9443 ' + (port && port !== '22' ? '-p ' + port + ' ' : '') + 'operator@' + name
    },
    get suggest() { return !!s.rights?.server && !dismissed.value && !m.loading && !m.readError && !m.on && !m.busy },
    dismiss() {
      dismissed.value = true
      try { store?.setItem(later, '1') } catch { /* It is suggested again next time. */ }
    },
    async save(action, fields) {
      if (m.busy || m.loading) return
      Object.assign(m, idle, { busy: true, section: action })
      const signal = life.signal, here = outside()
      try {
        await (action === 'Save' ? protect(fields, signal) : turn(action === 'Turn on', fields, here, signal))
      } catch (e) {
        if (!signal.aborted) m.error = said(e)
      } finally { if (!signal.aborted) m.busy = false }
    }
  })
  s.panelAccess = m
  s.endPanelStep = () => { s.panelStep = false }

  const proof = ({ password, code }) => ({ ...(password && { password }), ...(code && { code: code.replaceAll(' ', '') }) })
  const show = (x) => { Object.assign(m, panelView(x), { loading: false, readError: '' }); return x }
  const ask = async (signal) => { asked = Date.now(); return c.toolRequest('panel', signal) }

  async function protect(fields, signal) {
    const { basic, user, basicPassword, networks, timeout } = fields
    const body = { basic, networks, timeout, ...(basic && { user, ...(basicPassword && { basicPassword }) }), ...proof(fields) }
    let x
    try {
      x = show(await c.toolRequest('panel/save', signal, body))
    } catch (e) {
      if (signal.aborted || !unanswered(e)) throw e
      await ask(signal).then(show).catch(() => {})
      if (!signal.aborted) m.error = lost
      return
    }
    m.done = x.shutOut ? 'Saved. Your address ' + x.myAddress + ' is not in these networks, so you need the tunnel from now on.' : 'Saved.'
  }

  async function turn(on, fields, here, signal) {
    let x
    try {
      x = await c.toolRequest(on ? 'panel/on' : 'panel/off', signal, { ...(on && { domain: fields.domain }), ...proof(fields) })
    } catch (e) {
      if (signal.aborted || !unanswered(e)) throw e
    }
    await follow(on, here, signal, x)
  }

  // Asks until the work ends. The server may have restarted in between, and then it
  // knows only how the address is now.
  async function follow(on, here, signal, x) {
    for (const end = Date.now() + t.work; !signal.aborted; ) {
      if (x) {
        show(x)
        if (x.work?.running) m.step = on && steps[x.work.step] || ''
        else return finish(on, x)
      }
      if (Date.now() > end) { m.error = lost; return }
      await sleep(t.poll, signal)
      if (signal.aborted) return
      try {
        x = await ask(signal)
      } catch (e) {
        if (signal.aborted) return
        // The address of this page is gone, and its session with it.
        if (!on && here) { Object.assign(m, { on: false, error: gone }); return }
        if (!unanswered(e)) throw e
        x = null
      }
    }
  }
  function finish(on, x) {
    const w = x.work
    if (x.on === on && !w?.problem) return Object.assign(m, { step: '', done: 'Saved.' })
    m.step = on && steps[w?.step] || ''
    m.error = (m.step && m.step + ' · ') + (w?.problem ? reason(w.problem) : lost)
  }

  async function load() {
    const signal = life.signal
    try {
      const first = m.loading, x = show(await ask(signal))
      if (m.busy) return
      if (x.upgradeCommand) m.readError = 'Upgrade the server’s inventory first: ' + x.upgradeCommand
      // Somebody else turns it on or off, or did so while this page was closed.
      if (x.work?.running) {
        const { on } = x.work
        Object.assign(m, idle, { busy: true, section: on ? 'Turn on' : 'Turn off' })
        try { await follow(on, outside(), signal, x) } finally { if (!signal.aborted) m.busy = false }
      } else if (first && x.work?.problem && x.on !== x.work.on) finish(x.work.on, x)
    } catch (e) {
      if (signal.aborted || !m.loading) return
      Object.assign(m, { loading: false, readError: ['role', 'forbidden'].includes(e.code) ? 'Only an administrator can see this page.' : 'Could not read the panel access. Refresh to try again.' })
    }
  }

  watch(() => s.login, (login) => {
    if (!login) return
    life.abort()
    life = new AbortController()
    asked = 0
    Object.assign(m, unread, idle, { loading: true, readError: '' })
  }, { flush: 'sync' })
  // The page itself, the step after the first account and the overview with its suggestion.
  const needed = () => !s.login && (s.panelStep || s.area === 'server' && (s.tab === 'Panel access' || s.page === 'Overview' && !!s.rights?.server && !dismissed.value))
  watch(() => [s.login, s.area, s.tab, s.page, s.panelStep, s.rights?.server], () => {
    if (!needed() || m.busy) return
    Object.assign(m, { section: '', step: '', error: '', done: '' })
    if (m.loading || m.readError || Date.now() - asked >= t.again) void load()
  }, { immediate: true })
  // This server cannot do it yet, or did not say.
  watch(() => s.panelStep && m.readError, (no) => { if (no) s.endPanelStep() })
  return m
}
