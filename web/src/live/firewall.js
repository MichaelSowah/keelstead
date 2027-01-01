// The firewall and the restart of Keelstead's own services. A change that could
// close SSH or the web waits for an answer: the server takes it back by itself,
// so this page only counts along and asks the server how it is.
import { reactive, watch } from 'vue'
import { presets } from '../../dashboard/server.js'
import { codeWarning, Failure } from '../api'
import { readServices } from '../console'
import { jobName } from '../presentation'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const verbs = { 'Turn on': 'on', 'Turn off': 'off', 'Add rule': 'add', Edit: 'edit', Remove: 'remove' }
const services = { 'Keelstead agent': 'agent', 'Keelstead API': 'api', 'File transfer': 'sftp' }
// The panels that this file connects. The others stay as they are.
export const toolPanels = ['Firewall', 'System services']
const lost = 'The answer did not arrive. The page shows how it is now.'
const messages = {
  invalid: 'Check the name, the port and the source.',
  reauth_denied: 'The password or code is not correct.',
  firewall_missing: 'UFW is not installed. Run sudo apt install ufw on the server, then refresh.',
  firewall_other: 'Another firewall is active on this server. Keelstead only works with UFW. Turn the other one off first, or keep using it.',
  firewall_broken: 'UFW does not answer as expected. Run sudo ufw status verbose on the server to see why, then refresh.',
  firewall_name: 'Use a name of up to 64 characters without an apostrophe.',
  firewall_family: 'The source and the family do not match.',
  firewall_ipv6: 'UFW leaves out IPv6 on this server. Set IPV6=yes in /etc/default/ufw first.',
  firewall_exists: 'There is already a rule for this port, protocol and source. Edit that one.',
  firewall_changed: 'This rule has changed on the server. The list shows how it is now.',
  firewall_ssh: 'The port of SSH could not be read, so nothing was changed. Run sudo sshd -T on the server to see why.',
  firewall_waiting: 'Another change waits for an answer. Choose Keep or Undo now first.',
  firewall_gone: 'This change was already kept or undone.',
  firewall_reconnect: 'Connect to the server by SSH once more first. That shows that the new rules let you in. Then choose Keep.',
  firewall_units: 'The timer that undoes a change is missing, so nothing was changed. Run keelstead doctor on the server.',
  firewall_failed: 'UFW refused the change. Run sudo ufw status verbose on the server to see the rules now.',
  tool_busy: 'Another change or restart is running. Try again in a moment.',
  service_missing: 'File transfer runs only while an account is on.',
  restart_waited: 'A job was still running after 10 minutes, so nothing was restarted.',
  restart_failed: 'The service did not start again. Run keelstead doctor on the server.'
}
const said = (e) => e.code === 'code_throttled' ? codeWarning : Object.hasOwn(messages, e.code) ? messages[e.code] : refusal(e, 'firewall')
// Without an answer, or with one from a server in trouble, only a new read
// says what happened.
const unanswered = (e) => !e.status || e.status >= 500

const text = (x) => typeof x === 'string'
const whole = (x) => Number.isSafeInteger(x) && x >= 0
export function firewallView(x) {
  if (typeof x?.enabled !== 'boolean' || !Array.isArray(x.ssh) || !x.ssh.every(whole) || !Array.isArray(x.listeners) || !Array.isArray(x.rules) ||
    !x.listeners.every((l) => text(l?.name) && text(l.port)) || x.pending && !whole(x.pending.seconds) ||
    !x.rules.every((r) => ['id', 'name', 'port', 'protocol', 'family', 'source', 'action'].every((key) => text(r?.[key])))) throw new Failure()
  return {
    firewall: x.enabled, ssh: x.ssh.join(', '), transfer: x.transfer || 0, listeners: x.listeners,
    rules: x.rules.map((r) => ({
      id: r.id, Rule: r.name, Port: r.port, Protocol: r.protocol, Family: r.family, Source: r.source, Action: r.action,
      Preset: r.protocol === 'TCP' && Object.keys(presets).find((name) => String(presets[name]) === r.port) || 'Custom',
      terminal: !!r.terminal, readOnly: !!r.readOnly
    }))
  }
}

const unread = { firewall: false, ssh: '', transfer: 0, listeners: [], rules: [] }
const times = { poll: 2000, slow: 5000, tick: 500, back: 150000, restart: 720000, again: 10000 }

export function serverTools({ s, c, read = readServices, t = times }) {
  let life = new AbortController(), timer, until = 0, over = 0, asked = 0, following = false
  const m = reactive({
    panels: toolPanels, loading: true, readError: '', ...unread, pending: null, seconds: 0, settling: false, settleError: '',
    busy: '', section: '', error: '', done: '',
    get running() {
      return (c.services.value?.running || []).map((j) => jobName({ operation: j.operation, scope: j.domain ? 'site' : 'server' }) + (j.domain && ' · ' + j.domain)).join(', ')
    },
    reset() {
      if (m.busy) return
      m.error = m.done = ''
      // Which job runs may have changed since the page was opened.
      if (s.tab === 'System services') void list().catch(() => {})
    },
    async save(section, action, data) {
      if (m.busy) return
      Object.assign(m, { busy: action, section, error: '', done: '' })
      const signal = life.signal
      try {
        const error = section === 'Services' ? await restart(data, signal) : await change(action, data, signal)
        if (signal.aborted) return
        m.error = error
        if (!error) m.done = section === 'Services' ? data.service + ' restarted.' : 'Saved.'
        return !error
      } catch (e) {
        if (!signal.aborted) m.error = said(e)
      } finally { if (!signal.aborted) m.busy = '' }
    },
    async settle(keep) {
      if (m.settling || !m.pending) return
      Object.assign(m, { settling: true, settleError: '' })
      const signal = life.signal
      try {
        const x = await finished(await c.toolRequest('firewall/settle', signal, { keep }), signal)
        if (!signal.aborted && x?.failed) m.settleError = messages[x.failed] || messages.firewall_failed
      } catch (e) {
        if (signal.aborted) return
        const x = await load(signal)
        if (!signal.aborted && m.pending) m.settleError = unanswered(e) ? x ? 'The answer did not arrive. Try again.' : 'The server does not answer. It undoes the change by itself.' : said(e)
      } finally { if (!signal.aborted) m.settling = false }
    }
  })
  s.tools = m

  function show(x) {
    // The list is empty while a change is still being made, so it stays.
    if (x.busy) return
    Object.assign(m, firewallView(x), { loading: false, readError: x.problem ? messages[x.problem] || messages.firewall_broken : '' })
    clearInterval(timer)
    if (!x.pending) { over = 0; return Object.assign(m, { pending: null, seconds: 0, settleError: '' }) }
    until = Date.now() + x.pending.seconds * 1000
    over = x.pending.seconds ? 0 : over || Date.now()
    m.pending ||= {}
    const count = () => { m.seconds = Math.max(0, Math.ceil((until - Date.now()) / 1000)) }
    count()
    timer = setInterval(count, t.tick)
    void follow()
  }
  async function load(signal = life.signal) {
    asked = Date.now()
    try {
      return await finished(await c.toolRequest('firewall', signal), signal)
    } catch (e) {
      if (signal.aborted || !m.loading) return
      Object.assign(m, { loading: false, readError: e.code === 'forbidden' ? 'Only an administrator can see the firewall.' : 'Could not read the firewall. Refresh to try again.' })
    }
  }
  // Somebody else may answer, and the server does so at the end of the time.
  // Who only watches the bar sees that too. An abandoned page stops asking later.
  async function follow() {
    if (following) return
    following = true
    const signal = life.signal
    while (!signal.aborted && m.pending) {
      await sleep(m.seconds ? Math.min(t.slow, Math.max(t.poll, m.seconds * 1000)) : t.poll, signal)
      if (!m.seconds) over ||= Date.now()
      if (!signal.aborted && m.pending && !m.settling && !(c.idle() && over && Date.now() - over > t.back)) await load(signal)
    }
    if (!signal.aborted) following = false
  }
  // UFW can need longer than one request may take.
  async function finished(x, signal) {
    for (const end = Date.now() + t.back; x?.busy && !signal.aborted && Date.now() < end;) {
      await sleep(t.poll, signal)
      x = await c.toolRequest('firewall', signal).catch(() => x)
    }
    if (!signal.aborted && x) show(x)
    return x
  }

  async function change(action, { rule, allowed, password, code }, signal) {
    const verb = verbs[action]
    const body = { action: verb, password, ...(code && { code: code.replaceAll(' ', '') }),
      ...(verb === 'on' && { allowed: allowed || [] }), ...(['edit', 'remove'].includes(verb) && { id: rule.id }),
      ...(['add', 'edit'].includes(verb) && { rule: { name: rule.Rule, port: rule.Port, protocol: rule.Protocol, family: rule.Family, source: rule.Source, action: rule.Action } }) }
    let x
    try {
      x = await finished(await c.toolRequest('firewall', signal, body), signal)
    } catch (e) {
      if (signal.aborted) return
      if (!unanswered(e)) {
        if (['firewall_changed', 'firewall_waiting', 'firewall_exists'].includes(e.code)) await load(signal)
        return said(e)
      }
      // The new rules may have cut this connection. Then the server undoes them.
      x = await finished({ busy: true }, signal)
      if (!x?.pending) return lost
    }
    return x?.busy ? lost : x?.failed ? messages[x.failed] || messages.firewall_failed : ''
  }

  async function list(signal = life.signal) {
    const x = await read(signal)
    if (!signal.aborted) c.services.value = x
    return x
  }
  // The server answers first and restarts then. It is back when it says that no
  // restart is running any more.
  async function restart({ service, code }, signal) {
    try {
      await c.toolRequest('services/restart', signal, { service: services[service], ...(code && { code: code.replaceAll(' ', '') }) })
    } catch (e) {
      if (signal.aborted || !unanswered(e)) return said(e)
      if (!(await list(signal).catch(() => null))?.restarting) return 'The answer did not arrive. Try again.'
    }
    for (const end = Date.now() + t.restart; !signal.aborted && Date.now() < end;) {
      await sleep(t.poll, signal)
      if (signal.aborted) return
      try {
        const x = await list(signal)
        if (!x.restarting) return x.restartFailed ? messages[x.restartFailed] || messages.restart_failed : ''
      } catch (e) {
        if (signal.aborted) return
        if (e.status === 401) { c.lookupFailure(e); return said(e) }
      }
    }
    return 'The server does not answer again. Run keelstead doctor on the server.'
  }

  watch(() => s.login, (login) => {
    if (!login) return void load()
    life.abort()
    life = new AbortController()
    clearInterval(timer)
    following = false
    Object.assign(m, unread, { loading: true, readError: '', pending: null, seconds: 0, settling: false, settleError: '', busy: '', section: '', error: '', done: '' })
  }, { immediate: true, flush: 'sync' })
  // The bar is on every page, also when somebody else made the change.
  watch(() => [s.area, s.page, s.tab, s.sid], () => {
    if (!s.login && !m.busy && !m.settling && (s.tab === 'Firewall' || Date.now() - asked >= t.again)) void load()
  })
  return m
}
