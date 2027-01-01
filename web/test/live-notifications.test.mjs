// The page Notifications, the alerts and the check of a site. Only the API is a
// stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { messagesView, problemText, siteNotifications } = await vite.ssrLoadModule('/src/live/notifications.js')
const { Failure, actionPath, validAudit } = await vite.ssrLoadModule('/src/api.ts')
const { events, services } = await vite.ssrLoadModule('/dashboard/alerts.js')

const shop = '11111111-1111-4111-8111-111111111111', rule = '22222222-2222-4222-8222-222222222222', tried = '33333333-3333-4333-8333-333333333333'
const page = (more) => ({ email: { service: 'smtp', from: 'ops@example.com', server: 'mail.example.com', port: 465, user: 'ops' }, slack: true, muted: ['site'],
  alerts: [{ id: rule, metric: 'disk', threshold: 80, email: true, slack: true, enabled: true, last: '2027-01-01T10:00:00Z' }], now: { cpu: 12.34, load: 0.72 }, ...more })
const settle = async () => { for (let i = 0; i < 20; i++) await new Promise((done) => setImmediate(done)) }

// reads answers a GET, and sends one of each change. A function can fail.
async function lab({ area = 'server', tab = 'Notifications', read = page(), sends = [] } = {}) {
  const x = { read, reads: [], sent: [], ended: 0 }
  globalThis.fetch = async (path) => {
    x.reads.push(String(path))
    const data = typeof x.read === 'function' ? x.read(String(path)) : x.read
    return data instanceof Failure ? new Response(JSON.stringify({ code: data.code }), { status: data.status, headers: { 'Content-Type': 'application/json' } })
      : new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json' } })
  }
  const site = reactive({ id: shop, staging: false }), curr = ref(site)
  const s = reactive({ login: false, area, page: 'Settings', tab })
  siteNotifications({ s, curr, wait: async () => {}, c: { lookupFailure() { x.ended++ }, async applicationRequest(action, id, signal, body) {
    x.sent.push([action, id, structuredClone(body)])
    const next = sends.shift() ?? page()
    if (next instanceof Failure) throw next
    return next
  } } })
  await settle()
  return { s, x, site, curr, m: s.notifications, sends }
}

test('the page shows what the server has, without a secret', async () => {
  const { m, x } = await lab({ read: page({ failure: { channel: 'email', service: 'smtp', problem: 'key_refused', time: '2027-01-01T11:00:00Z' } }) })
  assert.deepEqual(x.reads, ['/api/v1/server/messages'])
  assert.equal(m.loading, false)
  assert.deepEqual({ ...m.email }, { service: 'Other (SMTP)', from: 'ops@example.com', server: 'mail.example.com', port: 465, user: 'ops' })
  assert.deepEqual([m.slack, m.events['A site is down'], m.events[events[0]], Object.keys(m.events).length], [true, false, true, events.length])
  assert.deepEqual({ ...m.now }, { CPU: '12.3%', Memory: '—', 'Disk usage': '—', 'Load average': '0.7' })
  assert.deepEqual({ ...m.rules[0] }, { id: rule, Metric: 'Disk usage', Threshold: 80, Destination: 'Email and Slack', Status: 'Enabled', last: Date.parse('2027-01-01T10:00:00Z') })
  assert.deepEqual({ ...m.failure }, { reason: 'The mail server refused the user or password.', time: Date.parse('2027-01-01T11:00:00Z') })
  assert.throws(() => messagesView(page({ muted: null })))
  assert.match(messagesView({ upgradeCommand: 'keelstead inventory upgrade --to=40' }).readError, /--to=40 on the server to use/)
})

test('an email service is saved only with the test that it accepted', async () => {
  const accepted = page({ email: null, test: { id: tried, channel: 'email', state: 'accepted' } })
  const { m, x, sends } = await lab({ read: page({ email: null }) })
  const form = { service: 'Brevo', from: 'ops@example.com', key: 'the-key' }
  assert.equal(await m.save('Email', 'Save', { password: 'p' }), false)
  sends.push(page({ email: null, test: { id: tried, channel: 'email', state: 'refused', problem: 'sender_refused' } }), accepted, new Failure(403, 'reauth_denied'), page())
  assert.equal(await m.save('Email', 'Send test', form), false)
  assert.deepEqual([m.error, m.test, m.busy], ['Brevo refused the From address. Confirm it there first.', null, ''])
  assert.equal(await m.save('Email', 'Send test', form), true)
  assert.equal(m.done, 'Brevo accepted the message.')
  assert.deepEqual({ ...m.test }, { id: tried, service: 'Brevo', from: 'ops@example.com' })
  assert.equal(await m.save('Email', 'Save', { password: 'wrong', code: '' }), false)
  assert.deepEqual([m.error, m.test.id], ['The password or code is not correct.', tried])
  assert.equal(await m.save('Email', 'Save', { password: 'right', code: '123 456' }), true)
  assert.deepEqual([m.done, m.test, m.section], ['Saved.', null, 'Email'])
  assert.deepEqual(x.sent.slice(1), [
    ['messages/email/test', '', { service: 'brevo', from: 'ops@example.com', secret: 'the-key' }],
    ['messages/email/save', '', { test: tried, password: 'wrong' }],
    ['messages/email/save', '', { test: tried, password: 'right', code: '123456' }]])
  assert(!JSON.stringify(m).includes('the-key') && !JSON.stringify(m).includes('right'))
})

test('the page offers only the services that were tried with a real account', () => {
  assert.deepEqual(services, ['Brevo', 'Other (SMTP)'])
})

test('a mail server and a slow answer', async () => {
  let asked = 0
  const { m, x } = await lab({ sends: [page({ test: { id: tried, channel: 'email', state: 'sending' } })],
    read: () => page({ test: { id: tried, channel: 'email', state: ++asked < 4 ? 'sending' : 'refused', problem: 'no_encryption' } }) })
  await m.save('Email', 'Send test', { service: 'Other (SMTP)', from: 'ops@example.com', server: '10.0.0.5', port: '587', user: 'ops', smtpPassword: 'pw' })
  assert.deepEqual(x.sent, [['messages/email/test', '', { service: 'smtp', from: 'ops@example.com', secret: 'pw', server: '10.0.0.5', port: 587, user: 'ops' }]])
  assert.equal(asked, 4)
  assert.equal(m.error, 'The mail server offers no encryption, so nothing was sent. Use another port or server.')
})

test('Slack, alerts, what to report and the check of a site', async () => {
  const slack = (state, problem) => page({ test: { id: tried, channel: 'slack', state, problem } })
  const { m, x, site, sends } = await lab()
  sends.push(slack('refused', 'key_refused'), slack('accepted'), slack('accepted'))
  assert.equal(await m.save('Slack', 'Connect', { webhook: ' https://hooks.slack.com/x ', password: 'p' }), false)
  assert.equal(m.error, 'Slack does not know this webhook address. Make a new one there.')
  assert.equal(await m.save('Slack', 'Connect', { webhook: 'https://hooks.slack.com/x', password: 'p' }), true)
  assert.equal(await m.save('Slack', 'Send test'), true)
  assert.equal(m.done, 'Slack accepted the message.')
  await m.save('Slack', 'Disconnect', { password: 'p' })
  await m.save('Alerts', 'Add alert', { rule: { Metric: 'Load average', Threshold: 4, Destination: 'Slack', Status: 'Disabled' }, code: '123456', threshold: '4' })
  await m.save('Alerts', 'Edit', { rule: { ...m.rules[0], Threshold: 90 }, threshold: '90' })
  await m.save('Alerts', 'Remove', { rule: m.rules[0] })
  await m.save('What to report', 'Save', { name: 'The disk is filling up', value: false })
  sends.push({ minutes: 0 })
  assert.equal(await m.save('Check that it is up', 'Save', { site, value: 'Off' }), true)
  assert.equal(site.checkInterval, 'Off')
  assert.deepEqual(x.sent.slice(1), [
    ['messages/slack/connect', '', { secret: 'https://hooks.slack.com/x', password: 'p' }], ['messages/slack/test', '', {}], ['messages/slack/remove', '', { password: 'p' }],
    ['alerts/save', '', { metric: 'load', threshold: 4, email: false, slack: true, enabled: false, code: '123456' }],
    ['alerts/save', '', { id: rule, metric: 'disk', threshold: 90, email: true, slack: true, enabled: true }], ['alerts/remove', '', { id: rule }],
    ['alerts/event', '', { event: 'disk', on: false }], ['check', shop, { minutes: 0 }]])
  // A refusal changes nothing on the screen.
  sends.push(new Failure(409, 'alert_limit'), new Failure(404, 'not_found'))
  assert.equal(await m.save('Alerts', 'Add alert', { rule: { Metric: 'CPU', Threshold: 4, Destination: 'Email', Status: 'Enabled' } }), false)
  assert.match(m.error, /32 alerts/)
  assert.equal(await m.save('Check that it is up', 'Save', { site, value: 'Every minute' }), false)
  assert.equal(site.checkInterval, 'Off')
})

test('a site shows its own interval', async () => {
  const { s, x, site, m } = await lab({ area: 'site', read: () => ({ minutes: 15 }) })
  assert.deepEqual([x.reads, site.checkInterval], [['/api/v1/environments/' + shop + '/check'], 'Every 15 minutes'])
  x.read = () => new Failure(503, 'unavailable')
  s.page = 'Overview'
  await nextTick()
  s.page = 'Settings'
  await settle()
  assert.deepEqual([m.section, m.error], ['Check that it is up', 'Could not read this. Refresh to try again.'])
})

test('the interval stays when the site is read again', async () => {
  const { x, site, curr, m, sends } = await lab({ area: 'site', read: () => ({ minutes: 15 }) })
  // Every refresh of a site makes a new object of it.
  curr.value = { id: shop, staging: false }
  assert.equal(curr.value.checkInterval, 'Every 15 minutes')
  // The site is read again while its change is on the way.
  sends.push({ minutes: 0 })
  const saved = m.save('Check that it is up', 'Save', { site: curr.value, value: 'Off' })
  curr.value = { id: shop, staging: false }
  assert.equal(await saved, true)
  assert.equal(curr.value.checkInterval, 'Off')
  assert.equal(x.reads.length, 1)
  assert.equal(site.checkInterval, 'Every 15 minutes')
})

test('a read that was slower than a change does not undo it', async () => {
  let answer
  const { s, x, curr, m, sends } = await lab({ area: 'site', read: () => ({ minutes: 15 }) })
  globalThis.fetch = () => new Promise((done) => { answer = () => done(new Response(JSON.stringify({ minutes: 15 }), { headers: { 'Content-Type': 'application/json' } })) })
  s.page = 'Overview'
  await nextTick()
  s.page = 'Settings'
  await settle()
  sends.push({ minutes: 1 })
  await m.save('Check that it is up', 'Save', { site: curr.value, value: 'Every minute' })
  answer()
  await settle()
  assert.equal(curr.value.checkInterval, 'Every minute')
  assert.equal(x.sent.length, 1)
})

test('signing out forgets the page, and a lost answer is read again', async () => {
  const { s, x, sends } = await lab()
  sends.push(new Failure(0))
  x.read = page({ slack: false })
  assert.equal(await s.notifications.save('Slack', 'Disconnect', { password: 'p' }), false)
  assert.match(s.notifications.error, /shows how it is now/)
  assert.equal(s.notifications.slack, false)
  s.login = true
  assert.equal(s.notifications, undefined)
})

test('every problem has a sentence, and the paths and the audit log know the actions', () => {
  for (const code of ['key_refused', 'sender_refused', 'address_refused', 'message_refused', 'service_busy', 'unreachable', 'no_encryption', 'certificate_wrong', 'no_login', 'not_saved', 'other'])
    assert.match(problemText(code, 'brevo'), /Brevo .*\.$/)
  assert.equal(actionPath('messages/slack/test', ''), 'server/messages/slack/test')
  assert.equal(actionPath('alerts/save', ''), 'server/alerts/save')
  assert.equal(actionPath('check', shop), 'environments/' + shop + '/check')
  assert.equal(actionPath('messages/slack/test', shop), '')
  const event = { time: '2027-01-01T10:00:00Z', event: 'site.check', actor: 'operator', target: shop, revision: 0, job: '', outcome: 'accepted', count: 0 }
  assert(validAudit({ items: [event, { ...event, event: 'messages.email_saved', target: '' }], people: [] }))
})
