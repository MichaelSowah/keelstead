// The pages of a Docker site and a reverse proxy, run as the console runs them.
// Only the API and the page around it are stand-ins.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { createSSRApp, nextTick, reactive, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { siteUpdates } = await vite.ssrLoadModule('/src/live/updates.js')
const { Failure, validSettings } = await vite.ssrLoadModule('/src/api.ts')
const { updateView } = await vite.ssrLoadModule('/src/update.ts')
const { publishDialog } = await vite.ssrLoadModule('/src/publish.ts')
const { proxyRows, startRow } = await vite.ssrLoadModule('/src/files.ts')
const { proxyReady, proxyProblem } = await vite.ssrLoadModule('/dashboard/proxy.js')

const [shop, job] = [1, 2].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const digest = 'sha256:' + 'a'.repeat(64), name = 'ghcr.io/team/kuma'
const until = async (check, what) => {
  for (let i = 0; i < 400; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const plain = (x) => JSON.parse(JSON.stringify(x))
const folder = (path, more) => ({ path, kind: 'kept', leaveOut: [], bytes: 40, used: true, ...more })
const settings = (more) => ({ upstream: 'https://origin.example', address: '192.0.2.10:443', healthPath: '/', keepHost: false, follow: false, local: false, private: false, canFollow: true, host: 'origin.example', editable: true, ...more })
const target = ({ host, editable, ...x } = settings(), more) => ({ ...x, ...more })

async function openConsole(t, type, { staging = false, more = {}, start = {} } = {}) {
  const x = { sent: [], checks: [], plan: {}, refuses: '', job: { state: 'succeeded', resultCode: 'complete' }, rev: 7, kept: ['/data'], unused: [], old: false,
    image: { startCommand: '', overlap: false, stopsFirst: true }, proxy: settings(), found: {}, lookup: { port: 3001, folders: ['/data'] }, ...start }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace('environments/' + shop + '/', '')
    const body = path.startsWith('jobs/') ? { id: job, operation: x.sent.findLast(([a]) => a.endsWith('!'))?.[0].slice(0, -1), waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...x.job }
      : path === 'server/settings' ? { version: 'v0.7.1', inventorySchema: 39, queueSchema: 7, recovery: 'confirmed' }
      : path === 'folders' ? x.old ? { folders: [], unused: [], reason: 'upgrade_required', upgrade: '39' } : { folders: x.kept.map((p) => folder(p)), unused: x.unused }
      : path === 'routing' ? { active: 1, document: { limit: 1, preserve: false }, lines: [], draft: null, names: [], history: [], managed: { domain: 'shop.test', type: 'proxy', keepHost: x.proxy.keepHost, online: true } }
      : path === 'commands' ? { set: 0, commands: [] }
      : path === 'files' ? { source: { repository: '' }, phpVersions: [], phpVersion: '', checks: [] }
      : path.startsWith('deployment-sources') || path === 'sources' ? { environmentId: shop, repository: type === 3 ? name : '', origins: [], truncated: false } : undefined
    return body ? Response.json(body) : Response.json({ code: 'unavailable' }, { status: 503 })
  }
  const record = () => keepOps({ id: shop, name: 'shop.test', rev: x.rev, type, container: type === 3, staging, detailLoaded: true, db: [], settings: {}, workers: [],
    stored: { runtime: type === 3 ? { image: { ...x.image }, port: { active: 3001, saved: 3001, editable: true }, healthPath: { active: '/', saved: '/', editable: true } } : { ...(x.proxy && { proxy: { ...x.proxy } }) } }, ...more })
  const curr = ref(record())
  const s = reactive({ login: false, sid: shop, area: 'site', page: 'Settings', projects: {}, setup: { ready: true }, sites: [{ id: shop, name: 'shop.test' }] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: shop }), domains: ref([]), services: ref(undefined), lookupFailure() {},
    async refresh() { curr.value = record(); await nextTick() },
    async applicationRequest(action, id, signal, body, key) {
      if (action === 'images/lookup') { x.checks.push(body.image); return { repository: name, digest, platform: 'linux/amd64', checkedAt: '', ...x.lookup } }
      if (action === 'upstream/check') { x.checks.push(plain(body)); return { ...target(x.proxy), upstream: body.upstream, address: body.address || '198.51.100.7:443', healthPath: body.healthPath || '/', host: new URL(body.upstream).hostname, ...x.found } }
      x.sent.push([action + (key ? '!' : ''), plain(body)])
      if (action === 'reauth') return
      if (x.refuses && !key) throw new Failure(409, x.refuses)
      if (!key) {
        const { proxy } = body
        const off = proxy && Object.keys(proxy).join() === 'follow' && !proxy.follow
        return { action, domain: 'shop.test', revision: x.rev, publish: false, planDigest: 'd'.repeat(64),
          requires: proxy ? off ? [] : ['password'] : body.startCommand !== undefined || body.overlap || action === 'folder-delete' ? ['password'] : [],
          ...(proxy && { proxy: { current: target(x.proxy), next: target(x.proxy, { ...proxy, ...(proxy.address || !proxy.upstream ? {} : { address: '198.51.100.7:443' }) }), newVersion: proxy.follow === undefined } }),
          ...(action === 'update' && { folders: x.kept.map((p) => folder(p)), interrupts: x.kept.length > 0 && !x.image.overlap }), ...x.plan }
      }
      if (body.folders) Object.assign(x, { kept: body.folders.map((f) => f.path), image: { ...x.image, stopsFirst: body.folders.length > 0 && !x.image.overlap } })
      if (body.overlap !== undefined) x.image = { ...x.image, overlap: body.overlap, stopsFirst: !body.overlap }
      if (body.startCommand !== undefined) x.image = { ...x.image, startCommand: body.startCommand }
      if (body.proxy) { const { label, ...change } = body.proxy; x.proxy = settings({ ...x.proxy, ...change }) }
      return { jobId: job }
    }
  }
  siteOps({ s, c, curr })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/sites/:id', name: 'site', component: {} }] })
  await router.push({ name: 'site', params: { id: shop } })
  createSSRApp({}).use(router).runWithContext(() => siteUpdates({ s, c, curr, go: async (page) => { x.went = page }, note() {}, openDialog() {}, confirm() {} }))
  t.after(async () => { s.login = true; await nextTick() })
  await nextTick()
  Object.assign(x, { s, c, curr, router, update: s.update, actions: () => x.sent.map(([a]) => a),
    async open() {
      await router.push({ hash: '#deploy-update' })
      Object.assign(s, { area: 'update', page: 'Deploy update' })
      await until(() => s.update.plan && !s.update.plan.reading, 'the form did not open')
      return s.update.plan
    } })
  if (type === 3) await until(() => !curr.value.ops.docker.loading, 'the folders were not read')
  return x
}

test('the settings of a Docker site are saved one by one', async (t) => {
  const x = await openConsole(t, 3, { start: { unused: [{ path: '/old', bytes: 9 }] } }), m = x.curr.value.ops.docker
  assert.deepEqual([m.paths, m.unused.map((f) => f.path), m.stopFirst, m.startCommand, m.locked], [['/data'], ['/old'], true, '', ''])
  await m.save({ paths: ['/data', '/media'] })
  assert.deepEqual(x.sent.splice(0)[1], ['folders-save!', { folders: ['/data', '/media'].map((path) => ({ path, kind: 'kept', leaveOut: [] })), expectedRevision: 7, planDigest: 'd'.repeat(64) }])
  assert.deepEqual([m.error, m.done, m.paths], ['', 'Saved. Used with the next deployment.', ['/data', '/media']])
  await m.save({ startCommand: 'node "my app.js"', password: 'correct horse' })
  assert.deepEqual(x.actions(), ['runtime', 'reauth!', 'runtime!'])
  assert.deepEqual(x.sent.splice(0)[0][1], { startCommand: 'node "my app.js"', restart: true })
  assert.deepEqual([m.done, m.startCommand], ['The new version is online.', 'node "my app.js"'])
  await m.save({ stopFirst: false, password: 'correct horse' })
  assert.deepEqual(x.sent.splice(0)[0], ['overlap-save', { overlap: true }])
  assert.equal(m.stopFirst, false)
  await m.save({ stopFirst: true })
  assert.deepEqual(x.actions(), ['overlap-save', 'overlap-save!'])
  x.sent.length = 0
  await m.save({ remove: '/old', password: 'correct horse' })
  assert.deepEqual(x.sent[0], ['folder-delete', { path: '/old' }])
})
test('a staging copy of a Docker site changes only itself, and an old server says what is missing', async (t) => {
  const x = await openConsole(t, 3, { staging: true })
  await x.curr.value.ops.docker.save({ startCommand: '', password: 'correct horse' })
  assert.deepEqual(x.actions(), ['stage-runtime', 'reauth!', 'stage-runtime!'])
  const y = await openConsole(t, 3, { start: { old: true, image: { startCommand: '', overlap: false, stopsFirst: false, reason: 'upgrade_required' } } })
  assert.notEqual(y.curr.value.ops.docker.locked, '')
  await y.curr.value.ops.docker.save({ paths: ['/data'] })
  assert.deepEqual(y.sent, [])
  const plan = await y.open()
  assert.equal(plan.kept, undefined)
})
test('Deploy update saves new kept folders before the version that uses them', async (t) => {
  const x = await openConsole(t, 3, { start: { kept: [], image: { startCommand: '', overlap: false, stopsFirst: false } } })
  const plan = await x.open()
  assert.deepEqual([plan.kind, plan.kept, plan.repository], ['image', [], name])
  plan.source = name + '@' + digest
  assert.equal(x.update.imageText(), name + '@' + digest)
  x.update.image.type(x.update.imageText())
  assert.deepEqual(x.update.describeImage(plan.source), { checking: true })
  await until(() => x.update.describeImage(plan.source)?.folders, 'the image was not read')
  assert.deepEqual(x.update.describeImage(plan.source).folders, ['/data'])
  plan.kept = ['/data']
  x.job = { state: 'succeeded', resultCode: 'complete', committedRevision: 8 }
  await x.update.deploy()
  assert.deepEqual([plan.error, x.actions()], ['', ['folders-save', 'folders-save!', 'update', 'update!']])
  assert.deepEqual([x.sent[2][1].digest, x.router.currentRoute.value.hash], [digest, '#deploy-update/' + job])
})
test('a folder that could not be saved deploys nothing', async (t) => {
  const x = await openConsole(t, 3)
  const plan = await x.open()
  Object.assign(plan, { source: digest, kept: ['/data', '/media'] })
  x.job = { state: 'failed', resultCode: 'volume_inside' }
  await x.update.deploy()
  assert.notEqual(plan.error, '')
  assert.deepEqual(x.actions(), ['folders-save', 'folders-save!'])
})
test('a review with other folders, or a stop that nobody read about, is never sent', async (t) => {
  const x = await openConsole(t, 3)
  const plan = await x.open()
  plan.source = digest
  x.plan = { folders: [folder('/other')] }
  await x.update.deploy()
  assert.match(plan.error, /Nothing was done/)
  x.image = { startCommand: '', overlap: true, stopsFirst: false }
  await x.c.refresh()
  x.plan = { interrupts: true }
  await x.update.deploy()
  assert.match(plan.error, /Nothing was done/)
  assert(!x.actions().includes('update!'))
})
test('the progress of a site that stops first never says that the old version stays', () => {
  const running = { operation: 'update', state: 'running', waitCode: 'none', revision: 7, stages: [] }
  assert.match(updateView(running, 'shop.test').text, /stays in place/)
  assert.equal(updateView(running, 'shop.test', 'It stops first.').text, 'It stops first.')
  assert.doesNotMatch(updateView({ ...running, state: 'failed', resultCode: 'readiness_failed' }, 'shop.test', 'It stops first.').text, /No traffic/)
})

test('a proxy shows its destination and the new address of DNS', async (t) => {
  const x = await openConsole(t, 4, { more: { newAddress: { host: 'origin.example', current: '192.0.2.10:443', address: '192.0.2.24:443', since: '' } }, start: { proxy: undefined } })
  assert.deepEqual(plain(x.curr.value.proxy), { host: 'origin.example', address: '192.0.2.10:443', next: '192.0.2.24:443' })
  assert.notEqual(x.curr.value.ops.proxy.locked, '')
  x.proxy = settings({ found: { host: 'origin.example', current: '192.0.2.10:443', address: '192.0.2.24:443', since: '' }, previousAddress: '192.0.2.9:443', changedAt: '2026-12-31T10:00:00Z' })
  await x.c.refresh()
  assert.deepEqual([x.curr.value.proxy.next, x.curr.value.proxy.previous, x.curr.value.proxy.health, x.curr.value.ops.proxy.locked], ['192.0.2.24:443', '192.0.2.9:443', '/', ''])
})
test('only the address that was shown is approved', async (t) => {
  const x = await openConsole(t, 4), m = x.curr.value.ops.proxy
  assert.deepEqual(m.check({ address: '192.0.2.24:443' }), { checking: true })
  await until(() => m.check({ address: '192.0.2.24:443' }).address, 'not checked')
  assert.deepEqual(x.checks, [{ upstream: 'https://origin.example', healthPath: '/', address: '192.0.2.24:443', environmentId: shop }])
  await m.save({ address: '192.0.2.24:443', approvedAddress: '192.0.2.24:443', password: 'correct horse' })
  assert.deepEqual(x.actions(), ['runtime', 'reauth!', 'runtime!'])
  assert.deepEqual(x.sent.splice(0)[0][1], { proxy: { address: '192.0.2.24:443' } })
  assert.equal(m.done, 'The new version is online.')
  // DNS answered differently for the review.
  x.plan = { proxy: { current: target(), next: target(settings(), { upstream: 'https://other.example', address: '203.0.113.5:443' }), newVersion: true } }
  await m.save({ upstream: 'https://other.example', approvedAddress: '198.51.100.7:443', password: 'correct horse' })
  assert.match(m.error, /Nothing was done/)
  assert.deepEqual(x.actions(), ['runtime'])
})
test('another health path keeps the address, and following ends without a password', async (t) => {
  const x = await openConsole(t, 4), m = x.curr.value.ops.proxy
  m.check({ health: '/up' })
  await until(() => x.checks.length, 'not checked')
  assert.deepEqual(x.checks[0], { upstream: 'https://origin.example', healthPath: '/up', address: '192.0.2.10:443', environmentId: shop })
  await m.save({ health: '/up', approvedAddress: '192.0.2.10:443', password: 'correct horse' })
  assert.deepEqual(x.sent.splice(0)[0][1], { proxy: { healthPath: '/up' } })
  await m.save({ follow: true, approvedAddress: '192.0.2.10:443', password: 'correct horse' })
  assert.deepEqual([x.sent.splice(0)[0][1], x.curr.value.proxy.follow], [{ proxy: { follow: true } }, true])
  await m.save({ follow: false })
  assert.deepEqual([x.actions(), x.curr.value.proxy.follow, m.done], [['runtime', 'runtime!'], false, 'Saved.'])
})
test('Deploy update of a proxy names the version and sends the checked address', async (t) => {
  const x = await openConsole(t, 4)
  const plan = await x.open()
  assert.deepEqual([plan.kind, plan.source, plan.active, plan.error], ['proxy', 'https://origin.example', { healthPath: '/' }, ''])
  plan.source = 'https://other.example'
  x.update.checkUpstream(plan.source, '/')
  await until(() => proxyReady(x.update.checkUpstream(plan.source, '/')), 'not checked')
  const { address } = x.update.checkUpstream(plan.source, '/')
  assert.equal(address, '198.51.100.7:443')
  plan.serving = { healthPath: '/up' }
  await x.update.deploy({ password: 'correct horse', approvedAddress: address })
  assert.deepEqual([plan.error, x.actions()], ['', ['runtime', 'reauth!', 'runtime!']])
  assert.deepEqual(x.sent[0][1], { proxy: { upstream: 'https://other.example', address, healthPath: '/up', label: 'Release r8' } })
  assert.equal(x.router.currentRoute.value.hash, '#deploy-update/' + job)
})
test('nothing new, or another address, leaves the form open', async (t) => {
  const x = await openConsole(t, 4)
  const plan = await x.open()
  x.refuses = 'same_release'
  await x.update.deploy({ password: 'correct horse', approvedAddress: '192.0.2.10:443' })
  assert.match(plan.error, /Nothing changed/)
  x.refuses = ''
  await x.update.deploy({ password: 'correct horse', approvedAddress: '192.0.2.99:443' })
  assert.match(plan.error, /Nothing was done/)
  assert(!x.actions().includes('runtime!'))
  plan.title = ' '
  await x.update.deploy({ password: 'correct horse', approvedAddress: '192.0.2.10:443' })
  assert.equal(plan.error, 'Enter a release label.')
})
test('the answers of the server are checked', () => {
  const found = { host: 'origin.example', current: '192.0.2.10:443', address: '', since: '', problem: 'upstream_unsteady' }
  const row = { active: '/', saved: '/', editable: false, reason: 'fixed' }
  const read = (more) => validSettings({ port: 0, healthPath: '/', memoryMiB: 0, liveMemoryMiB: null, uploads: false, spa: false, pending: false, variables: [], total: 0, savedConfig: 0, folder: { ready: false, active: '', base: '', files: null },
    runtime: { workers: 0, scheduler: false, free: null, healthPath: row, ...more } })
  const proper = { image: { startCommand: '', overlap: false, stopsFirst: true }, proxy: settings({ found }) }
  for (const good of [{}, { image: proper.image }, { proxy: proper.proxy }]) assert.equal(read(good), true, JSON.stringify(good))
  for (const bad of [{ image: { startCommand: 1 } }, { proxy: settings({ address: 1 }) }, { proxy: settings({ found: { host: 'x' } }) }]) assert.equal(read(bad), false)
  assert.match(proxyProblem({ status: 302, path: '/' }), /302/)
})

test('the name that a proxy sends is a change of its version, not of the draft', async (t) => {
  const x = await openConsole(t, 4)
  Object.assign(x.s, { page: 'Domains' })
  await until(() => x.curr.value.ops.routing.keepHost === false, 'the routing settings were not read')
  const r = x.curr.value.ops.routing
  await r.saveHost(true, 'correct horse')
  assert.deepEqual(x.actions(), ['runtime', 'reauth!', 'runtime!'])
  assert.deepEqual(x.sent[0][1], { proxy: { keepHost: true } })
  await until(() => r.keepHost === true, 'the switch was not read again')
  x.sent.length = 0
  x.refuses = 'site_stopped'
  await r.saveHost(false, 'correct horse')
  assert.equal(r.error.code, 'host')
  r.closeHost()
  assert.equal(r.error, null)
})
test('only a service inside asks for the password before a site goes online', () => {
  const check = () => '', site = { name: 'x.localhost', rev: 1 }
  const inside = publishDialog({ ...site, proxy: { upstream: 'http://10.0.0.5:3000', address: '10.0.0.5:3000', private: true } }, check)
  assert.deepEqual(inside.fields, [['Domain'], ['Your password', 'password']])
  assert.match(inside.text, /Visitors then reach http:\/\/10\.0\.0\.5:3000/)
  assert.deepEqual(publishDialog({ ...site, proxy: { upstream: 'https://origin.example', local: false, private: false } }, check).fields, [['Domain']])
  assert.match(publishDialog({ ...site, container: true, wp: {} }, check).text, /address inside the database\. A backup runs first/)
})
test('a review names the old and the new destination or command', () => {
  assert.deepEqual(proxyRows({ proxy: { current: target(), next: target(settings(), { address: '192.0.2.24:443', keepHost: true }) } }),
    [['Upstream URL', 'https://origin.example'], ['Pinned address', '192.0.2.10:443 → 192.0.2.24:443'], ['Preserve original Host', 'Off → On']])
  assert.deepEqual(proxyRows({}), [])
  assert.deepEqual(startRow({ startChange: { current: 'node a.js', next: '' } }, true), [['Start command', 'node a.js → Set by the image']])
  assert.deepEqual(startRow({ type: 'docker', startChange: { current: '', next: 'node a.js' } }), [['Start command', 'Set by the image → node a.js']])
})
