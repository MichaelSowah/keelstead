// The PHP version of a live site and the PHP images on the server, run as the
// console runs them. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { sitePhp } = await vite.ssrLoadModule('/src/live/php.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [shop, job, one, two] = [1, 2, 3, 4].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const until = async (check, what) => {
  for (let i = 0; i < 600; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const images = (state = 'available', more = {}) => [{ phpVersion: '8.5', supportUntil: '2029-12-31T00:00:00Z', imageDate: '2026-12-20', state: 'installed', sites: [{ id: shop, domain: 'shop.test' }, { id: two, domain: 'stage.shop.test' }] },
  { phpVersion: '8.6', state, sites: [], ...more }]
const check = (id, phpVersion, more = {}) => ({ id, source: 'online', state: 'ready', steps: [], startedAt: '2026-12-28T10:00:00Z', expiresAt: '2026-12-29T10:00:00Z', phpVersion, files: 12, bytes: 4096,
  commit: { id: 'a'.repeat(40), shortId: 'aaaaaaa', message: '', author: '', at: '', url: '', online: false }, migrations: [], notices: [], writableFolders: [], ...more })

async function openConsole(t, { files = {}, commands = { commands: [], migration: null, set: 0 }, area = 'site' } = {}) {
  const api = { sent: [], asked: [], reads: [], checks: [one, two], check: {}, refuse: {}, plan: {}, job: { state: 'succeeded', resultCode: 'complete' }, commands, images: images() }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace('environments/' + shop + '/', '')
    api.reads.push(path)
    const x = path.startsWith('jobs/') ? { id: job, operation: api.operation, waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...api.job }
      : path === 'server/services' ? { phpVersions: api.images }
        : path === 'files' ? { source: { repository: 'team/shop', branch: 'main' }, phpVersions: ['8.4', '8.5', '8.6'], phpVersion: '8.5', newerImage: { from: '8.5.9', to: '8.5.10' }, checks: [], ...files }
          : path === 'commands' ? api.commands : path === 'folders' ? { root: 'public', folders: [], unused: [] } : undefined
    return x ? Response.json(x) : Response.json({ code: 'unavailable' }, { status: 503 })
  }
  const record = (rev = 7) => keepOps({ id: shop, name: 'shop.test', rev, type: 0, container: true, staging: false, detailLoaded: true, db: [], settings: {}, workers: [] })
  const curr = ref(area === 'site' ? record() : null)
  const s = reactive({ login: false, sid: area === 'site' ? shop : 0, area, page: area === 'site' ? 'Settings' : 'Services', projects: {}, sites: [{ id: shop, name: 'shop.test' }, { id: two, name: 'stage.shop.test', staging: true }] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: shop }), domains: ref([]), services: ref(undefined), failures: 0, lookupFailure() { this.failures++ },
    async refresh() { curr.value = record(api.job.state === 'succeeded' ? 8 : 7) },
    async filesRequest(action, id, signal, body) {
      api.asked.push([action, structuredClone(JSON.parse(JSON.stringify(body)))])
      if (api.refuse[action]) throw api.refuse[action]
      if (action === 'check') return check(api.checks.shift(), body.phpVersion, api.check)
      return {}
    },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action + (key ? '!' : ''), structuredClone(JSON.parse(JSON.stringify(body)))])
      if (api.refuse[action]) throw api.refuse[action]
      if (!key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64), project: { id: body.preparedId }, ...api.plan }
      api.operation = action
      return { jobId: job }
    }
  }
  const go = async (page, site) => { Object.assign(s, { area: 'site', sid: site.id, page }); curr.value = record() }
  const ops = siteOps({ s, c, curr })
  sitePhp({ s, c, curr, go, ...ops })
  t.after(async () => { s.login = true; await nextTick() })
  if (area === 'site') await until(() => curr.value.ops.source.project, 'the source was not read')
  return { s, c, curr, api, p: s.projects }
}
const checked = async (x, version) => {
  x.p.version(x.curr.value, version)
  const { model } = x.p.versionDialog
  model.check()
  await until(() => model.result, 'the check did not end')
  return model
}

test('another PHP version checks the online files and deploys them without other commands', async (t) => {
  const line = { text: 'php artisan about', limit: 5, words: ['php'] }
  const x = await openConsole(t, { commands: { set: 3, approved: true, migration: line, commands: [line, line] } })
  assert.deepEqual(x.curr.value.newerImage, { from: '8.5.9', to: '8.5.10' })
  x.p.version(x.curr.value)
  assert.deepEqual([x.p.versionDialog.form.version, x.p.versionDialog.versions], ['8.5', ['8.4', '8.5', '8.6']])
  const model = await checked(x, '8.6')
  assert.deepEqual(x.api.asked, [['check', { source: 'online', phpVersion: '8.6' }]])
  await x.p.apply(false, { prepared: two })
  assert.equal(x.api.sent.length, 0)
  await x.p.apply(false, { prepared: one })
  assert.equal(model.done, 'PHP 8.6 is online.')
  assert.deepEqual([model.applying, model.applyError], [false, ''])
  const body = { preparedId: one, label: 'Updated PHP image', omit: [0, 1, 2] }
  assert.deepEqual(x.api.sent, [['update', body], ['update!', { ...body, expectedRevision: 7, planDigest: 'd'.repeat(64) }]])
  // The next time it begins again.
  x.p.version(x.curr.value)
  assert.notEqual(x.p.versionDialog.model, model)
})
test('Try in staging takes the checked files there and deploys nothing', async (t) => {
  const x = await openConsole(t)
  const model = await checked(x, '8.6')
  const tried = []
  x.p.tryInStaging = (site, files) => tried.push([site.id, files])
  await x.p.apply(true, { prepared: two })
  assert.deepEqual(tried, [])
  await x.p.apply(true, { prepared: one })
  assert.deepEqual(tried, [[shop, { prepared: one, commit: model.result.commit, file: model.result.file, version: '8.6' }]])
  assert.equal(x.p.versionDialog, null)
  assert.deepEqual(x.api.sent, [])
})
test('a closed window keeps its check until the site or the version changes', async (t) => {
  const x = await openConsole(t)
  const model = await checked(x, '8.6')
  x.p.versionDialog = null
  x.p.version(x.curr.value)
  assert.equal(x.p.versionDialog.model, model)
  x.p.version(x.curr.value, '8.4')
  assert.notEqual(x.p.versionDialog.model, model)
  const other = x.p.versionDialog.model
  x.curr.value = keepOps({ ...x.curr.value, id: shop, rev: 9 })
  x.p.version(x.curr.value, '8.4')
  assert.notEqual(x.p.versionDialog.model, other)
  // A window that ended begins again, even if the page still shows the old site.
  const last = x.p.versionDialog.model
  last.done = 'PHP 8.4 is online.'
  x.p.version(x.curr.value, '8.4')
  assert.notEqual(x.p.versionDialog.model, last)
  x.s.page = 'Overview'
  await nextTick()
  assert.equal(x.p.versionDialog, null)
  x.s.login = true
  x.s.login = false
  x.p.version({ ...x.curr.value, ops: undefined })
  assert.equal(x.p.versionDialog, null)
})
test('a site that changed needs another check, and other reasons keep it', async (t) => {
  const x = await openConsole(t)
  let model = await checked(x, '8.6')
  x.api.plan = { project: { id: two } }
  await x.p.apply(false, { prepared: one })
  assert.deepEqual([model.applyError, model.result], ['The site or prepared files changed. Check the files again.', null])
  model.check()
  await until(() => model.result, 'the second check did not end')
  x.api.plan = {}
  x.api.refuse.update = new Failure(409, 'change_pending')
  await x.p.apply(false, { prepared: two })
  assert.match(model.applyError, /Another change to this site/)
  assert.equal(model.result.id, two)
  x.api.refuse = {}
  x.api.commands = null
  await x.p.apply(false, { prepared: two })
  assert.equal(model.applyError, 'Could not read the saved commands. Try again.')
  assert.equal(model.applying, false)
  assert(!x.api.sent.some(([action]) => action === 'update!'))
})
test('the server lists its PHP images and downloads one once', async (t) => {
  const x = await openConsole(t, { area: 'server' })
  const { runtimes } = x.p
  assert.equal(runtimes.loading, true)
  x.c.services.value = { phpVersions: images() }
  await nextTick()
  assert.equal(runtimes.loading, false)
  assert.deepEqual(runtimes.rows.map((r) => [r.version, r.state, r.sites, r.supportUntil]), [['8.5', 'installed', ['shop.test', 'stage.shop.test'], '2029-12-31T00:00:00Z'], ['8.6', 'available', [], '']])
  // A staging copy takes its version from production.
  assert.deepEqual(runtimes.sites, [{ id: shop, name: 'shop.test' }])
  await runtimes.install('8.5')
  x.api.refuse.php = new Failure(409, 'busy')
  await runtimes.install('8.6')
  assert.equal(runtimes.rows[1].state, 'available')
  assert(runtimes.rows[1].error && !runtimes.rows[1].error.includes('busy'))
  x.api.refuse = {}
  x.api.images = images('installing')
  await runtimes.install('8.6')
  await runtimes.install('8.6')
  assert.deepEqual([runtimes.rows[1].state, runtimes.rows[1].error], ['installing', ''])
  assert.deepEqual(x.api.asked, [['php', { phpVersion: '8.6' }], ['php', { phpVersion: '8.6' }]])
  await until(() => x.api.reads.length, 'nobody looked')
  x.api.images = images('available', { reason: 'install_failed' })
  await until(() => runtimes.rows[1].state === 'available', 'the end was not seen')
  assert.equal(runtimes.rows[1].error, 'The download did not work. Try again.')
  const reads = x.api.reads.length
  await new Promise((done) => setTimeout(done, 2300))
  assert.equal(x.api.reads.length, reads)
  x.c.services.value = { phpVersions: [{ phpVersion: '<b>' }] }
  await nextTick()
  assert.equal(runtimes.error, 'Could not read the PHP runtimes. Refresh to try again.')
})
test('Use version opens the site first, then its window', async (t) => {
  const x = await openConsole(t, { area: 'server' })
  await x.p.runtimes.use(shop, '8.6')
  await until(() => x.p.versionDialog, 'the window did not open')
  assert.deepEqual([x.s.page, x.p.versionDialog.form.version, x.p.versionDialog.a.id], ['Settings', '8.6', shop])
  // Whoever goes to another site instead gets no window there.
  x.p.versionDialog = null
  x.curr.value = null
  await x.p.runtimes.use(two, '8.6')
  await until(() => x.curr.value?.ops.source.loading === false, 'the source was not read')
  await nextTick()
  assert.equal(x.p.versionDialog, null)
})
