// Email, Slack, the alerts, and how often each site is asked whether it is up.
// An API key, a password and a webhook live only in the request that carries them.
import { reactive, watch } from 'vue'
import { Failure, request, validID } from '../api'
import { upgradeNote } from '../siteMessages'
import { events, intervals, metrics, services } from '../../dashboard/alerts.js'
import { refusal } from './refusals.js'

const needs = 40
const pause = 1500, patience = 40000
const unread = 'Could not read this. Refresh to try again.'
const lost = 'The answer did not arrive. This page shows how it is now.'
const serviceCodes = ['brevo', 'resend', 'postmark', 'smtp']
const eventCodes = ['backup', 'copy', 'site', 'deployment', 'certificate', 'service', 'disk', 'account', 'passwords']
const metricCodes = ['cpu', 'memory', 'disk', 'load']
const minutes = [1, 5, 15, 0]
const label = (code) => code === 'slack' ? 'Slack' : services[serviceCodes.indexOf(code)]
const spoken = (code) => code === 'smtp' ? 'The mail server' : label(code)

const problems = {
  key_refused: (n) => n === 'Slack' ? 'Slack does not know this webhook address. Make a new one there.' : n === 'The mail server' ? 'The mail server refused the user or password.' : n + ' refused the API key.',
  sender_refused: (n) => n + ' refused the From address. Confirm it there first.',
  address_refused: (n) => n + ' does not accept the IP address of this server. Allow it there first.',
  message_refused: (n) => n + ' did not accept the message. Check your account there.',
  service_busy: (n) => n + ' accepts no more messages at the moment. Check its limits.',
  no_encryption: (n) => n + ' offers no encryption, so nothing was sent. Use another port or server.',
  certificate_wrong: (n) => n + ' has no valid certificate for its name. Check the server name.',
  no_login: (n) => n + ' offers no login with a password. Use another port or server.',
  unreachable: (n) => n + ' did not answer. Check its address and the connection of this server.',
  not_saved: (n) => n + ' accepted the message, but the address was not saved. Try again.'
}
export const problemText = (code, service) => (problems[code] || ((n) => n + ' could not be used. Try again.'))(spoken(service))

const fields = {
  from: 'Enter the From address as name@example.com.', server: 'Enter the name or address of the mail server.', user: 'Check the user.', port: 'Choose another port.',
  secret: 'Check the key, password or webhook address. A webhook starts with https://hooks.slack.com/.',
  threshold: 'Enter a threshold above 0, and at most 100 for a percentage.'
}
const refusals = {
  reauth_denied: 'The password or code is not correct.', message_untested: 'This test is no longer valid. Send a new one.', no_message_service: 'Nothing is connected any more.',
  alert_limit: 'A server can have 32 alerts. Remove one first.', busy: 'Another test message is on its way. Try again in a moment.', not_found: 'This alert or site does not exist any more.',
  upgrade_needed: 'Upgrade the server’s inventory first. Refresh to see the command.'
}
const explain = (e) => refusals[e.code] || e.code === 'invalid' && fields[e.field] || (e.status && e.status < 500 ? refusal(e, 'notifications') : lost)

const number = (x) => typeof x === 'number' && Number.isFinite(x)
const time = (x) => typeof x === 'string' && !Number.isNaN(Date.parse(x))
const shown = (x) => String(Math.round(x * 10) / 10)

export function messagesView(x) {
  if (x?.upgradeCommand) return { readError: upgradeNote(x.upgradeCommand, needs) }
  const good = x && (x.email === null || label(x.email?.service) && typeof x.email.from === 'string') && typeof x.slack === 'boolean' && Array.isArray(x.muted) && x.now &&
    Array.isArray(x.alerts) && x.alerts.every((a) => validID(a?.id) && metricCodes.includes(a.metric) && number(a.threshold) && (a.last === undefined || time(a.last))) &&
    (!x.failure || label(x.failure.service) && time(x.failure.time)) && (!x.test || validID(x.test.id) && ['sending', 'accepted', 'refused'].includes(x.test.state))
  if (!good) throw new Failure()
  return {
    readError: '', slack: x.slack,
    email: x.email && { service: label(x.email.service), from: x.email.from, server: x.email.server || '', port: x.email.port || 0, user: x.email.user || '' },
    events: Object.fromEntries(events.map((name, i) => [name, !x.muted.includes(eventCodes[i])])),
    failure: x.failure ? { reason: problemText(x.failure.problem, x.failure.service), time: Date.parse(x.failure.time) } : null,
    now: Object.fromEntries(metrics.map((name, i) => { const v = x.now[metricCodes[i]]; return [name, number(v) ? shown(v) + (metricCodes[i] === 'load' ? '' : '%') : '—'] })),
    rules: x.alerts.map((a) => ({
      id: a.id, Metric: metrics[metricCodes.indexOf(a.metric)], Threshold: a.threshold, Status: a.enabled ? 'Enabled' : 'Disabled',
      Destination: a.email && a.slack ? 'Email and Slack' : a.email ? 'Email' : a.slack ? 'Slack' : '', ...(a.last && { last: Date.parse(a.last) })
    }))
  }
}

// What each form sends. Nothing is kept of it here.
function ask(model, section, action, data) {
  const code = data.code?.replaceAll(' ', '')
  const sure = { ...(data.password !== undefined && { password: data.password }), ...(code && { code }) }
  if (section === 'Email') {
    if (action === 'Send test') {
      const smtp = data.service === services[3]
      return ['messages/email/test', { service: serviceCodes[services.indexOf(data.service)], from: data.from?.trim(), secret: smtp ? data.smtpPassword : data.key,
        ...(smtp && { server: data.server?.trim(), port: Number(data.port), user: data.user }) }]
    }
    return action === 'Save' ? ['messages/email/save', { test: model.test.id, ...sure }] : ['messages/email/remove', sure]
  }
  if (section === 'Slack') return action === 'Connect' ? ['messages/slack/connect', { secret: data.webhook?.trim(), ...sure }]
    : action === 'Disconnect' ? ['messages/slack/remove', sure] : ['messages/slack/test', {}]
  if (section === 'Alerts') {
    const r = data.rule
    return action === 'Remove' ? ['alerts/remove', { id: r.id, ...sure }] : ['alerts/save', {
      ...(r.id && { id: r.id }), metric: metricCodes[metrics.indexOf(r.Metric)], threshold: Number(r.Threshold),
      email: r.Destination.startsWith('Email'), slack: r.Destination.endsWith('Slack'), enabled: r.Status === 'Enabled', ...sure }]
  }
  if (section === 'What to report') return ['alerts/event', { event: eventCodes[events.indexOf(data.name)], on: data.value }]
  return ['check', { minutes: minutes[intervals.indexOf(data.value)] }]
}

export function siteNotifications({ s, c, curr, wait = (ms) => new Promise((done) => setTimeout(done, ms)) }) {
  let flight
  // Each refresh makes a new object of a site, so its interval is kept here.
  const known = new Map()
  const show = (id, value) => {
    known.set(id, value)
    if (curr.value?.id === id) curr.value.checkInterval = value
  }
  const create = () => reactive({
    loading: true, readError: '', email: null, slack: false, test: null, events: {}, rules: [], now: {}, failure: null, section: '', busy: '', error: '', done: '',
    reset() { this.error = this.done = this.section = '' },
    async save(section, action, data = {}) {
      if (this.busy || section === 'Email' && action === 'Save' && !this.test) return false
      this.reset()
      Object.assign(this, { busy: action, section })
      const site = section === 'Check that it is up' ? data.site : null
      const [path, body] = ask(this, section, action, data)
      const sent = path === 'messages/email/test' ? { service: data.service, from: body.from, ...(body.server && { server: body.server, port: body.port, user: body.user }) } : null
      const value = data.value
      data = null
      const still = new AbortController()
      try {
        let x = await c.applicationRequest(path, site?.id || '', still.signal, body)
        if (s.login) return false
        if (site) {
          if (!minutes.includes(x?.minutes)) throw new Failure()
          show(site.id, value)
          this.done = 'Saved.'
          return true
        }
        const tested = ['messages/email/test', 'messages/slack/connect', 'messages/slack/test'].includes(path)
        if (tested) x = await settled(x)
        if (!x || s.login) return false
        // Another page of this model can have started a read meanwhile. This is newer.
        flight?.abort()
        Object.assign(this, messagesView(x), { loading: false })
        if (!tested) {
          this.test = null
          this.done = 'Saved.'
          return true
        }
        const service = sent ? sent.service : 'Slack'
        if (x.test?.state !== 'accepted') {
          this.error = x.test?.state === 'refused' ? problemText(x.test.problem, sent ? body.service : 'slack') : service + ' has not answered yet. Try again later.'
          return false
        }
        if (sent) this.test = { id: x.test.id, ...sent }
        this.done = path === 'messages/slack/connect' ? 'Saved.' : service + ' accepted the message.'
        return true
      } catch (e) {
        if (s.login) return false
        if (e?.code === 'message_untested') this.test = null
        this.error = explain(e || {})
        // The change can have arrived. Show what is true now.
        if (this.error === lost && !site) await load(this)
        return false
      } finally {
        body.secret = body.password = body.code = undefined
        this.busy = ''
      }
    }
  })
  // The server answers before a slow mail server does.
  async function settled(x) {
    for (const until = Date.now() + patience; x?.test?.state === 'sending' && Date.now() < until && !s.login;) {
      await wait(pause)
      if (s.login) return null
      x = await request('server/messages', new AbortController().signal).catch((e) => { if (e.status) throw e; return x })
    }
    return x
  }
  async function load(m) {
    flight?.abort()
    const mine = flight = new AbortController()
    try {
      const x = await request('server/messages', mine.signal)
      if (mine.signal.aborted) return
      Object.assign(m, messagesView(x), { loading: false })
    } catch (e) {
      if (mine.signal.aborted) return
      Object.assign(m, { loading: false, readError: unread })
      // Only an administrator reads this page. The others keep their session.
      if (e.status === 401) c.lookupFailure(e)
    }
  }
  async function interval(id) {
    const before = known.get(id)
    try {
      const x = await request('environments/' + id + '/check', new AbortController().signal)
      const at = minutes.indexOf(x?.minutes)
      if (at < 0) throw new Failure()
      // A change that was saved meanwhile is newer.
      if (!s.login && known.get(id) === before) show(id, intervals[at])
    } catch (e) {
      if (s.login) return
      if (e.status === 401) return c.lookupFailure(e)
      Object.assign(s.notifications, { section: 'Check that it is up', done: '', error: unread })
    }
  }
  watch(() => s.login, (login) => { flight?.abort(); known.clear(); s.notifications = login ? undefined : create() }, { immediate: true, flush: 'sync' })
  // The overview says when alerts do not arrive.
  watch(() => !s.login && s.rights?.server !== false && s.area === 'server' && ['Overview', 'Settings'].includes(s.page) && s.page + '/' + s.tab, (open) => {
    if (!open) return
    s.notifications.reset()
    void load(s.notifications)
  }, { immediate: true })
  watch(() => !s.login && s.area === 'site' && s.page === 'Settings' && curr.value && !curr.value.staging && !curr.value.privateRecovery && curr.value.id, (id) => {
    if (!id) return
    if (!s.notifications.busy) s.notifications.reset()
    void interval(id)
  }, { immediate: true })
  watch(() => curr.value, (site) => { if (site && known.has(site.id)) site.checkInterval = known.get(site.id) }, { flush: 'sync' })
}
