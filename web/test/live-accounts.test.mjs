// Accounts, the team and the rights of a role, run as the console runs them: the
// real console, router and sign-in. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { createServer } from 'vite'
import { createSSRApp, effectScope, nextTick, reactive, watch } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', ssr: { external: ['vue', 'vue-router'] },
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const kept = new Map()
globalThis.sessionStorage = { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v), removeItem: (k) => kept.delete(k), key: (i) => [...kept.keys()][i], get length() { return kept.size } }
// A real channel would keep this process alive.
globalThis.BroadcastChannel = class { postMessage() {} close() {} }
globalThis.document = { hidden: false, querySelector: () => null }
globalThis.window = { scrollTo() {}, setTimeout: (...x) => setTimeout(...x) }
const { useConsole } = await vite.ssrLoadModule('/src/console.ts')
const { siteAccounts, auditPeople, entryProblem } = await vite.ssrLoadModule('/src/live/accounts.js')
const { createSignIn } = await vite.ssrLoadModule('/src/live/signIn.js')
const { allRights, dashboardRights, readRight } = await vite.ssrLoadModule('/src/rights.ts')
const { auditAction, auditOutcome, jobActor } = await vite.ssrLoadModule('/src/presentation.ts')

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const [boss, ama, shop, blog, copy] = [1, 2, 3, 4, 5].map(uuid)
const rightsOf = { administrator: allRights, manager: allRights.slice(0, 10), user: allRights.slice(0, 5), viewer: allRights.slice(0, 1) }
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 5))
  }
  assert.fail(what)
}
const site = (id, domain, environment = 'production') => ({ id, domain, type: 'php', revision: 1, environment, state: 'public-active', lastBackupAt: null, workers: 'none' })
const member = (id, name, role, sites, more) => ({ id, name, email: name.toLowerCase() + '@example.com', timezone: 'UTC', role, allSites: !sites, sites: sites || [], enabled: true, twoFactor: false, ...more })

// One server with accounts. A test changes `api` the way another person would.
async function open(t, { role = 'administrator', signedIn = true, path = '/environments', ...more } = {}) {
  const api = {
    signedIn, setup: false, emailLogin: true, twoFactor: false, refuse: {}, sent: [], reads: [],
    me: { id: boss, access: 1, name: 'Esi', email: 'esi@example.com', timezone: 'Africa/Accra', role, allSites: true, rights: rightsOf[role] },
    own: { notify: true, emailReady: false, sites: [shop], sessions: [{ id: 'a', browser: 'Firefox on macOS', address: '', lastUsedAt: '2027-01-01T10:00:00Z', current: true },
      { id: 'b', browser: 'Chrome on Windows', address: '', lastUsedAt: '2027-01-01T09:00:00Z', current: false }] },
    team: [member(boss, 'Esi', 'administrator'), member(ama, 'Ama', 'manager', [shop])],
    access: [{ environmentId: shop, siteId: shop, ciKeys: ['GitHub'], sftpAccounts: ['ama'], databaseUsers: [] }, { environmentId: copy, siteId: shop, ciKeys: [], sftpAccounts: [], databaseUsers: ['report'] }],
    ...more
  }
  const session = () => ({ authenticated: api.signedIn, csrfToken: 'proof', expiresAt: new Date(Date.now() + 1800000).toISOString(), twoFactor: api.twoFactor,
    ...(api.signedIn ? { account: api.me } : { ...(api.setup && { setup: true }), ...(api.emailLogin && { emailLogin: true }) }) })
  const answer = (status, body) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  globalThis.fetch = async (url, { method, body, headers, signal }) => {
    signal?.throwIfAborted()
    const name = url.replace('/api/v1/', '')
    if (method === 'POST') {
      api.sent.push([name, body ? JSON.parse(body) : undefined, headers['X-CSRF-Token']])
      const no = api.refuse[name]
      if (no) return answer(no[0], { code: no[1], ...no[2] })
      if (['login', 'setup'].includes(name)) { Object.assign(api, { signedIn: true, setup: false }); return answer(200, { csrfToken: 'proof', expiresAt: session().expiresAt }) }
      api.done?.(name, JSON.parse(body))
      return answer(204)
    }
    api.reads.push(name)
    const needed = readRight(name)
    if (name !== 'session' && (!api.signedIn || needed && !api.me.rights.includes(needed))) return answer(api.signedIn ? 403 : 401, { code: api.signedIn ? 'forbidden' : 'session' })
    const found = { session: session(), environments: { items: [site(shop, 'shop.test'), site(blog, 'blog.test'), site(copy, 'try.shop.test', 'staging')], nextCursor: '' },
      account: api.own, team: { items: api.team }, 'team/resources': { items: api.access } }[name]
    return found ? answer(200, found) : name.startsWith('server/audit') ? answer(200, { items: [], people: [] }) : answer(404, { code: 'not_found' })
  }
  const page = { render: () => null }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: page }, { path: '/login', name: 'login', component: page }, { path: '/environments', name: 'sites', component: page },
    { path: '/environments/:id', name: 'site', component: page }, { path: '/server', name: 'server', component: page }, { path: '/server/activity', name: 'activity', component: page }] })
  await router.push(path)
  const app = createSSRApp(page).use(router), scope = effectScope()
  const s = reactive({ login: true, accountOpen: false, area: 'sites', page: 'Sites', sites: [], roles: [], settings: {}, codeStep: false })
  const auditFilter = reactive({ person: '', site: '' }), out = []
  const x = app.runWithContext(() => scope.run(() => {
    const warn = console.warn
    console.warn = () => {} // Nothing is mounted here.
    const c = useConsole({ allSites: true })
    console.warn = warn
    const accounts = siteAccounts({ s, c, auditFilter, logout: () => out.push('logout') })
    watch(() => [c.session.value, c.account.value], () => { s.login = !c.session.value || accounts.unnamed() }, { immediate: true, flush: 'sync' })
    watch(c.page, (p) => { if (p) s.sites = p.items.map((i) => ({ id: i.id, name: i.domain, staging: i.environment === 'staging' })) })
    return { c, accounts, ...createSignIn({ c, s }) }
  }))
  t.after(() => { s.login = true; scope.stop() })
  await until(() => !x.c.busy.value, 'the page never loaded')
  await nextTick()
  return { api, s, m: s.accounts, auditFilter, out, router, last: () => api.sent.at(-1), ...x }
}
async function users(x) {
  Object.assign(x.s, { area: 'server', page: 'Users' })
  await until(() => !x.m.loading, 'the team was not read')
  await nextTick()
}

test('without an account there is only the page for the first one', async (t) => {
  const x = await open(t, { signedIn: false, setup: true, emailLogin: false })
  assert.deepEqual([x.c.firstAccount.value, x.c.canLogin.value, x.api.reads], [true, true, ['session']])
  const form = { setupCode: 'ABCDEFGHJKLM', name: 'Esi', email: 'esi@example.com', password: 'a long password for esi' }
  x.api.refuse.setup = [409, 'setup_expired']
  x.accounts.enter(form)
  await until(() => x.c.refused.value, 'no answer')
  assert.equal(entryProblem(x.c.refused.value, ''), 'setup_expired')
  assert(!x.s.panelStep)
  x.api.refuse = {}
  x.accounts.enter(form)
  await until(() => x.c.session.value && !x.c.busy.value, 'not signed in')
  assert.deepEqual(x.last(), ['setup', form, 'proof'])
  assert.deepEqual([x.s.login, x.s.role, x.m.me.Name], [false, 'Administrator', 'Esi'])
  assert.equal(x.s.panelStep, true, 'next comes the optional panel domain')
  x.s.login = true
  assert.equal(x.s.panelStep, false)
})

test('a normal sign-in has no step after it', async (t) => {
  const x = await open(t)
  assert(!x.s.login && !x.s.panelStep)
})

test('a refused first account says which entry is wrong', () => {
  assert.match(entryProblem('invalid', 'email'), /email address/)
  assert.match(entryProblem('invalid', 'newPassword'), /15 characters/)
  assert.equal(entryProblem('login', ''), '')
})

test('the account from before is asked for name and email before anything opens', async (t) => {
  const x = await open(t, { signedIn: false, emailLogin: false })
  x.api.me = { ...x.api.me, name: '', email: '' }
  x.submit({ email: 'typed@example.com', password: 'old password' })
  await until(() => x.c.session.value && !x.c.busy.value, 'not signed in')
  // It has no email yet, so none is sent.
  assert.deepEqual(x.last()[1], { password: 'old password' })
  assert.deepEqual([x.accounts.unnamed(), x.s.login], [true, true])
  x.api.refuse['account/complete'] = [400, 'invalid', { field: 'email' }]
  await x.accounts.complete({ name: 'Esi', email: 'esi' })
  assert.match(x.s.authFailure, /email address/)
  x.api.refuse = {}
  x.api.done = (_, body) => Object.assign(x.api.me = { ...x.api.me }, body)
  await x.accounts.complete({ name: 'Esi', email: 'esi@example.com' })
  assert.deepEqual(x.last().slice(0, 2), ['account/complete', { name: 'Esi', email: 'esi@example.com' }])
  assert.deepEqual([x.accounts.unnamed(), x.s.login, x.s.accessChanged], [false, false, false])
})

test('signing in sends the email, and the session says what the role may do', async (t) => {
  const x = await open(t, { signedIn: false, role: 'viewer' })
  x.submit({ email: 'esi@example.com', password: 'pw' })
  await until(() => x.c.session.value && !x.c.busy.value, 'not signed in')
  assert.deepEqual(x.last()[1], { password: 'pw', email: 'esi@example.com' })
  assert.deepEqual([x.s.role, x.s.rights.readOnly, x.s.rights.server, x.s.rights.hiddenTabs.includes('Logs')], ['Viewer', true, false, true])
  assert(Date.parse(x.s.expiresAt) > Date.now())
  assert.equal(x.c.password.value + x.c.email.value, '')
})

test('the own account is saved, and only with what the form asked', async (t) => {
  const x = await open(t)
  await x.accounts.open(async () => {})
  await until(() => !x.m.loading, 'the account was not read')
  assert.deepEqual([x.m.me.Sites, x.m.me.Zone, x.m.me.notify, x.m.emailReady], ['All sites', 'Africa/Accra', true, false])
  assert.deepEqual(x.m.sessions.map((r) => [r.browser, r.current]), [['Firefox on macOS · This browser', true], ['Chrome on Windows', false]])
  assert(await x.m.save('Profile', { Name: 'Esi B', Email: 'esi@example.com', Zone: 'UTC' }))
  assert.deepEqual(x.last().slice(0, 2), ['account/profile', { name: 'Esi B', email: 'esi@example.com', timezone: 'UTC' }])
  assert.equal(x.m.done, 'Saved.')
  await x.m.save('Notifications', { notify: false })
  assert.deepEqual(x.last().slice(0, 2), ['account/notifications', { notify: false }])
  await x.m.save('End', { id: 'b' })
  assert.deepEqual(x.last().slice(0, 2), ['account/sessions/end', { id: 'b' }])
  await x.m.save('End all others', {})
  assert.deepEqual(x.last().slice(0, 2), ['account/sessions/end-others', {}])
  // The own session ends like with Sign out.
  await x.m.save('End', { id: 'a' })
  assert.deepEqual([x.out, x.last()[0]], [['logout'], 'account/sessions/end-others'])
})

test('a refused own change says why and keeps nothing secret', async (t) => {
  const x = await open(t)
  await x.accounts.open(async () => {})
  await until(() => !x.m.loading, 'the account was not read')
  const words = { reauth_denied: [403, /^Your present password is not correct\.$/], email_taken: [409, /already in use/], throttled: [429, /Try again in 8 s/, { retryAfterSeconds: 8 }] }
  for (const [code, [status, text, more]] of Object.entries(words)) {
    x.api.refuse['account/password'] = [status, code, more]
    assert.equal(await x.m.save('Password', { password: 'present secret', newPassword: 'a new long secret' }), false)
    assert.match(x.m.error, text)
    assert(x.c.session.value, code + ' closed the page')
  }
  assert.doesNotMatch(JSON.stringify([x.s, x.c.notice.value]), /secret/)
})

test('an own new password is no changed access', async (t) => {
  const x = await open(t)
  x.api.done = () => { x.api.me = { ...x.api.me, access: 2 } }
  assert(await x.m.save('Password', { password: 'old', newPassword: 'a new long password' }))
  assert.deepEqual([x.c.account.value.access, x.s.accessChanged], [2, false])
  // The next change is one of somebody else.
  x.api.me = { ...x.api.me, access: 3 }
  await x.c.refresh()
  assert.equal(x.s.accessChanged, true)
})

test('the team is shown by name, and changes name people and sites by ID', async (t) => {
  const x = await open(t, { twoFactor: true })
  await users(x)
  assert.deepEqual(x.s.roles.map((r) => [r.Name, r.Role, r.Sites, r.Status]), [['Esi', 'Administrator', 'All sites', 'Active'], ['Ama', 'Site manager', ['shop.test'], 'Active']])
  const proof = { password: 'mine', code: '123 456' }, sent = { password: 'mine', code: '123456' }
  const kofi = { Name: 'Kofi', Email: 'kofi@example.com', newPassword: 'a long password for kofi', Role: 'User', Sites: ['blog.test'], id: undefined, ...proof }
  const cases = {
    'Add user': [kofi, 'team/add', { name: 'Kofi', email: 'kofi@example.com', timezone: 'UTC', newPassword: 'a long password for kofi', role: 'user', allSites: false, sites: [blog] }],
    Edit: [{ Name: 'Ama', Email: 'ama@example.com', Role: 'Administrator', Sites: 'All sites', id: ama, ...proof }, 'team/change', { id: ama, name: 'Ama', email: 'ama@example.com', role: 'administrator', allSites: true, sites: [] }],
    'Set a new password': [{ id: ama, newPassword: 'another long password', ...proof }, 'team/password', { id: ama, newPassword: 'another long password' }],
    Disable: [{ id: ama, ...proof }, 'team/disable', { id: ama }], Enable: [{ id: ama, ...proof }, 'team/enable', { id: ama }],
    'Turn off two-factor login': [{ id: ama, ...proof }, 'team/two-factor-off', { id: ama }], Remove: [{ id: ama, ...proof }, 'team/remove', { id: ama }]
  }
  for (const [action, [form, path, body]] of Object.entries(cases)) {
    assert(await x.m.save(action, form), action)
    assert.deepEqual(x.last().slice(0, 2), [path, { ...body, ...sent }], action)
  }
  const before = x.api.sent.length
  assert.equal(await x.m.save('Remove', { id: ama, password: 'mine', code: '12' }), false)
  assert.deepEqual([x.api.sent.length, x.m.error], [before, 'Enter the six digits from your authenticator.'])
})

test('a refused change of the team keeps the form and says why', async (t) => {
  const x = await open(t)
  await users(x)
  const words = { last_administrator: /needs one administrator/, email_taken: /already in use/, not_found: /no longer exists/, code_used: /Wait for the next one: 9 s/ }
  for (const [code, text] of Object.entries(words)) {
    x.api.refuse['team/remove'] = [code === 'not_found' ? 404 : 409, code, { retryAfterSeconds: 9 }]
    assert.equal(await x.m.save('Remove', { id: ama, password: 'mine' }), false)
    assert.match(x.m.error, text)
  }
  x.api.refuse['team/add'] = [400, 'invalid', { field: 'sites' }]
  await x.m.save('Add user', { Name: 'K', Email: 'k@example.com', newPassword: 'x', Role: 'User', Sites: [], password: 'mine' })
  assert.match(x.m.error, /at least one site/)
})

test('before a removal the page shows what stays, also of a copy', async (t) => {
  const x = await open(t)
  await users(x)
  assert.deepEqual(x.m.keys, [{ siteId: shop, name: 'GitHub' }])
  const [first] = x.m.sites, staged = x.m.sites.find((a) => a.staging)
  assert.deepEqual([first.name, first.ops.sftp.rows], ['shop.test', [{ username: 'ama' }]])
  assert.deepEqual([staged.name, staged.stagingOf.name, staged.db[0].users], ['try.shop.test', 'shop.test', [{ name: 'report' }]])
})

test('a role that changes while a page is open is noticed at the next refusal', async (t) => {
  const x = await open(t, { role: 'manager' })
  x.api.me = { ...x.api.me, role: 'viewer', access: 2, rights: rightsOf.viewer }
  const { Failure } = await vite.ssrLoadModule('/src/api.ts')
  x.c.lookupFailure(new Failure(403, 'forbidden'))
  await until(() => x.s.accessChanged, 'the change was not noticed')
  assert.deepEqual([x.c.session.value, x.s.role, x.s.rights.readOnly], [true, 'Viewer', true])
  // The end of the session still closes the page.
  x.c.lookupFailure(new Failure(403, 'csrf'))
  assert.equal(x.c.session.value, false)
})

test('a page never asks for what the role cannot read', async (t) => {
  for (const [role, path, unread] of [['viewer', '/environments/' + shop, /backups|settings|databases|domains|staging/], ['user', '/environments/' + shop, /settings|databases|domains/], ['viewer', '/server/activity', /^server|^jobs/], ['manager', '/server', /^server/]]) {
    const x = await open(t, { role, path })
    await until(() => !x.c.busy.value, 'never loaded')
    assert(!x.api.reads.some((r) => unread.test(r)), role + ' ' + path + ' ' + x.api.reads)
    assert(x.c.session.value)
    if (path.startsWith('/server')) assert.equal(x.router.currentRoute.value.path, '/environments')
  }
})

test('a part of a page that asks anyway is refused here, without a request', async (t) => {
  const x = await open(t, { role: 'viewer' }), { request } = await vite.ssrLoadModule('/src/api.ts')
  const before = x.api.reads.length
  await assert.rejects(request('team'), { status: 403, code: 'role' })
  await assert.rejects(request('server/audit'), { status: 403, code: 'role' })
  assert.equal(x.api.reads.length, before)
})

const alone = !existsSync(new URL('../../go.mod', import.meta.url))
test('the names of the rights and the filters are those of the server', { skip: alone && 'needs the server code' }, () => {
  const go = readFileSync(new URL('../../internal/agent/rights.go', import.meta.url), 'utf8')
  const names = [...go.matchAll(/^\tright[A-Z]\w+\s+= "([a-z.-]+)"/gm)].map((m) => m[1]).filter((n) => !['signed-in', 'everybody'].includes(n))
  assert.deepEqual([...allRights].sort(), names.sort())
  assert.deepEqual(dashboardRights(rightsOf.manager).blockedPanels, [])
  assert.equal(dashboardRights(rightsOf.manager).add, false)
})

test('the audit filter asks the server by ID', async (t) => {
  const x = await open(t)
  const people = [{ id: ama, name: 'Ama' }, { id: boss, name: 'Esi', removed: true }]
  const list = { items: [], people }
  x.c.audit.value = list
  await nextTick()
  assert.deepEqual(x.s.auditPeople, ['Ama', 'Esi (removed)', 'Server CLI', 'CI', 'Keelstead', 'Not signed in'])
  await x.router.push('/server')
  await until(() => !x.c.busy.value, 'never loaded')
  x.c.audit.value = list
  Object.assign(x.auditFilter, { person: 'Esi (removed)', site: 'blog.test' })
  await until(() => x.api.reads.includes('server/audit?person=' + boss + '&site=' + blog), 'not asked: ' + x.api.reads)
  x.c.audit.value = list
  await nextTick()
  Object.assign(x.auditFilter, { person: 'Server CLI', site: '' })
  await until(() => x.api.reads.includes('server/audit?person=terminal'), 'not asked: ' + x.api.reads)
})

test('people with one name can be told apart', () => {
  const same = auditPeople([{ id: ama, name: 'Ama' }, { id: boss, name: 'Ama' }, { id: shop, name: 'Ama', removed: true }, { id: blog, name: 'CI' }, { id: copy, name: '' }])
  assert.deepEqual(same.map((p) => p.label), ['Ama · 2222', 'Ama · 1111', 'Ama (removed)', 'CI · 4444', 'Operator'])
})

test('a changed role is told with both roles, and a job with its person', () => {
  const e = { event: 'account.role', outcome: 'manager_to_user' }
  assert.deepEqual([auditAction(e), auditOutcome(e)], ['Role changed · Site manager → User', 'Site manager → User'])
  assert.equal(auditOutcome({ event: 'account.add', outcome: 'manager' }), 'Site manager')
  assert.equal(jobActor({ source: 'dashboard', person: { id: ama, name: 'Ama', removed: true } }), 'Ama (removed)')
  assert.equal(jobActor({ source: 'terminal' }), 'Terminal')
})
