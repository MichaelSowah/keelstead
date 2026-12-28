// What sites from files share, run as the console runs it. Only the API is a
// stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { setFlagsFromString } from 'node:v8'
import { runInNewContext } from 'node:vm'
import { createServer } from 'vite'
import { nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { siteProjects } = await vite.ssrLoadModule('/src/live/projects.js')
const { accessRows } = await vite.ssrLoadModule('/src/files.ts')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [server, draft, job, team, host] = [1, 2, 3, 4, 5].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const at = '2026-12-28T10:00:00Z'
const saved = () => [{ id: team, kind: 'github', name: 'Team', token: true, lastCheck: 'ok', savedAt: at, checkedAt: at, sites: ['shop.test'] },
  { id: host, kind: 'composer', name: 'cdn.example.com', token: false, lastCheck: 'none', savedAt: at, sites: [] }]
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
function openConsole(t, { on = true, items = saved(), upgrade } = {}) {
  const api = { sent: [], keys: [], lose: 0, items, upgrade, result: ['succeeded', 'complete'], refuse: {}, asks: ['password', ...(on ? ['code'] : [])] }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    if (path === 'server/access' && api.refuse.list) return new Response(JSON.stringify({ code: 'unavailable' }), { status: 503, headers: { 'Content-Type': 'application/json' } })
    const body = path === 'server/access' ? { items: api.items, upgrade: api.upgrade } : { id: job, operation: api.operation, state: api.result[0], resultCode: api.result[1],
      waitCode: 'none', environmentId: '', siteActive: false, domain: '', revision: 0, scope: 'server' }
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'server', page: 'Settings', tab: 'General', access: { enabled: on } })
  const c = {
    now: ref(Date.now()), failures: [], lookupFailure(e) { c.failures.push(e.status) },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action + (key ? '' : '/preview'), JSON.stringify(body)])
      if (api.refuse[action]) throw api.refuse[action]
      if (action === 'reauth') return
      if (key) api.keys.push(key)
      if (key && api.lose-- > 0) throw new Failure()
      if (!key) return { action, domain: 'SERVER', serverId: server, revision: 0, publish: false, planDigest: 'd'.repeat(64), requires: api.asks, ...(action !== 'access-remove' && { draftId: draft }) }
      api.operation = action
      return { jobId: job }
    }
  }
  siteProjects({ s, c })
  t.after(async () => { s.login = true; await nextTick() })
  return { s, c, api, p: s.projects }
}
const form = { token: 'secret-token', password: 'long password', code: '123456' }

test('the list shows owners and hosts, and never a sign that it has a token', async (t) => {
  const { s, p } = openConsole(t)
  s.tab = 'Integrations'
  await until(() => p.github.length, 'the list was not read')
  assert.deepEqual(p.github, [{ id: team, owner: 'Team', username: '', onlyHost: false, createdAt: at, lastCheck: at, sites: ['shop.test'] }])
  assert.deepEqual([p.composer[0].host, p.composer[0].onlyHost, p.composer[0].lastCheck], ['cdn.example.com', true, ''])
  assert(p.secret('team') && !p.secret('other'))
  s.access.enabled = false
  assert(!p.secret('team'))
  for (const wrong of [{ sites: 'x' }, { savedAt: '' }, { kind: 'other' }, { id: 'x' }]) assert.throws(() => accessRows({ items: [{ ...saved()[0], ...wrong }] }), Failure)
  s.login = true
  assert.deepEqual([p.github, p.composer], [[], []])
})

test('an old inventory and a failed read say so', async (t) => {
  const { p, c, api } = openConsole(t, { items: [], upgrade: 'keelstead inventory upgrade --to=33' })
  await p.load()
  assert.match(p.locked, /Run keelstead inventory upgrade --to=33/)
  assert.equal(p.lockCommand, 'keelstead inventory upgrade --to=33')
  await p.open('github')
  assert.equal(p.dialog.locked, p.locked)
  api.refuse.list = true
  await p.load()
  assert.match(p.error, /^Could not read the access secrets\./)
  assert.deepEqual(c.failures, [503])
})

test('a token is reviewed, confirmed and sent once', async (t) => {
  const { p, api } = openConsole(t, { items: [] })
  await p.open('github', 'team')
  assert.deepEqual([p.dialog.action, p.dialog.name], ['add', 'team'])
  await Promise.all([p.submit('github', 'add', { owner: 'team', ...form }), p.submit('github', 'add', { owner: 'team', ...form })])
  assert.equal(p.dialog.done, 'Access saved.')
  assert.deepEqual(api.sent.map(([path]) => path), ['access-add/preview', 'reauth', 'access-add'])
  assert.deepEqual(api.sent.map(([, body]) => body.includes('secret-token')), [true, false, false])
  assert.deepEqual(JSON.parse(api.sent[2][1]), { kind: 'github', name: 'team', draftId: draft, expectedRevision: 0, planDigest: 'd'.repeat(64) })
})

test('a check that names a known owner replaces its token', async (t) => {
  const { p, api } = openConsole(t)
  await p.open('github', 'team')
  assert.deepEqual([p.dialog.action, p.dialog.row.id], ['replace', team])
  await p.submit('github', 'replace', { id: team, owner: 'Team', ...form })
  assert.deepEqual(JSON.parse(api.sent[0][1]), { credentialId: team, token: 'secret-token' })
})

test('a host can stand alone, or have a user name and a token', async (t) => {
  const { p, api } = openConsole(t, { items: [] })
  await p.open('composer', 'cdn.example.com', true)
  assert(p.dialog.onlyHost)
  await p.submit('composer', 'add', { host: 'cdn.example.com', onlyHost: true, username: 'left', token: 'left', password: 'x', code: '123456' })
  assert.deepEqual(JSON.parse(api.sent[0][1]), { kind: 'composer', name: 'cdn.example.com' })
  api.sent = []
  await p.open('composer')
  await p.submit('composer', 'add', { host: 'repo.example.com', username: 'robot', ...form })
  assert.deepEqual(JSON.parse(api.sent[0][1]), { kind: 'composer', name: 'repo.example.com', username: 'robot', token: 'secret-token' })
})

test('removing asks for the password alone while two-factor login is off', async (t) => {
  const { p, api } = openConsole(t, { on: false })
  await p.load()
  await p.open('github', '', false, 'remove', p.github[0])
  await p.submit('github', 'remove', { id: team, password: 'long password' })
  assert.equal(p.dialog.done, 'Access removed.')
  assert.deepEqual(JSON.parse(api.sent[0][1]), { credentialId: team })
  assert.deepEqual(JSON.parse(api.sent[1][1]), { environmentId: server, operation: 'access-remove', planDigest: 'd'.repeat(64), password: 'long password' })
})

test('every refusal has its words and keeps the window open', async (t) => {
  const { p, api } = openConsole(t, { items: [] })
  await p.open('github')
  const ask = async () => { await p.submit('github', 'add', { owner: 'team', ...form }); return p.dialog.error }
  for (const [e, want] of [[new Failure(400, 'invalid', 0, '', 'name'), /owner/], [new Failure(400, 'invalid', 0, '', 'token'), /token/], [new Failure(400, 'invalid'), /fields/],
    [new Failure(409, 'access_exists'), /^name_taken$/], [new Failure(409, 'two_factor_required'), /^Turn on two-factor login first\.$/], [new Failure(404, 'not_found'), /no longer exists/]]) {
    api.refuse['access-add'] = e
    assert.match(await ask(), want)
  }
  api.refuse = { reauth: new Failure(403, 'reauth_denied') }
  assert.equal(await ask(), 'login')
  api.refuse = {}
  for (const [code, want] of [['pending_approval', /^pending_approval$/], ['token_refused', /^token_refused$/], ['access_exists', /^name_taken$/], ['github_unreachable', /GitHub/], ['draft_expired', /expired/], ['some_new_code', /does not know the reason/]]) {
    api.result = ['failed', code]
    assert.match(await ask(), want)
    assert(!p.dialog.busy && !p.dialog.done)
  }
})

test('a closed window sends nothing more', async (t) => {
  const { p, api } = openConsole(t, { items: [] })
  await p.open('github')
  const asked = p.submit('github', 'add', { owner: 'team', ...form })
  p.dialog = null
  await asked
  assert.deepEqual(api.sent.map(([path]) => path), ['access-add/preview'])
})

test('a lost answer is asked again with the same key', async (t) => {
  const { p, api } = openConsole(t, { items: [] })
  await p.open('github')
  api.lose = 3
  await p.submit('github', 'add', { owner: 'team', ...form })
  assert.match(p.dialog.error, /may have accepted/)
  // So does the same form sent again.
  await p.submit('github', 'add', { owner: 'team', ...form })
  assert.equal(p.dialog.done, 'Access saved.')
  assert.deepEqual([api.keys.length, new Set(api.keys).size], [4, 1])
  assert.equal(api.sent.filter(([path]) => path.endsWith('/preview')).length, 1)
})

test('a request that gave up keeps no password, code or token', async (t) => {
  setFlagsFromString('--expose_gc')
  const collect = runInNewContext('gc')
  for (const lost of ['answer', 'review', 'answer without a password']) {
    const { p, api, s } = openConsole(t, { items: [] })
    await p.open('github')
    if (lost === 'answer') api.lose = 3
    if (lost === 'review') api.refuse['access-add'] = new Failure()
    if (lost.endsWith('password')) Object.assign(api, { lose: 3, asks: [] })
    // Objects in place of the words, because only an object can be watched.
    const held = Object.fromEntries(['token', 'password', 'code'].map((k) => [k, new WeakRef({ toJSON: () => k })]))
    await p.submit('github', 'add', { owner: 'team', token: held.token.deref(), password: held.password.deref(), code: held.code.deref() })
    assert(p.dialog.error)
    for (let i = 0; i < 5; i++) { await new Promise((done) => setTimeout(done, 5)); collect() }
    assert.deepEqual(Object.keys(held).filter((k) => held[k].deref()), [], lost)
    s.login = true
    await nextTick()
  }
})

test('of two windows only the last one opens', async (t) => {
  const { p } = openConsole(t)
  const first = p.open('github', 'team')
  await p.open('composer')
  await first
  assert.equal(p.dialog.kind, 'composer')
})

test('the source of a site is saved by its own form', (t) => {
  const { p } = openConsole(t)
  const sent = []
  p.source({ ops: { source: { save: (x) => sent.push(x) } } }, { source: 'files' })
  assert.deepEqual(sent, [{ source: 'files' }])
})
