// Creating a site from the form, run as the console runs it. Only the API and
// the page around it are stand-ins.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { createSSRApp, nextTick, reactive } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { siteSetup } = await vite.ssrLoadModule('/src/live/setup.js')
const { siteUpdates } = await vite.ssrLoadModule('/src/live/updates.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
const { siteDraft, selectType, selectPreset, suppliedNames } = await vite.ssrLoadModule('/dashboard/siteDraft.js')
globalThis.document = { hidden: false }

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const [site, first, second, draft] = [1, 2, 3, 4].map(uuid)
const digest = 'sha256:' + 'a'.repeat(64)
const stage = (id, state) => ({ id, state })
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
function form() {
  const f = siteDraft('site-3f9a1c20.localhost:9443')
  selectType(f, 'PHP')
  selectPreset(f, 'Laravel')
  return Object.assign(f, { source: 'image', image: 'ghcr.io/team/shop:1.0', domain: 'shop.test',
    vars: [{ name: 'MAIL_PASSWORD', value: 'typed-value' }] })
}

async function openConsole(t, { schema = 29, area = 'add-site', arch } = {}) {
  const f = form()
  const server = {
    jobs: {}, activity: [], sent: [], lookups: 0, image: { repository: 'ghcr.io/team/shop', digest, platform: 'linux/arm64', checkedAt: '2026-12-24T10:00:00Z' },
    plan: { action: 'setup', draftId: draft, environmentId: site, domain: 'shop.test', release: digest, repository: 'ghcr.io/team/shop',
      supplied: suppliedNames(f).toReversed(), requires: [], publish: false, planDigest: 'd'.repeat(64) },
    fail: null
  }
  const job = (id, state, more) => server.jobs[id] = { id, operation: 'setup', state, environmentId: site, siteActive: true, domain: 'shop.test',
    revision: 0, resultCode: 'pending', waitCode: 'none', scope: 'site', ...more }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const body = path === 'server/settings' ? { version: 'v0.4.1', inventorySchema: schema, queueSchema: 6, recovery: 'confirmed', arch }
      : path.startsWith('jobs/') ? server.jobs[path.slice(5)] : { items: server.activity }
    return new Response(JSON.stringify(body || { code: 'not_found' }), { status: body ? 200 : 404, headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area, sid: 0, page: '' })
  t.after(async () => { s.login = true; await nextTick() })
  const went = []
  const shop = reactive({ id: site, name: 'shop.test', rev: 0, visibility: '', container: true, db: '', detailLoaded: true })
  const curr = { get value() { return s.sid === site ? shop : undefined } }
  const c = {
    site: { get value() { return { id: s.sid } } }, refreshed: 0, lookupFailure() {}, async refresh() { this.refreshed++ },
    async applicationRequest(action, id, signal, body, key) {
      if (action === 'images/lookup') {
        server.lookups++
        if (!server.image) throw new Failure(409, server.refuses)
        return server.image
      }
      server.sent.push({ action, id, body, key })
      const fail = server.fail?.(action, body, key)
      if (fail) throw fail
      if (action === 'reauth') return
      if (!key) return typeof server.plan === 'function' ? server.plan(body) : server.plan
      const jobId = action === 'setup' ? first : second
      job(jobId, 'running', { operation: action.replace('/', '-'), stages: [stage('register', 'running')] })
      return { jobId, environmentId: site }
    }
  }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments', name: 'sites', component: {} }, { path: '/sites/:id', name: 'site', component: {} }] })
  await router.push('/environments#add-site/configure')
  const app = createSSRApp({}).use(router)
  app.runWithContext(() => {
    const go = async (...args) => { went.push(args) }
    siteUpdates({ s, c, curr, go, note() {}, openDialog() {} })
    siteSetup({ s, c, go })
  })
  await until(() => s.setup.ready !== null || area !== 'add-site', 'schema never read')
  return { s, c, f, server, job, router, went, setup: s.setup, shop, hash: () => router.currentRoute.value.hash }
}
const failed = (more) => ({ resultCode: 'readiness_failed', next: 'continue',
  stages: [stage('register', 'done'), stage('check', 'failed'), stage('online', 'skipped')], ...more })

test('one click looks up the image, creates the site and follows it to the end', async (t) => {
  const x = await openConsole(t)
  await x.setup.create(x.f)
  assert.equal(x.setup.problem, '')
  assert.equal(x.hash(), '#add-site/progress/' + first)
  assert.deepEqual(x.server.sent.map((q) => [q.action, q.id, !!q.key]), [['setup', '', false], ['setup', '', true]])
  assert.equal(x.server.sent[0].body.digest, digest)
  assert.deepEqual(x.server.sent[1].body, { draftId: draft, planDigest: 'd'.repeat(64) })
  await until(() => x.setup.view?.kind === 'working', 'no progress')
  assert.equal(x.setup.view.title, 'Creating shop.test')
  x.job(first, 'succeeded', { resultCode: 'complete', stages: [stage('register', 'done')], committedRevision: 1 })
  await until(() => x.went.length, 'never opened the site')
  assert.deepEqual([x.went[0][0], x.went[0][1].id], ['Overview', site])
  assert.equal(x.s.update.results[site].text, 'Your site is online.')
  assert(x.c.refreshed)
})

test('the digest shown under the image is the one that is deployed', async (t) => {
  const x = await openConsole(t)
  x.setup.image.type(x.f.image)
  await until(() => x.setup.image.found, 'not looked up')
  assert.match(x.setup.image.text, /linux\/arm64/)
  // The tag moves before the form is sent.
  x.server.image = { ...x.server.image, digest: 'sha256:' + 'b'.repeat(64) }
  await x.setup.create(x.f)
  assert.equal(x.server.lookups, 1)
  assert.equal(x.server.sent[0].body.digest, digest)
})

test('an image whose platform the registry does not name can be used', async (t) => {
  const x = await openConsole(t)
  x.server.image = { ...x.server.image, platform: '' }
  x.setup.image.type(x.f.image)
  await until(() => x.setup.image.found, 'not looked up')
  assert.equal(x.setup.image.text, 'Found · ' + digest.slice(0, 19) + '…')
  await x.setup.create(x.f)
  assert.equal(x.hash(), '#add-site/progress/' + first)
})

test('an image that cannot be used stops before anything is sent', async (t) => {
  const x = await openConsole(t)
  x.server.image = null
  x.server.refuses = 'image_private'
  await x.setup.create(x.f)
  assert.match(x.setup.problem, /does not exist or is private/)
  assert.deepEqual(x.server.sent, [])
  assert.equal(x.hash(), '#add-site/configure')
})

test('a review of anything else than the form is not submitted', async (t) => {
  const x = await openConsole(t)
  const plan = x.server.plan
  for (const other of [{ domain: 'other.test' }, { release: 'sha256:' + 'b'.repeat(64) }, { supplied: [...plan.supplied, 'DB_EXTRA'] }, { draftId: '' }, { environmentId: '' }]) {
    x.server.sent.length = 0
    x.server.plan = { ...plan, ...other }
    await x.setup.create(x.f)
    assert.equal(x.server.sent.length, 1, JSON.stringify(other))
    assert.match(x.setup.problem, /something else/)
  }
})

test('a lost reply repeats the same request, and an edit starts a new one', async (t) => {
  const x = await openConsole(t)
  let lose = true
  x.server.fail = (action, body, key) => key && lose && new Failure(0)
  await x.setup.create(x.f)
  assert(x.setup.retry)
  assert.match(x.setup.problem, /may have accepted/)
  await x.setup.create(x.f)
  assert.equal(x.server.sent.length, 3)
  assert.deepEqual(x.server.sent[2], x.server.sent[1])
  x.setup.edited()
  assert(!x.setup.retry)
  lose = false
  await x.setup.create(x.f)
  assert.notEqual(x.server.sent.at(-1).key, x.server.sent[1].key)
  assert.equal(x.hash(), '#add-site/progress/' + first)
})

test('a refused database name is pointed at its field', async (t) => {
  const x = await openConsole(t)
  x.server.fail = (action, body, key) => !key && new Failure(409, 'name_taken', 0, '', 'databaseName')
  await x.setup.create(Object.assign(x.f, { databaseName: 'shop' }))
  assert.match(x.setup.problem, /already used/)
  assert.equal(x.setup.field, 'databaseName')
  x.setup.edited()
  assert.equal(x.setup.field, '')
})

test('schema 28 keeps the button locked and names the command', async (t) => {
  const x = await openConsole(t, { schema: 28 })
  assert.equal(x.setup.ready, false)
  await x.setup.create(x.f)
  assert.match(x.setup.problem, /inventory upgrade --to=29/)
  assert.deepEqual(x.server.sent, [])
})

test('a reload finds the same creation again', async (t) => {
  const x = await openConsole(t)
  x.job(first, 'running', { stages: [stage('register', 'running')], siteActive: false, environmentId: '', domain: '' })
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view, 'no progress')
  assert.equal(x.setup.view.title, 'Creating your site')
  assert.deepEqual(x.server.sent, [])
  // Any other job must not be shown as a creation.
  x.job(second, 'running', { operation: 'backup' })
  await x.router.push('/environments#add-site/progress/' + second)
  await until(() => x.setup.problem, 'no problem shown')
  assert.equal(x.setup.view, null)
})

test('continue is one click when nothing is missing', async (t) => {
  const x = await openConsole(t)
  x.job(first, 'failed', failed())
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view?.actions.includes('continue'), 'no way to continue')
  x.server.plan = { action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.test', requires: [], publish: false, planDigest: 'e'.repeat(64) }
  await x.setup.choose('continue')
  assert.deepEqual(x.server.sent.map((q) => [q.action, q.id, q.body]), [
    ['setup/continue', site, {}], ['setup/continue', site, { draftId: draft, planDigest: 'e'.repeat(64) }]])
  assert.equal(x.hash(), '#add-site/progress/' + second)
})

test('continue sends the corrected health path, also with the password', async (t) => {
  const x = await openConsole(t)
  x.job(first, 'failed', failed({ failure: { port: 8080, healthPath: '/status', status: 404 } }))
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view?.correct, 'no field for the health path')
  assert.deepEqual({ ...x.setup.correct }, { healthPath: '/status', port: 8080 })
  x.setup.correct.healthPath = 'up'
  await x.setup.choose('continue')
  assert.match(x.setup.problem, /Start the health path with/)
  assert.equal(x.server.sent.length, 0)
  x.setup.correct.healthPath = '/up'
  const plan = { action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.test', publish: false, planDigest: 'e'.repeat(64) }
  x.server.plan = { ...plan, requires: ['password'] }
  await x.setup.choose('continue')
  assert(x.setup.needs.password)
  await x.setup.proceed({ values: {}, key: '', password: 'typed' })
  const previews = x.server.sent.filter((q) => q.action === 'setup/continue' && !q.body.planDigest)
  assert.deepEqual(previews.map((q) => q.body), [{ healthPath: '/up' }, { healthPath: '/up' }])
  assert.equal(x.hash(), '#add-site/progress/' + second)
})

test('continue says that MySQL can keep half a migration', async (t) => {
  const x = await openConsole(t)
  x.job(first, 'failed', failed())
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view?.actions.includes('continue'), 'no way to continue')
  x.server.plan = { action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.test', publish: false, planDigest: 'e'.repeat(64), requires: ['password'], migratesData: true, migrationCannotUndo: true }
  await x.setup.choose('continue')
  assert.deepEqual({ ...x.setup.needs }, { variables: [], key: false, password: true, partial: true })
})

test('continue asks for exactly what was never saved, and for the password', async (t) => {
  const x = await openConsole(t)
  x.job(first, 'failed', failed())
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view?.actions.includes('continue'), 'no way to continue')
  const plan = { action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.test', publish: false, planDigest: 'e'.repeat(64) }
  x.server.plan = (body) => body.variables ? { ...plan, requires: ['password'] } : { ...plan, requires: ['password'], missing: ['MAIL_PASSWORD'], missingKey: true }
  await x.setup.choose('continue')
  assert.deepEqual({ ...x.setup.needs }, { variables: ['MAIL_PASSWORD'], key: true, password: true, partial: false })
  assert.equal(x.server.sent.length, 1)

  x.server.fail = (action) => action === 'reauth' && new Failure(403, 'reauth_denied')
  const given = { values: { MAIL_PASSWORD: 'again' }, key: 'base64:' + Buffer.alloc(32, 1).toString('base64'), password: 'typed' }
  await x.setup.proceed(given)
  assert.match(x.setup.problem, /Password incorrect/)
  assert(x.setup.needs, 'the fields must stay')

  x.server.fail = null
  x.server.sent.length = 0
  await x.setup.proceed(given)
  assert.deepEqual(x.server.sent[0].body, { variables: [{ name: 'MAIL_PASSWORD', value: 'again', secret: true }], encryptionKey: { mode: 'existing', value: given.key } })
  assert.equal(x.server.sent[1].body.operation, 'setup-continue')
  assert.deepEqual(x.server.sent[2].body, { draftId: draft, planDigest: 'e'.repeat(64) })
  assert.equal(x.setup.needs, null)
  assert(!JSON.stringify(x.setup).includes('again') && !JSON.stringify(x.setup).includes('typed'))
  assert.equal(x.hash(), '#add-site/progress/' + second)
})

test('an unfinished setup is found again from its site', async (t) => {
  const x = await openConsole(t, { area: 'site' })
  x.job(first, 'failed', failed())
  x.server.activity = [x.server.jobs[first]]
  x.s.sid = site
  await until(() => x.s.update.results[site]?.kind === 'stopped', 'not shown on the site')
  const { job, setup } = x.s.update.results[site]
  assert.deepEqual([job, setup], [first, true])
  // Once it cannot be continued there is nothing to show.
  x.job(first, 'failed', failed({ next: '' }))
  delete x.s.update.results[site]
  x.s.sid = 0
  await nextTick()
  x.s.sid = site
  await new Promise((done) => setTimeout(done, 60))
  assert.equal(x.s.update.results[site], undefined)
})

test('a site from files sends its check, and nothing about an image', async (t) => {
  const x = await openConsole(t, { schema: 33 })
  const prepared = uuid(6), folders = [{ path: 'storage', kind: 'kept', leaveOut: ['logs'], bytes: 0, used: true }]
  Object.assign(x.f, { source: 'files', file: 'shop.zip', folders,
    commandSet: { fileCommands: [{ text: 'php artisan package:discover', limit: 5 }], migration: { text: 'php artisan migrate --force', limit: 15 }, commands: [{ text: 'php sync', limit: 5 }] } })
  const { release, repository, ...plan } = x.server.plan
  const mine = { ...plan, requires: ['password'], project: { id: prepared }, writableFolders: [{ path: 'storage', kind: 'kept', leaveOut: ['logs'] }],
    commands: [{ text: 'php artisan package:discover', fileCommand: true }, { text: 'php artisan migrate --force' }, { text: 'php sync' }] }
  for (const other of [{ project: { id: uuid(7) } }, { project: undefined }, { writableFolders: [] }, { commands: mine.commands.slice(1) }]) {
    x.server.plan = { ...mine, ...other }
    await x.setup.create(x.f, 'typed', prepared)
    assert.match(x.setup.problem, /something else/, JSON.stringify(other))
  }
  x.server.plan = mine
  x.server.sent.length = 0
  await x.setup.create(x.f, 'typed', prepared)
  assert.equal(x.setup.problem, '')
  assert.equal(x.server.lookups, 0)
  const [asked, , submitted] = x.server.sent
  assert.equal(asked.body.preparedId, prepared)
  assert.deepEqual(asked.body.writableFolders, mine.writableFolders)
  assert.deepEqual(asked.body.commandSet.fileCommands, [{ text: 'php artisan package:discover', limit: 5 }])
  for (const key of ['image', 'digest', 'files', 'git']) assert(!(key in asked.body), key)
  assert.deepEqual(submitted.body, { draftId: draft, planDigest: 'd'.repeat(64) })
  assert.equal(x.hash(), '#add-site/progress/' + first)
})
test('a check that is out of date is named, and files wait for the inventory', async (t) => {
  const x = await openConsole(t, { schema: 32 })
  assert.equal(x.setup.files, false)
  assert.equal(x.setup.filesCommand, 'keelstead inventory upgrade --to=33')
  assert.match(x.setup.filesNote, /--to=33 on the server to use this here/)
  Object.assign(x.f, { source: 'git', repository: 'team/shop', folders: [] })
  x.server.fail = () => new Failure(409, 'prepared_changed')
  await x.setup.create(x.f, '', uuid(6))
  assert.equal(x.setup.code, 'prepared_changed')
  assert.match(x.setup.problem, /changed since this check/)
})

// A finished build of Node.js, as the form and the server agree on it.
const nodeForm = (f, more) => { selectType(f, 'Node.js'); return Object.assign(f, { file: 'api.zip', startCommand: 'node dist/main.js', customStart: true, health: '/', vars: [{ name: 'API_KEY', value: 'typed-value' }], ...more }) }
test('a Node.js site is created from its checked build', async (t) => {
  const x = await openConsole(t, { schema: 36 })
  assert.equal(x.setup.nodeReady, true)
  const prepared = uuid(6), folders = [{ path: 'uploads', kind: 'kept', leaveOut: [], bytes: 0, used: true }]
  nodeForm(x.f, { folders, database: true })
  const names = ['DATABASE_URL', 'DB_URL', 'DB_CONNECTION', 'DB_HOST', 'DB_PORT', 'DB_DATABASE', 'DB_USERNAME', 'DB_PASSWORD']
  const { release, repository, ...plan } = x.server.plan
  x.server.plan = { ...plan, supplied: names, project: { id: prepared, startCommand: 'node dist/main.js' }, writableFolders: [{ path: 'uploads', kind: 'kept', leaveOut: [] }], startChange: { next: 'node dist/main.js' } }
  await x.setup.create(x.f, '', prepared)
  assert.equal(x.setup.problem, '')
  const { body } = x.server.sent[0]
  assert.equal(x.server.lookups, 0)
  assert.deepEqual([body.type, body.preparedId, body.startCommand, body.folder, body.memoryMiB, body.port, body.workers], ['node', prepared, 'node dist/main.js', '.', 512, 3000, 0])
  for (const key of ['version', 'preset', 'image', 'digest', 'files', 'encryptionKey']) assert(!(key in body), key)
})
test('a refused start command is said beside the form', async (t) => {
  const x = await openConsole(t, { schema: 36 })
  nodeForm(x.f)
  x.server.fail = () => new Failure(409, 'start_missing', 0, '', 'startCommand')
  await x.setup.create(x.f, '', uuid(6))
  assert.match(x.setup.problem, /not in the build/)
  assert.equal(x.setup.field, 'startCommand')
  x.server.fail = () => new Failure(409, 'node_setting', 0, 'NODE_OPTIONS')
  await x.setup.create(x.f, '', uuid(6))
  assert.match(x.setup.problem, /^NODE_OPTIONS: .*load code/)
})
test('a Node.js site from an image has no start command of its own', async (t) => {
  const x = await openConsole(t, { schema: 36 })
  nodeForm(x.f, { source: 'image', image: 'ghcr.io/team/shop:1.0' })
  x.server.plan = { ...x.server.plan, supplied: [] }
  await x.setup.create(x.f)
  assert.equal(x.setup.problem, '')
  const { body } = x.server.sent[0]
  assert.deepEqual([body.type, body.digest, 'startCommand' in body, 'preset' in body, 'version' in body], ['node', digest, false, false, false])
})
test('Node.js waits for its inventory and names the next step', async (t) => {
  const x = await openConsole(t, { schema: 35 })
  assert.equal(x.setup.nodeReady, false)
  assert.equal(x.setup.nodeNote, 'Run keelstead inventory upgrade --to=36 on the server to use this here.')
  assert.match((await openConsole(t, { schema: 34 })).setup.nodeNote, /--to=35 on the server first\. Another upgrade follows/)
})
test('a Node.js setup that stopped names what can be wrong with a build', async (t) => {
  const x = await openConsole(t, { schema: 36 })
  x.s.sites = [{ id: site, type: 5 }]
  x.job(first, 'failed', failed({ filesFrom: 'zip' }))
  await x.router.push('/environments#add-site/progress/' + first)
  await until(() => x.setup.view?.kind === 'stopped', 'never stopped')
  assert.match(x.setup.view.hints.join(' '), /PORT and HOST/)
  assert.doesNotMatch(x.setup.view.hints.join(' '), /index\.php/)
})

test('a static site is created from one folder of its files, without variables', async (t) => {
  const x = await openConsole(t, { schema: 37 })
  assert.deepEqual([x.setup.staticReady, x.setup.staticNote], [true, ''])
  const prepared = uuid(6), { release, repository, supplied, ...plan } = x.server.plan
  selectType(x.f, 'Static')
  Object.assign(x.f, { source: 'files', file: 'docs.zip', root: 'dist', spa: true })
  const mine = { ...plan, project: { id: prepared }, targetCode: { publicFolder: 'dist' }, static: { indexFile: 'index.html', spa: true, notFound: '' } }
  for (const other of [{ targetCode: { publicFolder: 'docs' } }, { static: { spa: false } }, { project: { id: uuid(7) } }]) {
    x.server.plan = { ...mine, ...other }
    await x.setup.create(x.f, '', prepared)
    assert.match(x.setup.problem, /something else/, JSON.stringify(other))
  }
  x.server.plan = mine
  x.server.sent.length = 0
  await x.setup.create(x.f, '', prepared)
  assert.equal(x.setup.problem, '')
  assert.deepEqual(x.server.sent[0].body, { type: 'static', preparedId: prepared, access: 'public', domain: 'shop.test', folder: 'dist', spa: true, dailyBackup: '02:00' })
  assert.equal(x.server.lookups, 0)
})
test('static sites wait for their inventory', async (t) => {
  const x = await openConsole(t, { schema: 36 })
  assert.deepEqual([x.setup.nodeReady, x.setup.staticReady, x.setup.staticNote], [true, false, 'Run keelstead inventory upgrade --to=37 on the server to use this here.'])
})

test('Python and Go sites come with the same inventory, and the server names its processor', async (t) => {
  const x = await openConsole(t, { schema: 38, arch: 'arm64' })
  assert.deepEqual([x.setup.pythonReady, x.setup.goReady, x.setup.pythonNote, x.setup.arch], [true, true, '', 'arm64'])
  const old = await openConsole(t, { schema: 37 })
  assert.deepEqual([old.setup.staticReady, old.setup.pythonReady, old.setup.goReady], [true, false, false])
  assert.equal(old.setup.goNote, 'Run keelstead inventory upgrade --to=38 on the server to use this here.')
  assert.equal(old.setup.pythonNote, old.setup.goNote)
})
const names = ['DATABASE_URL', 'DB_URL', 'DB_CONNECTION', 'DB_HOST', 'DB_PORT', 'DB_DATABASE', 'DB_USERNAME', 'DB_PASSWORD']
test('a Python and a Go site are created from their checked files', async (t) => {
  for (const [kind, type, start, memory] of [['Python', 'python', 'gunicorn app:app', 512], ['Go', 'go', './api', 256]]) {
    const x = await openConsole(t, { schema: 38 })
    selectType(x.f, kind)
    const prepared = uuid(6), { release, repository, ...plan } = x.server.plan
    Object.assign(x.f, { source: 'files', file: 'api.zip', startCommand: start, customStart: true, folders: [], health: '/', vars: [], database: true })
    x.server.plan = { ...plan, supplied: names, project: { id: prepared, startCommand: start }, writableFolders: [], startChange: { next: start } }
    await x.setup.create(x.f, '', prepared)
    assert.equal(x.setup.problem, '', kind)
    const { body } = x.server.sent[0]
    assert.deepEqual([body.type, body.preparedId, body.startCommand, body.memoryMiB], [type, prepared, start, memory])
    for (const key of ['version', 'preset', 'image', 'digest', 'files', 'encryptionKey']) assert(!(key in body), key)
    x.server.fail = () => new Failure(409, 'start_shell', 0, '', 'startCommand')
    await x.setup.create(x.f, '', prepared)
    assert.doesNotMatch(x.setup.problem, /Node\.js|npm/)
    assert.match(x.setup.problem, /\.$/)
    x.s.login = true
  }
})
