// The public address of the dashboard on a live server. Only the API is a stand-in,
// and time runs faster.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { reactive } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { panelAccess, panelView } = await vite.ssrLoadModule('/src/live/panelAccess.js')
const { Failure, validAudit } = await vite.ssrLoadModule('/src/api.ts')
const { auditAction } = await vite.ssrLoadModule('/src/presentation.ts')

const state = (more) => ({ on: false, domain: '', previews: false, basic: false, user: '', networks: [], idleMinutes: 30, ...more })
const working = (step, more) => state({ work: { on: true, domain: 'panel.example.com', running: true, step }, ...more })
const pause = (ms = 5) => new Promise((done) => setTimeout(done, ms))
async function until(check) {
  for (let i = 0; i < 400; i++) { if (check()) return; await pause() }
  assert.fail('never: ' + check)
}
const times = { poll: 4, work: 400, again: 10000 }
const proof = { password: 'long password', code: '123 456' }

// answers are what the reads say one after the other. The last one stays.
async function open(t, answers = [state()], { change = () => state(), place, store, ready = true, ...more } = {}) {
  const x = { answers: [answers].flat(), change, sent: [], reads: 0 }
  const s = reactive({ login: false, area: 'server', tab: 'Panel access', settings: { Hostname: 'server.example.com' }, tools: { ssh: '22' }, ...more })
  const give = (y) => { if (y instanceof Error || y instanceof Failure) throw y; return structuredClone(y) }
  const c = {
    async toolRequest(path, signal, body) {
      if (body) { x.sent.push([path, structuredClone(body)]); return give(x.change(path, body)) }
      assert.equal(path, 'panel')
      x.reads++
      return give(x.answers.length > 1 ? x.answers.shift() : x.answers[0])
    }
  }
  const m = panelAccess({ s, c, t: times, place, store })
  t.after(() => { s.login = true })
  if (ready) await until(() => !m.loading)
  return { x, s, m }
}

test('the page shows what the server has', async (t) => {
  const { m, s } = await open(t, state({ on: true, domain: 'panel.example.com', expiresAt: '2027-04-01T12:00:00Z', previews: true, basic: true, user: 'team', networks: ['192.0.2.0/24'], myAddress: '192.0.2.9', idleMinutes: 60 }))
  assert.equal(s.panelAccess, m)
  assert.deepEqual([m.on, m.domain, m.expires, m.wildcard, m.basic, m.user, m.networks, m.myAddress, m.timeout], [true, 'panel.example.com', '2027-04-01T12:00:00Z', true, true, 'team', ['192.0.2.0/24'], '192.0.2.9', 60])
  assert.equal(m.command, 'ssh -N -L 9443:127.0.0.1:9443 operator@panel.example.com')
  for (const wrong of [null, {}, state({ networks: null }), state({ idleMinutes: 31 }), state({ on: 1 }), state({ work: {} })]) assert.throws(() => panelView(wrong))
})

test('the command for the tunnel knows the port of SSH', async (t) => {
  const { m, s } = await open(t)
  assert.equal(m.command, 'ssh -N -L 9443:127.0.0.1:9443 operator@server.example.com')
  s.tools.ssh = '2222, 22'
  assert.equal(m.command, 'ssh -N -L 9443:127.0.0.1:9443 -p 2222 operator@server.example.com')
  s.settings.Hostname = 'Reading…'
  assert.match(m.command, /operator@server\.example$/)
})

test('turning on goes through the three steps', async (t) => {
  const on = state({ on: true, domain: 'panel.example.com', expiresAt: '2027-04-01T12:00:00Z' })
  const { m, x } = await open(t, undefined, { change: () => working('') })
  x.answers = [working('points'), working('certificate'), working('certificate'), working('answers'), on]
  const seen = []
  const done = m.save('Turn on', { domain: 'panel.example.com', ...proof })
  while (m.busy) { if (m.step && seen.at(-1) !== m.step) seen.push(m.step); await pause(1) }
  await done
  assert.deepEqual(seen, ['Domain points here', 'Certificate', 'Address answers'])
  assert.deepEqual(x.sent, [['panel/on', { domain: 'panel.example.com', password: 'long password', code: '123456' }]])
  assert.deepEqual([m.on, m.step, m.error, m.busy], [true, '', '', false])
  assert(!JSON.stringify(m).includes('long password'))
})

test('a step that fails is named with its reason, and the domain stays', async (t) => {
  for (const [step, problem, text] of [['points', 'dns_elsewhere', /^Domain points here · The domain points to another server/], ['points', 'domain_taken', /^Domain points here · A site on this server/],
    ['certificate', 'certificate_failed', /^Certificate · No certificate/], ['answers', 'panel_silent', /^Address answers · The address did not answer/], ['certificate', 'unavailable', /^Certificate · .*keelstead doctor/]]) {
    const { m, x } = await open(t, undefined, { change: () => working(step) })
    x.answers = [state({ work: { on: true, domain: 'panel.example.com', running: false, step, problem } })]
    await m.save('Turn on', { domain: 'panel.example.com', ...proof })
    assert.match(m.error, text)
    assert.deepEqual([m.on, m.domain, m.busy], [false, 'panel.example.com', false])
  }
})

test('a refusal says why, and the password is not blamed alone', async (t) => {
  for (const [e, text] of [[new Failure(403, 'reauth_denied'), /password or code/], [new Failure(409, 'domain_taken'), /uses this domain/], [new Failure(409, 'panel_busy'), /turned on or off right now/],
    [new Failure(429, 'throttled', 30), /wait 30 seconds/], [new Failure(409, 'panel_password_missing'), /basic authentication/]]) {
    const { m } = await open(t, undefined, { change: () => e })
    await m.save('Turn on', { domain: 'panel.example.com', ...proof })
    assert.match(m.error, text)
    assert.deepEqual([m.on, m.busy, m.step], [false, false, ''])
  }
})

test('a lost answer or a restart of the server ends with how it is', async (t) => {
  const on = state({ on: true, domain: 'panel.example.com' })
  const { m, x } = await open(t, undefined, { change: () => new Failure(503) })
  x.answers = [new Failure(503), new TypeError('network'), on]
  await m.save('Turn on', { domain: 'panel.example.com', ...proof })
  assert.deepEqual([m.on, m.error], [true, ''])
  const two = await open(t, undefined, { change: () => working('certificate') })
  two.x.answers = [state()]
  await two.m.save('Turn on', { domain: 'panel.example.com', ...proof })
  assert.match(two.m.error, /did not arrive/)
  const three = await open(t, undefined, { change: () => working('certificate') })
  three.x.answers = [new Failure(503)]
  await three.m.save('Turn on', { domain: 'panel.example.com', ...proof })
  assert.match(three.m.error, /did not arrive/)
  assert(!three.m.busy)
})

test('turning off needs no password, also from the address itself', async (t) => {
  const on = state({ on: true, domain: 'panel.example.com' })
  const off = { ...on, work: { on: false, domain: '', running: true } }
  const tunnel = { port: '9443', hostname: 'ks-test.localhost' }, itself = { port: '', hostname: 'panel.example.com' }
  const a = await open(t, on, { change: () => off, place: tunnel })
  a.x.answers = [state()]
  await a.m.save('Turn off', { code: '123456' })
  assert.deepEqual(a.x.sent, [['panel/off', { code: '123456' }]])
  assert.deepEqual([a.m.on, a.m.error], [false, ''])
  for (const end of [new Failure(421), new Failure(401), new TypeError('network')]) {
    const b = await open(t, on, { change: () => off, place: itself })
    b.x.answers = [end]
    await b.m.save('Turn off', {})
    assert.match(b.m.error, /off now.*tunnel/)
    assert.equal(b.m.on, false)
  }
})

test('saving sends every field, and the password in front only if it is new', async (t) => {
  const { m, x } = await open(t, state({ basic: true, user: 'team' }), { change: (_, b) => state({ basic: b.basic, user: b.user || '', networks: b.networks, idleMinutes: b.timeout }) })
  await m.save('Save', { basic: true, user: 'team', basicPassword: '', networks: [], timeout: 15, ...proof })
  await m.save('Save', { basic: true, user: 'team', basicPassword: 'a new long one', networks: ['192.0.2.0/24'], timeout: 60, password: 'long password' })
  await m.save('Save', { basic: false, user: 'team', networks: [], timeout: 30, password: 'long password' })
  assert.deepEqual(x.sent.map(([, body]) => body), [
    { basic: true, networks: [], timeout: 15, user: 'team', password: 'long password', code: '123456' },
    { basic: true, networks: ['192.0.2.0/24'], timeout: 60, user: 'team', basicPassword: 'a new long one', password: 'long password' },
    { basic: false, networks: [], timeout: 30, password: 'long password' }])
  assert.deepEqual([m.done, m.timeout, m.basic], ['Saved.', 30, false])
  assert(!JSON.stringify(m).includes('a new long one'))
})

test('networks that leave out the own address are saved, and the page says it', async (t) => {
  const { m } = await open(t, state({ myAddress: '198.51.100.7' }), { change: () => state({ networks: ['192.0.2.0/24'], myAddress: '198.51.100.7', shutOut: true }) })
  await m.save('Save', { basic: false, networks: ['192.0.2.0/24'], timeout: 30, ...proof })
  assert.match(m.done, /^Saved\. .*198\.51\.100\.7.*tunnel/)
  assert.equal(m.error, '')
})

test('a page opened in between follows the work of somebody else', async (t) => {
  const { m } = await open(t, [working('certificate'), working('certificate'), working('answers'), state({ on: true, domain: 'panel.example.com' })])
  await until(() => m.step === 'Certificate' && m.busy && m.domain === 'panel.example.com')
  await until(() => m.on && !m.busy)
  const later = await open(t, state({ work: { on: true, domain: 'panel.example.com', running: false, step: 'points', problem: 'dns_missing' } }))
  await until(() => later.m.error)
  assert.match(later.m.error, /no DNS record/)
})

test('without the right, or without an answer, the page says so', async (t) => {
  const a = await open(t, new Failure(403, 'role'))
  assert.match(a.m.readError, /Only an administrator/)
  const b = await open(t, new Failure(503))
  assert.match(b.m.readError, /Could not read/)
  b.x.answers = [state()]
  b.s.tab = 'Firewall'
  await pause()
  b.s.tab = 'Panel access'
  await until(() => !b.m.readError)
  const c = await open(t, state({ upgradeCommand: 'keelstead upgrade' }))
  await until(() => c.m.readError)
  assert.match(c.m.readError, /keelstead upgrade/)
})

test('signing out forgets the page, and nothing is asked on other pages', async (t) => {
  const { m, s, x } = await open(t, state({ on: true, domain: 'panel.example.com', myAddress: '192.0.2.9' }))
  s.login = true
  assert.deepEqual([m.loading, m.domain, m.myAddress, m.on], [true, '', '', false])
  const reads = x.reads
  s.tab = 'Firewall'
  s.login = false
  await pause()
  assert.equal(x.reads, reads)
})

const overview = { page: 'Overview', tab: 'Summary', rights: { server: true } }
const memory = (kept = {}) => ({ getItem: (k) => kept[k] ?? null, setItem(k, v) { kept[k] = v } })

test('the server overview suggests a domain until there is one, or until it was dismissed', async (t) => {
  const store = memory()
  const { m } = await open(t, state(), { ...overview, store })
  assert.equal(m.suggest, true)
  m.dismiss()
  assert.equal(m.suggest, false)
  const later = await open(t, state(), { ...overview, store, ready: false })
  await pause(20)
  assert.deepEqual([later.m.suggest, later.x.reads], [false, 0], 'this browser remembers it')
  const on = await open(t, state({ on: true, domain: 'panel.example.com' }), { ...overview, store: memory() })
  assert.equal(on.m.suggest, false)
  const old = await open(t, state({ upgradeCommand: 'keelstead upgrade' }), { ...overview, store: memory() })
  await until(() => old.m.readError)
  assert.equal(old.m.suggest, false, 'not possible here yet')
  const broken = { getItem() { throw new Error('closed') }, setItem() { throw new Error('closed') } }
  const closed = await open(t, state(), { ...overview, store: broken })
  closed.m.dismiss()
  assert.equal(closed.m.suggest, false)
})

test('others are not asked about a domain', async (t) => {
  const { m, x } = await open(t, state(), { ...overview, rights: { server: false }, store: memory(), ready: false })
  await pause(20)
  assert.deepEqual([x.reads, m.suggest], [0, false])
})

test('the step after the first account turns it on, or is left at any time', async (t) => {
  const on = state({ on: true, domain: 'panel.example.com' })
  const first = { area: 'sites', tab: '', page: 'Sites', rights: { server: true }, panelStep: true, store: memory() }
  const { m, s, x } = await open(t, state(), { ...first, change: () => working('points') })
  x.answers = [working('points'), working('certificate'), on]
  const done = m.save('Turn on', { domain: 'panel.example.com', password: 'long password' })
  await until(() => m.step === 'Certificate')
  s.endPanelStep()
  await done
  assert.deepEqual([s.panelStep, m.on, m.error], [false, true, ''], 'skipped, and the work went on')
  const old = await open(t, state({ upgradeCommand: 'keelstead upgrade' }), { ...first })
  await until(() => !old.s.panelStep)
})

test('the activity has words for the three events', () => {
  for (const event of ['panel.on', 'panel.off', 'panel.save']) {
    const e = { time: '2027-01-01T00:00:00Z', event, actor: 'operator', target: '', job: '', revision: 0, outcome: 'success', count: 0 }
    assert(validAudit({ items: [e], people: [] }) !== false)
    assert(!auditAction(e).includes('.'), auditAction(e))
  }
})
