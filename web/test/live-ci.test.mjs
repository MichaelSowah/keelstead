// The page Set up CI of a live site and the keys of the whole server, run as
// the console runs them. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

// Every request that asks for a password, as src/update.ts gets it.
globalThis.asks = []
const noted = { name: 'noted', enforce: 'pre', resolveId: (id, from) => id === '../update' && from?.endsWith('/live/ops.js') ? '\0noted' : null,
  load: (id) => id === '\0noted' ? "import { reviewed as real } from '/src/update.ts'\nexport const reviewed = (send, ask) => { globalThis.asks.push(ask); return real(send, ask) }" : null }
const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [noted],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { ciPage } = await vite.ssrLoadModule('/src/live/ci.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [shop, job, other] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const digest = 'd'.repeat(64)
const publicKey = 'ssh-ed25519 ' + 'A'.repeat(68)
const print = (c) => 'SHA256:' + c.repeat(43)
const key = (c, state, more = {}) => ({ id: c.repeat(64), name: 'key-' + c, fingerprint: print(c.toUpperCase()), state, ...more })
const form = { values: [{ name: 'DEPLOY_HOST', kind: 'variable', value: '192.0.2.1' }], workflow: 'name: x', workflowPath: '.github/workflows/keelstead-shop.test.yml' }
const access = (more = {}) => ({ kind: 'files', host: '192.0.2.1', port: 22, keys: [key('a', 'active'), key('b', 'stopped', { reason: 'went_online' }), key('c', 'old', { name: '' })], ...form, environment: 'shop.test', repository: form, branch: '', runCommands: false, ...more })
const wait = (ms) => new Promise((done) => setTimeout(done, ms))
const settled = async (check, tries = 1000) => { for (let i = 0; i < tries && !check(); i++) await wait(10); assert(check(), 'timed out') }

async function openConsole(t, { page = access(), more = {}, s: state = {} } = {}) {
  const api = { page, sent: [], asked: [], reads: [], lose: 0, refuse: {}, plans: {}, job: { state: 'succeeded', resultCode: 'complete' }, keys: { items: [{ ...key('a', 'active'), environmentId: shop, domain: 'shop.test' }, { ...key('d', 'stopped'), environmentId: other, domain: 'other.test' }] } }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace('environments/' + shop + '/', '')
    api.reads.push(path)
    if (path.startsWith('jobs/')) return Response.json({ id: job, operation: api.operation, waitCode: 'none', environmentId: api.of || shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...api.job })
    if (path === 'server/settings') return Response.json({ version: 'v0.4.6', inventorySchema: 32, queueSchema: 7, recovery: 'confirmed' })
    const x = path === 'server/ci' ? api.keys : path === 'ci/access' ? api.page : new Failure(404)
    if (path === 'ci/access') await api.hold
    return x instanceof Failure ? Response.json({ code: x.code }, { status: x.status }) : Response.json(structuredClone(x))
  }
  const record = () => keepOps({ id: shop, name: 'shop.test', rev: 7, type: 0, container: true, detailLoaded: true, db: [], settings: {}, workers: [], ...more })
  const curr = ref(record())
  const s = reactive({ login: false, sid: shop, area: 'site', page: 'Deployments', tab: '', projects: {}, sites: [], ...state })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), domains: ref([]), site: ref({ id: shop }), refreshed: 0, idle: () => false, lookupFailure() {},
    async refresh() { this.refreshed++; curr.value = record() },
    async ciRequest(action, id, signal, body) {
      api.asked.push([action, JSON.parse(JSON.stringify(body)), id])
      if (api.lose-- > 0) throw new Failure()
      if (api.refuse[action]) throw api.refuse[action]
      return structuredClone(await api.answer?.(action, body) || api.page)
    },
    async applicationRequest(action, id, signal, body, sent) {
      api.sent.push([action + (sent ? '!' : ''), JSON.parse(JSON.stringify(body)), id])
      if (action === 'reauth') { if (body.password === 'wrong') throw new Failure(403, 'reauth_denied'); return }
      if (!sent) return { action, domain: id === other ? 'other.test' : 'shop.test', revision: 7, publish: false, requires: ['password'], planDigest: digest, ...api.plans[action] }
      api.operation = action
      return { jobId: job }
    }
  }
  const pushed = [], guards = []
  const router = { push: async (to) => { pushed.push(to) }, beforeEach: (f) => { guards.push(f) } }
  siteOps({ s, c, curr })
  ciPage({ s, router })
  t.after(async () => { s.login = true; await nextTick() })
  await wait(5)
  if (s.area === 'site') await settled(() => !curr.value.ci.loading)
  return { s, c, curr, api, pushed, guards, m: curr.value.ci }
}

test('the page of CI has its keys at once and survives a refresh', async (t) => {
  const { s, c, curr, m, api } = await openConsole(t)
  assert.deepEqual(m.keys.map((k) => [k.name, k.state, k.siteId, k.siteName]), [['key-a', 'active', shop, 'shop.test'], ['key-b', 'stopped', shop, 'shop.test'], ['Key CCCCCCCC', 'old', shop, 'shop.test']])
  assert.deepEqual([m.locked, m.reason, m.runCommands, m.host], ['', '', false, '192.0.2.1'])
  // What was read stays while the next read is on its way, and when it fails.
  api.page = new Failure(503, 'unavailable')
  await c.refresh()
  await wait(20)
  assert.equal(curr.value.ci, m)
  assert.deepEqual([m.loading, m.keys.length, m.unread], [false, 3, false])
  s.login = true
  assert.equal(curr.value.ci, undefined)
})
test('a page that was never read says so, and names no command that an older inventory refuses', async (t) => {
  const { s, m } = await openConsole(t, { page: new Failure(503, 'unavailable') })
  assert.deepEqual([m.unread, m.keys.length], [true, 0])
  assert.match(m.locked, /Could not read/)
  s.login = true
  const old = await openConsole(t, { page: access({ values: [], keys: [], host: '', port: 0, workflow: '', workflowPath: '', repository: undefined, environment: undefined, reason: 'upgrade_needed', upgradeCommand: 'keelstead inventory upgrade --to=34' }) })
  assert.equal(old.m.lockCommand, 'keelstead inventory upgrade --to=33')
  assert.match(old.m.locked, /newer inventory/)
  old.s.login = true
  const proxy = await openConsole(t, { more: { container: false, type: 4 } })
  assert.equal(proxy.m.reason, 'proxy')
  assert(!proxy.api.reads.includes('ci/access'))
})
test('a new key is sent again after a lost answer, and only with its public half', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  const made = key('e', 'waiting', { name: 'github', install: "keelstead ci install shop.test --key='" + publicKey + "'", endsAt: '2026-12-29T10:00:00Z' })
  api.answer = async () => (api.page = access({ keys: [made, ...access().keys] }))
  api.lose = 2
  const work = s.ci.create(curr.value, { name: 'github', publicKey }, false)
  assert(m.busy)
  assert.equal(await work, true)
  assert.deepEqual(api.asked, Array(3).fill(['add', { name: 'github', publicKey }, shop]))
  assert.deepEqual([m.keys[0].id, m.keys[0].manual, m.busy, m.error], [made.id, false, false, ''])
  // One that came from a terminal is marked, so its owner is not asked for it.
  const pasted = await s.ci.create(curr.value, { name: 'github', publicKey }, true)
  assert(pasted && m.keys[0].manual)
})
test('a key that nobody confirmed is never shown as made', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  api.lose = 9
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), 'unknown')
  assert.match(m.error, /Could not confirm the new key/)
  assert.equal(m.busy, false)
  api.lose = 0
  for (const [code, says] of [['key_known', /already used/], ['too_many_waiting', /5 keys wait/], ['not_online', /first version online yourself/]]) {
    api.refuse.add = new Failure(409, code)
    assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), code === 'key_known' ? 'known' : false)
    assert.match(m.error, says)
  }
  // Only a lost answer is asked again.
  assert.equal(api.asked.length, 3 + 3)
  // An answer about another key is not this one.
  api.refuse = {}
  api.page = access({ keys: [key('f', 'waiting', { install: "keelstead ci install shop.test --key='ssh-ed25519 " + 'B'.repeat(68) + "'" })] })
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), 'unknown')
  assert.match(m.error, /Could not confirm/)
})
test('the server can save a change and then fail, so the page is read again', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  const broken = new Failure(503, 'unavailable')
  // Every request fails, and the first one was saved.
  const fails = (action, page) => { api.refuse = { [action]: broken }; api.page = page }
  fails('stop', access({ keys: [key('a', 'stopped')] }))
  s.ci.confirm(curr.value, 'stop', m.keys[0])
  await s.ci.dialog.send({})
  assert.match(s.ci.dialog.error, /^Could not confirm this change/)
  assert.deepEqual([s.ci.dialog.done, m.keys.map((k) => k.state)], ['', ['stopped']])
  fails('address', access({ host: 'deploy.test' }))
  await s.ci.setAddress(curr.value, { host: 'deploy.test', port: 22 })
  assert.match(m.addressError, /^Could not confirm the address/)
  assert.equal(m.host, 'deploy.test')
  fails('discard', access({ keys: [] }))
  await s.ci.discard(curr.value, m.keys[0])
  assert.match(m.error, /^Could not confirm this change/)
  assert.equal(m.keys.length, 0)
  m.runCommands = true
  fails('commands-off', access({ runCommands: false }))
  s.ci.confirm(curr.value, 'disable')
  await s.ci.dialog.send({})
  assert.match(s.ci.dialog.error, /^Could not confirm this change/)
  assert.equal(m.runCommands, false)
  // The new key is there, so its private half can be shown.
  const made = key('e', 'waiting', { name: 'github', install: "keelstead ci install shop.test --key='" + publicKey + "'" })
  fails('add', access({ keys: [made] }))
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), true)
  assert.deepEqual([m.error, m.keys.length], ['', 1])
  assert(!JSON.stringify([m, s.ci.dialog]).includes('was not made'))
  // Not even this read works. The key can be there, so it is not refused.
  fails('add', broken)
  m.keys = []
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), 'unknown')
  assert.match(m.error, /Could not confirm the new key/)
  // A later read has it, and nothing is open any more.
  api.page = access({ keys: [made] })
  s.page = 'Overview'; await nextTick(); s.page = 'Deployments'
  await settled(() => m.keys.length)
  assert.equal(m.error, '')
})
test('a refusal after a lost answer leaves open whether the first request was saved', async (t) => {
  const { s, curr, api } = await openConsole(t)
  api.lose = 1
  api.refuse.add = new Failure(409, 'site_stopped')
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), 'unknown')
  api.refuse.add = new Failure(409, 'site_stopped')
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), false)
})
test('a read from before a change never replaces what the change answered', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  const made = key('e', 'waiting', { name: 'github', install: "keelstead ci install shop.test --key='" + publicKey + "'" })
  let answer
  api.hold = new Promise((done) => { answer = done })
  s.page = 'Overview'; await nextTick(); s.page = 'Deployments'; await wait(5)
  api.answer = async () => access({ keys: [made] })
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), true)
  answer()
  await wait(20)
  assert.deepEqual(m.keys.map((k) => k.name), ['github'])
})
test('a second press changes nothing twice, and a locked page nothing at all', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  const made = access({ keys: [key('e', 'waiting', { name: 'github', install: "keelstead ci install shop.test --key='" + publicKey + "'" })] })
  api.answer = async () => { await wait(20); return made }
  const first = s.ci.create(curr.value, { name: 'github', publicKey }, false)
  assert.equal(await s.ci.create(curr.value, { name: 'github', publicKey }, false), false)
  assert.equal(await first, true)
  assert.equal(api.asked.length, 1)
  s.ci.confirm(curr.value, 'stop', m.keys[0])
  await Promise.all([s.ci.dialog.send({}), s.ci.dialog.send({})])
  assert.equal(api.asked.length, 2)
  m.locked = 'Upgrade first.'
  s.ci.confirm(curr.value, 'stop', m.keys[0])
  await s.ci.dialog.send({})
  assert.equal(api.asked.length, 2)
})
test('stopping needs no password, allowing again does', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  s.ci.confirm(curr.value, 'stop', m.keys[0])
  assert.deepEqual([s.ci.dialog.title, s.ci.dialog.password, s.ci.dialog.site], ['Stop key-a?', false, 'shop.test'])
  api.answer = async () => (api.page = access({ keys: [key('a', 'stopped')] }))
  await s.ci.dialog.send({})
  assert.deepEqual(api.asked, [['stop', { keyId: 'a'.repeat(64) }, shop]])
  assert.deepEqual([s.ci.dialog.done, s.ci.dialog.busy, m.keys[0].state], ['key-a stopped.', false, 'stopped'])
  api.plans['ci-allow'] = { ciKey: { id: 'a'.repeat(64), name: 'key-a', fingerprint: print('A') } }
  s.ci.confirm(curr.value, 'allow', m.keys[0])
  await s.ci.dialog.send({ password: 'wrong' })
  assert.match(s.ci.dialog.error, /Password incorrect/)
  assert.equal(api.sent.some(([a]) => a === 'ci-allow!'), false)
  api.page = access()
  await s.ci.dialog.send({ password: 'long password' })
  assert.deepEqual(api.sent.at(-1), ['ci-allow!', { keyId: 'a'.repeat(64), expectedRevision: 7, planDigest: digest }, shop])
  assert.deepEqual([s.ci.dialog.done, m.keys[0].state], ['key-a allowed again.', 'active'])
  assert(!JSON.stringify(s.ci).includes('long password'))
})
test('no password stays after its request, however that ends', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  api.plans['ci-allow'] = { ciKey: { id: 'b'.repeat(64), reason: 'went_online' } }
  s.ci.confirm(curr.value, 'allow', m.keys[1])
  for (const password of ['wrong', 'long password']) {
    asks.length = 0
    const work = s.ci.dialog.send({ password })
    assert.deepEqual(asks.map((a) => a.password), [password])
    await work
    assert.deepEqual(asks.map((a) => a.password), [''])
  }
  assert.equal(s.ci.dialog.done, 'key-b allowed again.')
})
test('a key that changed since the dialog opened is not allowed', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  api.plans['ci-allow'] = { ciKey: { id: 'b'.repeat(64), reason: '' } }
  s.ci.confirm(curr.value, 'allow', m.keys[1]) // It says that a push now reaches every visitor.
  await s.ci.dialog.send({ password: 'long password' })
  assert.match(s.ci.dialog.error, /changed/)
  assert(!api.sent.some(([a]) => a === 'ci-allow!'))
  // Also not another key with the same reason.
  api.plans['ci-allow'] = { ciKey: { id: 'a'.repeat(64), reason: 'went_online' } }
  await s.ci.dialog.send({ password: 'long password' })
  assert(!api.sent.some(([a]) => a === 'ci-allow!'))
})
test('the switch of a copy says that there is no backup, and turning it off is direct', async (t) => {
  const words = 'Keelstead makes no backup of a staging copy.'
  const { s, curr, m, api } = await openConsole(t, { page: access({ noBackup: words }) })
  s.ci.confirm(curr.value, 'enable')
  assert.equal(s.ci.dialog.noBackup, words)
  // The review must say the same.
  await s.ci.dialog.send({ password: 'long password' })
  assert.match(s.ci.dialog.error, /changed/)
  api.plans['ci-commands-on'] = { noBackup: words }
  api.page = access({ noBackup: words, runCommands: true })
  await s.ci.dialog.send({ password: 'long password' })
  assert.deepEqual([m.runCommands, s.ci.dialog.done], [true, 'CI can run saved commands.'])
  s.ci.confirm(curr.value, 'disable')
  assert.equal(s.ci.dialog.password, false)
  api.page = access({ noBackup: words })
  await s.ci.dialog.send({})
  assert.deepEqual([api.asked.at(-1)[0], m.runCommands], ['commands-off', false])
})
test('the address is saved for itself, and a refusal stays beside it', async (t) => {
  const { s, curr, m, api } = await openConsole(t)
  api.refuse.address = new Failure(400, 'invalid', 0, '', 'host')
  await s.ci.setAddress(curr.value, { host: 'x', port: 22 })
  assert.deepEqual([m.addressError, m.error], ['Check this field.', ''])
  api.refuse = {}
  api.page = access({ host: 'deploy.test', port: 2222 })
  await s.ci.setAddress(curr.value, { host: 'deploy.test', port: 2222 })
  assert.deepEqual([m.addressError, m.host, m.port], ['', 'deploy.test', 2222])
  await s.ci.discard(curr.value, { ...key('e', 'waiting') })
  assert.deepEqual([api.asked.at(-1), m.done], [['discard', { keyId: 'e'.repeat(64) }, shop], 'Waiting key discarded.'])
})
test('the last push is text, with the sentence of its exact code', async (t) => {
  const last = { environmentId: shop, domain: 'shop.test', commit: 'a'.repeat(40), state: 'failed', reason: 'needs_operator', message: 'Somebody has to look.', code: 'migration_doubt', command: 'x\u202ey', sentAt: '2026-12-28T10:00:00Z' }
  const { m } = await openConsole(t, { page: access({ last }) })
  assert.deepEqual([m.last.commit, m.last.command], ['aaaaaaa', 'x�y'])
  assert.match(m.last.why, /last migration failed/)
})
test('an exact code that nobody knows yet locks nothing', async (t) => {
  const last = { environmentId: shop, domain: 'shop.test', keyName: 'github', state: 'failed', reason: 'needs_operator', message: 'Somebody has to look.', code: 'needs_32', sentAt: '2026-12-28T10:00:00Z' }
  const { m } = await openConsole(t, { page: access({ last, reason: 'new_reason_2', keys: [key('a', 'active', { reason: 'other_7' })] }) })
  assert.deepEqual([m.locked, m.unread, m.keys.length, m.last.code, m.last.keyName], ['', false, 1, 'needs_32', 'github'])
})
test('a page that was not read at first is read again, and says when it can be old', async (t) => {
  const broken = new Failure(503, 'unavailable')
  const waiting = access({ keys: [key('a', 'waiting')] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const real = (n = 40) => new Promise((done) => { const next = () => n-- ? setImmediate(next) : done(); next() })
  const opening = openConsole(t, { page: broken })
  await real(); t.mock.timers.tick(5); await real(); t.mock.timers.tick(10)
  const x = await opening
  assert(x.m.unread)
  x.s.ci.page = true
  await nextTick()
  const turn = async (ms) => { t.mock.timers.tick(ms); await real() }
  x.api.page = waiting
  await turn(15000)
  assert.deepEqual([x.m.unread, x.m.locked, x.m.keys.length, x.m.stale], [false, '', 1, ''])
  // One read that fails is nothing. Several say so, and the page stays.
  x.api.page = broken
  await turn(3000)
  assert.equal(x.m.stale, '')
  await turn(3000); await turn(3000)
  assert.match(x.m.stale, /can be old/)
  assert.deepEqual([x.m.keys.length, x.m.locked, x.m.error], [1, '', ''])
  x.api.page = waiting
  await turn(3000)
  assert.equal(x.m.stale, '')
  t.mock.timers.reset()
})
test('nothing of CI is left after the end of a session', async (t) => {
  const { s, curr } = await openConsole(t, { s: { area: 'server', page: 'Settings', tab: 'CI access' } })
  await settled(() => !s.ci.loading)
  s.ci.confirm(curr.value, 'stop', s.ci.keys[0])
  s.ci.beforeLeave = () => true
  assert.equal(s.ci.keys.length, 2)
  s.login = true
  assert.deepEqual([s.ci.keys, s.ci.dialog, s.ci.beforeLeave, s.ci.loading], [[], null, null, true])
})
test('the open page follows a waiting key', async (t) => {
  const waiting = access({ keys: [key('a', 'waiting')] })
  const x = await openConsole(t, { page: waiting })
  const reads = () => x.api.reads.filter((p) => p === 'ci/access').length
  x.s.ci.page = true
  await settled(() => reads() >= 2)
  x.api.page = access()
  await settled(() => x.m.keys[0].state === 'active')
})
test('all keys of the server, also of a site that is not open', async (t) => {
  const { s, api, pushed } = await openConsole(t, { s: { area: 'server', page: 'Settings', tab: 'CI access', sid: 0 } })
  await settled(() => !s.ci.loading)
  assert.deepEqual(s.ci.keys.map((k) => [k.siteId, k.siteName, k.state]), [[shop, 'shop.test', 'active'], [other, 'other.test', 'stopped']])
  api.plans['ci-allow'] = { ciKey: { id: 'd'.repeat(64) } }
  api.of = other
  s.ci.confirm({ id: other, name: 'other.test', rev: 3 }, 'allow', s.ci.keys[1])
  await s.ci.dialog.send({ password: 'long password' })
  assert.equal(s.ci.dialog.done, 'key-d allowed again.')
  await s.ci.open({ id: other }, true)
  assert.deepEqual(pushed, [{ name: 'site', params: { id: other }, hash: '#deployments/ci/commands' }])
  // A read that fails keeps the list, and says so. So does one with a command
  // that root should never run.
  const bad = { items: [{ ...key('a', 'waiting', { install: 'reboot' }), environmentId: shop, domain: 'shop.test' }] }
  for (const answer of [new Failure(503, 'unavailable'), bad]) {
    api.keys = answer
    s.ci.error = ''
    s.tab = ''; await nextTick(); s.tab = 'CI access'
    await settled(() => s.ci.error)
    assert.equal(s.ci.keys.length, 2)
  }
})
test('leaving the page asks first, also with the buttons of the browser', async (t) => {
  const { s, guards, pushed } = await openConsole(t)
  const [guard] = guards
  const to = { fullPath: '/server' }, from = { fullPath: '/environments/1#deployments/ci' }
  s.ci.page = true
  assert.notEqual(guard(to, from), false)
  let next
  s.ci.beforeLeave = (go) => { next = go; return true }
  assert.equal(guard(to, from), false)
  assert.notEqual(guard(from, from), false)
  next()
  assert.deepEqual(pushed, ['/server'])
  // The end of the session never waits for an answer.
  s.login = true
  assert.notEqual(guard(to, from), false)
})
test('a push that never became a job finds the reason in the check of its files', async (t) => {
  const last = { environmentId: shop, domain: 'shop.test', commit: 'a'.repeat(40), state: 'failed', reason: 'archive_refused', message: 'See Deployments.', sentAt: '2026-12-28T10:00:00Z' }
  const { curr, m } = await openConsole(t, { page: access({ last }) })
  assert.equal(m.check, null)
  const check = (more) => ({ id: job, source: 'files', state: 'failed', steps: [], phpVersion: '8.4', startedAt: '2026-12-28T10:00:00Z', refusal: { code: 'links' }, ...more })
  const { siteFiles } = await vite.ssrLoadModule('/src/files.ts')
  const { pushed } = siteFiles({ phpVersions: [], phpVersion: '8.4', checks: [check({ reportedCommit: 'b'.repeat(40) }), check({ reportedCommit: last.commit }), check({ reportedCommit: last.commit, startedAt: '2026-12-28T11:00:00Z', refusal: { code: 'too_large' } }), check(), check({ state: 'ready', refusal: undefined, reportedCommit: last.commit })] })
  assert.equal(pushed.length, 3)
  curr.value.ops.source.pushed = pushed
  assert.equal(m.check.code, 'too_large')
  // A job says it itself.
  m.last = { ...m.last, jobId: job }
  assert.equal(m.check, null)
})

// The workflow for a build of Node.js names what the site gets. The page can
// try another list, and nothing of it is sent or saved.
const nodeFlow = (name) => 'name: ' + name + '\nenv:\n  APP_DIR: \'.\'\n  # What the site gets.\n  PACK: |\n    dist\n    node_modules\n  # Variables for the build.\n  BUILD_ENV: |\n    CI=true\njobs: $& $1\n'
const nodeAccess = (more = {}) => access({ workflow: nodeFlow('environment'), repository: { ...form, workflow: nodeFlow('repository') }, pack: ['dist', 'node_modules'], ...more })
test('the list of a Node.js workflow changes only its own lines, in both files', async (t) => {
  const { m, api } = await openConsole(t, { page: nodeAccess(), more: { type: 5 } })
  assert.deepEqual(m.pack, ['dist', 'node_modules'])
  for (const [x, name] of [[m, 'environment'], [m.repository, 'repository']]) {
    assert.equal(x.previewWorkflow(m.pack), nodeFlow(name))
    assert.equal(x.previewWorkflow(['.output/', 'a $& b']), nodeFlow(name).replace('    dist\n    node_modules\n', () => '    .output/\n    a $& b\n'))
  }
  assert.deepEqual(api.asked, [])
})
test('reading the page again keeps the list, so nothing that was typed is lost', async (t) => {
  const { s, curr, m, api } = await openConsole(t, { page: nodeAccess(), more: { type: 5 } })
  const { pack } = m
  api.answer = async () => nodeAccess({ runCommands: false, port: 2222 })
  await s.ci.setAddress(curr.value, { host: '192.0.2.1', port: 2222 })
  assert.equal(m.port, 2222)
  assert.equal(m.pack, pack)
  api.answer = async () => nodeAccess({ pack: ['server.js'] })
  await s.ci.setAddress(curr.value, { host: '192.0.2.1', port: 2222 })
  assert.deepEqual(m.pack, ['server.js'])
})
test('without a list there is none to change', async (t) => {
  for (const page of [access(), nodeAccess({ pack: undefined, workflow: '', workflowReason: 'pack_names', repository: { ...form, workflow: '' } })]) {
    const { s, m } = await openConsole(t, { page, more: { type: 5 } })
    assert.deepEqual([m.pack, m.previewWorkflow], [undefined, undefined])
    s.login = true
  }
})

test('a static site shows its output folder in every form of the workflow', async (t) => {
  const workflow = "env:\n  APP_DIR: '.'\n  OUTPUT_DIR: 'dist'\n  BUILD: 'npm run build'\n"
  const { m } = await openConsole(t, { more: { type: 2, container: false }, page: access({ outputFolder: 'dist', workflow, repository: { ...form, workflow } }) })
  assert.deepEqual([m.reason, m.outputFolder], ['', 'dist'])
  for (const shown of [m, m.repository]) {
    assert.equal(shown.previewWorkflow(['web/out']), workflow.replace("'dist'", "'web/out'"))
    assert.match(shown.previewWorkflow(['.']), /OUTPUT_DIR: '\.'/)
    // A folder is text, never a pattern for the replacement.
    assert.match(shown.previewWorkflow(['$1']), /OUTPUT_DIR: '\$1'/)
  }
})
test('only a proxy has no CI', async (t) => {
  assert.equal((await openConsole(t, { more: { type: 4, container: false } })).m.reason, 'proxy')
})

// The two lines of a Go workflow that the page can try: the package with
// func main, and the other files, of which there can be none.
const goFlow = "env:\n  APP_DIR: '.'\n  # The package.\n  MAIN_PACKAGE: './cmd/api'\n  PROGRAM: 'api'\n  PACK: |\n    \n\njobs: MAIN_PACKAGE: 'x'\n"
test('the package and the other files of a Go workflow change only their own lines', async (t) => {
  const { m } = await openConsole(t, { more: { type: 1 }, page: access({ kind: 'files', mainPackage: './cmd/api', pack: [], workflow: goFlow, repository: { ...form, workflow: goFlow } }) })
  assert.deepEqual([m.mainPackage, m.python], ['./cmd/api', false])
  for (const shown of [m, m.repository]) {
    assert.equal(shown.previewWorkflow([], './cmd/api'), goFlow)
    assert.equal(shown.previewWorkflow(['templates', 'a $& b'], './cmd/$1'), goFlow.replace("'./cmd/api'", () => "'./cmd/$1'").replace('PACK: |\n    \n', () => 'PACK: |\n    templates\n    a $& b\n'))
  }
})
test('a Python site from files has a workflow without a list', async (t) => {
  const { m } = await openConsole(t, { more: { type: 6 }, page: access({ kind: 'files', workflow: 'name: x\n', repository: { ...form, workflow: 'name: x\n' } }) })
  assert.deepEqual([m.python, m.mainPackage, m.pack, m.previewWorkflow], [true, undefined, undefined, undefined])
})
