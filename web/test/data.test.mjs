// Variables and databases, run as the console runs them. Only the API and the
// page around them are stand-ins.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const kept = new Map()
globalThis.sessionStorage = { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v), removeItem: (k) => kept.delete(k) }
globalThis.document = { hidden: false }
const { siteData } = await vite.ssrLoadModule('/src/live/data.js')
const { pendingSettings, forgetSetting } = await vite.ssrLoadModule('/src/live/runtime.ts')
const { Failure, auditEvents } = await vite.ssrLoadModule('/src/api.ts')
const { auditAction, jobResult } = await vite.ssrLoadModule('/src/presentation.ts')
const { readSettings } = await vite.ssrLoadModule('/src/console.ts')
const { variablesFrom } = await vite.ssrLoadModule('/src/live/records.js')

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const [shop, blog, first, draft] = [1, 2, 3, 4].map(uuid)
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const database = (name, more) => ({ name, connectionDatabase: name, engine: 'postgresql-16', main: true, owner: name + '_owner',
  variables: ['DB_DATABASE'], users: [{ name: name + '_owner', permission: 'owner', system: true, status: 'ready' },
    { name: name + '_app', permission: 'application', system: true, status: 'ready' }], status: 'ready', applied: false, sizeBytes: 0, access: 'verified', ...more })

function openConsole(t) {
  forgetSetting()
  const site = reactive({ id: shop, name: 'shop.test', rev: 7, container: true, staging: false, privateRecovery: false, stopped: false,
    detailLoaded: true, db: [database('shop')], vars: [], settings: {}, stored: { pending: false } })
  const server = { jobs: {}, sent: [], previews: [], reauth: [], cancelled: [], databases: [database('shop')], requires: null, refuse: null, lose: 0,
    state: 'succeeded', result: 'complete', more: {}, password: 'once-only', mysql: { available: true, version: '8.0.44' } }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const body = path.startsWith('jobs/') ? server.jobs[path.split('/')[1]]
      : path === 'server/services' ? { services: ['caddy', 'postgresql', 'docker', 'agent', 'api', 'network'].map((name) => ({ name, version: '', memoryBytes: null, state: name === 'network' ? 'active' : 'running' })), runtimes: [], databaseEngines: [
        { name: 'postgresql', engine: 'postgresql-16', version: '16', available: true }, { name: 'mysql', engine: 'mysql-8.0', version: '', ...server.mysql }] }
      : path.endsWith('/databases') ? { items: server.databases } : null
    return new Response(JSON.stringify(body || { code: 'not_found' }), { status: body ? 200 : 404, headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'site', sid: shop, page: 'Settings', update: { results: {}, recent: { site: '', items: [] } } })
  t.after(async () => { s.login = true; await nextTick() })
  const needed = ['env-set', 'env-unset', 'database-user-add', 'database-user-password', 'database-export']
  const made = {}
  const c = {
    services: ref(), refreshed: 0, parts: [], ended: [],
    async exportPart(job, number, signal) {
      this.parts.push([job, number])
      if (server.part) return server.part(number, signal)
      return { data: new Blob(['part ' + number + ';']), total: 14 }
    },
    async exportEnd(job, whole) { this.ended.push([job, whole]); if (server.end) await server.end() }, lookupFailure() {}, async refresh() { this.refreshed++ },
    async applicationRequest(action, id, signal, body, key) {
      if (action === 'reauth') { server.reauth.push({ ...body, key }); if (body.password === 'wrong') throw new Failure(403, 'reauth_denied'); return }
      if (action === 'env-set/cancel') { server.cancelled.push(body.draftId); return { ok: true } }
      if (action === 'env-set/lookup') { if (made[key]) return { jobId: made[key] }; throw new Failure(404, 'not_found') }
      if (!key) {
        server.previews.push([action, body])
        if (server.refuse) throw server.refuse
        return { action, domain: 'shop.test', revision: 7, publish: false, requires: needed.includes(action) ? ['password'] : [], planDigest: 'd'.repeat(64),
          ...(action === 'env-set' && { draftId: draft }), ...(action === 'database-create' && { database: body.name, databaseOwner: body.owner }),
          ...(action.startsWith('database-user') && { database: body.database, databaseUser: body.name, permission: body.permission }),
          ...(action === 'database-app-password' && { database: body.database, databaseUser: 'shop_app' }),
          ...(action === 'database-export' && { database: body.database }) }
      }
      server.sent.push({ action, body, key })
      const again = made[key]
      made[key] ||= first
      server.jobs[first] = { id: first, operation: action, state: server.state, resultCode: server.result, waitCode: 'none', environmentId: shop,
        siteActive: true, domain: 'shop.test', revision: 7, scope: 'site', ...server.more }
      if (server.lose-- > 0) throw new Failure()
      return { jobId: first, ...(!again && /user-(add|password)$/.test(action) && { password: server.password }) }
    }
  }
  const acts = []
  const curr = { get value() { return s.sid === shop ? site : undefined } }
  const data = siteData({ s, c, curr, act: (...x) => acts.push(x) })
  return { s, c, server, site, data, acts, flow: s.flow }
}
const plain = { name: 'MAIL_HOST', kind: 'setting', mode: 'add', value: 'smtp.example.test' }

test('a variable is reviewed, confirmed and sent once without its value', async (t) => {
  const x = openConsole(t)
  x.flow.password = 'right'
  assert.equal(await x.flow.saveVariable(x.site, null, { ...plain, restart: true }), undefined)
  assert.deepEqual(x.server.previews, [['env-set', { ...plain, restart: true }]])
  const [sent] = x.server.sent
  assert.deepEqual(sent.body, { name: 'MAIL_HOST', kind: 'setting', mode: 'add', restart: true, draftId: draft, expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.deepEqual(x.server.reauth, [{ environmentId: shop, operation: 'env-set', planDigest: 'd'.repeat(64), password: 'right', key: sent.key }])
  assert.equal(x.flow.password, '')
  await until(() => x.c.refreshed, 'the page is not read again')
  assert.equal(x.flow.changes[shop].text, 'Saved MAIL_HOST.')
  assert.deepEqual(pendingSettings(shop), [])
  assert.doesNotMatch(JSON.stringify(x.flow) + JSON.stringify([...kept]), /smtp\.example|right/)
})

test('removing a variable sends its name only', async (t) => {
  const x = openConsole(t)
  x.flow.password = 'right'
  assert.equal(await x.flow.saveVariable(x.site, { name: 'MAIL_HOST' }, { name: 'MAIL_HOST' }), undefined)
  assert.deepEqual(x.server.previews, [['env-unset', { name: 'MAIL_HOST' }]])
  assert.deepEqual(x.server.sent[0].body, { name: 'MAIL_HOST', expectedRevision: 7, planDigest: 'd'.repeat(64) })
  await until(() => x.c.refreshed, 'not followed')
  assert.equal(x.flow.changes[shop].text, 'Removed MAIL_HOST.')
})

test('a wrong password keeps the form and drops the unused value', async (t) => {
  const x = openConsole(t)
  x.flow.password = 'wrong'
  assert.match((await x.flow.saveVariable(x.site, null, plain)).error, /Password incorrect/)
  assert.deepEqual(x.server.sent, [])
  assert.deepEqual(x.server.cancelled, [draft])
  assert.equal(x.flow.changes[shop], undefined)
})

test('a missing password is asked for and nothing is sent', async (t) => {
  const x = openConsole(t)
  assert.match((await x.flow.saveVariable(x.site, null, plain)).error, /operator password/)
  assert.deepEqual([x.server.reauth, x.server.sent, x.server.cancelled], [[], [], [draft]])
})

test('a lost answer is repeated as the same request', async (t) => {
  const x = openConsole(t)
  x.server.lose = 1
  x.flow.password = 'right'
  assert.match((await x.flow.saveVariable(x.site, null, plain)).error, /may have accepted/)
  assert.equal(x.flow.retry, true)
  assert.equal(pendingSettings(shop).length, 1)
  assert.deepEqual(x.server.cancelled, [])
  assert.equal(await x.flow.saveVariable(x.site, null, plain), undefined)
  assert.equal(x.server.previews.length, 1)
  assert.equal(x.server.reauth.length, 1)
  assert.equal(x.server.sent[0].key, x.server.sent[1].key)
  assert.equal(x.flow.retry, false)
  assert.deepEqual(pendingSettings(shop), [])
})

test('another value after a lost answer is a new request', async (t) => {
  const x = openConsole(t)
  x.server.lose = 1
  x.flow.password = 'right'
  await x.flow.saveVariable(x.site, null, plain)
  x.flow.password = 'right'
  await x.flow.saveVariable(x.site, null, { ...plain, value: 'other.example.test' })
  assert.equal(x.server.previews.length, 2)
  assert.notEqual(x.server.sent[0].key, x.server.sent[1].key)
  // The first may still have been accepted, so its reminder stays.
  assert.deepEqual(pendingSettings(shop).map((p) => p.key), [x.server.sent[0].key])
})

test('an unanswered change is found again by its request', async (t) => {
  const x = openConsole(t)
  x.server.lose = 1
  x.flow.password = 'right'
  await x.flow.saveVariable(x.site, null, plain)
  x.flow.closeVariable()
  const [{ key }] = pendingSettings(shop)
  assert.equal(await x.flow.findSetting(x.site, key), true)
  await until(() => x.c.refreshed, 'the job is not followed')
  assert.equal(x.flow.changes[shop].text, 'Variable saved.')
  assert.deepEqual(pendingSettings(shop), [])
  assert.equal(await x.flow.findSetting(x.site, uuid(9)), false)
})

test('a change held by a deployment blocks a second one', async (t) => {
  const x = openConsole(t)
  Object.assign(x.server, { state: 'waiting', result: 'pending', more: { waitCode: 'deployment' } })
  x.flow.password = 'right'
  await x.flow.saveVariable(x.site, null, plain)
  await until(() => x.flow.changes[shop]?.waiting, 'the wait is not shown')
  assert.equal(x.flow.changeWaiting(x.site), true)
  Object.assign(x.server.jobs[first], { state: 'succeeded', resultCode: 'complete', waitCode: 'none' })
  await until(() => x.c.refreshed, 'not followed to its end')
  assert.equal(x.flow.changeWaiting(x.site), false)
})

test('a reload finds a running variable change', async (t) => {
  const x = openConsole(t)
  x.server.jobs[first] = { id: first, operation: 'env-set', state: 'running', resultCode: 'pending', waitCode: 'none', environmentId: shop, siteActive: true, domain: 'shop.test', scope: 'site' }
  x.s.update.recent = { site: shop, items: [x.server.jobs[first]] }
  await until(() => x.flow.changes[shop]?.kind === 'working', 'not found')
  Object.assign(x.server.jobs[first], { state: 'succeeded', resultCode: 'complete' })
  await until(() => x.c.refreshed, 'not followed')
  assert.equal(x.flow.changes[shop].text, 'Variable saved.')
})

test('a deployment in progress is known from the site’s jobs', (t) => {
  const x = openConsole(t)
  assert.equal(x.flow.deploying(x.site), false)
  x.s.update.recent = { site: shop, items: [{ id: first, operation: 'update', state: 'running' }] }
  assert.equal(x.flow.deploying(x.site), true)
  x.s.update.recent = { site: shop, items: [{ id: first, operation: 'backup', state: 'running' }, { id: draft, operation: 'update', state: 'succeeded' }] }
  assert.equal(x.flow.deploying(x.site), false)
})

test('Restart now uses the site’s own restart', (t) => {
  const x = openConsole(t)
  x.flow.changes[shop] = { kind: 'done', text: 'Saved MAIL_HOST.' }
  x.flow.restart(x.site)
  assert.deepEqual(x.acts, [[x.site, 'restart']])
  assert.equal(x.flow.changes[shop], undefined)
})

test('a new database is reviewed, followed and shown', async (t) => {
  const x = openConsole(t)
  x.data.newDB(x.site)
  const { model } = { model: x.flow.database }
  assert.deepEqual([model.action, model.sample, model.connection, model.requires], ['database-create', false, null, []])
  await until(() => model.mysql?.available, 'the engines are not read')
  x.server.databases = [database('shop'), database('stats', { main: false, engine: 'mysql-8.0' })]
  const said = []
  const result = await model.submit({ name: 'stats', engine: 'mysql', owner: 'stats_owner' }, (text) => said.push(text))
  assert.deepEqual(x.server.previews, [['database-create', { name: 'stats', engine: 'mysql', owner: 'stats_owner' }]])
  assert.deepEqual(x.server.reauth, [])
  assert.equal(result.message, 'Database created')
  assert.equal(result.created.name, 'stats')
  assert.deepEqual(result.created.users.map((u) => u.name), ['stats_owner', 'stats_app'])
  assert.ok(x.c.refreshed)
})

test('a refused name is shown at its field', async (t) => {
  const x = openConsole(t)
  x.data.newDB(x.site)
  x.server.refuse = new Failure(409, 'name_taken', 0, '', 'owner')
  const result = await x.flow.database.submit({ name: 'stats', engine: 'postgresql', owner: 'shop_owner' }, () => {})
  assert.match(result.error, /already used/)
  assert.equal(result.field, 'owner')
})

test('a new user’s password is returned once and never kept', async (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-user-add', x.site, x.site.db[0])
  assert.deepEqual(x.flow.database.requires, ['password'])
  x.flow.password = 'right'
  const input = { database: 'shop', name: 'reports', permission: 'read' }
  const result = await x.flow.database.submit(input, () => {})
  assert.deepEqual([result.message, result.password], ['User added', 'once-only'])
  assert.deepEqual(x.server.sent[0].body, { ...input, expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.doesNotMatch(JSON.stringify(x.flow) + JSON.stringify([...kept]), /once-only|right/)
})

test('a password whose answer was lost is not invented', async (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-user-password', x.site, x.site.db[0], x.site.db[0].users[0])
  x.server.lose = 1
  x.flow.password = 'right'
  const input = { database: 'shop', name: 'shop_owner' }
  assert.match((await x.flow.database.submit(input, () => {})).error, /may have accepted/)
  const result = await x.flow.database.submit(input, () => {})
  assert.deepEqual([result.message, result.password], ['Password changed', undefined])
  assert.equal(x.server.sent[0].key, x.server.sent[1].key)
})

test('a new password survives a job that cannot be read', async (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-user-add', x.site, x.site.db[0])
  x.flow.password = 'right'
  Object.assign(x.server, { state: 'review', result: 'unknown' })
  const result = await x.flow.database.submit({ database: 'shop', name: 'reports', permission: 'read' }, () => {})
  assert.equal(result.message, 'Result not confirmed')
  assert.match(result.detail, /Activity/)
  assert.equal(result.password, 'once-only')
})

test('a failed database change shows why and gives no password', async (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-user-add', x.site, x.site.db[0])
  x.flow.password = 'right'
  Object.assign(x.server, { state: 'failed', result: 'user_incomplete' })
  const result = await x.flow.database.submit({ database: 'shop', name: 'reports', permission: 'read' }, () => {})
  assert.match(result.error, /did not finish/)
  assert.equal(result.password, undefined)
  assert.ok(x.c.refreshed)
})

test('the application password needs no operator password and sends no name', async (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-app-password', x.site, x.site.db[0], x.site.db[0].users[1])
  assert.deepEqual(x.flow.database.requires, [])
  const result = await x.flow.database.submit({ database: 'shop' }, () => {})
  assert.equal(result.message, 'Application password changed')
  assert.deepEqual(x.server.previews[0][1], { database: 'shop' })
})

test('an unfinished change is offered as a continuation', (t) => {
  const x = openConsole(t)
  x.data.dbAction('database-create', x.site, { ...x.site.db[0], status: 'incomplete' })
  assert.equal(x.flow.database.continuing, true)
  x.data.dbAction('database-user-add', x.site, x.site.db[0], { name: 'reports', permission: 'read', status: 'incomplete', pendingAction: 'adding' })
  assert.equal(x.flow.database.continuing, true)
  x.data.dbAction('database-user-remove', x.site, x.site.db[0], { name: 'reports', permission: 'read', status: 'ready' })
  assert.equal(x.flow.database.continuing, false)
})

test('controls without a server action say why', (t) => {
  const x = openConsole(t)
  assert.equal(x.data.dbBlocked(x.site, 'database-import'), 'Not connected yet')
  assert.equal(x.data.dbBlocked(x.site, 'database-export'), '')
  assert.match(x.data.dbBlocked({ ...x.site, staging: true }, 'database-export'), /production/)
  assert.equal(x.data.dbBlocked(x.site, 'database-user-add'), '')
  assert.equal(x.data.dbBlocked(x.site, 'details'), '')
  assert.match(x.data.dbBlocked({ ...x.site, staging: true }, 'database-user-add'), /production/)
  assert.equal(x.data.dbBlocked({ ...x.site, staging: true }, 'inspect'), '')
  assert.match(x.data.dbBlocked({ ...x.site, stopped: true }, 'database-app-password'), /Start the site/)
  assert.equal(x.data.variableBlocked(x.site), '')
  assert.equal(x.data.variableBlocked({ ...x.site, staging: true }), '')
  assert.match(x.data.variableBlocked({ ...x.site, container: false }), /Not available/)
  assert.match(x.data.variableBlocked({ ...x.site, privateRecovery: true }), /Not available/)
  assert.match(x.data.dbBlocked({ ...x.site, rev: 0 }, 'database-app-password'), /Deploy the site/)
})

function downloads() {
  const saved = []
  globalThis.document.createElement = () => ({ click() { saved.push([this.download, this.href]) } })
  URL.createObjectURL = (file) => file
  URL.revokeObjectURL = () => {}
  return saved
}
function exporting(t) {
  const x = openConsole(t)
  x.saved = downloads()
  x.data.dbAction('database-export', x.site, x.site.db[0])
  x.flow.password = 'right'
  return x
}

test('an export is confirmed, prepared, downloaded and deleted on the server', async (t) => {
  const x = exporting(t)
  assert.deepEqual(x.flow.database.requires, ['password'])
  const said = []
  const result = await x.flow.database.submit({ database: 'shop' }, (...step) => said.push(step))
  assert.deepEqual(x.server.sent[0].body, { database: 'shop', expectedRevision: 7, planDigest: 'd'.repeat(64) })
  assert.deepEqual(x.c.parts, [[first, 0], [first, 1]])
  assert.equal(x.saved.length, 1)
  const [name, file] = x.saved[0]
  assert.match(name, /^shop-\d{4}-\d\d-\d\d\.sql\.gz$/)
  assert.equal(await file.text(), 'part 0;part 1;')
  assert.deepEqual([result.message, result.detail], ['Download started', name + ' · Export again if you need another copy.'])
  assert.deepEqual(x.c.ended, [[first, true]])
  assert.deepEqual(said.at(-1).slice(1), [14, 14])
  const [row] = x.flow.transfers
  assert.deepEqual([row.siteId, row.name, row.running, row.message, row.detail], [shop, 'shop', false, 'Download started', result.detail])
  assert.doesNotMatch(JSON.stringify(x.flow) + JSON.stringify([...kept]), /right|part 0/)
})

test('an export goes on after its window is closed, one at a time', async (t) => {
  const x = exporting(t)
  let more
  const held = new Promise((done) => { more = done })
  x.server.part = async () => { await held; return { data: new Blob(['whole']), total: 5 } }
  const { submit } = x.flow.database
  const running = submit({ database: 'shop' }, () => {})
  await until(() => x.c.parts.length, 'not asked for')
  x.flow.closeDatabase()
  assert.equal(x.flow.transfers[0].running, true)
  assert.match((await submit({ database: 'shop' }, () => {})).error, /already running/)
  more()
  assert.equal((await running).message, 'Download started')
  assert.equal(x.flow.transfers.length, 1)
  assert.equal(x.saved.length, 1)
})

test('an export that failed or ended saves no file and says why', async (t) => {
  for (const [part, words] of [[new Failure(404, 'not_found'), /no longer has this copy/], [new Failure(409, ''), /No file was saved/]]) {
    const x = exporting(t)
    x.server.part = async () => { throw part }
    const result = await x.flow.database.submit({ database: 'shop' }, () => {})
    assert.match(result.error, words)
    assert.deepEqual([x.saved.length, x.c.ended, x.flow.transfers[0].warning], [0, [[first, false]], true])
  }
  for (const [state, code, words] of [['failed', 'export_failed', /could not copy/], ['cancelled', 'cancelled', /stopped/]]) {
    const x = exporting(t)
    Object.assign(x.server, { state, result: code })
    assert.match((await x.flow.database.submit({ database: 'shop' }, () => {})).error, words)
    assert.deepEqual([x.saved.length, x.c.parts], [0, []])
  }
  const x = exporting(t)
  x.server.refuse = new Failure(409, 'transfer_busy')
  assert.match((await x.flow.database.submit({ database: 'shop' }, () => {})).error, /Another export/)
})

test('the server hears of the whole file even when the first message is lost', async (t) => {
  const x = exporting(t)
  let lost = 2
  x.server.end = async () => { if (lost-- > 0) throw new Failure() }
  assert.equal((await x.flow.database.submit({ database: 'shop' }, () => {})).message, 'Download started')
  await until(() => x.c.ended.length === 3, 'not repeated')
  await new Promise((done) => setTimeout(done, 50))
  assert.deepEqual(x.c.ended, Array(3).fill([first, true]))
  // A refusal is final.
  const y = exporting(t)
  y.server.end = async () => { throw new Failure(404, 'not_found') }
  await y.flow.database.submit({ database: 'shop' }, () => {})
  await new Promise((done) => setTimeout(done, 1200))
  assert.equal(y.c.ended.length, 1)
})

test('an export that cannot leave the server names what holds it', async (t) => {
  for (const [code, detail, words] of [
    ['export_own_name', 'procedure totals', /^The procedure totals names this database/],
    ['export_built_name', 'procedure totals', /^The procedure totals .*DATABASE\(\)/],
    ['export_same_name', 'view seen', /^The view seen .*same name/],
    ['export_needs_account', 'policy mine on public.facts (shop_app)', /^The policy mine on public\.facts \(shop_app\) .*account/]]) {
    const x = exporting(t)
    Object.assign(x.server, { state: 'failed', result: code, more: { resultDetail: detail } })
    const { error } = await x.flow.database.submit({ database: 'shop' }, () => {})
    assert.match(error, words)
    assert.match(error, /Nothing was copied/)
    assert.match(jobResult('failed', code, 'database-export'), /^Something in this database /)
  }
})

test('every event that the server records has words', async () => {
  const { readFile } = await import('node:fs/promises')
  const go = await readFile(new URL('../../internal/management/reads.go', import.meta.url), 'utf8')
  const [, list] = go.match(/var AuditEvents = map\[string\]bool\{([^}]*)\}/)
  const events = [...list.matchAll(/"([a-z0-9.-]+)": true/g)].map(([, e]) => e)
  assert(events.length > 100)
  for (const event of events) {
    assert(auditEvents.includes(event), event + ' is not accepted')
    const words = auditAction({ event, outcome: 'success', count: 1 })
    assert.match(words || '', /^[A-Z]/, event + ' has no words')
    assert.doesNotMatch(words, /undefined/, event)
  }
  assert.equal(auditAction({ event: 'database-export.download-started', outcome: 'success' }), 'Database download started')
  assert.equal(auditAction({ event: 'database-export.download-completed', outcome: 'success' }), 'Database download completed')
})

test('signing out stops a download and forgets it', async (t) => {
  const x = exporting(t)
  x.server.part = (n, signal) => new Promise((_, stop) => signal.addEventListener('abort', () => stop(signal.reason)))
  const running = x.flow.database.submit({ database: 'shop' }, () => {})
  await until(() => x.c.parts.length, 'not asked for')
  x.s.login = true
  await nextTick()
  await running
  assert.deepEqual([x.saved.length, x.flow.transfers.length], [0, 0])
})

test('Connect leads to the socket of the engine with the real database name', (t) => {
  const x = openConsole(t)
  const command = (port, socket) => 'ssh -N -L 127.0.0.1:' + port + ':/run/' + socket + ' operator@server.example'
  for (const [engine, port, socket] of [['postgresql-16', 15432, 'postgresql/.s.PGSQL.5432'], ['mysql-8.0', 13306, 'mysqld/mysqld.sock']]) {
    x.data.dbAction('details', x.site, database('shop', { engine, connectionDatabase: 'ks_12ab' }))
    assert.deepEqual(x.flow.database.connection,
      { database: 'ks_12ab', host: '127.0.0.1', port, command: command(port, socket) })
  }
  x.data.dbAction('database-user-add', x.site, x.site.db[0])
  assert.equal(x.flow.database.connection, null)
})

test('MySQL is offered as the server reports it', async (t) => {
  const x = openConsole(t)
  assert.equal(x.flow.mysql, null)
  x.server.mysql = { available: false, reason: 'not_installed', command: 'keelstead database install mysql' }
  x.data.newDB(x.site)
  await until(() => x.flow.mysql, 'not read')
  assert.deepEqual({ ...x.flow.mysql }, { available: false, reason: 'Not installed', command: 'keelstead database install mysql' })
  assert.equal(x.flow.mysqlMissing, true)
  x.server.mysql = { available: false, reason: 'stopped' }
  x.data.newDB(x.site)
  await until(() => x.flow.mysql.reason === 'Stopped', 'not read again')
  assert.equal(x.flow.mysqlMissing, false)
})

test('signing out clears forms, passwords and results', async (t) => {
  const x = openConsole(t)
  x.data.editVariable(x.site, null)
  x.data.newDB(x.site)
  Object.assign(x.flow, { password: 'right' })
  x.flow.changes[shop] = { kind: 'done', text: 'Saved MAIL_HOST.' }
  x.s.login = true
  await nextTick()
  assert.deepEqual([x.flow.variable, x.flow.database, x.flow.password, { ...x.flow.changes }], [null, null, '', {}])
})

const many = (count, config = 3) => (page, size) => {
  const names = Array.from({ length: count }, (_, i) => 'NAME_' + String(i).padStart(3, '0'))
  return { port: 8080, healthPath: '/up', memoryMiB: 512, liveMemoryMiB: null, uploads: false, spa: false, pending: false,
    folder: { ready: true, active: '', base: '', files: null }, savedConfig: config, activeConfig: 3, total: count,
    variables: names.slice((page - 1) * size, page * size).map((name) => ({ name, secret: true, value: null, hidden: false, pending: false })) }
}
function settingsServer(answer) {
  const asked = []
  globalThis.fetch = async (url) => {
    const query = new URL(url, 'http://x').searchParams
    asked.push(+query.get('page'))
    return new Response(JSON.stringify(answer(+query.get('page'), +query.get('size'), asked.length)), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  return asked
}

test('every variable of a site is read, not only the first page', async () => {
  const asked = settingsServer(many(230))
  const x = await readSettings(shop, new AbortController().signal)
  assert.deepEqual([x.variables.length, new Set(x.variables.map((v) => v.name)).size, asked], [230, 230, [1, 2, 3]])
})

test('pages of two different saved settings are never mixed', async () => {
  const asked = settingsServer((page, size, count) => many(120, count < 2 ? 3 : 4)(page, size))
  const x = await readSettings(shop, new AbortController().signal)
  assert.deepEqual([x.savedConfig, x.variables.length, asked], [4, 120, [1, 2, 1, 2]])
  settingsServer((page, size, count) => many(120, count)(page, size))
  await assert.rejects(readSettings(shop, new AbortController().signal))
})

test('names Keelstead keeps itself are marked', () => {
  const x = { managed: ['APP_ENV'], variables: ['APP_ENV', 'DATABASE_URL', 'DB_HOST', 'PGHOST'].map((name) => ({ name, secret: true, value: null, hidden: false, pending: false })) }
  assert.deepEqual(variablesFrom(x).filter((v) => v.managed).map((v) => v.name), ['APP_ENV', 'PGHOST'])
})
