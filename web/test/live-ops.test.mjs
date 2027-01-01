// Domains, routing, commands, cron jobs and workers of a live site, run as the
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
const { rollbackRecovery } = await vite.ssrLoadModule('/src/live/recovery.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')
const { refusal } = await vite.ssrLoadModule('/src/live/refusals.js')
const { scheduleChoice, scheduleView } = await vite.ssrLoadModule('/src/live/schedules.js')
const { jobResult } = await vite.ssrLoadModule('/src/presentation.ts')

const [shop, job, draft, cronId] = [1, 2, 3, 4].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const digest = 'd'.repeat(64)
const upgrade = 'keelstead inventory upgrade --to=32'
const wait = (ms) => new Promise((done) => setTimeout(done, ms))
const settled = async (check, tries = 1500) => { for (let i = 0; i < tries && !check(); i++) await wait(10); assert(check(), 'timed out') }
const name = (domain, more = {}) => ({ domain, name: domain, main: domain === 'shop.test', mode: 'serve', source: 'automatic', status: 'issued', issuer: 'letsencrypt', expiresAt: '2027-05-01T00:00:00Z', dns: 'here', ...more })
const doc = (more = {}) => ({ https: true, redirect: '301', index: 'index.html', rules: [], limit: null, ...more })
const routing = (more = {}) => ({ active: 2, document: doc(), lines: ['shop.test {', '}'], draft: { number: 4, changes: [] }, names: [], managed: { domain: 'shop.test', type: 'php', port: 8080, healthPath: '/up', online: true },
  history: [{ number: 3, appliedAt: '2026-12-02T10:00:00Z', label: 'Changed limit', active: false }, { number: 2, appliedAt: '2026-12-01T10:00:00Z', label: 'First settings', active: true }], ...more })

let consoleOps
async function openConsole(t, page, answers = {}, more = {}, schema = 31) {
  const api = { sent: [], keys: [], reads: [], lose: 0, job: { state: 'succeeded', resultCode: 'complete' }, refuse: {}, plans: {}, schema, answers: { routing: routing(), ...answers } }
  globalThis.fetch = async (url) => {
    const path = String(url).replace('/api/v1/environments/' + shop + '/', '')
    if (path.startsWith('/api/v1/jobs/')) return Response.json({ id: job, operation: api.operation, waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...api.job })
    if (path === '/api/v1/server/settings') return api.schema ? Response.json({ version: 'v0.4.4', inventorySchema: api.schema, queueSchema: 7, recovery: 'confirmed' }) : Response.json({ code: 'unavailable' }, { status: 503 })
    api.reads.push(path)
    const x = api.answers[path]
    return x instanceof Failure ? Response.json({ code: x.code }, { status: x.status }) : Response.json(structuredClone(x))
  }
  const record = (extra) => keepOps({ id: shop, name: 'shop.test', rev: 7, type: 0, container: true, staging: false, detailLoaded: true, db: [], settings: {}, workers: [], ...more, ...extra })
  const curr = ref(record())
  const s = reactive({ login: false, sid: shop, area: 'site', page, projects: {} })
  const c = {
    used: ref(0), backupList: ref(), serverBackups: ref(), site: ref({ id: shop }), domains: ref([name('www.shop.test', { mode: 'redirect' }), name('shop.test')]), refreshed: 0, lookupFailure() {},
    async refresh() { this.refreshed++; curr.value = record() },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action + (key ? '!' : ''), structuredClone(JSON.parse(JSON.stringify(body))), id])
      if (api.refuse[action + (key ? '!' : '')]) throw api.refuse[action + (key ? '!' : '')]
      if (action === 'reauth') return
      if (action.includes('/')) return api.plans[action]?.(body, key)
      if (!key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: digest, ...api.plans[action]?.(body) }
      api.operation = action
      api.keys.push(key)
      if (api.lose-- > 0) throw new Failure()
      return { jobId: job }
    }
  }
  consoleOps = siteOps({ s, c, curr })
  rollbackRecovery({ s, c, ...consoleOps })
  t.after(async () => { s.login = true; await nextTick() })
  await wait(5)
  return { s, c, curr, api, ops: curr.value.ops }
}
const asks = { requires: ['password'] }

test('the parts exist at once, survive a refresh and are gone after sign-out', async (t) => {
  const { s, c, curr, ops } = await openConsole(t, 'Domains')
  assert.deepEqual(ops.domains.rows.map((r) => [r.name, r.main, r.mode, r.issuer, r.expiresAt]), [['shop.test', true, 'serve', 'Let’s Encrypt', '2027-05-01'], ['www.shop.test', false, 'redirect', 'Let’s Encrypt', '2027-05-01']])
  await c.refresh()
  assert.equal(curr.value.ops.domains, ops.domains)
  s.login = true
  assert.equal(curr.value.ops, undefined)
})
test('the server says which name is the main one', async (t) => {
  const { c, ops } = await openConsole(t, 'Domains')
  c.domains.value = [{ ...name('shop.test'), main: undefined, mode: 'redirect' }, { ...name('www.shop.test'), main: true }]
  await c.refresh()
  assert.deepEqual(ops.domains.rows.map((r) => [r.name, r.main]), [['www.shop.test', true], ['shop.test', false]])
})
test('adding looks up DNS first and sends once, also after a lost answer', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const d = ops.domains
  api.plans['domain-add'] = ({ names }) => ({ names: names.map((n) => ({ name: n, dns: n.startsWith('p') ? 'elsewhere' : 'here', ...(n.startsWith('m') && { dns: 'missing', refused: 'dns_missing' }), ...(n.startsWith('t') && { refused: 'domain_taken' }) })) })
  d.lookup(['bad name', 'shop.test'])
  d.lookup(['a.test', 'proxy.test', 'm.test', 'taken.test'])
  await settled(() => d.dns['a.test'])
  assert.deepEqual({ ...d.dns }, { 'a.test': 'ready', 'proxy.test': 'other', 'm.test': 'dns_missing', 'taken.test': 'domain_taken' })
  assert.equal(api.sent.length, 1)
  await d.action('add', { names: ['m.test'], mode: 'serve' })
  assert.equal(d.error, 'No DNS record. Add a record before continuing.')
  api.lose = 1
  await d.action('add', { names: ['a.test'], mode: 'serve' })
  assert.match(d.error, /may have accepted/)
  await d.action('add', { names: ['a.test'], mode: 'serve' })
  assert.equal(api.keys[0], api.keys[1])
  assert.deepEqual(api.sent.at(-1), ['domain-add!', { names: ['a.test'], mode: 'serve', expectedRevision: 7, planDigest: digest }, shop])
  assert.deepEqual([d.done, d.busy], ['Domains added.', false])
})
test('a new main domain says what it changes and needs the password', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const d = ops.domains, row = d.rows[1]
  api.plans['domain-main'] = () => ({ ...asks, names: [{ name: row.name }], movesAddress: true, restarts: true, reload: true })
  await d.open('main', row)
  assert.equal(d.changesURL, true)
  await d.action('main', { names: [row.name], password: 'long password' })
  assert.deepEqual(api.sent.map(([a]) => a), ['domain-main', 'domain-main', 'reauth!', 'domain-main!'])
  assert.equal(api.sent[2][1].password, 'long password')
  assert(!JSON.stringify(api.sent[3]).includes('long password'))
  assert(!JSON.stringify(d).includes('long password'))
  // What is true at the end must be what was on screen.
  d.close()
  await d.open('main', row)
  api.plans['domain-main'] = () => ({ ...asks, names: [{ name: row.name }], movesAddress: false, reload: true })
  await d.action('main', { names: [row.name], password: 'long password' })
  assert.match(d.error, /site changed/)
  api.refuse['domain-main'] = new Failure(409, 'certificate_waiting')
  d.close()
  await d.open('main', row)
  assert.equal(d.error, 'Wait for its certificate.')
  assert.equal(d.facts, null)
})
test('names of one certificate return to automatic HTTPS together', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const d = ops.domains
  api.plans['certificate-automatic'] = ({ names }) => names.length === 1
    ? { names: [{ name: names[0], refused: 'still_listed' }], together: ['www.shop.test'], reload: true } : { names: names.map((n) => ({ name: n })), reload: true, reloads: 2 }
  await d.open('automatic', d.rows[0])
  assert.deepEqual([d.error, [...d.facts.together]], ['', ['www.shop.test']])
  await d.action('automatic', { names: ['shop.test'] })
  assert.deepEqual(api.sent.at(-1)[1].names, ['shop.test', 'www.shop.test'])
  assert.equal(d.done, 'Automatic HTTPS is on.')
})
test('a certificate is checked once and its key is never kept', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const d = ops.domains, entered = { key: 'PRIVATE', certificate: 'CERT', chain: ' ', names: ['shop.test', 'www.shop.test'], all: true }
  const certificate = { issuer: 'My CA', validFrom: '2026-01-01T00:00:00Z', expiresAt: '2027-01-01T00:00:00Z', fingerprint: 'ab', covered: ['shop.test'], missing: ['www.shop.test'], trusted: false }
  api.plans['certificate-install'] = () => ({ ...asks, draftId: draft, certificate })
  await d.action('check', entered)
  assert.deepEqual(api.sent[0][1], { all: true, key: 'PRIVATE', certificate: 'CERT' })
  assert.match(d.error, /does not cover www\.shop\.test/)
  assert(!JSON.stringify(d).includes('PRIVATE'))
  api.plans['certificate-install'] = () => ({ ...asks, draftId: draft, certificate: { ...certificate, covered: ['shop.test', 'www.shop.test'], missing: [] } })
  d.close()
  await d.action('check', entered)
  api.lose = 1
  await d.action('install', { names: [], password: 'long password' })
  await d.action('install', { names: [], password: 'long password' })
  assert.deepEqual(api.sent.slice(2).map(([a]) => a), ['reauth!', 'certificate-install!', 'certificate-install!'])
  assert.equal(api.keys[0], api.keys[1])
  assert.deepEqual(api.sent.at(-1)[1], { all: true, draftId: draft, expectedRevision: 7, planDigest: digest })
  assert.equal(d.done, 'Certificate installed.')
  api.refuse['certificate-install'] = new Failure(409, 'key_mismatch')
  d.close()
  await d.action('check', entered)
  assert.deepEqual([d.error, d.review, d.busy], ['This key does not belong to this certificate.', null, false])
  await d.action('install', { names: [], password: 'x' })
  assert.equal(d.error, 'draft_expired')
})
test('an older inventory names the upgrade and sends nothing', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains', { routing: routing({ upgrade, refusal: 'needs_32', history: [] }) })
  assert.match(ops.domains.locked, /inventory upgrade --to=32/)
  await ops.domains.action('add', { names: ['a.test'], mode: 'serve' })
  assert.equal(api.sent.length, 0)
})

test('a changed domain also shows in the configuration below it', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  await settled(() => !ops.routing.loading)
  api.answers.routing = routing({ lines: ['shop.test, a.test {', '}'] })
  await ops.domains.action('add', { names: ['a.test'], mode: 'serve' })
  assert.equal(ops.domains.error, '')
  await settled(() => ops.routing.activeLines[0] === 'shop.test, a.test {', 100)
})

test('the upgrade goes one step at a time, and only the next step is named', async (t) => {
  const older = { routing: routing({ upgrade, history: [] }), commands: { set: 0, commands: [], upgrade }, cron: { jobs: [], upgrade } }
  for (const [page, part] of [['Domains', 'domains'], ['Domains', 'routing'], ['Deployments', 'commands'], ['Workers & Cron', 'cron']]) {
    const next = async (schema) => (await openConsole(t, page, older, {}, schema)).ops[part].locked
    assert.equal(await next(30), 'Run keelstead inventory upgrade --to=31 on the server first. Another upgrade follows.', part)
    assert.equal(await next(31), 'Run ' + upgrade + ' on the server to use this here.', part)
    // Without the number, no command is better than a wrong one.
    assert.equal(await next(0), 'Upgrade the server’s inventory to use this here.', part)
  }
})
test('a refusal for an older inventory offers no command that may be refused', () => {
  for (const action of ['domain-add', 'routing-apply', 'commands-save', 'cron-save', 'worker-save']) {
    const text = refusal(new Failure(409, 'needs_32'), action)
    assert.match(text, /inventory/, action)
    assert.doesNotMatch(text, /--to=/, action)
  }
})
test('a rule over the health path is named for each action and job', () => {
  for (const action of ['runtime', 'launch', 'update', 'activate', 'stage-runtime', 'stage-launch', 'stage-activate', 'stage-promote']) {
    assert.match(refusal(new Failure(400, 'rule_health'), action), /rule covers the health path/i, action)
    assert.match(jobResult('failed', 'rule_health', action, {}), /rule covers the health path/i, action)
  }
})
test('a cron name that the server refuses is named', () => {
  assert.match(refusal(Object.assign(new Failure(400, 'invalid'), { field: 'name' }), 'cron-save'), /name/i)
})

test('the routing draft is saved while typing, one save at a time', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const r = ops.routing
  await settled(() => !r.loading)
  assert.deepEqual(r.history.map((h) => [h.id, h.label, !!h.data]), [[2, 'First settings', true], [3, 'Changed limit', false]])
  assert.deepEqual(r.lines(doc()), ['shop.test {', '}'])
  r.save(doc())
  assert.equal(r.saving, false)
  let release
  api.plans['routing/draft'] = async ({ number, document }) => { if (document.limit === 1) await new Promise((go) => { release = go }); return { number: number + 1, lines: ['limit ' + document.limit], changes: [] } }
  r.save(doc({ limit: 9 }))
  r.save(doc({ limit: 1 }))
  assert.equal(r.saving, true)
  await settled(() => release)
  r.save(doc({ limit: 2 }))
  release()
  await settled(() => !r.saving)
  assert.deepEqual(api.sent.map(([, b]) => [b.number, b.document.limit]), [[4, 1], [5, 2]])
  assert.deepEqual([r.number, r.lines(doc({ limit: 2 }))[0]], [6, 'limit 2'])
})
test('a lost save repeats itself, a refused one points at its row', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const r = ops.routing
  await settled(() => !r.loading)
  let n = 0
  api.plans['routing/draft'] = ({ number }) => { if (!n++) throw new Failure(); return { number: number + 1, lines: [], changes: [] } }
  r.save(doc({ limit: 5 }))
  await settled(() => !r.saving)
  assert.deepEqual(api.sent[0], api.sent[1])
  api.plans['routing/draft'] = () => { throw new Failure(400, 'rule_health', 0, '', 'path', { area: 'rules', row: 0 }) }
  r.save(doc({ limit: 6 }))
  await settled(() => !r.saving)
  assert.deepEqual([r.error.code, r.error.area, r.error.row, r.error.field], ['rule_health', 'rules', 0, 'path'])
  api.plans['routing/draft'] = () => { throw new Failure(409, 'draft_changed') }
  r.save(doc({ limit: 7 }))
  await settled(() => !r.saving)
  assert.equal(r.error.code, 'draft_changed')
  const sent = api.sent.length
  r.save(doc({ limit: 8 }))
  await wait(450)
  assert.equal(api.sent.length, sent)
  api.answers.routing = routing({ draft: { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['x'] } })
  await r.load()
  assert.deepEqual([r.error, r.number, r.draft.limit, r.lines(doc({ limit: 3 }))[0]], [null, 9, 3, 'three'])
})
test('applying confirms the lines on screen, and an older version becomes the draft', async (t) => {
  const { c, curr, api, ops } = await openConsole(t, 'Domains', { routing: routing({ draft: { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['x'] } }),
    'routing/versions/3': { number: 3, appliedAt: '2026-12-02T10:00:00Z', label: '', active: false, document: doc({ limit: 8 }), lines: [], changes: [] } })
  const r = ops.routing
  await settled(() => !r.loading)
  api.plans['routing-apply'] = ({ draft }) => ({ draft, lines: ['other'] })
  await r.apply(9)
  assert.equal(r.error.code, 'stale_plan')
  api.plans['routing-apply'] = ({ draft }) => ({ draft, lines: ['three'] })
  api.job = { state: 'failed', resultCode: 'route_failed' }
  await r.apply(9)
  assert.equal(r.error.code, 'route_failed')
  api.job = { state: 'succeeded', resultCode: 'complete' }
  await r.apply(9)
  assert.deepEqual(api.sent.at(-1)[1], { draft: 9, expectedRevision: 7, planDigest: digest })
  // Twice at the start, as the domains on this page read it too, once after the
  // lines were out of date, once at the end.
  assert.equal(api.reads.filter((path) => path === 'routing').length, 4)
  // The page saves the document it was given again, and reads the site again.
  r.save(JSON.parse(JSON.stringify(r.draft)))
  curr.value = { ...curr.value, detailLoaded: false }
  await nextTick()
  await c.refresh()
  await wait(30)
  assert.deepEqual([r.done, r.error, r.busy], ['Routing changes applied.', null, false])
  const { refresh } = r
  await r.version(3)
  assert.deepEqual([r.draft.limit, r.refresh], [8, refresh + 1])
})

const line = (text, limit = 5, missing = false) => ({ text, limit, words: text.split(' '), missing })
const saved = (more = {}) => ({ set: 3, approved: true, saved: '2026-12-01T10:00:00Z', migration: line('php artisan migrate --force', 15), commands: [line('php artisan app:sync')], database: 'shop', ...more })
// A read of the routing settings that takes this long.
function slow(ms) {
  const send = globalThis.fetch
  globalThis.fetch = async (url) => { const x = await send(url); if (String(url).endsWith('/routing')) await wait(ms); return x }
}
test('a read that began before an edit never replaces the edit', async (t) => {
  for (const [ms, later] of [[100, 0], [700, 0], [700, 9]]) await t.test(ms + ' ms, ' + later, async (t) => {
    const { s, api, ops } = await openConsole(t, 'Domains')
    const r = ops.routing
    await settled(() => !r.loading)
    api.plans['routing/draft'] = ({ number, document }) => {
      api.answers.routing = routing({ draft: { number: number + 1, document, lines: ['x'], changes: ['limit'] } })
      return { number: number + 1, lines: ['x'], changes: ['limit'] }
    }
    // The page opens again and reads. The person edits at once.
    slow(ms)
    s.page = 'Overview'
    await nextTick()
    s.page = 'Domains'
    await nextTick()
    const { refresh } = r, reads = api.reads.length
    r.save(doc({ limit: 5 }))
    if (later) { await wait(300); r.save(doc({ limit: later })) }
    await wait(500)
    await settled(() => !r.unsaved)
    await settled(() => api.reads.length > reads)
    await wait(ms + 50)
    assert.deepEqual([r.draft.limit, r.number, r.error, r.unsaved, r.refresh], [later || 5, 5, null, false, refresh])
    r.save(doc({ limit: 7 }))
    await settled(() => !r.unsaved)
    assert.deepEqual([api.sent.at(-1)[1].number, r.error], [5, null])
  })
})
test('an edit that is undone during a read asks for that read again', async (t) => {
  const mine = { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['limit'] }
  const { api, ops } = await openConsole(t, 'Domains', { routing: routing({ draft: mine }) })
  const r = ops.routing
  await settled(() => !r.loading)
  api.plans['routing-apply'] = ({ draft }) => ({ draft, lines: ['three'] })
  api.answers.routing = routing({ active: 4, document: doc({ limit: 3 }), lines: ['three'], draft: undefined,
    history: [{ number: 4, appliedAt: '2026-12-03T10:00:00Z', label: 'Changed limit', active: true }, { number: 2, appliedAt: '2026-12-01T10:00:00Z', label: 'First settings', active: false }] })
  slow(100)
  const reads = api.reads.length
  const applied = r.apply(9)
  await settled(() => api.reads.length > reads)
  r.save(doc({ limit: 5 }))
  await applied
  r.save(doc({ limit: 3 }))
  await settled(() => r.history[0].id === 4, 100)
  assert.deepEqual([api.reads.length - reads, r.history.length, r.draft.limit, r.unsaved], [2, 2, 3, false])
  assert(!api.sent.some(([a]) => a === 'routing/draft'))
  r.save(doc({ limit: 3 }))
  await wait(150)
  assert.equal(api.reads.length - reads, 2)
})
test('an undone edit never takes the draft of another window', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains', { routing: routing({ draft: { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['limit'] } }) })
  const r = ops.routing
  await settled(() => !r.loading)
  api.refuse['routing-apply'] = new Failure(409, 'stale_plan')
  api.answers.routing = routing({ draft: { number: 10, document: doc({ limit: 4 }), lines: ['four'], changes: ['limit'] } })
  slow(100)
  const reads = api.reads.length
  const applied = r.apply(9)
  await settled(() => api.reads.length > reads)
  r.save(doc({ limit: 5 }))
  await applied
  r.save(doc({ limit: 3 }))
  await settled(() => r.error?.code === 'draft_changed', 100)
  assert.deepEqual([r.draft.limit, r.number], [3, 9])
})
test('loading the newer draft gives up the refused one', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains')
  const r = ops.routing
  await settled(() => !r.loading)
  api.refuse['routing/draft'] = new Failure(409, 'draft_changed')
  r.save(doc({ limit: 9 }))
  await settled(() => r.error)
  api.answers.routing = routing({ draft: { number: 8, document: doc({ limit: 3 }), lines: ['three'], changes: ['limit'] } })
  await r.load()
  assert.deepEqual([r.draft.limit, r.number, r.error, r.unsaved], [3, 8, null, false])
})
test('a review that is out of date reads again and keeps the draft', async (t) => {
  const mine = { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['limit'] }
  const { api, ops } = await openConsole(t, 'Domains', { routing: routing({ draft: mine }) })
  const r = ops.routing
  await settled(() => !r.loading)
  api.plans['routing-apply'] = ({ draft }) => ({ draft, lines: ['three', 'new alias'] })
  api.answers.routing = routing({ draft: { ...mine, lines: ['three', 'new alias'] } })
  await r.apply(9)
  assert.deepEqual([r.error.code, r.draft.limit, r.number, r.savedLines], ['stale_plan', 3, 9, ['three', 'new alias']])
  await r.apply(9)
  assert.deepEqual([r.done, r.error], ['Routing changes applied.', null])
})
test('a newer draft of another window is offered, never taken', async (t) => {
  const { api, ops } = await openConsole(t, 'Domains', { routing: routing({ draft: { number: 9, document: doc({ limit: 3 }), lines: ['three'], changes: ['limit'] } }) })
  const r = ops.routing
  await settled(() => !r.loading)
  api.refuse['routing-apply'] = new Failure(409, 'stale_plan')
  api.answers.routing = routing({ draft: { number: 10, document: doc({ limit: 4 }), lines: ['four'], changes: ['limit'] } })
  await r.apply(9)
  assert.deepEqual([r.error.code, r.draft.limit, r.number], ['draft_changed', 3, 9])
  await r.load()
  assert.deepEqual([r.error, r.draft.limit, r.number], [null, 4, 10])
})
test('a change that waited never writes into the form of the next one', { timeout: 30000 }, async (t) => {
  const { c, api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons() })
  await settled(() => !ops.cron.loading)
  const forms = {
    cron: [ops.cron, () => ops.cron.action('pause', { id: cronId }), 'cron-pause'],
    domains: [ops.domains, () => ops.domains.action('edit', { names: ['www.shop.test'], mode: 'serve' }), 'domain-edit'],
    worker: [ops.worker, () => ops.worker.save({ group: 'mail', replicas: 1, drainSeconds: 5, definitionId: 'app-worker-v1' }), 'worker-save'],
    commands: [ops.commands, () => ops.commands.save({ set: 0, migration: null, commands: [], password: 'x' }), 'commands-save'],
    routing: [ops.routing, () => ops.routing.apply(4), 'routing-apply']
  }
  api.answers.commands = { set: 0, approved: false, migration: null, commands: [] }
  await ops.routing.load()
  const jobs = {}, send = globalThis.fetch, request = c.applicationRequest
  globalThis.fetch = async (url) => {
    const id = String(url).split('/api/v1/jobs/')[1]
    return jobs[id] ? Response.json({ id, waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', resultCode: 'complete', ...jobs[id] }) : send(url)
  }
  c.applicationRequest = async function (action, id, signal, body, key) {
    if (action === 'routing-apply' && !key) return { action, domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: digest, draft: 4, lines: ops.routing.savedLines }
    const x = await request.call(this, action, id, signal, body, key)
    if (!key || action === 'reauth') return x
    const jobId = crypto.randomUUID()
    jobs[jobId] = { operation: action, state: 'queued' }
    return { jobId }
  }
  // More than ten seconds pass at once.
  let ahead = 0
  const now = Date.now
  t.mock.method(Date, 'now', () => now() + ahead)
  const newest = (action) => Object.values(jobs).filter((j) => j.operation === action).at(-1)
  setTimeout(() => { ahead = 11000 }, 500)
  await Promise.all(Object.entries(forms).map(async ([part, [m, submit, action]]) => {
    const first = submit()
    await settled(() => !m.busy && /Accepted/.test(m.done || ''))
    const waiting = newest(action)
    const second = submit()
    await settled(() => newest(action) !== waiting)
    const before = c.refreshed
    waiting.state = 'failed'
    waiting.resultCode = 'failed'
    await first
    assert.deepEqual([m.busy, m.done, !!m.error], [true, '', false], part)
    assert(c.refreshed > before, part)
    newest(action).state = 'succeeded'
    await second
    assert.deepEqual([m.busy, !!m.done, !!m.error], [false, true, false], part)
  }))
  // A form that was opened since is not finished by it either.
  const first = forms.domains[1]()
  setTimeout(() => { ahead = 22000 }, 500)
  await settled(() => /Accepted/.test(ops.domains.done || ''))
  ops.domains.close()
  newest('domain-edit').state = 'succeeded'
  await first
  assert.deepEqual([ops.domains.done, ops.domains.error, ops.domains.busy], ['', '', false])
})

test('saving commands asks for the password, sends plain lines and runs nothing', async (t) => {
  const { api, ops } = await openConsole(t, 'Deployments', { commands: saved() })
  const m = ops.commands
  await settled(() => !m.loading)
  assert.deepEqual([m.set, m.approved, m.migration.text, m.commands.length], [3, true, 'php artisan migrate --force', 1])
  api.plans['commands-save'] = ({ commandSet }) => ({ ...asks, set: current, commands: [commandSet.migration, ...commandSet.commands].filter(Boolean).map((c, i) => ({ ...c, position: i, missing: false })) })
  let current = 3
  api.answers.commands = saved({ set: 4 })
  await m.save({ set: 3, migration: null, commands: [{ ...line('php -v'), extra: 1 }], password: 'long password' })
  assert.deepEqual(api.sent[0][1], { commandSet: { migration: null, commands: [{ text: 'php -v', limit: 5 }] } })
  assert.deepEqual(api.sent.map(([a]) => a), ['commands-save', 'reauth!', 'commands-save!'])
  assert.deepEqual([m.done, m.set, m.busy], ['Commands saved. Nothing ran.', 4, false])
  assert(!JSON.stringify(m).includes('long password'))
  // Somebody else saved another set meanwhile.
  current = 4
  await m.save({ set: 3, migration: null, commands: [], password: 'long password' })
  assert.match(m.error, /changed\. Review/)
})
test('the commands of a site from files come with those that create files', async (t) => {
  const { s, api, ops } = await openConsole(t, 'Deployments', { commands: saved({ fileCommands: [line('php artisan package:discover'), line('gone', 5, true)] }) })
  const m = ops.commands
  await settled(() => !m.loading)
  assert.deepEqual([m.fileCommands.map((c) => c.text), m.inspect('gone')], [['php artisan package:discover', 'gone'], true])
  api.plans['commands-save'] = ({ commandSet }) => ({ ...asks, set: 3, commands: [{ fileCommand: true, text: 'gone', missing: true, position: 1 }, ...commandSet.commands.map((c) => ({ ...c, position: 1, missing: false }))] })
  m.inspect('php8')
  await wait(750)
  assert.equal(m.inspect('php8'), false)
  api.sent = []
  await m.save({ set: 3, fileCommands: [{ ...line('php a'), extra: 1 }], migration: null, commands: [], password: 'x' })
  assert.deepEqual(api.sent[0][1], { commandSet: { fileCommands: [{ text: 'php a', limit: 5 }], migration: null, commands: [] } })
  // An image has none, and saving does not invent any.
  api.answers.commands = saved()
  api.sent = []
  await m.save({ set: 3, migration: null, commands: [], password: 'x' })
  assert.deepEqual([m.fileCommands, api.sent[0][1]], [undefined, { commandSet: { migration: null, commands: [] } }])
  s.login = true
  await nextTick()
  const wrong = await openConsole(t, 'Deployments', { commands: saved({ fileCommands: 'php' }) })
  await settled(() => !wrong.ops.commands.loading)
  assert(wrong.ops.commands.locked)
})
test('a program is looked up once, and never during a change', async (t) => {
  const { api, ops } = await openConsole(t, 'Deployments', { commands: saved({ commands: [line('gone --all', 5, true)] }) })
  const m = ops.commands
  await settled(() => !m.loading)
  assert.deepEqual([m.inspect('gone'), m.inspect('php'), m.inspect('')], [true, false, false])
  api.plans['commands-save'] = ({ commandSet }) => ({ ...asks, set: 3, commands: commandSet.commands.map((c) => ({ ...c, position: 1, missing: c.text === "'no such'" })) })
  assert.equal(m.inspect('no such'), false)
  assert.equal(m.inspect('no such'), false)
  await settled(() => m.inspect('no such'))
  assert.equal(api.sent.length, 1)
  m.inspect('later')
  await m.save({ set: 3, migration: null, commands: [], password: 'x' })
  await wait(750)
  assert(!api.sent.some(([, b]) => JSON.stringify(b).includes('later')))
})
test('an older inventory shows the commands closed, and names the upgrade', async (t) => {
  const { ops } = await openConsole(t, 'Deployments', { commands: { set: 0, approved: false, migration: null, commands: [], upgrade } })
  await settled(() => !ops.commands.loading)
  assert.match(ops.commands.locked, /--to=32/)
})

const [cronB, runId, runB] = [5, 6, 7].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const cronJob = (more = {}) => ({ id: cronId, name: 'Report', schedule: '0 0 * * *', template: 'Daily', command: line('php report', 60), on: true, approved: true, next: ['2026-12-28T00:00:00Z', '2026-12-29T00:00:00Z', '2026-12-30T00:00:00Z'], running: false,
  last: { id: runId, start: '2026-12-27T00:00:00Z', state: 'failed', exitCode: 1, duration: 75 }, ...more })
const crons = (jobs = [cronJob()], more = {}) => ({ jobs, max: 20, paused: false, scheduler: true, ...more })
test('cron jobs show their times, last run and whether the scheduler runs', async (t) => {
  const { api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons([cronJob(), cronJob({ id: cronB, name: 'Own', schedule: '5 4 * * 1', template: 'Custom', approved: false, last: null })]) })
  const m = ops.cron
  await settled(() => !m.loading)
  assert.deepEqual([m.scheduler, m.rows.map((r) => [r.template, r.expression, r.next[0], r.approved, r.runs.length])],
    [true, [['Daily', '0 0 * * *', '2026-12-28 00:00', true, 1], ['Custom', '5 4 * * 1', '2026-12-28 00:00', false, 0]]])
  assert.deepEqual([m.rows[0].runs[0].start, m.rows[0].runs[0].duration, m.rows[0].runs[0].exitCode], ['2026-12-27 00:00:00', '1 min 15 s', 1])
  api.answers['cron/' + cronId + '/runs'] = { runs: [{ id: runId, start: '2026-12-27T00:00:00Z', state: 'failed', exitCode: 1, duration: 75, output: '<b>x</b>', outputCut: true }, { id: runB, start: '2026-12-26T00:00:00Z', state: 'skipped', reason: 'newer_reason', exitCode: null, duration: null }] }
  await m.action('runs', { id: cronId })
  assert.deepEqual(m.rows[0].runs.map((r) => [r.state, r.output, r.outputCut, r.reason, r.duration]), [['failed', '<b>x</b>', true, undefined, '1 min 15 s'], ['skipped', undefined, undefined, 'newer_reason', '—']])
})
test('a cron job is saved with the password, and turned off without', async (t) => {
  const { api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons() })
  const m = ops.cron
  await settled(() => !m.loading)
  api.plans['cron-save'] = ({ cron }) => ({ ...asks, cron: { ...cron, next: [] } })
  api.lose = 1
  const entered = { name: 'Sync', template: 'Hourly', expression: '0 * * * *', on: true, command: { ...line('php sync', 9), missing: true } }
  await m.action('add', { ...entered, password: 'long password' })
  assert.match(m.error, /may have accepted/)
  await m.action('add', { ...entered, password: 'long password' })
  assert.deepEqual(api.sent[0][1], { cron: { name: 'Sync', schedule: '0 * * * *', command: { text: 'php sync', limit: 9 }, on: true } })
  assert.equal(new Set(api.keys).size, 1)
  assert.equal(m.done, 'Cron job saved.')
  assert(!JSON.stringify(m).includes('long password'))
  await m.action('edit', { id: cronId, ...entered, password: 'long password' })
  assert.equal(api.sent.at(-1)[1].cron.id, cronId)
  await m.action('pause', { id: cronId })
  assert.deepEqual(api.sent.slice(-2).map(([a]) => a), ['cron-pause', 'cron-pause!'])
  api.refuse['cron-remove'] = new Failure(409, 'job_running')
  await m.action('remove', { id: cronId })
  assert.match(m.error, /Stop it or wait/)
})
test('run now repeats a lost request with its key and follows the run', async (t) => {
  const { api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons() })
  const m = ops.cron
  await settled(() => !m.loading)
  const keys = []
  api.plans['cron/run'] = (body, key) => { keys.push(key); if (keys.length === 1) throw new Failure(); return { id: runB, start: '2026-12-27T10:00:00Z', state: 'waiting' } }
  await m.action('run', { id: cronId })
  assert.match(m.error, /may have accepted/)
  await m.action('run', { id: cronId })
  assert.equal(keys[0], keys[1])
  assert.deepEqual([m.error, !!m.rows[0].waiting], ['', true])
  api.answers.cron = crons([cronJob({ running: true, last: { id: runB, start: '2026-12-27T10:00:00Z', state: 'running', exitCode: null, duration: null } })])
  await settled(() => m.rows[0].running)
  assert.equal(m.rows[0].waiting, '')
  api.plans['cron/stop'] = () => ({ id: runB, state: 'running' })
  await m.action('stop', { id: cronId })
  api.answers.cron = crons([cronJob({ last: { id: runB, start: '2026-12-27T10:00:00Z', state: 'stopped', reason: 'operator', exitCode: null, duration: 3 } })])
  await settled(() => !m.rows[0].running)
  assert.equal(m.rows[0].runs[0].state, 'stopped')
  await m.action('run', { id: cronId })
  assert.notEqual(keys[2], keys[1])
})
test('a clock that went back says when jobs start again', async (t) => {
  const { ops } = await openConsole(t, 'Workers & Cron', { cron: crons([cronJob()], { clockBackUntil: '2026-12-27T14:05:00Z' }) })
  await settled(() => !ops.cron.loading)
  assert.equal(ops.cron.clockBackUntil, '2026-12-27 14:05')
})
test('the open list is read again now and then, but not for an absent person', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const real = (ms) => new Promise((done) => setImmediate(() => ms ? real(ms - 1).then(done) : done()))
  const quiet = async (ms) => { t.mock.timers.tick(ms); await real(20) }
  const opening = openConsole(t, 'Workers & Cron', { cron: crons() })
  await real(20)
  t.mock.timers.tick(10)
  const { c, s, api, ops } = await opening
  await real(20)
  const reads = () => api.reads.filter((x) => x === 'cron').length
  assert.equal(reads(), 1)
  await quiet(14900)
  assert.equal(reads(), 1)
  api.answers.cron = crons([cronJob({ next: ['2026-12-29T00:00:00Z'] })])
  await quiet(200)
  assert.deepEqual([reads(), ops.cron.rows[0].next[0]], [2, '2026-12-29 00:00'])
  // Reads keep a session alive, so they stop when nobody is there.
  c.idle = () => true
  for (let i = 0; i < 4; i++) await quiet(15100)
  assert.equal(reads(), 2)
  c.idle = () => false
  await quiet(15100)
  assert.equal(reads(), 3)
  // A read that fails here says nothing, and the next one tries again.
  api.answers.cron = new Failure(503, 'unavailable')
  await quiet(15100)
  assert.deepEqual([reads(), ops.cron.error, ops.cron.rows.length], [4, '', 1])
  s.page = 'Logs'
  await real(20)
  const left = reads()
  for (let i = 0; i < 4; i++) await quiet(15100)
  assert.equal(reads(), left)
})
test('a running cron job is not followed for an absent person, and at once for one who returns', async (t) => {
  const running = cronJob({ running: true, last: { id: runB, start: '2026-12-27T10:00:00Z', state: 'running', exitCode: null, duration: null } })
  const { c, s, api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons([running]) })
  const reads = () => api.reads.filter((x) => x === 'cron').length
  await settled(() => reads() === 2, 300)
  let away = c.idle = () => true
  await wait(4300)
  assert.equal(reads(), 2)
  api.answers.cron = crons([cronJob()])
  c.idle = () => false
  c.used.value++
  await settled(() => reads() === 3 && !ops.cron.rows[0].running, 20)
  // A click while nothing was missed asks for nothing.
  c.used.value++
  await wait(50)
  assert.equal(reads(), 3)
  // Nor does one on another page, or after signing out.
  api.answers.cron = crons([running])
  await ops.cron.action('stop', { id: cronId })
  c.idle = away
  await wait(2300)
  const left = reads()
  s.page = 'Overview'
  c.idle = () => false
  c.used.value++
  await wait(50)
  assert.equal(reads(), left)
})
test('cron jobs of an older inventory stay closed', async (t) => {
  const { api, ops } = await openConsole(t, 'Workers & Cron', { cron: { jobs: [], max: 20, paused: false, scheduler: false, upgrade } })
  await settled(() => !ops.cron.loading)
  assert.match(ops.cron.locked, /--to=32/)
  await ops.cron.action('run', { id: cronId })
  assert.equal(api.sent.length, 0)
})
test('a worker group is saved from its form, and an own command needs the password', async (t) => {
  const { api, ops } = await openConsole(t, 'Workers & Cron', { cron: crons() })
  const w = ops.worker
  api.plans['worker-save'] = (b) => ({ ...(b.definitionId === 'own' && asks), currentReplicas: b.group === 'taken' ? 2 : 0 })
  w.open()
  await w.save({ group: 'mail', replicas: 2, drainSeconds: 20, definitionId: 'laravel-queue-v1', queues: 'high,low' })
  assert.deepEqual(api.sent[0][1], { group: 'mail', replicas: 2, drainSeconds: 20, definitionId: 'laravel-queue-v1', queues: 'high,low' })
  assert.equal(w.done, 'Worker group saved.')
  w.open()
  await w.save({ group: 'own', replicas: 1, drainSeconds: 20, definitionId: 'own', command: line('php my work'), password: 'long password' })
  assert.deepEqual(api.sent.slice(2).map(([a, b]) => [a, b.command]), [['worker-save', 'php my work'], ['reauth', undefined], ['worker-save!', 'php my work']].map(([a, b]) => [a === 'reauth' ? 'reauth!' : a, b]))
  assert(!JSON.stringify(w).includes('long password'))
  // A new group never replaces one that exists.
  w.open()
  const sent = api.sent.length
  await w.save({ group: 'taken', replicas: 1, drainSeconds: 20, definitionId: 'app-worker-v1' })
  assert.deepEqual([api.sent.length, w.error], [sent + 1, 'This group name is already in use.'])
  w.open({ Group: 'taken', Replicas: 2 })
  assert.equal(w.error, '')
  await w.save({ group: 'taken', replicas: 1, drainSeconds: 20, definitionId: 'app-worker-v1' })
  assert.equal(w.done, 'Worker group saved.')
})

const project = (more = {}) => ({ source: { repository: 'team/shop', branch: 'main', projectFolder: 'api' }, phpVersions: ['8.4', '8.5'], phpVersion: '8.4', checks: [], ...more })
const folder = (path, more = {}) => ({ path, kind: 'kept', leaveOut: [], bytes: 5, used: true, public: false, ...more })
test('a site from files says so, and keeps that while it is read again', async (t) => {
  const { c, curr, api, ops } = await openConsole(t, 'Deployments', { files: project({ newerImage: { from: '8.4.1', to: '8.4.2' } }) })
  await settled(() => !ops.source.loading)
  assert.deepEqual({ ...curr.value.project }, { source: 'git', repository: 'team/shop', branch: 'main', projectFolder: 'api', version: '8.4' })
  assert.deepEqual([curr.value.version, { ...curr.value.newerImage }], ['8.4', { from: '8.4.1', to: '8.4.2' }])
  api.answers.files = new Failure(503, 'unavailable')
  curr.value = { ...curr.value, detailLoaded: false }
  await nextTick()
  await c.refresh()
  await wait(20)
  assert.deepEqual([curr.value.project.repository, ops.source.unread], ['team/shop', false])
})
test('another PHP version shows once it is online, without opening the site again', async (t) => {
  const { c, curr, api, ops } = await openConsole(t, 'Settings', { files: project() })
  await settled(() => curr.value.version === '8.4')
  api.answers.files = project({ phpVersion: '8.5' })
  await c.refresh()
  await wait(20)
  assert.equal(curr.value.version, '8.4')
  curr.value = { ...curr.value, rev: 8, detailLoaded: true }
  curr.value = keepOps(curr.value)
  await settled(() => ops.source.project.version === '8.5')
  assert.equal(curr.value.version, '8.5')
})
test('a site from an image has no project, and an unread one is unknown', async (t) => {
  const image = await openConsole(t, 'Deployments', { files: project({ reason: 'files_image' }) })
  await settled(() => !image.ops.source.loading)
  assert.deepEqual([image.curr.value.project, image.ops.source.unread, image.ops.folders.root], [undefined, false, ''])
  image.s.login = true
  await nextTick()
  const lost = await openConsole(t, 'Deployments')
  await settled(() => !lost.ops.source.loading)
  assert.deepEqual([lost.curr.value.project, lost.ops.source.unread], [undefined, true])
  lost.s.login = true
  await nextTick()
  const node = await openConsole(t, 'Deployments', {}, { type: 3 })
  assert.deepEqual([node.ops.source, node.ops.folders], [undefined, undefined])
})
test('a new source needs the password and is read again', async (t) => {
  const { api, ops } = await openConsole(t, 'Deployments', { files: project() })
  const m = ops.source
  await settled(() => !m.loading)
  api.plans['source-save'] = () => asks
  api.answers.files = project({ source: { repository: '', branch: '' } })
  await m.save({ source: 'files', repository: 'team/shop', branch: 'main', projectFolder: '/api/', password: 'long password' })
  assert.deepEqual(api.sent[0][1], { source: { repository: '', branch: '', projectFolder: '' } })
  assert.deepEqual(api.sent.map(([a]) => a), ['source-save', 'reauth!', 'source-save!'])
  assert.deepEqual([m.done, m.project.source], ['Source saved. Your online version is unchanged.', 'files'])
  assert(!JSON.stringify(m).includes('long password'))
  m.edit()
  assert.equal(m.done, '')
  await m.save({ source: 'git', repository: 'https://github.com/team/shop.git', branch: ' ', projectFolder: '/api/', password: 'x' })
  assert.deepEqual(api.sent[3][1], { source: { repository: 'team/shop', branch: '', projectFolder: 'api' } })
  api.refuse['source-save'] = new Failure(400, 'invalid', 0, '', 'branch')
  await m.save({ source: 'git', repository: 'team/shop', branch: 'a b', projectFolder: '', password: 'x' })
  assert.match(m.error, /Check the repository, the branch/)
})
test('writable folders are saved without a password, and data is deleted with it', async (t) => {
  const rows = [folder('storage', { leaveOut: ['logs'], public: true }), folder('cache', { kind: 'version', bytes: null })]
  const { api, ops } = await openConsole(t, 'Settings', { folders: { root: 'public', folders: rows, unused: [{ path: 'old<b>', bytes: null, used: false }] } })
  const m = ops.folders
  await settled(() => !m.loading)
  assert.deepEqual([m.root, m.rows.map((r) => [r.path, r.kind, r.bytes, r.public]), { ...m.unused[0] }], ['public', [['storage', 'kept', 5, true], ['cache', 'version', null, false]], { path: 'old<b>', bytes: null, used: false }])
  await m.save([...m.rows, { path: '/media/', kind: 'kept', leaveOut: [], bytes: 0 }])
  assert.deepEqual(api.sent[0][1], { folders: [{ path: 'storage', kind: 'kept', leaveOut: ['logs'] }, { path: 'cache', kind: 'version' }, { path: 'media', kind: 'kept' }] })
  assert.deepEqual([api.sent.length, m.done], [2, 'Saved. Used with the next deployment.'])
  m.close()
  assert.equal(m.done, '')
  api.plans['folder-delete'] = () => asks
  await m.deleteData({ path: 'old', password: 'long password' })
  assert.deepEqual([api.sent[2][1], m.done], [{ path: 'old' }, 'Folder data deleted.'])
  assert.equal(api.reads.filter((x) => x === 'folders').length, 3)
  api.refuse['folder-delete'] = new Failure(404, 'not_found')
  await m.deleteData({ path: 'old', password: 'long password' })
  assert.equal(m.error, 'This folder has no data any more. Refresh the page.')
  for (const [code, want] of [['writable_waiting', /waits to go online/], ['writable_used', /can still start/], ['writable_new_code', /./]]) {
    api.refuse['folders-save'] = new Failure(409, code)
    await m.save(m.rows)
    assert.match(m.error, want)
    assert(!m.error.includes(code))
  }
})
test('opening or closing a form during its save still shows how that ended', async (t) => {
  const { ops } = await openConsole(t, 'Deployments', { files: project(), folders: { root: 'public', folders: [folder('storage')], unused: [] } })
  await settled(() => !ops.source.loading)
  const saved = ops.source.save({ source: 'files', repository: '', branch: '', projectFolder: '' })
  assert.equal(ops.source.busy, true)
  ops.source.edit()
  await saved
  assert.equal(ops.source.done, 'Source saved. Your online version is unchanged.')
  await ops.folders.load()
  const kept = ops.folders.save([folder('storage')])
  assert.equal(ops.folders.busy, true)
  ops.folders.close()
  await kept
  assert.equal(ops.folders.done, 'Saved. Used with the next deployment.')
})
test('folders that could not be read stay closed', async (t) => {
  const { api, ops } = await openConsole(t, 'Settings', { folders: { folders: [{ path: 'x' }], unused: [] } })
  await settled(() => !ops.folders.loading)
  assert.match(ops.folders.locked, /Could not read the writable folders/)
  await ops.folders.save([])
  assert.equal(api.sent.length, 0)
})
const failedRollback = { id: job, operation: 'rollback', state: 'failed', resultCode: 'file_command_failed', revision: 7, commands: [
  { position: 1, fileCommand: true, migration: false, text: 'php artisan config:cache', words: ['php'], state: 'done', exit: 0, duration: 1, output: 'Cached.', truncated: false },
  { position: 2, fileCommand: true, migration: false, text: 'php artisan package:discover', words: ['php'], state: 'command_failed', exit: 1, duration: 1, output: 'Cannot write cache.', truncated: false },
  { position: 3, fileCommand: true, migration: false, text: 'php artisan view:cache', words: ['php'], state: 'skipped', exit: null, duration: 0, output: '', truncated: false }] }
const rollbackPlan = (more = {}) => () => ({ action: undefined, revision: undefined, publish: undefined, currentRevision: 7, targetRevision: 6, eligible: true, emptyFolders: true, ...more })

test('a rollback that cannot make its files starts with empty folders, once', async (t) => {
  const { s, c, curr, api } = await openConsole(t, 'Deployments')
  const p = s.projects
  for (const other of [{ operation: 'update' }, { resultCode: 'readiness_failed' }]) assert.equal(p.recover(curr.value, { ...failedRollback, ...other }), false)
  assert.equal(p.recovery, undefined)
  assert.equal(p.recover(curr.value, failedRollback), true)
  assert.equal(p.recovery.output, 'php artisan package:discover\nCannot write cache.')
  api.plans.rollback = rollbackPlan()
  api.lose = 1
  await p.empty()
  assert.match(p.recovery.error, /may have accepted/)
  await p.empty()
  await settled(() => p.recovery.done)
  assert.equal(p.recovery.done, 'Rollback complete. The version started without its cache.')
  assert.deepEqual(api.sent.map(([a, body]) => [a, body.emptyFolders, body.expectedRevision]), [['rollback', true, undefined], ['rollback!', true, 7], ['rollback!', true, 7]])
  assert.equal(new Set(api.keys).size, 1)
  assert.equal(c.refreshed, 1)
  await p.empty()
  assert.equal(api.sent.length, 3)
  s.login = true
  assert.equal(p.recovery, null)
})
test('a site that changed gets no empty folders', async (t) => {
  const { s, curr, api } = await openConsole(t, 'Deployments')
  const p = s.projects
  for (const more of [{ currentRevision: 8 }, { emptyFolders: false }, { eligible: false, planDigest: '' }]) {
    p.recover(curr.value, failedRollback)
    api.plans.rollback = rollbackPlan(more)
    await p.empty()
    assert.equal(p.recovery.error, 'The site changed. Review rollback again.')
  }
  assert(api.sent.every(([action]) => action === 'rollback'))
  api.plans.rollback = rollbackPlan()
  api.job = { state: 'failed', resultCode: 'readiness_failed' }
  await p.empty()
  await settled(() => !p.recovery.busy)
  assert.equal(p.recovery.error, jobResult('failed', 'readiness_failed', 'rollback', {}))
})
test('a failed rollback in the list opens the same window until the site changes', async (t) => {
  const { s, curr, api } = await openConsole(t, 'Deployments')
  const p = s.projects
  api.job = failedRollback
  api.operation = 'rollback'
  const row = { ...failedRollback, resultCode: 'failed', commands: undefined }
  const reads = []
  const read = globalThis.fetch
  globalThis.fetch = (url, ...rest) => { reads.push(String(url)); return read(url, ...rest) }
  t.after(() => { globalThis.fetch = read })
  assert.equal(await p.reopen(curr.value, { ...row, revision: 6 }), false)
  assert.equal(await p.reopen(curr.value, { ...row, state: 'succeeded' }), false)
  assert.equal(await p.reopen(curr.value, { ...row, operation: 'update' }), false)
  assert.equal(await p.reopen(null, row), false)
  assert.deepEqual(reads, [])
  assert.equal(p.recovery, undefined)
  assert.equal(await p.reopen(curr.value, row), true)
  assert.match(p.recovery.output, /Cannot write cache/)
  p.recovery = null
  api.job = { ...failedRollback, id: shop }
  assert.equal(await p.reopen(curr.value, row), false)
  api.job = { ...failedRollback, resultCode: 'checks_failed' }
  assert.equal(await p.reopen(curr.value, row), false)
  assert.equal(p.recovery, null)
})

const settings = (more = {}) => ({ frequency: 'Weekly', time: '02:00', minute: 0, weekday: 'Sunday', retention: 30, enabled: true, ...more })
const kept = (more = {}) => ({ items: [], schedule: { settings: settings(), offsite: true, health: 'attention', healthText: 'The last backup is late.', next: 'Sun 2027-01-03 02:00:00 UTC', last: '2026-12-27T02:00:01Z' },
  scheduleStats: { lastBytes: 10, freeBytes: 900, count: 41, scheduled: 5, capacity: 4096 }, ...more })
const form = (more = {}) => ({ frequency: 'Hourly', time: '02:00', minute: 5, weekday: 'Sunday', retention: 7, destination: 'Local', status: 'Enabled', ...more })

test('a schedule shows what the server saved and sends only the fields of its frequency', async (t) => {
  const { c, curr, api, ops } = await openConsole(t, 'Backups')
  const m = ops.schedule
  assert.equal(m.loading, true)
  c.backupList.value = kept()
  curr.value = { ...curr.value }
  keepOps(curr.value)
  await nextTick()
  assert.deepEqual([m.loading, m.scope, m.state, m.note, m.last, m.locked], [false, 'shop.test', 'Needs attention', 'The last backup is late.', '2026-12-27 02:00 UTC', ''])
  assert.deepEqual({ ...m.saved }, { frequency: 'Weekly', time: '02:00', minute: 0, weekday: 'Sunday', retention: 30, destination: 'Off-site', status: 'Enabled' })
  api.plans['site-schedule'] = () => ({ requires: ['password'] })
  await m.save(form({ password: 'test' }))
  assert.deepEqual(api.sent[0], ['site-schedule', { schedule: { frequency: 'Hourly', minute: 5, retention: 7, enabled: true }, mode: 'local' }, shop])
  assert.deepEqual(api.sent[1].slice(0, 1).concat(api.sent[1][2], api.sent[1][1].password), ['reauth!', shop, 'test'])
  assert.equal(api.sent[2][0], 'site-schedule!')
  assert.equal(m.done, 'Schedule saved.')
  assert.deepEqual(scheduleChoice(form({ frequency: 'Weekly', destination: 'Off-site', status: 'Disabled', retention: 0 }), [{ id: 'offsite.json', name: 'Off-site' }]),
    { schedule: { frequency: 'Weekly', time: '02:00', weekday: 'Sunday', retention: 0, enabled: false }, mode: 'offsite' })
  assert.deepEqual(scheduleChoice(form({ frequency: 'Daily' })).schedule, { frequency: 'Daily', time: '02:00', retention: 7, enabled: true })
})
test('a refused schedule says why and keeps the page', async (t) => {
  const { api, ops } = await openConsole(t, 'Backups')
  for (const [status, code, text] of [[507, 'insufficient_storage', /Too little space/], [409, 'backup_list_full', /Too many backups/], [409, 'page_outdated', /Reload the page/], [503, 'unavailable', /Nothing was saved/]]) {
    api.refuse['site-schedule'] = new Failure(status, code)
    await ops.schedule.save(form())
    assert.match(ops.schedule.error, text, code)
    assert.equal(ops.schedule.busy, false)
  }
})
test('the schedule of the server asks for the password of the server, not of a site', async (t) => {
  const { s, c, api } = await openConsole(t, 'Backups')
  s.area = 'server'
  c.serverBackups.value = kept({ schedule: null, scheduleStats: null, scheduleUpgrade: 'keelstead inventory upgrade --to=35' })
  const m = s.schedule
  assert.deepEqual([m.scope, m.saved, m.stats, m.lockCommand], ['Full server', null, null, 'keelstead inventory upgrade --to=35'])
  assert.match(m.locked, /--to=35 on the server to use this here/)
  Object.assign(api.job, { environmentId: '', siteActive: false, domain: '' })
  api.plans['host-unschedule'] = () => ({ domain: 'SERVER', serverId: draft, requires: ['password'] })
  await m.save({ remove: true, password: 'test' })
  assert.deepEqual(api.sent.map((x) => [x[0], x[2]]), [['host-unschedule', ''], ['reauth!', draft], ['host-unschedule!', '']])
  assert.deepEqual(api.sent[0][1], {})
  assert.equal(m.done, 'Schedule removed.')
  assert.equal(c.refreshed, 1)
  s.login = true
  assert.equal(s.schedule, undefined)
})
test('a timer that cannot be read still says so and can be saved again', () => {
  const x = scheduleView(kept({ schedule: { settings: settings({ frequency: '', time: '' }), inconsistent: true, health: 'attention', healthText: 'They differ.', offsite: false } }))
  assert.deepEqual([x.saved, x.state, x.note], [null, 'Needs attention', 'They differ.'])
})

const state = 'e'.repeat(64)
const guard = (more = {}, saved = {}) => ({ state, saved: { basic: true, names: ['ann'], paths: ['/webhooks/'], cloudflare: false, filter: true, exceptions: [], ...saved }, passwordsSavedAt: {}, https: true, private: false, staging: false,
  rules: [{ type: 'IP address', match: '203.0.113.7', action: 'Deny' }, { type: 'Bot', match: 'GPTBot', action: 'Allow' }], domains: [{ name: 'shop.test', proxied: false, unknown: true }], bots: ['GPTBot'], ...more })
const visitor = (more = {}) => ({ basic: true, names: ['ann', 'bob'], paths: [], cloudflare: false, filter: true, exceptions: [], replace: [], passwords: [{ name: 'bob', password: 'visitor test words' }], password: 'test', ...more })

test('both protection screens come from one read, and a visitor password is sent once', async (t) => {
  const { api, ops } = await openConsole(t, 'Settings', { protection: guard() })
  await settled(() => !ops.traffic.loading)
  assert.deepEqual(api.reads.filter((x) => x === 'protection').length, 1)
  assert.deepEqual([ops.traffic.saved.names, ops.traffic.https, ops.traffic.domains[0].unknown, ops.trafficRules.rows.length, ops.trafficRules.loading], [['ann'], true, true, 2, false])
  api.plans['protection-save'] = () => ({ draftId: draft, requires: ['password'], loosens: ['x'] })
  await ops.traffic.save(visitor())
  assert.deepEqual(api.sent.map((x) => x[0]), ['protection-save', 'reauth!', 'protection-save!'])
  const [review, , send] = api.sent.map((x) => x[1])
  assert.deepEqual(review, { protection: { state, traffic: { basic: true, names: ['ann', 'bob'], paths: [], cloudflare: false, filter: true, exceptions: [] } }, passwords: [{ name: 'bob', password: 'visitor test words' }] })
  assert.equal(send.passwords, undefined)
  assert.equal(send.draftId, draft)
  assert.equal(ops.traffic.done, 'Traffic restrictions saved.')
  assert.equal(api.reads.filter((x) => x === 'protection').length, 2)
  // No answer: the same words are never sent again under the old request.
  api.sent.length = 0
  api.lose = 1
  await ops.traffic.save(visitor())
  assert.match(ops.traffic.error, /may have accepted/)
  await ops.traffic.save(visitor())
  assert.deepEqual(api.sent.map((x) => x[0]), ['protection-save', 'reauth!', 'protection-save!', 'protection-save', 'reauth!', 'protection-save!'])
})
test('one changed rule sends the whole list and nothing of the other screen', async (t) => {
  const { api, ops } = await openConsole(t, 'Settings', { protection: guard() })
  await settled(() => !ops.trafficRules.loading)
  const m = ops.trafficRules
  api.plans['protection-save'] = () => ({ draftId: draft })
  await m.save({ type: 'Network', match: '10.0.0.0/8', action: 'Deny' })
  await m.save({ ...m.rows[0], match: '203.0.113.8', password: 'test' })
  await m.remove({ ...m.rows[1], password: 'test' })
  assert.deepEqual(api.sent.filter((x) => x[0] === 'protection-save').map((x) => x[1].protection.rules.map((r) => r.match)),
    [['203.0.113.7', 'GPTBot', '10.0.0.0/8'], ['203.0.113.8', 'GPTBot'], ['203.0.113.7']])
  assert(api.sent.every((x) => !x[1].protection?.traffic && !x[1].passwords))
  assert.equal(m.done, 'Rule removed.')
  // The server knows more reasons than the form.
  api.plans['protection-save'] = () => ({ draftId: draft, requires: ['password'], loosens: ['Allow added: 10.0.0.1'] })
  await m.save({ type: 'IP address', match: '10.0.0.1', action: 'Deny' })
  assert.deepEqual([[...m.asks], m.error], [['Allow added: 10.0.0.1'], 'This change needs the operator password. Try again.'])
  for (const [code, text] of [['password_missing', /needs a password/], ['https_required', /Force HTTPS/], ['draft_expired', /expired/]]) {
    api.refuse['protection-save'] = new Failure(409, code)
    await m.save({ type: 'Bot', match: 'x', action: 'Deny' })
    assert.match(m.error, text)
  }
})
test('changed Cloudflare networks are used only as they were shown', async (t) => {
  const { s, c, api } = await openConsole(t, 'Overview')
  let changed = true, added = ['192.0.2.0/24']
  const site = globalThis.fetch
  globalThis.fetch = async (url) => String(url) === '/api/v1/server/cloudflare' ? Response.json({ changed, added, removed: [], networks: [], sites: [] }) : site(url)
  Object.assign(s, { area: 'server', page: 'Security' })
  await settled(() => s.cloudflare.changed)
  Object.assign(api.job, { environmentId: '', siteActive: false, domain: '' })
  api.plans['cloudflare-accept'] = () => ({ domain: 'SERVER', serverId: draft, requires: ['password'], addedNetworks: ['198.51.100.0/24'] })
  await s.cloudflare.apply({ password: 'test' })
  assert.match(s.cloudflare.error, /changed this in the meantime/)
  assert.equal(api.sent.length, 1)
  api.plans['cloudflare-accept'] = () => ({ domain: 'SERVER', serverId: draft, requires: ['password'], addedNetworks: added })
  changed = false
  s.cloudflare.changed = true
  s.cloudflare.added = added
  await s.cloudflare.apply({ password: 'test' })
  assert.deepEqual([s.cloudflare.changed, s.cloudflare.done], [false, 'Cloudflare networks updated.'])
  assert.equal(api.sent.at(-2)[2], draft)
})

const cached = (more = {}, saved = {}) => ({ state, saved: { engine: 'Application', lifetime: '1 week', excluded: [], command: { text: 'php artisan cache:clear', limit: 5 }, ...saved }, container: true, staging: false, approved: true, jobId: cronId, run: null, ...more })
test('the cache policy is saved whole, and a purge is followed until it ends', async (t) => {
  const { api, ops } = await openConsole(t, 'Settings', { cache: cached() })
  const m = ops.cache
  await settled(() => !m.loading)
  await m.save({ engine: 'Disabled', lifetime: '1 day', excluded: ['/a/'], command: m.saved.command })
  assert.deepEqual(api.sent[0][1], { cache: { state, engine: 'Disabled', lifetime: '1 day', excluded: ['/a/'] } })
  assert.equal(m.done, 'Cache policy saved.')
  api.plans['cache/purge'] = () => ({ id: draft, state: 'running' })
  api.answers.cache = cached({ run: { id: draft, state: 'failed', exitCode: 2, output: 'no', reason: '' } })
  await m.purge()
  assert.deepEqual([m.output, m.error, m.done, m.busy], ['no', 'Failed. Exit status 2.', '', false])
  api.plans['cache/purge'] = () => ({ id: draft, state: 'ok', output: 'cleared' })
  await m.purge()
  assert.deepEqual([m.output, m.error, m.done], ['cleared', '', 'Cache purged.'])
  api.plans['cache/purge'] = () => ({ id: draft, state: 'skipped', reason: 'overlap' })
  await m.purge()
  assert.equal(m.error, 'Skipped. The previous run was still going.')
  // After a lost answer the same key goes again, so the command runs once.
  const keys = []
  api.plans['cache/purge'] = (_, key) => { keys.push(key); if (keys.length === 1) throw new Failure(); return { id: draft, state: 'ok' } }
  await m.purge()
  assert.match(m.error, /may have accepted/)
  await m.purge()
  assert.equal(keys[0], keys[1])
})

const logRow = (n, more = {}) => ({ time: '2026-12-29T10:00:0' + n + '.5Z', source: 'access', status: '200', text: 'row ' + n, ...more })
const found = (rows, more = {}) => ({ status: 'ok', rows, nextCursor: '', sources: { application: 3, access: 14, errors: 0, caddy: 30, worker: 0, cron: 7 }, ...more })
test('logs go on until there are enough lines, and older ones come first', async (t) => {
  const seen = []
  const { s, c, api, ops } = await openConsole(t, 'Overview')
  Object.assign(s, { log: 'All', day: 'Yesterday', search: '', limit: '5' })
  // The search waits for the end of the typing.
  await wait(450)
  const pages = [found([logRow(4), logRow(5)], { nextCursor: 'a' }), found([], { nextCursor: 'b', sources: undefined }), found([logRow(1), logRow(2), logRow(3)], { nextCursor: 'c', sources: undefined }), found([logRow(0)], { sources: undefined })]
  api.plans['logs/search'] = (body) => { seen.push(body); return pages.shift() }
  s.page = 'Logs'
  await settled(() => s.logOlder)
  const m = ops.logs
  assert.deepEqual(seen.map((x) => x.cursor), ['', 'a', 'b'])
  assert.deepEqual([seen[0].source, seen[0].day, seen[0].lines], ['all', new Date(Date.now() - 86400000).toISOString().slice(0, 10), 5])
  assert.deepEqual(m.read().map((r) => r[3]), ['row 1', 'row 2', 'row 3', 'row 4', 'row 5'])
  assert.deepEqual(m.read()[0].slice(0, 3), ['2026-12-29 10:00:01', 'Access', '200'])
  assert.deepEqual([m.sources.Access, m.sources['Error logs'], m.sources.Worker, m.sources.All], [14, 0, 1, 30])
  api.plans['logs/search'] = (body) => { seen.push(body); return found([logRow(0)], { sources: undefined }) }
  consoleOps.olderLogs()
  await settled(() => m.read().length === 6)
  assert.equal(seen.at(-1).cursor, 'c')
  assert.equal(m.read()[0][3], 'row 0')
  assert.equal(s.logOlder, false)
})
test('a static site asks only for its visits, whatever was chosen before', async (t) => {
  const seen = []
  const { s, api, ops } = await openConsole(t, 'Overview', {}, { type: 2, container: false })
  Object.assign(s, { log: 'Application', day: 'Today', search: '', limit: '100' })
  await wait(450)
  api.plans['logs/search'] = (body) => { seen.push(body.source); return found([], { status: 'off' }) }
  s.page = 'Logs'
  await settled(() => ops.logs.off)
  assert.deepEqual([seen, ops.logs.off], [['access'], 'Access'])
})
test('a log source that is off or not there says why, and a refusal is a sentence', async (t) => {
  const { s, api, ops } = await openConsole(t, 'Overview')
  Object.assign(s, { log: 'Access', day: 'Today', search: '', limit: '100' })
  // The search waits for the end of the typing.
  await wait(450)
  api.plans['logs/search'] = () => found([], { status: 'off' })
  s.page = 'Logs'
  await settled(() => ops.logs.off === 'Access')
  api.plans['logs/search'] = () => found([], { status: 'no_workers' })
  s.log = 'Worker'
  await settled(() => s.logNote === 'This site has no workers.')
  api.plans['logs/search'] = () => { throw new Failure(409, 'logs_slow') }
  s.log = 'All'
  await settled(() => ops.logs.readError)
  assert.equal(ops.logs.readError, 'This took too long. Choose one source.')
})
test('an export is saved only when every byte arrived', async (t) => {
  const { s, api, ops } = await openConsole(t, 'Overview')
  Object.assign(s, { log: 'Access', day: 'Today', search: '', limit: '100' })
  // The search waits for the end of the typing.
  await wait(450)
  const saved = []
  globalThis.document.createElement = () => ({ click() { saved.push(this.download) } })
  const bytes = (text) => Buffer.from(text).toString('base64')
  const piece = (offset, text, end, total = 6) => ({ exportId: draft, state: 'ready', offset, total, data: bytes(text), end })
  let pages
  api.plans['logs/export'] = () => ({ exportId: draft, state: 'preparing' })
  api.plans['logs/export/page'] = ({ offset }) => { const x = pages.shift(); if (x instanceof Failure) throw x; assert.equal(x.offset, offset); return x }
  const m = ops.logs, ask = { source: 'Error logs', day: 0, search: 'a', format: 'JSON' }
  pages = [piece(0, 'abc', false), piece(3, 'def', true)]
  await m.start(ask)
  assert.deepEqual([m.done, m.error, m.busy, saved.length], ['Logs exported.', '', false, 1])
  assert.match(saved[0], /^shop\.test-errors-\d{4}-\d\d-\d\d\.json$/)
  assert.deepEqual(api.sent[0][1], { source: 'errors', day: new Date().toISOString().slice(0, 10), search: 'a', format: 'json' })
  // The end came too early.
  pages = [piece(0, 'abc', true)]
  await m.start(ask)
  assert.deepEqual([m.done, m.error, saved.length], ['', 'Not complete. No file was saved.', 1])
  pages = [new Failure(413, 'export_too_large')]
  await m.start(ask)
  assert.equal(m.error, 'Choose one day or a search.')
  assert(api.sent.some((x) => x[0] === 'logs/export/stop'))
  assert.equal(saved.length, 1)
  // Leaving the page ends it here and on the server.
  api.plans['logs/export/page'] = () => ({ exportId: draft, state: 'preparing' })
  const stops = () => api.sent.filter((x) => x[0] === 'logs/export/stop').length, before = stops()
  void m.start(ask)
  await settled(() => api.sent.at(-1)[0] === 'logs/export/page')
  s.page = 'Backups'
  await settled(() => stops() > before)
  assert.deepEqual([m.busy, m.error], [false, 'Not complete. No file was saved.'])
})

test('a part that the role cannot read is not asked for and does not wait', async (t) => {
  const { allRights, setRights } = await vite.ssrLoadModule('/src/rights.ts')
  t.after(() => setRights(null))
  const pages = { Settings: ['cache', 'traffic', 'trafficRules'], Domains: ['routing'], 'Workers & Cron': ['cron'], 'Files & SSH': ['sftp'] }
  for (const [page, parts] of Object.entries(pages)) {
    setRights(allRights.slice(0, 1))
    const { api, ops, s } = await openConsole(t, page)
    assert.deepEqual([api.reads, parts.filter((p) => ops[p].loading)], [[], []], page)
    s.login = true
    await nextTick()
    setRights(allRights)
    assert((await openConsole(t, page)).api.reads.length, page + ' reads nothing at all')
  }
})
