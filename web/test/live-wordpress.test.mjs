// The WordPress of a site, run as the console runs it. Only the API is a
// stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
const { loginAs, packageRows, wordpressInfo } = await vite.ssrLoadModule('/src/wordpress.ts')

const [shop, job, one, copy, draft, other] = [1, 2, 3, 4, 5, 6].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const until = async (check, what) => {
  for (let i = 0; i < 400; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const item = (id, more) => ({ id, name: id, version: '1.0', active: true, directory: true, ...more })
const present = (more) => ({ mode: 'managed', network: false, updates: true, version: '7.1.5', next: '7.2', phpVersion: '8.5', known: true, title: 'Shop', administrator: 'owner', administrators: ['owner', 'kofi'], email: 'owner@example.test',
  plugins: [item('mail', { next: '1.1' }), item('own', { directory: false, own: true, active: false }), item('new', { directory: false })], themes: [item('plain'), item('astra', { active: false })], changed: [], checkedAt: '2026-12-31T18:00:00Z', checking: false, ...more })
const found = (id, more) => ({ id, name: id, version: '2.0', author: 'Someone', installed: false, tested: true, ...more })

async function openConsole(t, { mode = 'managed', state = {}, area = 'site', stagingOf } = {}) {
  const x = { sent: [], asked: [], went: [], reads: 0, refuse: {}, plan: {}, check: {}, items: [], state: present({ mode, ...state }), job: { state: 'succeeded', resultCode: 'complete' }, stage: null }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace(/environments\/[a-f0-9-]{36}\//, '')
    if (path === 'wordpress') x.reads++
    const body = path.startsWith('jobs/') ? { id: job, operation: x.sent.at(-1)[0].replace('!', ''), waitCode: 'none', environmentId: x.curr.value.id, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...x.job }
      : path === 'wordpress' ? x.state instanceof Response ? x.state.clone() : x.state
        : path === 'files' ? { source: { repository: '' }, phpVersions: ['8.5'], phpVersion: '8.5', checks: [] }
          : path === 'commands' ? { set: 1, migration: null, commands: [{ text: 'php warm.php', limit: 1 }] } : path === 'folders' ? { root: '.', folders: [], unused: [] } : undefined
    return body instanceof Response ? body : body ? Response.json(body) : Response.json({ code: 'unavailable' }, { status: 503 })
  }
  const record = (id = shop, rev = 7, from = stagingOf) => keepOps({ id, name: 'shop.test', rev, type: 0, container: true, staging: !!from, stagingOf: from, stage: x.stage, detailLoaded: true, db: [], settings: {}, workers: [], stored: { runtime: { ...(mode && { wordpress: mode }) } } })
  x.record = record
  const curr = ref(record())
  const s = reactive({ login: false, sid: shop, area, page: 'Settings', projects: {}, sites: [] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: shop }), domains: ref([]), services: ref(undefined), lookupFailure() {},
    async refresh() { curr.value = record() },
    async filesRequest(action, id, signal, body) {
      x.asked.push([action, id, JSON.parse(JSON.stringify(body))])
      if (x.refuse[action]) throw x.refuse[action]
      if (action === 'wordpress/search') return { items: x.items }
      if (action === 'wordpress/check') return x.state
      return action === 'check' ? { id: one, source: 'wordpress', state: 'ready', steps: [], startedAt: '2026-12-31T10:00:00Z', expiresAt: '2027-01-01T10:00:00Z', phpVersion: '8.5',
        fileName: 'Mail 1.1', files: 12, bytes: 4096, migrations: [], notices: [], writableFolders: [], wordPress: { changes: [], ...x.review }, ...x.check } : {}
    },
    async applicationRequest(action, id, signal, body, key) {
      x.sent.push([action + (key ? '!' : ''), JSON.parse(JSON.stringify(body))])
      if (x.refuse[action]) throw x.refuse[action]
      if (action === 'reauth') return
      if (!key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64), ...(body.preparedId && { project: { id: body.preparedId } }), ...(body.full && { database: 'full' }), ...x.plan }
      if (x.lose) throw new TypeError('no connection')
      return { jobId: job }
    }
  }
  s.projects.wordpressPage = (site, hash, tab) => x.went.push([site.id, hash, ...(tab ? [tab] : [])])
  s.projects.stageWordPress = (site) => x.went.push([site.id, 'staging'])
  siteOps({ s, c, curr })
  t.after(async () => { s.login = true; await nextTick() })
  if (mode) await until(() => !curr.value.ops.wordpress.loading, 'WordPress was not read')
  return Object.defineProperty(Object.assign(x, { s, c, curr }), 'wp', { get: () => curr.value.ops.wordpress })
}
const names = (m) => m.changes.map((x) => [x.group, x.action, x.id].join(' '))

test('only a site that runs WordPress has a panel, and only that one is read', async (t) => {
  const x = await openConsole(t, { mode: '' })
  await new Promise((done) => setTimeout(done, 50))
  assert.deepEqual([x.curr.value.wp, x.reads], [undefined, 0])
})
test('the panel has the words of the screen', async (t) => {
  const x = await openConsole(t)
  const { wp } = x.curr.value
  assert.deepEqual([wp.mode, wp.project, wp.automatic, wp.version, wp.next, wp.Title, wp.Administrator, wp.Multisite], ['Managed', false, true, '7.1.5', '7.2', 'Shop', 'owner', 'Disabled'])
  assert.deepEqual(wp.Plugins.map((p) => [p.id, p.next, p.active, p.source, p.own]), [['mail', '1.1', true, true, false], ['own', '', false, false, true], ['new', '', true, false, false]])
})
test('a project from GitHub shows its WordPress and has no mode', async (t) => {
  const x = await openConsole(t, { mode: 'project' })
  assert.deepEqual([x.curr.value.wp.project, x.curr.value.wp.mode], [true, ''])
})
test('an answer that is no WordPress is refused', () => {
  for (const wrong of [null, {}, present({ mode: 'other' }), present({ updates: 'yes' }), present({ plugins: [{ id: 'x' }] }), present({ changed: [1] })]) assert.throws(() => wordpressInfo(wrong))
  assert.throws(() => packageRows({ items: [{ id: 'x' }] }))
  assert.deepEqual(wordpressInfo(present({ changed: ['a.php'], moreChanged: 3 })).changed, ['a.php', 'and 3 more'])
})
test('a site without a version says when this works', async (t) => {
  const x = await openConsole(t, { state: {} })
  x.state = Response.json({ code: 'deployment_required' }, { status: 409 })
  Object.assign(x.wp, { loading: true })
  x.s.page = 'Overview'
  await nextTick()
  x.s.page = 'Settings'
  await until(() => x.wp.readError, 'no sentence')
  assert.equal(x.wp.readError, 'You can change this after the first deployment.')
})
test('changes replace what they contradict', async (t) => {
  const { wp, curr } = await openConsole(t)
  const [mail] = curr.value.wp.Plugins, [plain, astra] = curr.value.wp.Themes
  wp.queue({ group: 'Plugins', item: mail, action: 'Update' })
  wp.queue({ group: 'Plugins', item: mail, action: 'Deactivate' })
  assert.deepEqual(names(wp), ['Plugins Update mail', 'Plugins Deactivate mail'])
  wp.queue({ group: 'Plugins', item: mail, action: 'Remove' })
  assert.deepEqual(names(wp), ['Plugins Remove mail'])
  wp.queue({ group: 'Themes', item: astra, action: 'Activate' })
  wp.queue({ group: 'Themes', item: plain, action: 'Activate' })
  assert.deepEqual(names(wp), ['Plugins Remove mail', 'Themes Activate plain'])
  for (let i = 0; i < 60; i++) wp.queue({ group: 'Plugins', item: { ...mail, id: 'p' + i }, action: 'Update' })
  assert.equal(wp.changes.length, 50)
  assert.match(wp.error, /Up to 50 changes/)
})
test('a search leaves out what is installed and adds what a plugin needs', async (t) => {
  const x = await openConsole(t)
  x.items = [found('mail', { installed: true }), found('forms', { also: ['queue'], tested: false }), found('new', { needsPhp: '9.0' })]
  x.wp.open('Plugins')
  assert.deepEqual([x.went.at(-1), x.wp.searched], [[shop, 'wordpress-plugins'], false])
  await x.wp.search('  forms ')
  assert.deepEqual(x.asked, [['wordpress/search', shop, { kind: 'plugin', query: 'forms' }]])
  assert.deepEqual(x.wp.results.map((r) => [r.id, r.testedHere, r.php, r.dependency]), [['forms', false, '', ['queue']], ['new', true, '9.0', []]])
  x.wp.choose(x.wp.results[0])
  assert.deepEqual(names(x.wp), ['Plugins Add queue', 'Plugins Add forms'])
  assert.deepEqual(x.went.at(-1), [shop, 'settings', 'WordPress'])
  x.refuse['wordpress/search'] = new Failure(503, 'wordpress_unreachable')
  await x.wp.search('forms')
  assert.match(x.wp.error, /wordpress.org does not answer/)
  assert.equal(x.wp.busy, false)
})
test('changes of a Managed site become one version after a backup', async (t) => {
  const x = await openConsole(t, { area: 'wordpress' })
  const [mail] = x.curr.value.wp.Plugins
  x.wp.queue({ group: 'Plugins', item: mail, action: 'Update' })
  x.wp.queue({ group: 'Plugins', item: { id: 'forms', name: 'Forms', version: '2.0' }, action: 'Add' })
  x.wp.activate(1, true)
  x.wp.review(true)
  assert.deepEqual([names(x.wp).at(-1), x.went.at(-1)], ['WordPress Update wordpress', [shop, 'wordpress-update']])
  await x.wp.action('apply')
  assert.deepEqual(x.asked, [['check', shop, { source: 'wordpress', changes: [{ kind: 'plugin', id: 'mail', action: 'update' }, { kind: 'plugin', id: 'forms', action: 'add', activate: true }, { kind: 'core', action: 'update' }] }]])
  assert.deepEqual(x.sent, [['update', { preparedId: one, label: 'Mail 1.1', omit: [1], backup: true }], ['update!', { preparedId: one, label: 'Mail 1.1', omit: [1], backup: true, expectedRevision: 7, planDigest: 'd'.repeat(64) }]])
  assert.deepEqual([x.wp.changes, x.wp.error, x.wp.done, x.went.at(-1)], [[], '', 'The new version is online.', [shop, 'settings', 'WordPress']])
})
test('changes of a Standard site go into its folders, with nothing else in the request', async (t) => {
  const x = await openConsole(t, { mode: 'standard' })
  x.review = { direct: true }
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[1], action: 'Activate' })
  await x.wp.action('apply', {})
  assert.deepEqual(x.sent[0], ['update', { preparedId: one, backup: true }])
  assert.deepEqual([x.wp.done, x.wp.changes.length], ['The changes are online.', 0])
})
test('a refused check keeps the changes and names what is wrong', async (t) => {
  const x = await openConsole(t)
  x.check = { state: 'failed', refusal: { code: 'wordpress_php', entry: 'Forms', needs: '9.0', php: '8.5' } }
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[0], action: 'Update' })
  await x.wp.action('apply')
  assert.equal(x.wp.error, 'Forms needs PHP 9.0 or newer.')
  assert.deepEqual([x.sent, x.wp.changes.length, x.wp.busy], [[], 1, false])
})
test('a lost answer is asked for again with the same check', async (t) => {
  const x = await openConsole(t)
  x.lose = true
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[0], action: 'Update' })
  await x.wp.action('apply')
  assert.ok(x.wp.error)
  assert.equal(x.wp.changes.length, 1)
  x.lose = false
  await x.wp.action('apply')
  assert.equal(x.asked.filter(([action]) => action === 'check').length, 1)
  assert.equal(x.sent.filter(([action]) => action === 'update').length, 1, 'reviewed twice')
  assert.equal(x.wp.changes.length, 0)
})
test('another mode needs the password and a check of its own', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'], wordPressMode: 'standard' }
  x.review = { mode: 'standard' }
  await x.wp.action('mode', { password: 'typed', mode: 'Standard' })
  assert.deepEqual(x.asked, [['check', shop, { source: 'wordpress', mode: 'standard' }]])
  assert.deepEqual(x.sent.map(([action]) => action), ['update', 'reauth!', 'update!'])
  assert.equal(x.sent[0][1].label, 'Change to Standard')
  assert.equal(JSON.stringify([x.sent[0], x.sent[2]]).includes('typed'), false)
  x.plan = { requires: ['password'], wordPressMode: 'managed' }
  x.sent.length = 0
  await x.wp.action('mode', { password: 'typed', mode: 'Standard' })
  assert.deepEqual(x.sent.map(([action]) => action), ['update'], 'a plan for another mode was sent')
  assert.match(x.wp.error, /This site changed/)
})
test('the switch for security releases asks for the password', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'] }
  await x.wp.action('automatic', { password: 'typed' })
  assert.deepEqual([x.sent[0], x.sent[1][1].password, x.wp.done], [['wordpress-updates', { updates: false }], 'typed', 'Saved.'])
})
test('the new administrator password is in one request only', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'], draftId: draft }
  await x.wp.action('password', { password: 'typed', adminPassword: 'a new long password' })
  assert.deepEqual(x.sent.map(([action]) => action), ['wordpress-password', 'reauth!', 'wordpress-password!'])
  assert.deepEqual(x.sent[0][1], { adminPassword: 'a new long password' })
  assert.deepEqual(x.sent[2][1], { draftId: draft, expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.equal(JSON.stringify([x.sent.slice(1), x.wp]).includes('a new long password'), false)
  assert.equal(x.wp.done, 'The new password is set.')
})
test('a password that is too short says so', async (t) => {
  const x = await openConsole(t)
  x.refuse['wordpress-password'] = new Failure(400, 'wordpress_password')
  await x.wp.action('password', { password: 'typed', adminPassword: 'short' })
  assert.match(x.wp.error, /at least 12 characters/)
  assert.deepEqual([x.wp.busy, x.sent.length], [false, 1])
})
test('looking for updates goes on until the server is done', async (t) => {
  const x = await openConsole(t)
  x.state = present({ checking: true })
  const looked = x.wp.action('check')
  await until(() => x.wp.checking && x.asked.length, 'not asked')
  x.state = present({ checking: false, checkError: 'wordpress_unreachable', next: '7.3' })
  await looked
  assert.deepEqual([x.wp.checking, x.curr.value.wp.next], [false, '7.3'])
  assert.match(x.wp.checkProblem, /wordpress.org does not answer/)
})
test('changes go to the copy of a site and wait there', async (t) => {
  const x = await openConsole(t)
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[0], action: 'Update' })
  await x.wp.stage()
  assert.deepEqual([x.wp.changes, x.went.at(-1)], [[], [shop, 'staging']])
  x.s.sid = copy
  x.c.site.value = { id: copy }
  x.curr.value = x.record(copy, 1, { id: shop, name: 'shop.test' })
  await until(() => !x.wp.loading, 'the copy was not read')
  assert.deepEqual(names(x.wp), ['Plugins Update mail'])
  await x.wp.action('apply')
  assert.deepEqual([x.sent[0][0], 'backup' in x.sent[0][1]], ['update', false], 'a copy has no backup')
})
test('with a running copy its page of changes opens at once', async (t) => {
  const x = await openConsole(t)
  x.stage = { id: copy, name: 'copy.test', revision: 2 }
  x.curr.value = x.record()
  await nextTick()
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[0], action: 'Update' })
  await x.wp.stage()
  assert.deepEqual(x.went.at(-1), [copy, 'wordpress-update'])
})
test('a full copy is only sent if the server plans one', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'] }
  await x.wp.fullCopy({ stageDomain: 'copy.test', baselineId: other, password: 'typed' })
  assert.deepEqual([x.sent[0], x.wp.done], [['stage-seed', { stageDomain: 'copy.test', baselineId: other, full: true }], 'Copy created.'])
  x.sent.length = 0
  x.plan = { requires: ['password'], database: 'empty' }
  await x.wp.fullCopy({ stageDomain: 'copy.test', baselineId: other, password: 'typed' })
  assert.deepEqual(x.sent.map(([action]) => action), ['stage-seed'])
})
test('signing out forgets the changes', async (t) => {
  const x = await openConsole(t)
  x.wp.queue({ group: 'Plugins', item: x.curr.value.wp.Plugins[0], action: 'Update' })
  x.s.login = true
  await nextTick()
  assert.equal(x.curr.value.wp, undefined)
})

test('a login asks which administrator only if nobody can know', async (t) => {
  assert.equal(loginAs(['ama'], ''), 'ama')
  assert.equal(loginAs(['ama', 'kofi'], ''), '')
  assert.equal(loginAs(['ama', 'kofi'], 'kofi'), 'kofi')
  assert.equal(loginAs(['ama', 'kofi'], 'esi'), '')
  assert.equal(loginAs([], 'esi'), '')
  assert.deepEqual(wordpressInfo(present({})).Administrators, ['owner', 'kofi'])
  assert.throws(() => wordpressInfo(present({ administrators: undefined })))
})
