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
  const server = { jobs: {}, activity: { [shop]: [], [blog]: [] }, candidate: '', sent: [], lookups: [], reauth: [], updates: [], found: 'ghcr.io/team/shop', hold: null, refuses: '' }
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
