// WordPress, Docker sites and reverse proxies from the one form, run as the
// console runs it. Only the API and the page around it are stand-ins.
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
const { upstreamCheck } = await vite.ssrLoadModule('/src/live/upstream.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
const { setupView } = await vite.ssrLoadModule('/src/setup.ts')
const { siteDraft, selectType, selectPreset, suppliedNames } = await vite.ssrLoadModule('/dashboard/siteDraft.js')
globalThis.document = { hidden: false }

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const [site, first, second, draft, check] = [1, 2, 3, 4, 5].map(uuid)
const digest = 'sha256:' + 'a'.repeat(64)
const stage = (id, state) => ({ id, state })
const until = async (ready, what) => {
  for (let i = 0; i < 300; i++) {
    if (ready()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const checked = (state, more) => ({ id: check, source: 'wordpress', state, steps: [], expiresAt: '2026-12-31T20:00:00Z', phpVersion: '8.5', files: 3000, bytes: 90000000,
  migrations: [], notices: [], writableFolders: [], ...more })
const target = (more) => ({ upstream: 'https://origin.example', address: '192.0.2.10:443', healthPath: '/', keepHost: false, follow: false, local: false, private: false, canFollow: true, host: 'origin.example', ...more })

async function openConsole(t, f, { schema = 39, mysql } = {}) {
  const server = { jobs: {}, sent: [], checks: [], lookups: 0, check: [checked('ready')], fail: null, image: { repository: 'ghcr.io/team/kuma', digest, platform: 'linux/amd64', checkedAt: '2026-12-31T10:00:00Z', port: 3001, folders: ['/data'] },
    plan: (body) => ({ action: 'setup', type: body.type, draftId: draft, environmentId: site, domain: body.domain, supplied: suppliedNames(f), requires: [], publish: false, planDigest: 'd'.repeat(64),
      ...(body.preparedId ? { project: { id: body.preparedId } } : body.type === 'docker' && { release: digest, repository: 'ghcr.io/team/kuma', folders: body.writableFolders.map((r) => ({ ...r, bytes: null, used: false })), startCommand: body.startCommand }), ...server.more }) }
  const job = (id, state, more) => server.jobs[id] = { id, operation: 'setup', state, environmentId: site, siteActive: true, domain: 'shop.example', revision: 0, resultCode: 'pending', waitCode: 'none', scope: 'site', ...more }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const body = path === 'server/settings' ? { version: 'v0.7.1', inventorySchema: schema, queueSchema: 7, recovery: 'confirmed', arch: 'amd64' }
      : path.startsWith('jobs/') ? server.jobs[path.slice(5)] : path.startsWith('files/checks/') ? server.check.shift() : { items: [] }
    return new Response(JSON.stringify(body || { code: 'not_found' }), { status: body ? 200 : 404, headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'add-site', sid: 0, page: '', sites: [] })
  t.after(async () => { s.login = true; await nextTick() })
  const c = {
    site: { get value() { return { id: s.sid } } }, lookupFailure() {}, async refresh() {},
    async filesRequest(action, id, signal, body) { server.checks.push({ action, id, body }); return server.check.shift() },
    async applicationRequest(action, id, signal, body, key) {
      if (action === 'images/lookup') { server.lookups++; if (!server.image) throw new Failure(503, 'unavailable'); return server.image }
      if (action === 'upstream/check') { server.looked = (server.looked || 0) + 1; return target(server.found) }
      server.sent.push({ action, id, body: structuredClone(body), key })
      const fail = server.fail?.(action, body, key)
      if (fail) throw fail
      if (action === 'reauth') return
      if (!key) return server.plan(body)
      const jobId = action === 'setup' ? first : second
      job(jobId, 'running', { operation: action.replace('/', '-'), stages: [stage('register', 'running')] })
      return { jobId, environmentId: site }
    }
  }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments', name: 'sites', component: {} }, { path: '/jobs/:id', name: 'job', component: {} }, { path: '/sites/:id', name: 'site', component: {} }] })
  await router.push('/environments#add-site/configure')
  createSSRApp({}).use(router).runWithContext(() => {
    siteUpdates({ s, c, curr: { value: undefined }, go: async () => {}, note() {}, openDialog() {} })
    siteSetup({ s, c, go: async () => {} })
  })
  s.flow = { mysql }
  await until(() => s.setup.ready !== null, 'schema never read')
  return { s, c, f, server, job, setup: s.setup, hash: () => router.currentRoute.value.hash }
}
function form(type, more) {
  const f = siteDraft('')
  selectType(f, type)
  return Object.assign(f, { domain: 'shop.example', ...more })
}
function wordpress(more) {
  const f = form('PHP')
  selectPreset(f, 'WordPress')
  return Object.assign(f, { source: 'wordpress', root: '.', database: true, version: '8.5', wpTitle: ' My shop ', wpAdmin: 'editor', wpEmail: 'editor@shop.example', ...more })
}

test('a new WordPress is fetched, reviewed and created with one click', async (t) => {
  const x = await openConsole(t, wordpress())
  x.server.check = [checked('running'), checked('running'), checked('ready')]
  const work = x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  await until(() => x.setup.note, 'never said what it waits for')
  assert.equal(x.setup.note, 'Getting WordPress from wordpress.org…')
  await work
  assert.equal(x.setup.problem, '')
  assert.equal(x.setup.note, '')
  assert.deepEqual(x.server.checks, [{ action: 'check', id: '', body: { source: 'wordpress', preset: 'wordpress', phpVersion: '8.5' } }])
  const [review, submit] = x.server.sent
  assert.deepEqual(review.body, { type: 'php', preset: 'wordpress', access: 'public', domain: 'shop.example', preparedId: check,
    wordpress: { title: 'My shop', administrator: 'editor', email: 'editor@shop.example', password: 'a long password', language: '', mode: 'standard', network: false },
    port: 8080, healthPath: '/wp-login.php', folder: '.', memoryMiB: 512, database: true, databaseEngine: 'mysql', migrate: false, variables: [], workers: 0, scheduler: false, dailyBackup: '02:00' })
  assert.deepEqual(submit.body, { draftId: draft, planDigest: 'd'.repeat(64) })
  assert.equal(x.hash(), '#add-site/progress/' + first)
})

test('another language, WooCommerce and a refused fetch', async (t) => {
  const x = await openConsole(t, wordpress({ preset: 'WooCommerce', wpLanguage: 'de_DE', wpMode: 'Managed', multi: true }))
  x.server.check = [checked('failed', { refusal: { code: 'wordpress_unreachable' } })]
  await x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  assert.equal(x.setup.problem, 'wordpress.org does not answer. Try again later.')
  assert.deepEqual(x.server.sent, [])
  x.server.check = [checked('ready')]
  await x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  assert.deepEqual(x.server.checks[1].body, { source: 'wordpress', preset: 'woocommerce', phpVersion: '8.5', language: 'de_DE' })
  const w = x.server.sent[0].body.wordpress
  assert.deepEqual([w.language, w.mode, w.network], ['de_DE', 'managed', true])
})

test('the same WordPress is fetched once, and the password is not kept', async (t) => {
  const x = await openConsole(t, wordpress())
  x.server.fail = (action, body, key) => !key && new Failure(409, 'wordpress_password', 0, '', 'wordpress.password')
  await x.setup.create(x.f, '', '', { adminPassword: 'short' })
  assert.equal(x.setup.problem, 'Enter an administrator password with at least 12 characters.')
  x.server.fail = null
  await x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  assert.equal(x.server.checks.length, 1)
  assert.equal(x.server.sent.filter((q) => !q.key).length, 2)
  assert(!JSON.stringify([x.setup, x.f]).includes('a long password'))
})

test('WordPress says first that MySQL is missing', async (t) => {
  const x = await openConsole(t, wordpress(), { mysql: { available: false, reason: 'Not installed', command: 'keelstead database install mysql' } })
  await x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  assert.match(x.setup.problem, /WordPress needs MySQL, which is not installed on this server/)
  assert.deepEqual([x.server.checks, x.server.sent], [[], []])
})

test('a Docker site takes the port and the folders of its image', async (t) => {
  const x = await openConsole(t, form('Docker', { image: 'ghcr.io/team/kuma:1', kept: ['/data'], port: 3001 }))
  assert.equal(x.setup.describe(x.f.image), undefined)
  x.setup.image.type(x.f.image)
  await until(() => x.setup.describe(x.f.image)?.checking, 'never checked')
  await until(() => x.setup.image.found, 'never read')
  assert.deepEqual(x.setup.describe(x.f.image), { platform: 'linux/amd64', port: 3001, folders: ['/data'], startCommand: '', administrator: false })
  await x.setup.create(x.f)
  assert.equal(x.setup.problem, '')
  const { body } = x.server.sent[0]
  assert.deepEqual([body.type, body.digest, body.port, 'preset' in body, 'startCommand' in body], ['docker', digest, 3001, false, false])
  assert.deepEqual(body.writableFolders, [{ path: '/data', kind: 'kept', leaveOut: [] }])
})

test('a Docker image that could not be read is never used unseen', async (t) => {
  const x = await openConsole(t, form('Docker', { image: 'ghcr.io/team/kuma:1', kept: [], port: 3001 }))
  const { image } = x.server
  x.server.image = null
  x.setup.image.type(x.f.image)
  await until(() => x.setup.image.problem, 'never failed')
  assert.equal(x.setup.describe(x.f.image).unread, true)
  x.server.image = image
  await x.setup.create(x.f)
  assert.match(x.setup.problem, /Check its port and kept folders/)
  assert.deepEqual(x.server.sent, [])
  assert.deepEqual(x.setup.describe(x.f.image).folders, ['/data'])
})

test('a proxy is created only for the address that was shown', async (t) => {
  const x = await openConsole(t, form('Reverse proxy', { upstream: 'https://origin.example' }))
  x.server.more = { requires: ['password'], address: '192.0.2.11:443', proxy: { next: target({ address: '192.0.2.11:443' }), newVersion: true } }
  await x.setup.create(x.f, 'operator', '', { approvedAddress: '192.0.2.10:443' })
  assert.match(x.setup.problem, /reviewed something else/)
  assert.equal(x.server.sent.length, 1)
  await x.setup.create(x.f, 'operator', '', { approvedAddress: '192.0.2.11:443' })
  assert.equal(x.setup.problem, '')
  assert.deepEqual(x.server.sent[1].body, { type: 'proxy', access: 'public', domain: 'shop.example', upstream: 'https://origin.example', upstreamAddress: '192.0.2.11:443', healthPath: '/', follow: false, dailyBackup: '02:00' })
  assert.deepEqual(x.server.sent.map((q) => q.action), ['setup', 'setup', 'reauth', 'setup'])
  assert.equal(x.server.lookups, 0)
})

test('a proxy whose address left DNS looks again and shows the new one', async (t) => {
  const x = await openConsole(t, form('Reverse proxy', { upstream: 'https://origin.example' }))
  const shown = () => x.setup.upstream.check('https://origin.example', '/')
  await until(() => shown()?.address === '192.0.2.10:443', 'no address')
  Object.assign(x.server, { found: { address: '192.0.2.12:443' }, fail: () => Object.assign(new Failure(409, 'upstream_address'), { field: 'upstream' }) })
  await x.setup.create(x.f, 'operator', '', { approvedAddress: '192.0.2.10:443' })
  assert.match(x.setup.problem, /another address now/)
  assert.equal(x.setup.field, 'upstream')
  await until(() => shown()?.address === '192.0.2.12:443', 'the old address stayed')
  assert.equal(x.server.looked, 2)
})

test('an older inventory says which upgrade these types need', async (t) => {
  const x = await openConsole(t, form('Docker'), { schema: 38 })
  assert.deepEqual([x.setup.wordpressReady, x.setup.dockerReady, x.setup.proxyReady], [false, false, false])
  assert.match(x.setup.dockerNote, /--to=39/)
})

test('an address is checked when typing stops, and an old answer is never shown', async () => {
  const asked = []
  let answer = target()
  const u = upstreamCheck({ applicationRequest: async (action, id, signal, body) => { asked.push(body); await new Promise((done) => setTimeout(done, 5)); if (answer instanceof Failure) throw answer; return answer } }, 10)
  assert.match(u.check('origin', '/').error, /HTTP or HTTPS origin/)
  assert.deepEqual(u.check('https://orig.example', '/'), { checking: true })
  assert.deepEqual(u.check('https://origin.example', '/', { domain: 'shop.example' }), { checking: true })
  await until(() => u.check('https://origin.example', '/', { domain: 'shop.example' }).address, 'no answer')
  assert.deepEqual(asked, [{ upstream: 'https://origin.example', healthPath: '/', domain: 'shop.example' }])
  answer = target({ code: 'upstream_status', status: 302, path: '/' })
  u.check('https://origin.example', '/up')
  await until(() => u.check('https://origin.example', '/up').status, 'no status')
  answer = new Failure(409, 'upstream_insecure', 0, '', 'upstream')
  u.check('http://origin.example', '/')
  await until(() => !u.check('http://origin.example', '/').checking, 'no refusal')
  assert.equal(u.check('http://origin.example', '/').error, 'HTTP is not encrypted. Use HTTPS, or a private address.')
  u.stop()
})

test('a setup that stopped asks for what is missing and for a kept folder', async (t) => {
  const x = await openConsole(t, wordpress())
  await x.setup.create(x.f, '', '', { adminPassword: 'a long password' })
  x.job(first, 'failed', { resultCode: 'wordpress_install_failed', next: 'continue', stages: [stage('register', 'done'), stage('wordpress', 'failed'), stage('check', 'skipped')] })
  await until(() => x.setup.view?.kind === 'stopped', 'never stopped')
  assert.match(x.setup.view.text, /WordPress could not be installed/)
  assert.equal(x.setup.view.steps[1].label, 'Installing WordPress')
  x.server.plan = () => ({ action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.example', requires: [], publish: false, planDigest: 'e'.repeat(64), missingAdminPassword: !x.server.sent.at(-1).body.wordpress })
  await x.setup.proceed()
  assert.equal(x.setup.needs.admin, true)
  await x.setup.proceed({ values: {}, adminPassword: 'another password' })
  assert.deepEqual(x.server.sent.at(-2).body, { wordpress: { password: 'another password' } })
  assert.equal(x.hash(), '#add-site/progress/' + second)
})

test('a folder that the image needs is added on Continue', async (t) => {
  const x = await openConsole(t, form('Docker', { image: 'ghcr.io/team/kuma:1', kept: ['/data'], port: 3001 }))
  x.setup.image.type(x.f.image)
  await until(() => x.setup.image.found, 'never read')
  await x.setup.create(x.f)
  x.job(first, 'failed', { resultCode: 'read_only_folder', next: 'continue', failure: { folder: '/config' }, stages: [stage('register', 'done'), stage('check', 'failed'), stage('online', 'skipped')] })
  await until(() => x.setup.correct?.folder, 'folder not named')
  assert.match(x.setup.view.text, /tried to write to \/config/)
  x.server.plan = () => ({ action: 'setup-continue', draftId: draft, environmentId: site, domain: 'shop.example', requires: [], publish: false, planDigest: 'e'.repeat(64), folders: [{ path: '/data', kind: 'kept', leaveOut: [], bytes: null, used: false }] })
  await x.setup.proceed()
  assert.deepEqual(x.server.sent.at(-2).body, { writableFolders: [{ path: '/data', kind: 'kept', leaveOut: [] }, { path: '/config', kind: 'kept', leaveOut: [] }] })
})

test('a proxy whose service answers wrongly offers its health path', () => {
  const v = setupView({ state: 'failed', operation: 'setup', resultCode: 'upstream_status', siteActive: true, next: 'continue', failure: { status: 302, healthPath: '/' }, stages: [stage('register', 'done'), stage('check', 'failed'), stage('online', 'skipped')] }, 'shop.example', 'proxy')
  assert.match(v.text, /The service answered 302 at \/\. Enter a health path that answers 200\./)
  assert.deepEqual(v.correct, { healthPath: '/' })
  assert.deepEqual(v.hints, [])
})
