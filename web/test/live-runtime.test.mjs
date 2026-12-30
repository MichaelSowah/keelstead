// The Runtime panel and the port and health path of a new version, run as the
// console runs them. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive } from 'vue'
import { validCandidate, validDetail } from '../src/deployments.ts'
import { updateView } from '../src/update.ts'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepRuntimeState, servingChoice, servingNow, siteRuntime } = await vite.ssrLoadModule('/src/live/runtimeSettings.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [shop, job] = [1, 2].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const row = (active, saved = active) => ({ active, saved, editable: true })
const runtime = { port: row(8080), healthPath: row('/up'), memory: row(256, 512), grace: row(10), workers: 1, scheduler: false, free: 900 }

function openConsole(t, more = {}) {
  const api = { sent: [], keys: [], lose: 0, job: { state: 'succeeded', resultCode: 'complete' }, refuse: null }
  globalThis.fetch = async () => new Response(JSON.stringify({ id: job, operation: api.operation, waitCode: 'none', environmentId: shop, siteActive: true,
    domain: 'shop.test', revision: 7, scope: 'site', ...api.job }), { headers: { 'Content-Type': 'application/json' } })
  const site = reactive(keepRuntimeState({ id: shop, name: 'shop.test', rev: 7, type: 0, container: true, staging: false, stored: { runtime }, ...more }))
  const s = reactive({ login: false, sid: shop })
  const c = { refreshed: 0, lookupFailure() {}, async refresh() { this.refreshed++ },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action, body])
      if (api.refuse) throw api.refuse
      if (!key) return { action, domain: 'shop.test', revision: api.revision ?? 7, publish: false, requires: [], planDigest: 'd'.repeat(64), restarts: !!body.restart }
      api.operation = action
      api.keys.push(key)
      if (api.lose-- > 0) throw new Failure()
      return { jobId: job }
    } }
  siteRuntime({ s, c, curr: { value: site } })
  t.after(async () => { s.login = true; await nextTick() })
  return { s, c, site, api }
}

test('every row is there, and a fixed one says why', (t) => {
  const { s, site } = openConsole(t)
  assert.deepEqual(Object.keys(s.runtime.rows(site)), ['port', 'healthPath', 'memory', 'grace'])
  assert.equal(s.runtime.free, 900)
  const fixed = s.runtime.rows({ type: 2, stored: { runtime: { healthPath: undefined, workers: 0, scheduler: false, free: null } } })
  assert(Object.values(fixed).every((r) => !r.editable && r.hint === 'Static files have no port'))
  const old = s.runtime.rows({ type: 0, stored: { runtime: { ...runtime, memory: { active: 256, saved: 512, editable: false, reason: 'upgrade_required' } } } })
  assert.match(old.memory.hint, /inventory upgrade --to=31.*Change memory/)
  assert.equal(s.runtime.rows({ ...site, privateRecovery: true }).port.editable, false)
  assert.equal(s.runtime.rows({ type: 0 }), undefined)
})

test('a change is reviewed and sent once with the names the server knows', async (t) => {
  const { s, c, site, api } = openConsole(t)
  await Promise.all([s.runtime.save(site, { restart: true, port: 3000, memory: 1024 }), s.runtime.save(site, { restart: true, port: 3000, memory: 1024 })])
  assert.equal(api.sent.length, 2)
  assert.deepEqual(api.sent[0], ['runtime', { port: 3000, memoryMiB: 1024, restart: true }])
  assert.deepEqual(api.sent[1][1], { port: 3000, memoryMiB: 1024, restart: true, expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.equal(site.runtimeState.done, 'Runtime settings applied.')
  assert.equal(c.refreshed, 1)
  await s.runtime.save(site, { restart: false, grace: 20 })
  assert.deepEqual(api.sent[2][1], { graceSeconds: 20 })
  assert.match(site.runtimeState.done, /applies at the next restart/)
})

test('before the first version the health path is saved without a restart', async (t) => {
  const { s, site, api } = openConsole(t, { rev: 0 })
  api.revision = 0
  await s.runtime.save(site, { restart: false, healthPath: '/up' })
  assert.deepEqual(api.sent[0], ['runtime', { healthPath: '/up' }])
  assert.equal(site.runtimeState.done, 'Saved · used by the first version')
})

test('a staging copy uses its own action', async (t) => {
  const { s, site, api } = openConsole(t, { staging: true, stagingOf: { id: shop } })
  await s.runtime.save(site, { restart: true, healthPath: '/health' })
  assert.equal(api.sent[0][0], 'stage-runtime')
})

test('a lost answer repeats the same request, another form is a new one', async (t) => {
  const { s, site, api } = openConsole(t)
  api.lose = 1
  await s.runtime.save(site, { restart: false, grace: 20 })
  assert.match(site.runtimeState.error, /may have accepted/)
  await s.runtime.save(site, { restart: false, grace: 20 })
  assert.equal(api.keys[0], api.keys[1])
  api.lose = 1
  await s.runtime.save(site, { restart: false, grace: 21 })
  await s.runtime.save(site, { restart: false, grace: 22 })
  assert.notEqual(api.keys[2], api.keys[3])
})

test('a failure says where or how much', async (t) => {
  const { s, site, api } = openConsole(t)
  for (const [state, want] of [
    [{ resultCode: 'checks_failed', failure: { port: 3000, healthPath: '/health' } }, { code: 'checks_failed', port: 3000, healthPath: '/health' }],
    [{ resultCode: 'capacity', failure: { needed: 1024, free: 300 } }, { code: 'capacity', needed: 1024, free: 300 }],
    [{ resultCode: 'checks_failed', failure: { healthPath: '/health' } }, 'The application did not answer HTTP 200 at /health. The site is unchanged.']]) {
    api.job = { state: 'failed', ...state }
    await s.runtime.save(site, { restart: true, port: 3000 })
    assert.deepEqual(site.runtimeState.error, want)
  }
  api.refuse = new Failure(409, 'site_stopped')
  await s.runtime.save(site, { restart: true, port: 3000 })
  assert.match(site.runtimeState.error, /stopped/)
  api.refuse = new Failure(400, 'invalid', 0, '', 'healthPath')
  await s.runtime.save(site, { restart: true, healthPath: '/a?b' })
  assert.match(site.runtimeState.error, /health path/)
})

test('a new version starts from what is running now', () => {
  assert.deepEqual(servingNow({ runtime }), { active: { port: 8080, healthPath: '/up' }, note: '' })
  assert.deepEqual(servingNow({ runtime: { ...runtime, port: { active: null, saved: 3000, editable: true } } }).active, { port: 3000, healthPath: '/up' })
  assert.match(servingNow({ runtime: { ...runtime, healthPath: { active: '/', saved: '/', editable: false, reason: 'upgrade_required' } } }).note, /--to=31/)
  assert.match(servingNow(undefined).note, /keeps them/)
  assert.deepEqual(servingChoice({ port: 3000 }).values, { port: 3000 })
  assert.match(servingChoice({ port: '' }).error, /whole number/)
  assert.match(servingChoice({ port: 10001 }).error, /reserved/)
})

test('a release and a candidate may say where they answer and what they ran with', () => {
  const artifact = { kind: 'image', digest: 'sha256:' + 'a'.repeat(64), runtime: '', folder: '', files: null }
  const release = { environmentId: shop, revision: 3, action: 'runtime', visibility: 'public', publishedAt: '2026-12-27T10:00:00Z', live: true, source: 'operator', label: '', ...artifact }
  assert(validDetail({ ...release, port: 3000, healthPath: '/health', ranWith: { grace: 10 } }, shop, 3))
  assert(validDetail(release, shop, 3))
  assert(!validDetail({ ...release, port: '3000' }, shop, 3) && !validDetail({ ...release, ranWith: { cpu: 1 } }, shop, 3) && !validDetail({ ...release, origin: 'x' }, shop, 3))
  assert(validCandidate({ environmentId: shop, candidate: { id: job, step: 'ready', ...artifact, port: 3000, healthPath: '/' } }, shop))
})

test('an update that failed its check says where it asked', () => {
  const base = { id: job, operation: 'update', scope: 'site', siteActive: true, domain: 'shop.test', environmentId: shop, revision: 7, waitCode: 'none', state: 'failed' }
  assert.match(updateView({ ...base, resultCode: 'readiness_failed', failure: { port: 3000, healthPath: '/health' } }, 'shop.test').text, /did not answer HTTP 200 on port 3000 at \/health\. No traffic was switched\./)
  assert.match(updateView({ ...base, resultCode: 'image_private', registry: 'ghcr.io' }, 'shop.test').text, /credential for ghcr\.io/)
  const settings = { ...base, operation: 'runtime', state: 'succeeded', resultCode: 'complete' }
  assert.match(updateView({ ...settings, committedRevision: 8 }, 'shop.test').text, /applied\. Revision r8/)
  assert.match(updateView(settings, 'shop.test').text, /next restart/)
  assert.match(updateView({ ...settings, revision: 0 }, 'shop.test').text, /first version/)
})
