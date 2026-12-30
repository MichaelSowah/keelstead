// A static site in the live console: its files, its settings and its upgrade
// note. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { checkInput } = await vite.ssrLoadModule('/src/live/files.js')
const { checkResult, codeView, staticRows, validCheck, validCode } = await vite.ssrLoadModule('/src/files.ts')
const { staticClosed, staticNow, staticShort } = await vite.ssrLoadModule('/dashboard/staticSite.js')
const { folderReview } = await vite.ssrLoadModule('/src/folders.ts')
const { setupView } = await vite.ssrLoadModule('/src/setup.ts')

const [docs, job, one] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const sum = (c) => c.repeat(64)
const until = async (check, what) => {
  for (let i = 0; i < 400; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const answers = (indexFile, spa, notFound) => ({ indexFile, spa, notFound })
const plain = (x) => JSON.parse(JSON.stringify(x))

async function openConsole(t, { files = {}, staging = false, online = true } = {}) {
  const x = { sent: [], read: [], plan: {}, now: answers('index.html', false, '404.html'), job: { state: 'succeeded', resultCode: 'complete' } }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace('environments/' + docs + '/', '')
    x.read.push(path)
    const body = path.startsWith('jobs/') ? { id: job, operation: 'runtime', waitCode: 'none', environmentId: docs, siteActive: true, domain: 'docs.test', revision: 7, scope: 'site', ...x.job }
      : path === 'server/settings' ? { version: 'v0.5.2', inventorySchema: 36, queueSchema: 7, recovery: 'confirmed' }
      : path === 'files' ? { source: { repository: '' }, phpVersions: [], phpVersion: '', checks: [], ...files } : undefined
    return body ? Response.json(body) : Response.json({ code: 'unavailable' }, { status: 503 })
  }
  const record = (rev = 7) => keepOps({ id: docs, name: 'docs.test', rev, type: 2, container: false, staging, detailLoaded: true, db: [], settings: {}, workers: [],
    stored: { runtime: online ? { static: { htmlFiles: ['404.html', 'home.html', 'index.html'], ...x.now } } : {} } })
  const curr = ref(record())
  const s = reactive({ login: false, sid: docs, area: 'site', page: 'Settings', projects: {}, sites: [{ id: docs, name: 'docs.test' }] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: docs }), domains: ref([]), services: ref(undefined), lookupFailure() {},
    async refresh() { curr.value = record(x.sent.some(([a]) => a.endsWith('!')) ? 8 : 7) },
    async applicationRequest(action, id, signal, body, key) {
      x.sent.push([action + (key ? '!' : ''), plain(body)])
      if (!key) return { action, domain: 'docs.test', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64), static: body.static, ...x.plan }
      x.now = x.sent.at(-2)[1].static
      return { jobId: job }
    }
  }
  siteOps({ s, c, curr })
  t.after(async () => { s.login = true; await nextTick() })
  await until(() => !curr.value.ops.source.loading, 'the source was not read')
  return Object.assign(x, { s, c, curr, m: curr.value.ops.staticSettings })
}

test('a check of static files has no program and names its finished folders', () => {
  const ready = { id: one, source: 'files', state: 'ready', steps: [], startedAt: '', expiresAt: '', phpVersion: '', files: 4, bytes: 90, migrations: [], notices: [], writableFolders: [], fileName: 'docs.zip',
    publicFolders: [{ path: 'dist', htmlFiles: ['index.html'], spa: true, digest: sum('a') }] }
  assert(validCheck(ready))
  assert.deepEqual(checkResult(ready).publicFolders, ready.publicFolders)
  assert(validCheck({ ...ready, state: 'running', publicFolders: undefined }))
  assert(!validCheck({ ...ready, publicFolders: undefined }))
  for (const bad of [{ path: '' }, { path: 'a\u202eb' }, { digest: 'x' }, { spa: 'yes' }, { htmlFiles: 'index.html' }])
    assert(!validCheck({ ...ready, publicFolders: [{ ...ready.publicFolders[0], ...bad }] }), JSON.stringify(bad))
  assert.deepEqual(checkInput({ type: 2, source: 'files', version: '', folders: [] }, { id: one }), { type: 'static', source: 'files', uploadId: one })
  assert.deepEqual(checkInput({ type: 2, source: 'git', repository: 'team/docs', branch: '', projectFolder: 'web', version: '', folders: [] }), { type: 'static', source: 'git', repository: 'team/docs', projectFolder: 'web' })
})
test('a review names the folder, the answers and the versions that lose their files', () => {
  const code = (publicFolder, c) => ({ files: sum(c), origin: 'zip', name: 'docs.zip', publicFolder })
  assert(validCode(code('dist', 'a')))
  assert.deepEqual(codeView(code('dist', 'a')).staticConfig, { digest: sum('a'), root: 'dist' })
  const plan = { currentCode: code('dist', 'a'), targetCode: code('build', 'b'), currentStatic: answers('index.html', false, '404.html'), static: answers('index.html', true, ''),
    removesFiles: [{ revision: 3, publishedAt: '', files: sum('c') }, { revision: 4, publishedAt: '', label: 'Old', files: sum('d') }] }
  assert.deepEqual(staticRows(plan), [['Public folder', 'dist → build'], ['Index file', 'index.html'], ['SPA fallback', 'Off → On'], ['Page for missing addresses', '404.html → None'],
    ['Files that will be removed', 'r3, r4. You can no longer roll back to them.']])
  assert.deepEqual(staticRows({}), [])
  // The folder is named once.
  assert.deepEqual(folderReview({ revision: 3, currentFolder: '', folder: '', targetCode: plan.targetCode }, 'static', 'stage-launch', true).facts, [])
  assert.deepEqual(folderReview({ revision: 3, currentFolder: '', folder: '' }, 'static', 'stage-launch', true).facts, [['Folder', 'Whole bundle']])
})
test('edited files have no folder of their own, and the next ZIP begins with the last one', () => {
  const code = (origin, publicFolder, files) => ({ origin, publicFolder, files: sum(files) })
  assert.deepEqual(staticRows({ currentCode: code('zip', 'dist', 'a'), targetCode: code('edited', '.', 'b') }), [])
  assert.deepEqual(staticRows({ currentCode: code('edited', '.', 'b'), targetCode: code('zip', 'dist', 'c') }), [['Public folder', 'dist']])
  const release = (rev, c, live = false) => ({ rev, live, ...codeView(c) })
  const list = [release(3, code('edited', '.', 'b'), true), release(2, code('zip', 'dist', 'a')), release(1, code('zip', 'old', 'a'))]
  assert.deepEqual(staticNow(list), { digest: sum('b'), root: 'dist' })
  assert.deepEqual(staticNow([{ ...list[1], live: true }]), { digest: sum('a'), root: 'dist' })
  assert.deepEqual(staticNow([list[0], { ...release(2, code('ci', '.', 'a')), ci: {} }]), { digest: sum('b'), root: '.' })
  assert.equal(staticNow([]), undefined)
})

test('settings are read with the site and saved as a new version', async (t) => {
  const x = await openConsole(t)
  assert.deepEqual([x.m.loading, x.m.readError, x.m.current.indexFile, x.m.current.htmlFiles.length], [false, '', 'index.html', 3])
  x.m.reset()
  const next = answers('home.html', true, '')
  await x.m.save(next)
  assert.deepEqual([x.m.busy, x.m.error, x.m.done], [false, '', 'The new version is online.'])
  assert.deepEqual(x.sent.map(([a]) => a), ['runtime', 'runtime!'])
  assert.deepEqual(x.sent[0][1], { static: next })
  assert.equal(x.m.current.indexFile, 'home.html')
  assert.equal(x.curr.value.ops.folders, undefined)
  assert(!x.read.some((path) => ['commands', 'folders'].includes(path)), x.read.join())
})
test('a staging copy has its own settings', async (t) => {
  const x = await openConsole(t, { staging: true })
  await x.m.save(answers('index.html', false, ''))
  assert.deepEqual(x.sent.map(([a]) => a), ['stage-runtime', 'stage-runtime!'])
})
test('a change that also removes files says so before it is made', async (t) => {
  const x = await openConsole(t), next = answers('index.html', true, '')
  x.plan = { removesFiles: [{ revision: 2, publishedAt: '', files: sum('c') }] }
  await x.m.save(next)
  assert.match(x.m.error, /files of r2\..*Save again to go on/)
  assert.deepEqual(x.sent.map(([a]) => a), ['runtime'])
  await x.m.save(next)
  assert.deepEqual([x.m.error, x.m.done], ['', 'The new version is online.'])
  // Another answer than the one that was asked for is never sent.
  Object.assign(x, { sent: [], plan: { static: answers('home.html', true, ''), revision: 8 } })
  await x.m.save(next)
  assert.match(x.m.error, /Nothing was done/)
  assert.deepEqual(x.sent.map(([a]) => a), ['runtime'])
})
test('a site before the upgrade names the command, and is not called ready', async (t) => {
  const x = await openConsole(t, { files: { reason: 'static_upgrade', upgrade: 'keelstead inventory upgrade --to=37' }, online: false })
  const site = x.curr.value
  assert.equal(site.project, undefined)
  assert.equal(staticClosed(site), 'Run keelstead inventory upgrade --to=37 on the server to use this here.')
  assert.equal(staticShort(site), ' · Upgrade needed')
  assert.equal(x.m.readError, staticClosed(site))
})
test('a site after the upgrade is open for files', async (t) => {
  const ready = (await openConsole(t)).curr.value
  assert.deepEqual([staticClosed(ready), staticShort(ready), staticClosed({ type: 0 })], ['', '', ''])
})
test('a static setup that stopped gives no advice about programs', () => {
  const stopped = { id: job, operation: 'setup', state: 'failed', environmentId: docs, siteActive: true, domain: 'docs.test', revision: 0, resultCode: 'readiness_failed', waitCode: 'none', scope: 'site', next: 'continue', filesFrom: 'zip',
    stages: [{ id: 'register', state: 'done' }, { id: 'check', state: 'failed' }, { id: 'online', state: 'skipped' }] }
  const hints = setupView(stopped, 'docs.test', 'static').hints.join(' ')
  assert.match(hints, /public folder/)
  assert.doesNotMatch(hints, /PORT|index\.php|variable/)
})
