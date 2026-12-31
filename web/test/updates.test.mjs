// Deploy update and the one-click actions, run as the console runs them. Only
// the API and the page around them are stand-ins.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { createSSRApp, nextTick, reactive } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { siteUpdates } = await vite.ssrLoadModule('/src/live/updates.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
globalThis.document = { hidden: false }

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const [shop, blog, update, restart, a, b] = [1, 2, 3, 4, 5, 6].map(uuid)
const stages = (...states) => ['backup', 'download', 'test', 'switch'].map((id, i) => ({ id, state: states[i] }))
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}

// One console with two sites. The server side is plain data a test can change.
async function openConsole(t, ready = true) {
  const sites = [shop, blog].map((id, i) => reactive({ id, name: ['shop.test', 'blog.test'][i], rev: 7, visibility: 'local',
    container: true, staging: false, privateRecovery: false, db: '', detailLoaded: true }))
  const server = { jobs: {}, activity: { [shop]: [], [blog]: [] }, candidate: '', sent: [], lookups: [], reauth: [], updates: [], commands: { set: 0, commands: [] }, found: 'ghcr.io/team/shop', hold: null, refuses: '' }
  const job = (id, operation, state, more) => server.jobs[id] = { id, operation, state, environmentId: shop, siteActive: true,
    domain: 'shop.test', revision: 7, resultCode: 'pending', waitCode: 'none', scope: 'site', ...more }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const [, id, verb] = path.split('/')
    const body = path.startsWith('jobs/') ? server.jobs[id]
      : path === 'server/settings' ? { version: 'v0.4.4', inventorySchema: 30, queueSchema: 7, recovery: 'confirmed' }
      : verb === 'commands' ? server.commands
      : verb === 'activity' ? { items: server.activity[id] }
      : verb === 'candidate' ? { environmentId: id, candidate: { id: server.candidate, step: 'ready', digest: 'sha256:' + 'c'.repeat(64), kind: 'image', runtime: '', folder: '', files: null } }
      : { environmentId: id, repository: 'ghcr.io/team/shop', origins: [], truncated: false }
    return new Response(JSON.stringify(body || { code: 'not_found' }), { status: body ? 200 : 404, headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'site', sid: shop, page: 'Overview', setup: { ready } })
  // Signing out ends everything a test left running.
  t.after(async () => { s.login = true; await nextTick() })
  const curr = { get value() { return sites.find((x) => x.id === s.sid) } }
  const notes = [], opened = []
  const c = {
    site: { get value() { return { id: s.sid } } }, refreshed: 0,
    lookupFailure() {}, async refresh() { this.refreshed++ },
    // The agent reviews the named release and refuses any other.
    async applicationRequest(action, id, signal, body, key) {
      if (body.candidateId && body.candidateId !== server.candidate) throw new Failure(409, 'stale_plan')
      if (action === 'images/lookup') { server.lookups.push(body.image); return { repository: server.found, digest: 'sha256:' + 'e'.repeat(64), platform: 'linux/arm64', checkedAt: '' } }
      if (action === 'reauth') { server.reauth.push(body); return }
      if (action === 'update') server.updates.push(body)
      if (!key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: body.migrate ? ['password'] : [], planDigest: 'd'.repeat(64), candidateId: body.candidateId || '', ...server.plan?.(action, body) }
      server.sent.push([action, body.candidateId])
      await server.hold
      if (server.refuses) throw new Failure(409, server.refuses)
      job(restart, action, 'running')
      return { jobId: restart }
    }
  }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/sites/:id', name: 'site', component: {} }] })
  await router.push({ name: 'site', params: { id: shop } })
  const app = createSSRApp({}).use(router)
  const flow = app.runWithContext(() => siteUpdates({ s, c, curr, go: async () => {}, note: (x) => notes.push(x), openDialog(site, action, candidate) { opened.push([action, candidate?.id]) } }))
  return { opened, s, c, server, job, router, flow, notes, site: sites[0], update: s.update,
    async visit(area, sid = s.sid) { Object.assign(s, { area, sid }); await nextTick() } }
}
const interrupted = { resultCode: 'ready_to_continue', stages: stages('done', 'done', 'done', 'failed'), next: 'continue', candidateId: a }

for (const [choice, action] of [['continue', 'activate'], ['keep', 'discard']]) {
  test(choice + ' acts on the release of the interrupted update', async (t) => {
    const x = await openConsole(t)
    x.server.candidate = a
    x.job(update, 'update', 'failed', interrupted)
    await x.router.push({ hash: '#deploy-update/' + update })
    await x.visit('update')
    await until(() => x.update.view?.actions.includes(choice), 'no choice offered')
    await x.update.choose(choice)
    assert.deepEqual(x.server.sent, [[action, a]])
    })

  test(choice + ' never touches a release that replaced it', async (t) => {
    const x = await openConsole(t)
    x.server.candidate = a
    x.job(update, 'update', 'failed', interrupted)
    await x.router.push({ hash: '#deploy-update/' + update })
    await x.visit('update')
    await until(() => x.update.view?.actions.includes(choice), 'no choice offered')
    // Another tab discards A and prepares B.
    x.server.candidate = b
    x.job(update, 'update', 'failed', { ...interrupted, next: '', candidateId: undefined })
    await x.update.choose(choice)
    assert.deepEqual(x.server.sent, [])
    assert.match(x.update.problem, /This site changed\. Nothing was done\./)
    // The page is read again and no longer offers the choice.
    await until(() => !x.update.view.actions.includes(choice), 'still offers the old choice')
    assert.doesNotMatch(x.update.view.text, /still on revision|r7/)
    assert.equal(x.c.refreshed, 1)
    })
}

test('a choice needs the exact release from the server', async (t) => {
  const x = await openConsole(t)
  x.server.candidate = a
  x.job(update, 'update', 'failed', { ...interrupted, candidateId: undefined })
  await x.router.push({ hash: '#deploy-update/' + update })
  await x.visit('update')
  await until(() => x.update.view, 'no view')
  assert.deepEqual(x.update.view.actions, ['overview'])
})

const finished = (x) => {
  x.job(restart, 'restart', 'succeeded', { resultCode: 'complete', committedRevision: 8 })
  x.server.activity[shop] = [x.server.jobs[restart]]
}
const settled = (x) => until(() => x.update.results[shop]?.kind !== 'working', 'the buttons stay disabled')

test('a job that ended while the site was closed frees its buttons', async (t) => {
  const x = await openConsole(t)
  void x.flow.act(x.site, 'restart')
  await until(() => x.update.results[shop]?.job === restart, 'not followed')
  assert.equal(x.update.results[shop].operation, 'restart')
  await x.visit('site', blog)
  finished(x)
  await x.visit('site', shop)
  await settled(x)
  assert.equal(x.update.results[shop].text, 'Restarted. Revision r8 is online.')
  assert.equal(x.update.results[shop].operation, 'restart')
  assert(x.c.refreshed)
})

test('a result goes once a later version is online', async (t) => {
  const x = await openConsole(t)
  void x.flow.act(x.site, 'restart')
  await until(() => x.update.results[shop]?.job === restart, 'not followed')
  finished(x)
  await until(() => x.update.results[shop]?.kind === 'done', 'not finished')
  x.site.rev = 8
  await nextTick()
  assert.equal(x.update.results[shop].text, 'Restarted. Revision r8 is online.')
  // A rollback has a dialog of its own and says nothing here.
  x.site.rev = 9
  await nextTick()
  assert.equal(x.update.results[shop], undefined)
})

test('the message of an update goes once a later version is online', async (t) => {
  const x = await openConsole(t)
  x.job(update, 'update', 'succeeded', { resultCode: 'complete', stages: stages('done', 'done', 'done', 'done'), committedRevision: 8 })
  await x.router.push({ hash: '#deploy-update/' + update })
  await x.visit('update')
  await until(() => x.update.results[shop]?.kind === 'done', 'not finished')
  x.site.rev = 8
  await nextTick()
  assert.equal(x.update.results[shop].text, 'Revision r8 is online.')
  x.site.rev = 9
  await nextTick()
  assert.equal(x.update.results[shop], undefined)
})

test('a job older than the four latest is still found', async (t) => {
  const x = await openConsole(t)
  void x.flow.act(x.site, 'restart')
  await until(() => x.update.results[shop]?.job === restart, 'not followed')
  await x.visit('sites')
  finished(x)
  x.server.activity[shop] = []
  await x.visit('site')
  await settled(x)
  assert.equal(x.update.results[shop].kind, 'done')
})

test('leaving before the request is accepted frees the buttons too', async (t) => {
  const x = await openConsole(t)
  let accept
  x.server.hold = new Promise((done) => { accept = done })
  const act = x.flow.act(x.site, 'restart')
  await until(() => x.server.sent.length, 'not sent')
  await x.visit('site', blog)
  accept()
  await until(() => x.server.jobs[restart], 'not accepted')
  finished(x)
  await act
  assert.deepEqual(x.notes, ['shop.test · Restarted. Revision r8 is online.'])
  await x.visit('site', shop)
  await settled(x)
})

test('a refusal while the site is closed frees the buttons', async (t) => {
  const x = await openConsole(t)
  x.server.refuses = 'change_pending'
  let refuse
  x.server.hold = new Promise((done) => { refuse = done })
  const act = x.flow.act(x.site, 'restart')
  await until(() => x.server.sent.length, 'not sent')
  await x.visit('site', blog)
  refuse()
  await act
  await x.visit('site', shop)
  assert.equal(x.update.results[shop].kind, 'stopped')
})

test('coming back while the request is still being sent keeps its progress', async (t) => {
  const x = await openConsole(t)
  let accept
  x.server.hold = new Promise((done) => { accept = done })
  const act = x.flow.act(x.site, 'restart')
  await until(() => x.server.sent.length, 'not sent')
  await x.visit('site', blog)
  await x.visit('site', shop)
  await new Promise((done) => setTimeout(done, 50))
  assert.equal(x.update.results[shop].kind, 'working')
  accept()
  await until(() => x.server.jobs[restart], 'not accepted')
  finished(x)
  await act
  assert.equal(x.update.results[shop].kind, 'done')
})

test('unreadable activity never keeps the buttons disabled', async (t) => {
  const x = await openConsole(t)
  void x.flow.act(x.site, 'restart')
  await until(() => x.update.results[shop]?.job === restart, 'not followed')
  await x.visit('site', blog)
  x.server.activity[shop] = undefined
  await x.visit('site', shop)
  await settled(x)
  assert.equal(x.update.results[shop].kind, 'review')
})

async function openForm(t, ready) {
  const x = await openConsole(t, ready)
  x.site.db = [{ Database: 'app' }]
  await x.router.push({ hash: '#deploy-update' })
  await x.visit('update')
  await until(() => x.update.plan?.repository, 'no form')
  return { ...x, plan: x.update.plan }
}

test('a tag is looked up once and its digest is deployed with the label', async (t) => {
  const { server, plan, update } = await openForm(t)
  plan.source = 'ghcr.io/team/shop:2.0'
  plan.title = ' Spring sale '
  await update.deploy()
  assert.equal(plan.error, '')
  assert.deepEqual(server.lookups, ['ghcr.io/team/shop:2.0'])
  assert.deepEqual(server.updates[0], { digest: 'sha256:' + 'e'.repeat(64), label: 'Spring sale', backup: true })
  assert.equal(server.updates[1].label, 'Spring sale')
})

test('a tag of another repository is refused', async (t) => {
  const { server, plan, update } = await openForm(t)
  server.found = 'ghcr.io/team/other'
  plan.source = 'ghcr.io/team/shop:2.0'
  await update.deploy()
  assert.match(plan.error, /ghcr\.io\/team\/shop/)
  assert.deepEqual(server.updates, [])
})

test('migrations always take a backup and send the password on its own', async (t) => {
  const { server, plan, update } = await openForm(t)
  Object.assign(plan, { source: 'sha256:' + 'a'.repeat(64), migrate: true, backup: false })
  await update.deploy()
  assert.match(plan.error, /password/)
  assert.deepEqual(server.updates, [])
  plan.password = 'typed'
  await update.deploy()
  assert.deepEqual(server.updates[0], { digest: 'sha256:' + 'a'.repeat(64), label: 'Release r8', backup: true, migrate: true })
  assert.equal(server.reauth[0].password, 'typed')
  assert.equal(server.reauth[0].operation, 'update')
  assert.equal(server.updates.length, 2)
  assert(!JSON.stringify(server.updates).includes('typed'))
  assert.equal(plan.password, '')
})

test('schema 28 deploys without a label or migrations', async (t) => {
  const { server, plan, update } = await openForm(t, false)
  Object.assign(plan, { source: 'sha256:' + 'a'.repeat(64), migrate: true })
  await update.deploy()
  assert.deepEqual(server.updates[0], { digest: 'sha256:' + 'a'.repeat(64), backup: true })
})

const command = (position, text) => ({ position, migration: !position, text, words: text.split(' '), limit: 5 })
const set = (more) => ({ set: 3, approved: true, migration: { text: 'php migrate', limit: 5 }, commands: [{ text: 'php sync', limit: 5 }, { text: 'php warm', limit: 5 }], ...more })
const listed = (action, body) => action === 'update' && ({ set: 3, commands: [command(0, 'php migrate'), command(1, 'php sync'), command(2, 'php warm')].map((x) => ({ ...x, include: !(body.omit || []).includes(x.position) })) })
async function openCommands(t, more) {
  const x = await openConsole(t)
  x.site.db = [{ Database: 'app' }]
  Object.assign(x.server, { commands: set(more), plan: listed })
  await x.router.push({ hash: '#deploy-update' })
  await x.visit('update')
  await until(() => x.update.plan?.repository && !x.update.plan.reading, 'no form')
  x.update.plan.source = 'sha256:' + 'a'.repeat(64)
  return { ...x, plan: x.update.plan }
}
test('the saved commands are listed, and what is left out is named', async (t) => {
  const { server, plan, update } = await openCommands(t)
  assert.deepEqual(plan.commands.map((x) => [x.position, x.migration, x.include]), [[0, true, true], [1, undefined, true], [2, undefined, true]])
  assert.deepEqual([plan.migrate, plan.backup], [true, true])
  plan.commands[2].include = false
  await update.deploy({})
  assert.deepEqual(server.updates[1], { digest: 'sha256:' + 'a'.repeat(64), label: 'Release r8', backup: true, omit: [2], expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.equal(server.reauth.length, 0)
})
test('the database is the one that the server names, or none', async (t) => {
  assert.equal((await openCommands(t, { database: 'app' })).plan.database, 'app')
  assert.equal((await openCommands(t, { database: undefined })).plan.database, '')
})
test('commands that nobody approved after a restore run only when confirmed', async (t) => {
  const { server, plan, update } = await openCommands(t, { approved: false })
  assert(plan.commands.every((x) => !x.include))
  await update.deploy({})
  assert.deepEqual(server.updates[0].omit, [0, 1, 2])
})
test('a set that changed is shown before anything runs', async (t) => {
  const { server, plan, update } = await openCommands(t)
  server.commands = set({ set: 4, commands: [{ text: 'php other', limit: 5 }] })
  server.plan = () => ({ set: 4, commands: [command(0, 'php migrate'), command(1, 'php other')] })
  await update.deploy({})
  assert.equal(server.updates.length, 1)
  assert.match(plan.error, /changed\. Nothing was done/)
  assert.deepEqual(plan.commands.map((x) => x.text), ['php migrate', 'php other'])
})
test('a migration after an unclear one asks for the password, once', async (t) => {
  const { server, plan, update } = await openCommands(t)
  server.plan = (action, body) => ({ ...listed(action, body), retryMigration: true, requires: ['password'] })
  await update.deploy({})
  assert.deepEqual([plan.retryMigration, plan.error, server.updates.length], [true, '', 1])
  await update.deploy({ password: 'typed' })
  assert.equal(server.reauth[0].password, 'typed')
  assert.equal(server.updates.length, 3)
  assert(!JSON.stringify([server.updates, plan]).includes('typed'))
})
test('a command that finished with this version is named before it runs again', async (t) => {
  const { server, plan, update } = await openCommands(t)
  server.plan = (action, body) => { const x = listed(action, body); for (const c of x.commands) c.finished = c.position > 0; return x }
  plan.commands[2].include = false
  await update.deploy({})
  assert.deepEqual([server.updates.length, plan.error, update.busy], [1, '', false])
  assert.deepEqual(plan.commands.map((x) => !!x.finished), [false, true, false])
  // The next try goes on with the same choice.
  await update.deploy({})
  assert.deepEqual([server.updates.length, server.updates[2].omit], [3, [2]])
})
test('a finished command of another set does not stand for the listed one', async (t) => {
  const { server, plan, update } = await openCommands(t)
  server.plan = () => ({ set: 4, commands: [command(0, 'php migrate'), { ...command(1, 'php other'), finished: true }] })
  await update.deploy({})
  assert.match(plan.error, /changed\. Nothing was done/)
  assert(plan.commands.every((x) => !x.finished))
})
test('an older inventory keeps its own migration choice and names the upgrade', async (t) => {
  const { plan } = await openCommands(t, { set: 0, migration: null, commands: [], upgrade: 'keelstead inventory upgrade --to=32' })
  assert.deepEqual([plan.commands, plan.canSave], [undefined, false])
  assert.match(plan.commandNote, /--to=31 on the server first/)
})
test('continue shows commands that were saved after the version was prepared', async (t) => {
  const x = await openConsole(t)
  x.server.candidate = a
  x.server.plan = (action) => action === 'activate' ? { set: 1, commands: [command(1, 'php sync')] } : {}
  x.job(update, 'update', 'failed', interrupted)
  await x.router.push({ hash: '#deploy-update/' + update })
  await x.visit('update')
  await until(() => x.update.view?.actions.includes('continue'), 'no choice offered')
  await x.update.choose('continue')
  assert.deepEqual([x.server.sent, x.opened], [[], [['activate', a]]])
})
test('continue is offered again while the release that did not go online waits', async (t) => {
  const x = await openConsole(t)
  x.server.candidate = a
  x.job(update, 'update', 'failed', interrupted)
  await x.router.push({ hash: '#deploy-update/' + update })
  await x.visit('update')
  await until(() => x.update.view?.actions.includes('continue'), 'no choice offered')
  await x.update.choose('continue')
  await until(() => x.update.view?.kind === 'working', 'not followed')
  // A cron job still ran, so the server kept the release.
  x.job(restart, 'activate', 'failed', { resultCode: 'job_running' })
  await until(() => x.update.view?.kind === 'stopped' && x.update.view.actions.length, 'no end')
  assert.deepEqual(x.update.view.actions, ['continue', 'keep'])
  assert.equal(x.update.view.candidate, a)
  assert.match(x.update.view.text, /cron job of this site was still running.*private release was kept/)
  await x.update.choose('continue')
  assert.deepEqual(x.server.sent, [['activate', a], ['activate', a]])
  // Also after a reload, for as long as the server says that it waits.
  const page = x.router.currentRoute.value.hash
  await x.visit('site')
  await x.router.push({ hash: '' })
  x.job(restart, 'activate', 'failed', { resultCode: 'job_running' })
  await x.router.push({ hash: page })
  await x.visit('update')
  await until(() => x.update.view?.actions.includes('continue'), 'not offered after a reload')
  x.job(update, 'update', 'failed', { ...interrupted, next: '', candidateId: undefined })
  await x.visit('site')
  await x.router.push({ hash: '' })
  await x.router.push({ hash: page })
  await x.visit('update')
  await until(() => x.update.view?.actions.join() === 'overview', 'still offers it')
})
test('put online says when the saved commands are newer', async (t) => {
  const x = await openConsole(t)
  x.server.plan = (action, body) => action === 'publish' ? { newDomain: body.domain, dns: 'here', commandsChanged: true } : {}
  const going = x.flow.act(x.site, 'publish', { domain: 'new.example.com' })
  await until(() => x.server.jobs[restart], 'not sent')
  x.job(restart, 'publish', 'succeeded', { resultCode: 'complete', domain: 'new.example.com' })
  await going
  assert.match(x.update.results[shop].text, /The new commands run with the next deployment\.$/)
})

test('a job that is followed is not read again when the source of the site arrives', async (t) => {
  const x = await openConsole(t)
  x.site.ops = { source: { loading: true, unread: false } }
  x.server.candidate = a
  x.job(update, 'update', 'failed', interrupted)
  await x.router.push({ hash: '#deploy-update/' + update })
  await x.visit('update')
  await until(() => x.update.view?.actions.includes('continue'), 'no choice offered')
  const { fetch } = globalThis
  let reads = 0
  globalThis.fetch = (...args) => { reads++; return fetch(...args) }
  x.site.ops.source.loading = false
  await new Promise((done) => setTimeout(done, 50))
  assert.equal(reads, 0)
})

// A site from files. Its commits, checks and folders are plain data too.
const [checkID, zipID] = [7, 8].map(uuid)
const commit = (letter, message) => ({ id: letter.repeat(40), shortId: letter.repeat(7), message, author: 'Sam', at: '2026-12-27T10:00:00Z', url: '', online: false })
const newest = commit('a', 'Add reviews'), older = commit('b', 'Fix total')
const checked = (more) => ({ id: checkID, environmentId: shop, source: 'git', state: 'ready', steps: ['get', 'unpack', 'packages'].map((id) => ({ id, state: 'done' })), expiresAt: '2026-12-29T10:00:00Z',
  phpVersion: '8.5', files: 3, bytes: 30, migrations: [], notices: [], writableFolders: [], commit: newest, ...more })
async function filesConsole(t, { source = 'git', commits = [newest, older], ...more } = {}) {
  const store = new Map()
  globalThis.sessionStorage = new Proxy({}, { ownKeys: () => [...store.keys()], getOwnPropertyDescriptor: () => ({ enumerable: true, configurable: true }),
    get: (_, name) => ({ getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v), removeItem: (k) => store.delete(k) })[name] })
  const x = await openConsole(t)
  Object.assign(x, { store, asked: [], check: checked(), commits, unread: null })
  const load = async () => { x.loaded = (x.loaded || 0) + 1; return true }
  Object.assign(x.site, { type: 0, project: { source, repository: 'team/shop', branch: '', projectFolder: '', version: '8.5' },
    ops: { source: { loading: false, unread: false }, folders: { rows: [{ path: 'storage', kind: 'kept', bytes: 5 }], load } }, ...more })
  x.s.projects = { secret: () => false, load() {}, addVariables() {} }
  const given = globalThis.fetch
  globalThis.fetch = async (url) => url.includes('/files/checks/')
    ? new Response(JSON.stringify(x.check || { code: 'not_found' }), { status: x.check ? 200 : 404, headers: { 'Content-Type': 'application/json' } }) : given(url)
  x.c.filesRequest = async (action, id, signal, body) => {
    x.asked.push([action, body])
    if (action === 'commits') { if (x.unread) throw x.unread; return { repository: 'team/shop', branch: 'main', items: x.commits, checkedAt: '2026-12-28T10:00:00Z' } }
    return action === 'check' ? x.check : {}
  }
  x.server.plan = (action, body) => ({ project: { id: body.preparedId }, writableFolders: [{ path: 'storage', kind: 'kept' }], ...x.review })
  x.open = async (given) => {
    x.flow.open(x.site, 'Overview', given)
    await until(() => x.router.currentRoute.value.hash === '#deploy-update', 'not opened')
    await x.visit('update')
    await until(() => x.update.plan && !x.update.plan.reading, 'no form')
    return x.update.plan
  }
  return x
}

test('a site from files deploys exactly the files that were checked', async (t) => {
  const x = await filesConsole(t)
  x.server.commands = { set: 2, approved: true, database: 'app', fileCommands: [{ text: 'php a', limit: 5 }], migration: { text: 'php m', limit: 5 }, commands: [{ text: 'php b', limit: 5 }] }
  x.review = { set: 2, commands: [{ fileCommand: true, text: 'php a', limit: 5 }, { migration: true, text: 'php m', limit: 5 }, { text: 'php b', limit: 5 }] }
  const plan = await x.open()
  const m = plan.project
  await until(() => m.checked, 'no commits')
  assert.deepEqual([m.form.commit, m.commits.length, x.asked], [newest.id, 2, [['commits', {}]]])
  assert.deepEqual(plan.commands.map((c) => [!!c.fileCommand, c.position, c.include]), [[true, 1, true], [false, 0, true], [false, 1, true]])
  await x.update.deploy()
  assert.equal(plan.error, 'Check the files first.')
  await m.check()
  assert.deepEqual(x.asked.at(-1), ['check', { source: 'git', commit: newest.id, phpVersion: '8.5' }])
  plan.commands[2].include = false
  await x.update.deploy({ password: 'x' })
  assert.deepEqual(x.server.updates[0], { preparedId: checkID, label: 'Add reviews', backup: true, omit: [1] })
  assert.match(x.router.currentRoute.value.hash, /^#deploy-update\/4/)
  // The check has done its work. Trying again finds it.
  assert.deepEqual([x.update.plan, x.store.size], [null, 0])
  x.job(restart, 'update', 'failed', { resultCode: 'checks_failed' })
  await x.update.choose('again')
  await until(() => x.update.plan?.project?.result, 'the check is not there')
  assert.equal(x.update.plan.project.form.commit, newest.id)
})

test('nothing is sent before the writable folders are read', async (t) => {
  const x = await filesConsole(t)
  const m = x.site.ops.folders, rows = m.rows
  Object.assign(m, { rows: [], loading: true, locked: '' })
  const answers = [false, false, undefined, true]
  m.load = async () => {
    const read = answers.shift()
    if (read === false) Object.assign(m, { loading: false, locked: 'x' })
    if (read) Object.assign(m, { rows, loading: false, locked: '' })
    return read
  }
  const plan = await x.open()
  await until(() => plan.project.checked, 'no commits')
  await plan.project.check()
  const unread = 'Could not read the writable folders. Nothing was done. Try again.'
  for (const _ of [1, 2]) {
    await x.update.deploy()
    assert.deepEqual([plan.error, x.server.updates.length, x.update.busy], [unread, 0, false])
  }
  // Another read replaced this one. The last one counts.
  await x.update.deploy()
  assert.deepEqual([plan.error, x.server.updates.length, answers], ['', 2, []])
})

test('a refusal is not called a change when the folders cannot be read again', async (t) => {
  const x = await filesConsole(t)
  x.site.ops.folders.load = async () => false
  const plan = await x.open()
  await until(() => plan.project.checked, 'no commits')
  await plan.project.check()
  x.review = { writableFolders: [{ path: 'storage', kind: 'version' }] }
  await x.update.deploy()
  assert.deepEqual([plan.error, x.server.updates.length], ['Could not read the writable folders. Nothing was done. Try again.', 1])
})

test('saved commands that could not be read are read first, and shown before they run', async (t) => {
  const x = await filesConsole(t)
  x.server.commands = undefined
  const plan = await x.open()
  assert.match(plan.commandNote, /Could not read the saved commands/)
  await until(() => plan.project.checked, 'no commits')
  await plan.project.check()
  await x.update.deploy()
  assert.deepEqual([plan.error, x.server.updates.length], ['Could not read the saved commands. Nothing was done. Try again.', 0])
  x.server.commands = { set: 2, approved: true, migration: null, commands: [{ text: 'php b', limit: 5 }] }
  x.review = { set: 2, commands: [{ text: 'php b', limit: 5, position: 1 }] }
  await x.update.deploy()
  assert.deepEqual([plan.error, plan.commands.length, x.server.updates.length], ['The saved commands are listed now. Check them and try again.', 1, 0])
  await x.update.deploy()
  assert.deepEqual([plan.error, x.server.updates.length], ['', 2])
})

test('an update that was left is found with its choices', async (t) => {
  const x = await filesConsole(t)
  x.server.commands = { set: 2, approved: true, migration: null, commands: [{ text: 'php b', limit: 5 }, { text: 'php c', limit: 5 }] }
  const plan = await x.open()
  await until(() => plan.project.checked, 'no commits')
  plan.project.form.commit = older.id
  x.check = checked({ commit: older })
  await plan.project.check()
  plan.commands[1].include = false
  plan.serving = { healthPath: '/up' }
  plan.backup = true
  await x.visit('site')
  assert.equal(x.update.plan, null)
  // The branch went on. The chosen commit stays, and its check with it.
  x.commits = [newest, older]
  x.asked.length = 0
  const again = await x.open()
  await until(() => again.project.checked && again.project.result, 'not found again')
  assert.deepEqual([again.project.form.commit, again.project.commits.map((c) => c.message)], [older.id, ['Fix total', 'Add reviews']])
  assert.deepEqual([again.commands.map((c) => c.include), { ...again.serving }, again.backup], [[true, false], { healthPath: '/up' }, true])
  assert.deepEqual(x.asked, [['commits', {}]])
  // Another set of commands is shown anew.
  await x.visit('site')
  x.server.commands.set = 3
  assert.deepEqual((await x.open()).commands.map((c) => c.include), [true, true])
})

test('files that no longer fit ask for another check, and other folders are shown first', async (t) => {
  const x = await filesConsole(t)
  const plan = await x.open()
  const m = plan.project
  await until(() => m.checked, 'no commits')
  await m.check()
  x.review = { writableFolders: [{ path: 'storage', kind: 'version' }] }
  await x.update.deploy()
  assert.match(plan.error, /Nothing was done/)
  assert.equal(x.loaded, 1)
  x.review = { project: { id: zipID } }
  await x.update.deploy()
  assert.match(plan.error, /Nothing was done/)
  x.review = {}
  x.server.refuses = 'prepared_changed'
  plan.error = ''
  await x.update.deploy()
  assert.deepEqual([plan.error, m.error.code, m.result], ['', 'prepared_changed', null])
  assert.equal(x.server.sent.length, 1)
})

test('a commit of the history stays chosen, and a private repository says so', async (t) => {
  const x = await filesConsole(t, { source: 'files' })
  const release = { rev: 3, title: 'Old total', publishedAt: '2026-12-20T10:00:00Z', commit: { id: 'c'.repeat(40), shortId: 'ccccccc' } }
  const m = (await x.open({ release })).project
  await until(() => m.checked, 'no commits')
  await m.refresh()
  assert.deepEqual(x.asked, [['commits', {}], ['commits', { now: true }]])
  assert.deepEqual([m.form.source, m.form.commit, m.commits[0].message, m.commits.length], ['git', release.commit.id, 'Old total', 3])
  x.unread = new Failure(404, 'not_found')
  await m.refresh()
  assert(m.privateMissing && !m.refreshing && m.commits.length === 3)
  await x.visit('site')
  x.site.project.source = 'git'
  const zip = (await x.open({ release: { rev: 2, file: 'shop.zip' } })).project
  assert.deepEqual([zip.form.source, zip.form.file, zip.commits], ['files', '', []])
})

test('the source must be known before the form is there', async (t) => {
  const x = await filesConsole(t)
  x.site.ops.source.loading = true
  x.flow.open(x.site)
  await until(() => x.router.currentRoute.value.hash === '#deploy-update', 'not opened')
  await x.visit('update')
  assert.equal(x.update.plan, null)
  Object.assign(x.site.ops.source, { loading: false, unread: true })
  await nextTick()
  assert.match(x.update.problem, /Could not read the source/)
  x.site.ops.source.unread = false
  await until(() => x.update.plan?.project, 'no form')
  assert.equal(x.update.problem, '')
})

test('the history wins over a check that was left', async (t) => {
  const x = await filesConsole(t)
  x.store.set('keelstead.files.' + shop, JSON.stringify({ check: checkID, form: { source: 'git', commit: newest } }))
  const m = (await x.open({ release: { rev: 2, file: 'shop.zip' } })).project
  await new Promise((done) => setTimeout(done, 20))
  assert.deepEqual([m.form.source, m.result, m.busy], ['files', null, false])
})

test('trying a ZIP again needs no archive, and commands that nobody approved stay out', async (t) => {
  const x = await filesConsole(t)
  x.server.commands = { set: 1, approved: false, fileCommands: [{ text: 'php a', limit: 5 }], migration: null, commands: [{ text: 'php b', limit: 5 }] }
  x.review = { commands: [{ fileCommand: true, text: 'php a', limit: 5 }, { text: 'php b', limit: 5 }] }
  x.store.set('keelstead.files.' + shop, JSON.stringify({ check: checkID, form: { source: 'files', file: 'shop.zip' }, upload: { id: zipID, size: 30 } }))
  x.check = checked({ source: 'files', commit: undefined, fileName: 'shop.zip' })
  const given = globalThis.fetch
  globalThis.fetch = async (url) => url.includes('/files/uploads/') ? new Response(JSON.stringify({ id: zipID, name: 'shop.zip', size: 30, sent: 30, state: 'done', pieceSize: 30, next: 1, expiresAt: '2026-12-29T10:00:00Z' })) : given(url)
  const plan = await x.open()
  await until(() => plan.project.result, 'not found again')
  await x.update.deploy()
  assert.deepEqual(x.server.updates[0], { preparedId: checkID, label: 'shop.zip', omit: [1] })
  assert.deepEqual(x.asked, [['cancel', {}]])
  assert.equal(x.update.sent.left.upload, undefined)
})

const image = 'sha256:' + 'e'.repeat(64)
async function form(t) {
  const x = await openConsole(t), tried = []
  x.s.projects = { tryInStaging: (site, chosen, serving) => tried.push([site.id, chosen, serving]) }
  await x.router.push({ hash: '#deploy-update' })
  await x.visit('update')
  await until(() => x.update.plan?.repository && !x.update.plan.reading, 'no form')
  return { ...x, plan: x.update.plan, tried }
}
test('Try in staging takes the image that its tag means now, and deploys nothing', async (t) => {
  const x = await form(t)
  x.plan.source = 'ghcr.io/team/shop:2.0'
  x.plan.serving = { port: '9000' }
  await x.update.stage()
  assert.deepEqual(x.server.lookups, ['ghcr.io/team/shop:2.0'])
  assert.deepEqual(x.tried, [[shop, { image }, { port: '9000' }]])
  assert.deepEqual([x.server.sent, x.server.updates, x.plan.error, x.update.busy], [[], [], '', false])
  // A digest needs no question.
  x.plan.source = 'ghcr.io/team/shop@' + image
  await x.update.stage()
  assert.deepEqual([x.server.lookups.length, x.tried.length], [1, 2])
})
test('Try in staging refuses what Deploy update would refuse', async (t) => {
  const x = await form(t)
  for (const [source, why] of [['', /Enter the release image/], ['ghcr.io/other/shop:1', /only runs images from ghcr\.io\/team\/shop/]]) {
    x.plan.source = source
    await x.update.stage()
    assert.match(x.plan.error, why)
  }
  x.plan.source = 'ghcr.io/team/shop:2.0'
  x.server.found = 'ghcr.io/team/moved'
  await x.update.stage()
  assert.match(x.plan.error, /only runs images from/)
  assert.deepEqual([x.tried, x.update.busy], [[], false])
})
test('Try in staging goes nowhere after the page was left', async (t) => {
  const x = await form(t)
  x.plan.source = 'ghcr.io/team/shop:2.0'
  const asked = x.update.stage()
  await x.visit('site')
  await asked
  assert.deepEqual([x.tried, x.update.busy], [[], false])
})
test('an update without an answer goes out again with the same image', async (t) => {
  const x = await form(t)
  x.plan.source = 'ghcr.io/team/shop:2.0'
  x.server.hold = Promise.reject(new TypeError('no connection'))
  await x.update.deploy()
  assert.equal(x.plan.retry, true)
  x.server.hold = null
  await x.update.deploy()
  assert.deepEqual([x.server.sent.length, x.server.lookups.length], [2, 1])
  assert(x.server.updates.every((body) => body.digest === image))
})

// A Node.js site gets a finished build. Its version and start command belong to
// the check, so another one is checked again before anything is deployed.
async function nodeConsole(t) {
  const x = await filesConsole(t, { type: 5, project: { source: 'files', repository: '', branch: '', projectFolder: '', version: '26', startCommand: 'node server.js' } })
  x.build = (more) => (x.check = checked({ source: 'files', commit: undefined, fileName: 'api.zip', phpVersion: '', nodeVersion: '26', startCommand: 'node server.js', ...more }))
  x.build()
  const plan = await x.open()
  plan.project.upload = { id: zipID, size: 30, sent: 30, state: 'done', error: '' }
  plan.project.form.file = 'api.zip'
  return { ...x, x, plan, m: plan.project, checks: () => x.asked.filter(([action]) => action === 'check').map(([, body]) => body) }
}
test('a build is checked with the version and command of its site', async (t) => {
  const { x, plan, m, checks } = await nodeConsole(t)
  assert.deepEqual([m.form.type, m.form.source, m.form.startCommand, plan.version], [5, 'files', 'node server.js', '26'])
  assert.deepEqual(x.asked, [])
  await m.check()
  assert.deepEqual(checks(), [{ source: 'files', uploadId: zipID, nodeVersion: '26' }])
  await x.update.deploy()
  assert.deepEqual(x.server.updates[0], { preparedId: checkID, label: 'api.zip' })
  assert.equal(checks().length, 1)
})
test('another command and version are checked with one click, then deployed', async (t) => {
  const { x, plan, m, checks } = await nodeConsole(t)
  await m.check()
  m.form.startCommand = 'node worker.js'
  plan.version = '24'
  assert.equal(plan.version, '24')
  x.build({ id: b, nodeVersion: '24', startCommand: 'node worker.js' })
  x.review = { requires: ['password'], startChange: { current: 'node server.js', next: 'node worker.js' } }
  await x.update.deploy({ password: 'typed' })
  assert.equal(plan.error, '')
  assert.deepEqual(checks()[1], { source: 'files', uploadId: zipID, nodeVersion: '24', startCommand: 'node worker.js' })
  assert.equal(x.server.updates[0].preparedId, b)
  assert.equal(x.server.reauth[0].password, 'typed')
})
test('a command that does not fit stops before anything is deployed, and stays in the form', async (t) => {
  const { x, plan, m, checks } = await nodeConsole(t)
  await m.check()
  m.form.startCommand = 'node worker.js'
  x.build({ state: 'failed', refusal: { code: 'start_missing', entry: 'worker.js' } })
  await x.update.deploy({ password: 'typed' })
  assert.deepEqual([x.server.updates, m.error.code, m.form.startCommand, x.update.busy], [[], 'start_missing', 'node worker.js', false])
  // Check files asks with what the form has now.
  m.form.startCommand = 'node main.js'
  plan.version = '24'
  x.build({ nodeVersion: '24', startCommand: 'node main.js' })
  await m.check()
  assert.deepEqual(checks().at(-1), { source: 'files', uploadId: zipID, nodeVersion: '24', startCommand: 'node main.js' })
})
test('a review that would start something else is not sent', async (t) => {
  const { x, plan, m } = await nodeConsole(t)
  await m.check()
  x.review = { requires: ['password'], startChange: { current: 'node server.js', next: 'node other.js' } }
  await x.update.deploy()
  assert.deepEqual(x.server.sent, [])
  assert.match(plan.error, /changed\. Nothing was done/)
})
test('Try in staging checks another command first and takes that build', async (t) => {
  const { x, plan, m } = await nodeConsole(t), tried = []
  x.s.projects.tryInStaging = (site, files, serving) => tried.push([site.id, files, serving])
  await m.check()
  m.form.startCommand = 'node worker.js'
  x.build({ id: b, startCommand: 'node worker.js' })
  await x.update.stage()
  assert.deepEqual(tried, [[shop, { prepared: b, commit: null, file: 'api.zip', version: '26', type: 5 }, {}]])
  assert.deepEqual([x.server.updates, x.update.busy], [[], false])
})
test('a build that was left comes back with its version and command', async (t) => {
  const { x, plan, m } = await nodeConsole(t)
  await m.check()
  m.form.startCommand = 'node worker.js'
  await nextTick()
  const kept = JSON.parse(x.store.get('keelstead.files.' + shop))
  assert.equal(kept.form.startCommand, 'node worker.js')
  await x.visit('site')
  await x.router.push({ hash: '' })
  x.flow.open(x.site, 'Overview')
  await until(() => x.router.currentRoute.value.hash === '#deploy-update', 'not opened')
  await x.visit('update')
  await until(() => x.update.plan?.project?.result, 'not found again')
  assert.equal(x.update.plan.project.form.startCommand, 'node worker.js')
  x.build({ id: b, startCommand: 'node worker.js' })
  x.review = { requires: ['password'], startChange: { current: 'node server.js', next: 'node worker.js' } }
  await x.update.deploy({ password: 'typed' })
  assert.equal(x.server.updates[0].preparedId, b)
})
test('two quick clicks deploy or check once, for an image and for a build', async (t) => {
  const image1 = await form(t)
  image1.plan.source = 'ghcr.io/team/shop@' + image
  await Promise.all([image1.update.deploy(), image1.update.deploy()])
  assert.deepEqual([image1.server.updates.length, image1.server.sent.length], [2, 1])
  const { x, m, checks } = await nodeConsole(t)
  await m.check()
  m.form.startCommand = 'node worker.js'
  x.build({ id: b, startCommand: 'node worker.js' })
  x.review = { requires: ['password'], startChange: { current: 'node server.js', next: 'node worker.js' } }
  await Promise.all([x.update.deploy({ password: 'typed' }), x.update.deploy({ password: 'typed' })])
  assert.deepEqual([checks().length, x.server.sent.length], [2, 1])
})

test('a command that changed in Settings meanwhile is checked and deployed as the page shows it', async (t) => {
  const { x, plan, m, checks } = await nodeConsole(t)
  await m.check()
  await nextTick()
  await x.visit('site')
  await x.router.push({ hash: '' })
  x.site.project = { ...x.site.project, startCommand: 'node worker.js' }
  x.flow.open(x.site, 'Overview')
  await until(() => x.router.currentRoute.value.hash === '#deploy-update', 'not opened')
  await x.visit('update')
  await until(() => x.update.plan?.project?.result, 'not found again')
  assert.equal(x.update.plan.project.form.startCommand, 'node server.js')
  x.build({ id: b })
  x.review = { requires: ['password'], startChange: { current: 'node worker.js', next: 'node server.js' } }
  await x.update.deploy({ password: 'typed' })
  assert.deepEqual(checks()[1], { source: 'files', uploadId: zipID, nodeVersion: '26', startCommand: 'node server.js' })
  assert.equal(x.server.updates[0].preparedId, b)
})
test('a review without the change that the page shows is not sent', async (t) => {
  const { x, plan, m } = await nodeConsole(t)
  await m.check()
  m.form.startCommand = 'node worker.js'
  x.build({ id: b, startCommand: 'node worker.js' })
  await x.update.deploy({ password: 'typed' })
  assert.deepEqual(x.server.sent, [])
  assert.match(plan.error, /changed\. Nothing was done/)
})
test('trying again with another command asks for the ZIP that the server no longer has', async (t) => {
  const { x, m, checks } = await nodeConsole(t)
  await m.check()
  await x.update.deploy()
  x.job(restart, 'update', 'failed', { resultCode: 'readiness_failed' })
  await x.update.choose('again')
  await until(() => x.update.plan?.project?.result, 'not found again')
  const again = x.update.plan
  again.project.form.startCommand = 'node worker.js'
  for (const act of [() => x.update.deploy({ password: 'typed' }), () => x.update.stage()]) {
    again.error = ''
    await act()
    assert.match(again.error, /Choose the ZIP again/)
    assert.deepEqual([checks().length, x.server.sent.length, !!again.project.result, x.update.busy], [1, 1, true, false])
  }
  await again.project.check()
  assert.deepEqual([checks().length, !!again.project.result], [1, true])
  // The same command and version need no other check.
  again.project.form.startCommand = 'node server.js'
  await x.update.deploy()
  assert.deepEqual([checks().length, x.server.sent.length], [1, 2])
})

// A static site: one folder of the files, and no commands or writable folders.
const sum = (c) => c.repeat(64)
async function staticConsole(t) {
  const live = { rev: 7, title: 'Now', staticConfig: { digest: sum('a'), root: 'dist' } }, old = { rev: 6, title: 'Before', staticConfig: { digest: sum('b'), root: 'dist' } }
  const x = await filesConsole(t, { source: 'files', type: 2, container: false, releases: [live, old], staticConfig: live.staticConfig,
    project: { source: 'files', repository: '', branch: '', projectFolder: '', version: '' }, stored: { runtime: { static: { htmlFiles: ['index.html'], indexFile: 'index.html', spa: true, notFound: '' } } },
    ops: { source: { loading: false, unread: false } } })
  x.folder = (path, c, more) => ({ path, htmlFiles: ['index.html'], spa: false, digest: sum(c), ...more })
  x.check = checked({ source: 'files', commit: undefined, fileName: 'docs.zip', phpVersion: '', publicFolders: [x.folder('dist', 'c'), x.folder('docs', 'd')] })
  x.gone = [{ revision: 6, publishedAt: '', files: sum('b') }]
  x.server.plan = (action, body) => ({ project: { id: body.preparedId }, targetCode: { publicFolder: body.folder }, static: { indexFile: 'index.html', spa: body.spa, notFound: '' }, removesFiles: x.gone, ...x.review })
  const given = globalThis.fetch
  globalThis.fetch = async (url) => { (x.read ||= []).push(url); return given(url) }
  x.ready = async () => {
    const plan = await x.open()
    plan.project.form.file = 'docs.zip'
    plan.project.upload = { id: zipID, size: 30, sent: 30, state: 'done', error: '' }
    await plan.project.check()
    await until(() => plan.project.result, 'no result')
    return plan
  }
  return x
}
test('a static site deploys its folder with the choice that it has', async (t) => {
  const x = await staticConsole(t)
  const plan = await x.ready()
  assert.deepEqual(x.asked.filter(([a]) => a === 'check').map(([, body]) => body), [{ source: 'files', uploadId: zipID }])
  assert.deepEqual([plan.project.form.root, plan.project.form.spa], ['dist', true])
  await x.update.deploy()
  assert.equal(plan.error, '')
  assert.deepEqual(x.server.updates[0], { preparedId: checkID, folder: 'dist', spa: true, label: 'docs.zip' })
  assert.deepEqual(x.server.sent.map(([a]) => a), ['update'])
  assert(!x.read.some((url) => /\/(commands|folders)$/.test(url)), x.read.join(' '))
})
test('nothing is sent without a folder, or for another folder or choice than the page shows', async (t) => {
  const x = await staticConsole(t)
  const plan = await x.ready()
  plan.project.form.root = 'gone'
  await x.update.deploy()
  assert.equal(plan.error, 'Choose a public folder.')
  plan.project.form.root = 'docs'
  for (const review of [{ project: { id: zipID } }, { targetCode: { publicFolder: 'dist' } }, { static: { spa: false } }]) {
    Object.assign(x, { review })
    plan.error = ''
    await x.update.deploy()
    assert.match(plan.error, /Nothing was done/, JSON.stringify(review))
  }
  assert.deepEqual(x.server.sent, [])
})
test('versions that only the server knows of are listed before their files go', async (t) => {
  const x = await staticConsole(t)
  const plan = await x.ready()
  x.gone = [{ revision: 2, publishedAt: '', label: 'First', files: sum('e') }, ...x.gone]
  await x.update.deploy()
  assert.match(plan.error, /are listed now/)
  assert.deepEqual([x.server.sent.length, plan.removes.rows.map((r) => r.rev), plan.removes.rows.map((r) => r.title)], [0, [2, 6], ['First', 'Before']])
  plan.error = ''
  await x.update.deploy()
  assert.deepEqual([plan.error, x.server.sent.length], ['', 1])
})
test('Try in staging takes the folder and choice of a static site along', async (t) => {
  const x = await staticConsole(t), tried = []
  x.s.projects.tryInStaging = async (site, files) => tried.push([site.id, files])
  const plan = await x.ready()
  Object.assign(plan.project.form, { root: 'docs', spa: false })
  await x.update.stage()
  assert.deepEqual(tried.map(([id, f]) => [id, f.prepared, f.type, f.folder, f.spa]), [[shop, checkID, 2, 'docs', false]])
  assert.deepEqual(x.server.sent, [])
})
test('a static update that was left comes back with its folder and choice', async (t) => {
  const x = await staticConsole(t)
  const plan = await x.ready()
  Object.assign(plan.project.form, { root: 'docs', spa: false })
  await x.visit('site')
  const given = globalThis.fetch
  globalThis.fetch = async (url) => url.includes('/files/uploads/') ? Response.json({ id: zipID, name: 'docs.zip', size: 30, sent: 30, state: 'done', pieceSize: 30, next: 1, expiresAt: '2026-12-29T10:00:00Z' }) : given(url)
  const again = await x.open()
  await until(() => again.project.result, 'not found again')
  assert.deepEqual([again.project.form.root, again.project.form.spa], ['docs', false])
})
