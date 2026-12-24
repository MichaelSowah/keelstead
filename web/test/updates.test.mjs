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
async function openConsole(t) {
  const sites = [shop, blog].map((id, i) => reactive({ id, name: ['shop.test', 'blog.test'][i], rev: 7, visibility: 'local',
    container: true, staging: false, privateRecovery: false, db: '', detailLoaded: true }))
  const server = { jobs: {}, activity: { [shop]: [], [blog]: [] }, candidate: '', sent: [], hold: null, refuses: '' }
  const job = (id, operation, state, more) => server.jobs[id] = { id, operation, state, environmentId: shop, siteActive: true,
    domain: 'shop.test', revision: 7, resultCode: 'pending', waitCode: 'none', scope: 'site', ...more }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const [, id, verb] = path.split('/')
    const body = path.startsWith('jobs/') ? server.jobs[id]
      : verb === 'activity' ? { items: server.activity[id] }
      : verb === 'candidate' ? { environmentId: id, candidate: { id: server.candidate, step: 'ready', digest: 'sha256:' + 'c'.repeat(64), kind: 'image', runtime: '', folder: '', files: null } }
      : { environmentId: id, repository: 'ghcr.io/team/shop', origins: [], truncated: false }
    return new Response(JSON.stringify(body || { code: 'not_found' }), { status: body ? 200 : 404, headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'site', sid: shop, page: 'Overview' })
  // Signing out ends everything a test left running.
  t.after(async () => { s.login = true; await nextTick() })
  const curr = { get value() { return sites.find((x) => x.id === s.sid) } }
  const notes = []
  const c = {
    site: { get value() { return { id: s.sid } } }, refreshed: 0,
    lookupFailure() {}, async refresh() { this.refreshed++ },
    // The agent reviews the named release and refuses any other.
    async applicationRequest(action, id, signal, body, key) {
      if (body.candidateId && body.candidateId !== server.candidate) throw new Failure(409, 'stale_plan')
      if (!key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64), candidateId: body.candidateId || '' }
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
  const flow = app.runWithContext(() => siteUpdates({ s, c, curr, go: async () => {}, note: (x) => notes.push(x), openDialog() {} }))
  return { s, c, server, job, router, flow, notes, site: sites[0], update: s.update,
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
  await x.visit('site', blog)
  finished(x)
  await x.visit('site', shop)
  await settled(x)
  assert.equal(x.update.results[shop].text, 'Restarted. Revision r8 is online.')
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
