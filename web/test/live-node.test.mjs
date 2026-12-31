// The version, the start command and the server's versions of a Node.js site,
// run as the console runs them. Only the API is a stand-in.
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
const { codeRows, startRow } = await vite.ssrLoadModule('/src/files.ts')

const [api, job, one, two] = [1, 2, 3, 4].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const until = async (check, what) => {
  for (let i = 0; i < 400; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const image = (nodeVersion, state, sites = []) => ({ nodeVersion, version: nodeVersion + '.1.0', supportUntil: '2029-04-30T00:00:00Z', imageDate: '2026-12-30', state, sites })
const check = (id, more = {}) => ({ id, source: 'online', state: 'ready', steps: [], startedAt: '2026-12-30T10:00:00Z', expiresAt: '2026-12-31T10:00:00Z', phpVersion: '', nodeVersion: '26', startCommand: 'node server.js',
  fileName: 'api.zip', files: 12, bytes: 4096, migrations: [], notices: [], writableFolders: [], ...more })

async function openConsole(t, { files = {}, area = 'site' } = {}) {
  const x = { sent: [], asked: [], check: {}, refuse: {}, plan: {}, job: { state: 'succeeded', resultCode: 'complete' }, start: 'node server.js',
    commands: { set: 1, migration: null, commands: [{ text: 'node warm.js', limit: 1 }] }, images: [image('24', 'available'), image('26', 'installed', [{ id: api, domain: 'api.test' }])] }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '').replace('environments/' + api + '/', '')
    const body = path.startsWith('jobs/') ? { id: job, operation: 'update', waitCode: 'none', environmentId: api, siteActive: true, domain: 'api.test', revision: 7, scope: 'site', ...x.job }
      : path === 'server/services' ? { phpVersions: [], nodeVersions: x.images }
        : path === 'files' ? { source: { repository: '' }, phpVersions: [], phpVersion: '', nodeVersions: ['24', '26'], nodeVersion: '26', startCommand: x.start, checks: [], ...files }
          : path === 'commands' ? x.commands : path === 'folders' ? { root: '.', folders: [], unused: [] } : undefined
    return body ? Response.json(body) : Response.json({ code: 'unavailable' }, { status: 503 })
  }
  const record = (rev = 7) => keepOps({ id: api, name: 'api.test', rev, type: 5, container: true, staging: false, detailLoaded: true, db: [], settings: {}, workers: [] })
  const curr = ref(area === 'site' ? record() : null)
  const s = reactive({ login: false, sid: area === 'site' ? api : 0, area, page: area === 'site' ? 'Settings' : 'Services', projects: {}, sites: [{ id: api, name: 'api.test' }] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: api }), domains: ref([]), services: ref(undefined), lookupFailure() {},
    async refresh() { curr.value = record(x.job.state === 'succeeded' ? 8 : 7) },
    async filesRequest(action, id, signal, body) {
      x.asked.push([action, id, JSON.parse(JSON.stringify(body))])
      if (x.refuse[action]) throw x.refuse[action]
      return action === 'check' ? check(x.asked.length === 1 ? one : two, { nodeVersion: body.nodeVersion || '26', startCommand: body.startCommand || 'node server.js', ...x.check }) : {}
    },
    async applicationRequest(action, id, signal, body, key) {
      x.sent.push([action + (key ? '!' : ''), JSON.parse(JSON.stringify(body))])
      if (x.refuse[action]) throw x.refuse[action]
      if (action === 'reauth') return
      if (!key) return { action, domain: 'api.test', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64), project: { id: body.preparedId }, ...x.plan }
      if (x.lose) throw new TypeError('no connection')
      if (x.plan.startChange) x.start = x.plan.startChange.next
      return { jobId: job }
    }
  }
  const go = async (page, site) => { Object.assign(s, { area: 'site', sid: site.id, page }); curr.value = record() }
  const ops = siteOps({ s, c, curr })
  sitePhp({ s, c, curr, go, ...ops })
  t.after(async () => { s.login = true; await nextTick() })
  if (area === 'site') await until(() => !curr.value.ops.source.loading, 'the source was not read')
  return Object.assign(x, { s, c, curr, p: s.projects })
}

test('a Node.js site from files has its version, command and folders', async (t) => {
  const x = await openConsole(t)
  const site = x.curr.value
  assert.deepEqual([site.version, site.project.source, site.project.startCommand, site.ops.source.versions], ['26', 'files', 'node server.js', ['24', '26']])
  assert.ok(site.ops.start && site.ops.folders)
  assert.equal(site.ops.php, undefined)
})
test('one from an image has none of it', async (t) => {
  const x = await openConsole(t, { files: { reason: 'files_image', startCommand: undefined, nodeVersion: undefined } })
  assert.equal(x.curr.value.project, undefined)
})
test('another version checks the same files and leaves the saved commands out', async (t) => {
  const x = await openConsole(t)
  x.p.version(x.curr.value, '24')
  assert.deepEqual(x.p.versionDialog.versions, ['24', '26'])
  const { model } = x.p.versionDialog
  model.check()
  await until(() => model.result, 'no result')
  assert.deepEqual(x.asked, [['check', api, { source: 'online', nodeVersion: '24' }]])
  await x.p.apply(false, { prepared: one })
  assert.equal(model.done, 'Node.js 24 is online.')
  assert.deepEqual(x.sent[0], ['update', { preparedId: one, label: 'Updated Node.js image', omit: [1] }])
})
test('another start command is checked first and deployed with the password', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'], startChange: { current: 'node server.js', next: 'node worker.js' } }
  const { start } = x.curr.value.ops
  start.reset()
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.deepEqual([start.busy, start.error, start.done], [false, '', 'The new version is online.'])
  assert.deepEqual(x.asked, [['check', api, { source: 'online', startCommand: 'node worker.js' }]])
  assert.deepEqual(x.sent.map(([action]) => action), ['update', 'reauth!', 'update!'])
  assert.deepEqual(x.sent[0][1], { preparedId: one, label: 'Changed start command', omit: [1] })
  assert.equal(x.sent[1][1].password, 'typed')
  assert.equal(JSON.stringify([x.sent[0], x.sent[2]]).includes('typed'), false)
  await until(() => x.curr.value.project.startCommand === 'node worker.js', 'the page keeps the old command')
})
test('a command whose file is missing changes nothing', async (t) => {
  const x = await openConsole(t)
  x.check = { state: 'failed', refusal: { code: 'start_missing', entry: 'worker.js' } }
  const { start } = x.curr.value.ops
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.match(start.error, /not in the build. · worker\.js/)
  assert.deepEqual([start.busy, x.sent], [false, []])
  x.refuse.check = new Failure(400, 'invalid', 0, '', 'startCommand')
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.match(start.error, /Check the start command/)
})
test('a review of another command than the one that was typed is not sent', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'], startChange: { current: 'node server.js', next: 'node other.js' } }
  const { start } = x.curr.value.ops
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.deepEqual(x.sent.map(([action]) => action), ['update'])
  assert.ok(start.error)
})
test('the server lists its Node.js versions beside those of PHP and downloads one', async (t) => {
  const x = await openConsole(t, { area: 'server' })
  assert.equal(x.p.nodeRuntimes.loading, true)
  x.c.services.value = { phpVersions: [], nodeVersions: x.images }
  await nextTick()
  const { nodeRuntimes, runtimes } = x.p
  assert.deepEqual([nodeRuntimes.loading, runtimes.rows, nodeRuntimes.rows.map((r) => r.version), nodeRuntimes.sites], [false, [], ['24', '26'], [{ id: api, name: 'api.test' }]])
  x.images = [image('24', 'installed'), x.images[1]]
  await nodeRuntimes.install('24')
  assert.deepEqual(x.asked, [['php', '', { nodeVersion: '24' }]])
  await until(() => nodeRuntimes.rows[0].state === 'installed', 'the download never ended')
  await nodeRuntimes.use(api, '24')
  await until(() => x.p.versionDialog, 'no window')
  assert.equal(x.p.versionDialog.form.version, '24')
})
test('a review names both start commands', () => {
  assert.deepEqual(startRow({ startChange: { current: 'node a.js', next: 'node b.js' } }), [['Start command', 'node a.js → node b.js']])
  assert.deepEqual(startRow({ startChange: { current: '', next: 'node b.js' } }), [['Start command', 'node b.js']])
  assert.deepEqual(startRow({ currentCode: { startCommand: 'node a.js' }, targetCode: { startCommand: 'node b.js' } }), [['Start command', 'node a.js → node b.js']])
  for (const none of [{}, { currentCode: { startCommand: 'node a.js' }, targetCode: { startCommand: 'node a.js' } }, { currentCode: {}, targetCode: {} }]) assert.deepEqual(startRow(none), [])
})
test('another folder in staging names the program that starts there', () => {
  const startChange = { current: 'node server.js in /app', next: 'node server.js in /app/api' }
  const row = ['Start command', 'node server.js in /app → node server.js in /app/api']
  assert.deepEqual(codeRows({ startChange, release: '' }, 'Digest').at(-1), row)
  const code = { files: 'a', origin: 'zip', name: 'a.zip', nodeVersion: '26', startCommand: 'node server.js' }
  assert.deepEqual(codeRows({ startChange, currentCode: code, targetCode: code }, 'Digest').map((r) => r[0]), ['Current files', 'New files', 'Start command'])
  assert.deepEqual(codeRows({ release: 'sha256:1' }, 'Digest'), [['Digest', 'sha256:1']])
})
test('the window for the start command names only what it has', async (t) => {
  const x = await openConsole(t)
  x.refuse.update = new Failure(409, 'stale_plan')
  const { start } = x.curr.value.ops
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.match(start.error, /Nothing was done/)
  assert.doesNotMatch(start.error, /Check the files/)
})
test('a lost answer sends the same request again, with the same check', async (t) => {
  const x = await openConsole(t)
  x.plan = { requires: ['password'], startChange: { current: 'node server.js', next: 'node worker.js' } }
  x.lose = true
  const { start } = x.curr.value.ops
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.match(start.error, /same request/)
  x.lose = false
  await start.save({ startCommand: 'node worker.js', password: 'typed' })
  assert.equal(start.error, '')
  const submitted = x.sent.filter(([action]) => action === 'update!')
  assert.deepEqual([x.asked.length, submitted.length], [1, 2])
  assert.deepEqual(submitted[0], submitted[1])
})
