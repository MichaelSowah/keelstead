// The settings of PHP of a live site, run as the console runs them. Only the
// API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { nextTick, reactive, ref } from 'vue'
import { mount } from './fixtures/mount.mjs'
import { phpPlan } from '../dashboard/php.js'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue()],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { keepOps, siteOps } = await vite.ssrLoadModule('/src/live/ops.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
const { validPhp, validPhpReview } = await vite.ssrLoadModule('/src/phpSettings.ts')

const [shop, job] = [1, 2].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const digest = 'd'.repeat(64)
const now = { threads: 2, scriptMemory: 64, executionTime: 30, inputTime: 60, inputVars: 1000, uploadLimit: 2, postLimit: 8, opcache: true, directives: [] }
const units = { scriptMemory: 'MiB', executionTime: 's', inputTime: 's', uploadLimit: 'MiB', postLimit: 'MiB' }
const model = (more = {}, values = now) => ({
  rows: Object.fromEntries(Object.entries(values).map(([k, active]) => [k, { name: k, active, editable: !more.reason, ...(more.reason && { reason: more.reason }),
    ...(k === 'opcache' ? { kind: 'switch' } : k === 'directives' ? { kind: 'list' } : { kind: 'number', unit: units[k], min: 1, max: 100000 }) }])),
  allowed: [{ name: 'precision', kind: 'number', min: -1, max: 17 }, { name: 'display_errors', kind: 'switch' }],
  serverMemory: 60, opcacheMemory: 128, tmpMemory: 32, siteMemory: 512, routePath: '/', routeLimitBytes: null, ...more })
const wait = (ms) => new Promise((done) => setTimeout(done, ms))

async function openConsole(t, { php = model(), site = {}, schema = 34 } = {}) {
  const api = { php, sent: [], lose: 0, plan: {}, rev: 7, job: { state: 'succeeded', resultCode: 'complete' } }
  assert(!php || validPhp(php), 'the API would refuse this model')
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/', '')
    if (path.startsWith('jobs/')) return Response.json({ id: job, operation: api.operation, waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...api.job })
    if (path === 'server/settings') return Response.json({ version: 'v0.4.6', inventorySchema: schema, queueSchema: 7, recovery: 'confirmed' })
    return Response.json({ code: 'not_found' }, { status: 404 })
  }
  const record = () => keepOps({ id: shop, name: 'shop.test', rev: api.rev, type: 0, container: true, detailLoaded: true, db: [], settings: {}, workers: [], stored: { runtime: { php: api.php } }, ...site })
  const curr = ref(record())
  const s = reactive({ login: false, sid: shop, area: 'site', page: 'Settings', tab: '', projects: {}, sites: [] })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), domains: ref([]), site: ref({ id: shop }), idle: () => false, lookupFailure() {},
    async refresh() { curr.value = record(); await nextTick() },
    async applicationRequest(action, id, signal, body, sent) {
      api.sent.push([action + (sent ? '!' : ''), JSON.parse(JSON.stringify(body)), sent])
      if (!sent && api.refuse) throw api.refuse
      if (!sent) return { action, domain: 'shop.test', revision: api.rev, publish: false, requires: [], restarts: true, planDigest: digest, ...api.plan }
      if (api.lose-- > 0) throw new Failure()
      api.operation = action
      if (api.job.state === 'succeeded') { api.rev = 8; api.php = model({}, body.php) }
      return { jobId: job }
    }
  }
  siteOps({ s, c, curr })
  t.after(async () => { s.login = true; await nextTick() })
  await wait(10)
  return { s, c, curr, api, m: curr.value.ops.php }
}

test('saving sends all nine values with their types, once, and names the new version', async (t) => {
  const { curr, api, m } = await openConsole(t)
  assert.deepEqual([m.loading, m.locked, m.note, m.rows.threads.active], [false, '', '', 2])
  api.lose = 1
  const values = { ...now, threads: '4', directives: [{ name: 'precision', value: '-1' }, { name: 'display_errors', value: false }] }
  await m.save(values)
  assert.match(m.error, /may have accepted/)
  await m.save(values)
  const php = { ...now, threads: 4, directives: [{ name: 'precision', value: -1 }, { name: 'display_errors', value: false }] }
  const sent = api.sent.filter(([a]) => a === 'runtime!')
  assert.equal(sent.length, 2)
  assert.equal(sent[0][2], sent[1][2])
  assert.deepEqual(sent[1][1], { php, restart: true, expectedRevision: 7, planDigest: digest })
  assert.deepEqual([m.error, m.done, m.busy], ['', 'PHP settings applied to r8.', false])
  assert.equal(curr.value.ops.php, m)
  assert.equal(m.rows.threads.active, 4)
})
test('a version that does not start keeps the site as it is', async (t) => {
  const { api, m } = await openConsole(t)
  api.job = { state: 'failed', resultCode: 'checks_failed' }
  await m.save({ ...now, threads: 3 })
  assert.match(m.error, /The site is unchanged\.$/)
  assert.deepEqual([m.done, m.rows.threads.active], ['', 2])
  m.edit()
  assert.equal(m.error, '')
  api.refuse = new Failure(409, 'insufficient_storage')
  await m.save({ ...now, threads: 3 })
  assert.match(m.error, /enough room/)
})
test('a review that does not restart the site is not accepted', async (t) => {
  const { api, m } = await openConsole(t)
  api.plan = { restarts: false }
  await m.save({ ...now, threads: 3 })
  assert.match(m.error, /changed/)
  assert(!api.sent.some(([a]) => a === 'runtime!'))
})
test('names of directives and both sides of a review are checked', () => {
  const odd = { ...now, directives: [{ name: 'a b', value: 1 }] }
  assert(validPhpReview({ current: now, next: now, memoryMiB: 1, limitMiB: 2 }))
  for (const x of [{ current: odd, next: now }, { current: now, next: odd }, { current: now }]) assert(!validPhpReview({ memoryMiB: 1, limitMiB: 2, ...x }))
})
test('a review of a deployment with settings of PHP that make no sense is not shown', async (t) => {
  const { default: dialog } = await vite.ssrLoadModule('/src/live/DeploymentDialog.vue')
  const review = async (php) => {
    const plan = { action: 'restart', domain: 'shop.test', revision: 7, planDigest: digest, requires: ['password'], publish: false, workers: 0, memoryMiB: 512, php }
    const { state, close } = mount(dialog, { model: { action: 'restart', site: { id: shop, name: 'shop.test', rev: 7, type: 0, container: true }, send: async () => plan, failure() {} } })
    t.after(close)
    await wait(5)
    return [!!state.review, state.php?.changes, /changed/.test(state.problem)]
  }
  const plan = (next) => ({ current: now, next, memoryMiB: 124, limitMiB: 512 })
  assert.deepEqual(await review(plan({ ...now, threads: 3 })), [true, [['PHP threads', '2 → 3']], false])
  for (const next of [{ ...now, threads: 'x' }, { ...now, directives: [{ name: 'a b', value: 1 }] }, null]) assert.deepEqual(await review(plan(next)), [false, undefined, true], JSON.stringify(next))
})
test('a staging copy saves its own settings', async (t) => {
  const { api, m } = await openConsole(t, { site: { staging: true, stagingOf: 'x' } })
  await m.save({ ...now, threads: 3 })
  assert.deepEqual(api.sent.map(([a]) => a), ['stage-runtime', 'stage-runtime!'])
})
test('what cannot be changed says why, once and without a code', async (t) => {
  const old = await openConsole(t, { php: model({ reason: 'upgrade_required', upgradeCommand: 'keelstead inventory upgrade --to=34' }), schema: 32 })
  assert.match(old.m.locked, /^Upgrade the inventory/)
  assert.equal(old.m.lockCommand, 'keelstead inventory upgrade --to=33')
  assert.equal(JSON.stringify(old.m.rows).includes('upgrade_required'), false)
  await old.m.save({ ...now, threads: 3 })
  assert.equal(old.api.sent.length, 0)
  old.s.login = true
  const { rows: _, allowed: _a, ...bare } = model()
  for (const [reason, note] of [['image', /Set by the image/], ['deployment_required', /first deployment/]]) {
    const { s, m } = await openConsole(t, { php: { ...bare, reason } })
    assert.match(m.note, note)
    assert.equal(m.rows, undefined)
    s.login = true
  }
  const copy = await openConsole(t, { site: { privateRecovery: true } })
  assert.equal(copy.m.locked, 'Not available for this copy')
  copy.s.login = true
  assert.equal((await openConsole(t, { site: { type: 1 } })).m, undefined)
})
test('a review shows what changes and the memory that the server counted', () => {
  const x = model()
  const next = { ...now, threads: 6, opcache: false, directives: [{ name: 'precision', value: 5 }] }
  const plan = { current: now, next, memoryMiB: 476, limitMiB: 256 }
  const facts = phpPlan(plan, x)
  assert.deepEqual(facts.changes, [['PHP threads', '2 → 6'], ['Page optimization', 'On → Off'], ['precision', 'Default → 5']])
  assert.equal(facts.memory.over, true)
  assert.match(facts.memory.text, /476 of 256 .*6 threads/)
  // Numbers that do not add up are not explained.
  assert.equal(phpPlan({ ...plan, memoryMiB: 500 }, x).memory.text, 'About 500 of 256 MiB if all threads use their limit.')
  assert.equal(phpPlan({ ...plan, limitMiB: 512 }).memory.over, false)
  assert.deepEqual(phpPlan({ ...plan, next: { ...now, scriptMemory: 96 } }).changes, [['Memory for each script', '64 MiB → 96 MiB']])
  assert.equal(phpPlan(undefined, x), null)
})
