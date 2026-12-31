// Files of a site as the console sends and checks them. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { createServer } from 'vite'
import { reactive } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { preparation } = await vite.ssrLoadModule('/src/live/files.js')
const { checkError, checkResult, codeLabel, codeView, nodeImages, phpImages, pythonImages, rootCommand, siteFiles, validCheck, validCode, validRefusal } = await vite.ssrLoadModule('/src/files.ts')
const { Failure, filePath, refusalDetails } = await vite.ssrLoadModule('/src/api.ts')
const { fileRefusal, startWarning } = await vite.ssrLoadModule('/dashboard/project.js')
const { fileMessages } = await vite.ssrLoadModule('/src/fileMessages.ts')
globalThis.document = { hidden: false }
const store = new Map()
globalThis.sessionStorage = new Proxy({ getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)), removeItem: (k) => store.delete(k) },
  { ownKeys: () => [...store.keys()], getOwnPropertyDescriptor: () => ({ enumerable: true, configurable: true }) })
const { forgetChecks, leftCheck } = await vite.ssrLoadModule('/src/live/leftChecks.ts')
const { fillAgain, harmless, siteDraft } = await vite.ssrLoadModule('/dashboard/siteDraft.js')

const uuid = (n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12)
const until = async (check, what) => {
  for (let i = 0; i < 400; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
const commit = { id: 'a'.repeat(40), shortId: 'aaaaaaa', message: 'Fix the cart\n\nMore', author: 'Sam', at: '2026-12-28T10:00:00Z', url: 'https://github.com/team/shop/commit/a', online: false }
const steps = (...states) => ['get', 'unpack', 'packages'].map((id, i) => ({ id, state: states[i] || 'waiting' }))
const answer = (state, more) => ({ id: uuid(5), source: 'files', state, steps: steps('done', 'running'), startedAt: '', expiresAt: '2026-12-29T10:00:00Z', phpVersion: '8.5',
  files: 0, bytes: 0, migrations: [], notices: [], writableFolders: [], ...more })
const ready = (more) => answer('ready', { steps: steps('done', 'done', 'skipped'), files: 12, bytes: 3000, fileName: 'shop.zip', packages: { state: 'sent', count: 2 }, migrations: ['001.php'],
  notices: [{ code: 'left_out', items: ['.git', '.env'], total: 700 }, { code: 'variables_missing', items: ['MAIL_HOST', 'APP_KEY'], total: 2 }, { code: 'malware_unchecked', items: [], total: 0 }],
  detected: { preset: 'laravel', rootFolder: 'public', writableFolders: [{ path: 'storage', kind: 'kept', leaveOut: ['logs'] }], fileCommands: [{ text: 'php artisan package:discover', words: [], limit: 5 }], migration: null, healthPath: '/up' }, ...more })

// A server with the rules for pieces. fail can refuse or lose one request.
function files(form = {}, more = () => ({})) {
  const piece = 100, server = { sent: [], got: Buffer.alloc(0), checks: [], reads: 0, done: false, gone: false, fail: null }
  const up = () => ({ id: uuid(4), name: 'shop.zip', size: server.size, sent: server.got.length, state: server.done ? 'done' : 'sending', pieceSize: piece, next: Math.ceil(server.got.length / piece), expiresAt: '2026-12-29T10:00:00Z' })
  const reply = (body, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    server.reads++
    if (path.startsWith('files/uploads/')) return server.gone ? reply({ code: 'not_found' }, 404) : reply(up())
    const next = server.checks.length > 1 ? server.checks.shift() : server.checks[0]
    return next instanceof Response ? next : reply(next)
  }
  const locked = []
  const c = {
    lookupFailure: (e) => locked.push(e),
    async filesRequest(action, id, signal, body, n) {
      server.sent.push({ action, id, n, body })
      const wrong = await server.fail?.(action, n)
      if (wrong) throw wrong
      signal.throwIfAborted()
      if (action === 'upload') { Object.assign(server, { size: body.size, got: Buffer.alloc(0), done: false, gone: false }); return up() }
      if (action === 'piece') {
        if (n * piece > server.got.length) throw new Failure(409, 'piece_order')
        if (n * piece === server.got.length) server.got = Buffer.concat([server.got, Buffer.from(await body.arrayBuffer())])
        return server.change ? server.change(action, up()) : up()
      }
      if (action === 'finish') {
        if (body.sha256 !== createHash('sha256').update(server.got).digest('hex')) throw new Failure(409, 'wrong_sum')
        server.done = true
        return up()
      }
      if (action === 'stop') return answer('stopped')
      if (action === 'check') return server.checks.shift()
    }
  }
  const f = reactive({ source: 'files', file: '', version: '8.5', vars: [{ name: 'APP_KEY' }], ...form })
  const m = preparation(c, f, { known: () => f.vars.map((v) => v.name), secret: (owner) => owner === 'known', ...more(f) })
  return { server, f, m, locked, actions: () => server.sent.map((x) => x.action) }
}
const zip = (size = 450) => new File([Buffer.from(Array.from({ length: size }, (_, i) => i % 251))], 'shop.zip')

test('a ZIP goes to the server in pieces and is compared as a whole', async () => {
  const x = files()
  await x.m.send(zip())
  assert.deepEqual(x.actions(), ['upload', 'piece', 'piece', 'piece', 'piece', 'piece', 'finish'])
  assert.deepEqual([x.m.upload.state, x.m.upload.sent, x.f.file], ['done', 450, 'shop.zip'])
  assert.equal(x.server.got.length, 450)
})
test('a busy server gets the same piece again, and a lost answer is no problem', async () => {
  const x = files()
  let times = 0
  x.server.fail = (action, n) => action === 'piece' && n === 1 && times++ === 0 && new Failure(429, 'busy', 1)
  await x.m.send(zip(250))
  assert.deepEqual(x.server.sent.filter((q) => q.action === 'piece').map((q) => q.n), [0, 1, 1, 2])
  assert.equal(x.m.upload.state, 'done')
})
test('an answer that does not fit the ZIP or brings nothing forward ends the upload', async () => {
  for (const wrong of [(up) => ({ ...up, size: 9 }), (up) => ({ ...up, pieceSize: 0 }), (up) => ({ ...up, id: uuid(9) }), (up) => ({ ...up, next: 0, sent: 0 }), () => null]) {
    const x = files()
    x.server.change = (action, up) => action === 'piece' ? wrong(up) : up
    await x.m.send(zip())
    assert.deepEqual([x.m.upload.state, x.actions().filter((a) => a === 'piece').length], ['lost', 1])
  }
})
test('a piece that comes too early goes back to where the server is', async () => {
  const x = files()
  let lost = 0
  // The server loses what it had, once.
  x.server.fail = (action, n) => { if (action === 'piece' && n === 3 && !lost++) x.server.got = x.server.got.subarray(0, 100) }
  await x.m.send(zip())
  assert.deepEqual(x.server.sent.filter((q) => q.action === 'piece').map((q) => q.n), [0, 1, 2, 3, 1, 2, 3, 4])
  assert.equal(x.m.upload.state, 'done')
})
test('after a lost connection the upload goes on where the server stopped', async () => {
  const x = files()
  x.server.fail = (action, n) => action === 'piece' && n === 2 && new TypeError('fetch failed')
  await x.m.send(zip())
  assert.deepEqual([x.m.upload.state, x.m.upload.error, x.m.upload.sent], ['lost', '', 200])
  x.server.fail = null
  x.server.sent.length = 0
  await x.m.send()
  assert.deepEqual(x.server.sent.map((q) => [q.action, q.n]), [['piece', 2], ['piece', 3], ['piece', 4], ['finish', undefined]])
  assert.equal(x.m.upload.state, 'done')
})
test('an upload that the server dropped begins again, and refusals say why', async () => {
  const x = files()
  x.server.fail = (action, n) => action === 'piece' && n === 2 && new TypeError('fetch failed')
  await x.m.send(zip())
  x.server.fail = null
  x.server.gone = true
  await x.m.send()
  assert.match(x.m.upload.error, /no longer has this ZIP/)
  assert.equal(x.m.upload.state, 'lost')
  await x.m.send()
  assert.equal(x.m.upload.state, 'done')
  x.server.fail = (action) => action === 'upload' && new Failure(507, 'disk_full', 0, '', '', refusalDetails({ limit: 1048576, found: 2097152 }))
  await x.m.send(zip())
  assert.match(x.m.upload.error, /Free disk space.*1 MiB.*2 MiB/)
  x.server.fail = (action) => action === 'upload' && new Failure(409, 'some_new_code')
  await x.m.send()
  assert.equal(x.m.upload.error, 'The upload stopped. Try again.')
})
test('a piece that needs too long says that the connection is slow', async (t) => {
  const x = files()
  let now = Date.now()
  t.mock.method(Date, 'now', () => now)
  x.server.fail = (action, n) => { if (action === 'piece' && n === 1) { now += 38000; return new DOMException('late', 'TimeoutError') } }
  await x.m.send(zip())
  assert.match(x.m.upload.error, /too slow/)
  assert.equal(x.m.upload.state, 'lost')
})
test('another file or a closed form removes the ZIP from the server', async () => {
  const x = files()
  await x.m.send(zip())
  await x.m.send(zip(120))
  assert.equal(x.actions().filter((a) => a === 'cancel').length, 1)
  x.m.close()
  assert.equal(x.actions().filter((a) => a === 'cancel').length, 2)
  assert.deepEqual([x.m.upload, x.f.file], [null, ''])
})

test('a check runs on the server and fills the form', async () => {
  const x = files()
  await x.m.send(zip())
  x.server.checks = [answer('running'), answer('running', { steps: steps('done', 'done', 'running') }), ready()]
  const begun = x.m.check()
  await until(() => x.m.step === 1 && x.m.busy, 'no progress')
  await until(() => x.m.step === 2, 'no second step')
  await begun
  assert.deepEqual(x.server.sent.find((q) => q.action === 'check').body, { source: 'files', uploadId: uuid(4), phpVersion: '8.5' })
  const r = x.m.result
  assert.deepEqual([r.id, r.count, r.file, r.vendor, r.packages, r.totals.left_out], [uuid(5), 12, 'shop.zip', true, null, 700])
  assert.deepEqual(r.notices.variables_missing, ['MAIL_HOST'], 'the form has the other one')
  x.f.vars.push({ name: 'MAIL_HOST' })
  assert.deepEqual(r.notices.variables_missing, [])
  assert.deepEqual(r.suggestions.preset, 'Laravel')
  assert.deepEqual(r.suggestions.folders, [{ path: 'storage', kind: 'kept', leaveOut: ['logs'], bytes: 0, used: true }])
  x.m.reset()
  assert(x.m.result, 'the same form keeps its check')
  x.f.version = '8.6'
  x.m.reset()
  assert.equal(x.m.result, null)
})
test('a served folder without index.php is named, and only when the server knows it', () => {
  const zipped = 'No index.php in the served folder. The site may not start. Check Public folder and your ZIP.'
  const cloned = 'No index.php in the served folder. The site may not start. Check Project folder and Public folder.'
  const says = (startFolders, root, source = 'files') => startWarning(checkResult(ready({ startFolders })), { source, root })
  const some = { folders: ['public', 'shop/public'], levels: 8 }
  assert.equal(says(some, '.'), zipped)
  assert.equal(says(some, '.', 'git'), cloned)
  // The form can change after the check. The answer has every folder.
  for (const root of ['public', 'shop/public']) assert.equal(says(some, root), '', root)
  for (const root of ['Public', 'shop', 'web/public']) assert.equal(says(some, root), zipped, root)
  assert.equal(says({ folders: [], levels: 8 }, 'public', 'git'), cloned)
  assert.equal(says({ folders: ['.'], levels: 8 }, '.'), '')
  // The list ends above this folder.
  assert.equal(says({ folders: ['.', 'web'], levels: 1 }, 'plugins/one'), '')
  assert.equal(says({ folders: ['.', 'web'], levels: 1 }, 'plugins'), zipped)
  assert.equal(says({ folders: ['web'], levels: 0 }, '.'), zipped)
  // The server refuses these names, with its own words.
  for (const root of ['', '/public', 'public/', '../x', 'my shop', undefined]) assert.equal(says({ folders: [], levels: 8 }, root), '', root)
  // An older server says nothing, and nothing else may break the check.
  for (const x of [undefined, null, {}, [], 'public', { folders: 'public', levels: 8 }, { folders: [1], levels: 8 }, { folders: [] }, { folders: [], levels: -1 }]) {
    assert(validCheck(ready({ startFolders: x })))
    assert.equal(says(x, '.'), '', JSON.stringify(x))
  }
  assert.equal(startWarning(null, { source: 'files', root: '.' }), '')
  // An existing site has no such fields on its page.
  assert.equal(startWarning(checkResult(ready({ startFolders: some })), { source: 'files' }), '')
})
// The form of Add site, which this tab remembers.
const newSite = (form) => files({ ...siteDraft(''), source: 'files', type: 0, choice: 'PHP', version: '8.5', folders: [], ...form }, (f) => ({ slot: 'new', kept: () => harmless(f) }))
const back = (x) => {
  const y = newSite()
  fillAgain(y.f, leftCheck('new').form)
  y.server.checks = x.server.checks
  return y
}
test('a check that runs or is ready is found again with the form, but without its secrets', async () => {
  const x = newSite({ domain: 'shop.example.com', preset: 'Laravel', keyMode: 'existing', keyValue: 'base64:never', vars: [{ name: 'MAIL_TOKEN', value: 'hidden' }], wpEmail: 'me@example.com',
    folders: [{ path: 'storage', kind: 'kept', leaveOut: ['logs'], bytes: 0, used: true }], customFolders: true, commandSet: { fileCommands: [], migration: { text: '', limit: 15 }, commands: [{ text: 'php a', limit: 5 }] } })
  await x.m.send(zip())
  x.server.checks = [answer('running'), answer('running')]
  void x.m.check()
  await until(() => x.m.busy && x.m.id, 'the check did not begin')
  x.f.port = 8123
  x.m.close()
  x.f.port = 1
  assert(!x.actions().some((a) => ['cancel', 'stop'].includes(a)))
  assert.doesNotMatch([...store.values()].join(), /never|hidden|password/)
  // It ended while nobody looked.
  const y = back(x)
  assert.deepEqual([y.f.domain, y.f.preset, y.f.port, y.f.file, y.f.keyValue, y.f.vars], ['shop.example.com', 'Laravel', 8123, 'shop.zip', '', [{ name: 'MAIL_TOKEN', value: '' }]])
  assert.deepEqual([y.f.folders[0].leaveOut, y.f.customFolders, y.f.commandSet.commands], [['logs'], true, [{ text: 'php a', limit: 5 }]])
  y.server.checks = [ready()]
  const work = y.m.resume()
  assert.equal(y.m.busy, true)
  await work
  assert.deepEqual([y.m.result.id, y.m.upload.state, y.m.upload.sent, y.actions()], [uuid(5), 'done', 450, []])
  y.m.close()
  assert.equal(leftCheck('new').check, uuid(5))
  assert.deepEqual(y.actions(), [])
  // The end of the session forgets it.
  forgetChecks()
  assert.equal(store.size, 0)
})
test('a cancelled, failed or used check is not found again', async () => {
  const begin = async (state) => {
    const x = newSite()
    await x.m.send(zip())
    x.server.checks = [state]
    await x.m.check()
    return x
  }
  const cancelled = await begin(ready())
  assert(leftCheck('new'))
  cancelled.m.cancelUpload()
  assert.equal(leftCheck('new'), null)
  const used = await begin(ready())
  used.m.discard()
  assert.deepEqual([leftCheck('new'), used.actions().at(-1)], [null, 'cancel'])
  const failed = await begin(answer('failed', { refusal: { code: 'lock_missing' } }))
  assert.equal(leftCheck('new'), null)
  // Nothing keeps its ZIP on the server.
  failed.m.close()
  assert.equal(failed.actions().at(-1), 'cancel')
  const other = await begin(ready())
  other.f.version = '8.6'
  other.m.reset()
  assert.equal(leftCheck('new'), null)
})
test('an answer about another check is not shown', async () => {
  const x = newSite()
  await x.m.send(zip())
  x.server.checks = [ready()]
  await x.m.check()
  x.m.close()
  const y = back(x)
  y.server.checks = [{ ...ready(), id: uuid(7) }]
  await y.m.resume()
  assert.deepEqual([y.m.result, y.m.error.code, leftCheck('new').check], [null, 'connection', uuid(5)])
  forgetChecks()
})
test('a check or ZIP that is gone says so once', async () => {
  const gone = () => new Response('{"code":"not_found"}', { status: 404, headers: { 'Content-Type': 'application/json' } })
  const leave = async () => {
    const x = newSite()
    await x.m.send(zip())
    x.server.checks = [ready()]
    await x.m.check()
    x.m.close()
    return x
  }
  const one = back(await leave())
  one.server.checks = [gone()]
  one.server.size = 450
  await one.m.resume()
  assert.match(fileRefusal(one.m.error), /^This check is no longer on the server\. Check the files again\.$/)
  assert.deepEqual([one.m.upload.state, leftCheck('new')], ['done', null])
  const both = back(await leave())
  both.server.checks = [gone()]
  both.server.gone = true
  await both.m.resume()
  assert.match(fileRefusal(both.m.error), /no longer has this ZIP\. Choose it again/)
  assert.deepEqual([both.m.upload, both.f.file], [null, ''])
  both.m.reset() // The page says that the file changed.
  assert(both.m.error)
  // The same if only the ZIP was removed.
  const x = newSite()
  await x.m.send(zip())
  x.server.fail = (action) => action === 'check' && new Failure(404, 'not_found')
  await x.m.check()
  assert.match(fileRefusal(x.m.error), /Choose it again/)
})
test('Check again finds a check that could not be read', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const x = newSite({ source: 'git', repository: 'team/shop' })
  const lost = () => new Response('', { status: 502 })
  x.server.checks = [answer('running', { source: 'git', repository: 'team/shop' }), lost(), lost(), lost(), lost(), lost(), ready({ source: 'git', fileName: undefined, commit })]
  const work = x.m.check()
  for (let i = 0; i < 60 && x.m.busy; i++) { await new Promise(setImmediate); t.mock.timers.tick(4000); await new Promise(setImmediate) }
  await work
  assert.match(fileRefusal(x.m.error), /continues on the server/)
  assert.equal(leftCheck('new').check, uuid(5))
  await x.m.check()
  assert.equal(x.m.result.id, uuid(5))
  assert.deepEqual(x.actions(), ['check'])
})
test('GitHub gets the clean name, folder and the folders that were changed by hand', async () => {
  const x = files({ source: 'git', repository: 'https://github.com/team/shop.git', branch: 'main', projectFolder: '/api/', customFolders: true, folders: [{ path: 'storage/', kind: 'kept', leaveOut: ['logs'], bytes: 0 }, { path: 'cache', kind: 'version', leaveOut: [] }] })
  x.server.checks = [ready({ source: 'git', commit })]
  await x.m.check()
  assert.deepEqual(x.server.sent[0].body, { source: 'git', repository: 'team/shop', branch: 'main', projectFolder: 'api', phpVersion: '8.5',
    writableFolders: [{ path: 'storage', kind: 'kept', leaveOut: ['logs'] }, { path: 'cache', kind: 'version' }] })
  assert.equal(x.m.result.commit.message, 'Fix the cart')
})
test('a ZIP is checked without the folder that was typed for a repository', async () => {
  const x = files({ source: 'git', repository: 'team/shop', projectFolder: '/api/' })
  x.f.source = 'files'
  await x.m.send(zip())
  x.server.checks = [ready()]
  await x.m.check()
  assert.deepEqual(x.server.sent.find((q) => q.action === 'check').body, { source: 'files', uploadId: uuid(4), phpVersion: '8.5' })
})
test('a repository that GitHub does not show asks for a token only if there is none', async () => {
  for (const [repository, missing] of [['team/shop', true], ['known/shop', false]]) {
    const x = files({ source: 'git', repository })
    x.server.checks = [answer('failed', { source: 'git', refusal: { code: 'not_found' } })]
    await x.m.check()
    assert.equal(x.m.privateMissing, missing)
    assert.equal(x.m.error.owner, repository.split('/')[0])
  }
})
test('Stop ends the check, and a changed form stops the one that goes on', async () => {
  const x = files({ source: 'git', repository: 'team/shop' })
  x.server.checks = [answer('running')]
  const first = x.m.check()
  await until(() => x.m.busy && x.server.sent.length, 'not begun')
  await new Promise((done) => setTimeout(done, 20))
  await x.m.stop()
  await first
  assert.deepEqual([x.m.stopped, x.m.busy, x.m.result], [true, false, null])
  x.server.checks = [answer('running'), answer('running')]
  const second = x.m.check()
  await new Promise((done) => setTimeout(done, 20))
  x.f.version = '8.4'
  x.m.reset()
  await second
  assert.equal(x.actions().filter((a) => a === 'stop').length, 2)
  assert.deepEqual([x.m.busy, x.m.error], [false, null])
})
test('a check that the server lost, and one that nobody can read, end with a sentence', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const run = async (...next) => {
    const x = files({ file: 'shop.zip' })
    x.m.upload = { id: uuid(4), state: 'done', sent: 1, size: 1, error: '' }
    x.server.checks = [answer('running'), ...next]
    const work = x.m.check()
    for (let i = 0; i < 60 && x.m.busy; i++) { await new Promise(setImmediate); t.mock.timers.tick(4000); await new Promise(setImmediate) }
    assert.equal(x.m.busy, false)
    await work
    return x
  }
  const gone = new Response('{"code":"not_found"}', { status: 404, headers: { 'Content-Type': 'application/json' } })
  assert.equal((await run(gone)).m.error.code, 'interrupted')
  // The answer about another check is no answer.
  for (const wrong of [{ ...ready(), id: uuid(6) }, { id: uuid(5) }]) {
    const x = await run(wrong)
    assert.equal(x.m.result, null)
    assert.match(fileRefusal(x.m.error), /Could not read this check/)
    assert.equal(x.server.reads, 5)
  }
})
test('files that changed after their check need another one', async () => {
  const x = files({ source: 'git', repository: 'team/shop' })
  x.server.checks = [ready({ changed: 'branch' })]
  await x.m.check()
  assert.deepEqual([x.m.result, x.m.error.code], [null, 'prepared_changed'])
  x.server.checks = [ready()]
  await x.m.check()
  x.m.expire('writable_missing')
  assert.equal(x.m.result, null)
  assert.match(fileRefusal(x.m.error), /not in the checked files/)
})

// Every code that internal/host can answer about files, each with its parts.
const codes = {
  php_unsupported: [{ needs: '8.3', available: ['8.5', '8.6'] }, /needs PHP 8\.3\. Available: 8\.5, 8\.6\./],
  extension_missing: [{ extension: 'imap' }, /PHP extension imap, which/],
  lock_missing: [{}, /composer\.lock is missing/],
  package_access: [{ host: 'repo.example.com' }, /^repo\.example\.com needs/],
  host_blocked: [{ host: 'cdn.example.com' }, /from cdn\.example\.com/],
  packages_failed: [{ reason: 'shop was not found in the package registry' }, /^The packages could not be installed\. · shop was not found/],
  package_needs_git: [{ package: 'acme/tool' }, /^acme\/tool can only/],
  package_harmful: [{ package: 'acme/x', version: '1.0.0', reason: 'Steals keys' }, /^acme\/x 1\.0\.0 is on the list of harmful packages of Packagist: Steals keys/],
  composer_failed: [{ package: 'symfony/runtime', reason: 'It needs a plugin.', output: 'x' }, /Composer stopped\. · symfony\/runtime · It needs a plugin\./],
  commit_not_on_branch: [{}, /^The branch main does not have this commit/],
  token_refused: [{}, /refused this token/], pending_approval: [{}, /has not approved/], not_found: [{}, /repository or the branch does not exist, or the repository is private and needs a token/],
  rate_limited: [{ until: '2026-12-28T14:20:00Z' }, /14:20 UTC/], github_unreachable: [{}, /did not answer/],
  helper_missing: [{ command: 'systemctl enable --now keelstead-archive.socket' }, /Run this once as root/],
  network_policy: [{ command: 'keelstead network protect --apply' }, /Run this once as root/],
  too_large: [{ reason: 'files', limit: 50000, found: 60000 }, /Number of files · 50,000 · Needed 60,000/],
  disk_full: [{ reason: 'disk', limit: 1048576, found: 2097152 }, /1 MiB.*2 MiB/],
  time_limit: [{ reason: 'seconds', limit: 600, found: 660 }, /600 s.*660 s/],
  archive_refused: [{ reason: 'unsafe_name', entry: '../x' }, /cannot be used\. · \.\.\/x · This name is not safe\./],
  writable_file: [{ entry: 'storage' }, /This path is a file.*storage/], writable_missing: [{}, /not in the checked files/], writable_many: [{}, /up to 8/],
  writable_address: [{}, /cannot protect/], writable_waiting: [{}, /waits to go online/],
  no_php_image: [{}, /no image/], no_repository: [{}, /no repository/], files_missing: [{}, /no longer kept/],
  check_running: [{}, /Another check/], check_limit: [{}, /Other checks/], upload_limit: [{}, /Two other ZIP/], check_gone: [{}, /no longer on the server/], upload_missing: [{}, /Choose it again/], busy: [{}, /busy/], interrupted: [{}, /stopped during/], not_ready: [{}, /not complete/]
}
test('every refusal has one understandable sentence with its parts', () => {
  for (const [code, [parts, wanted]] of Object.entries(codes)) assert.match(fileRefusal(checkError({ code, ...parts }, { repository: 'team/shop', branch: 'main' })), wanted, code)
  for (const reason of ['unreadable', 'encrypted', 'compression', 'unsafe_name', 'twice', 'capitals', 'special', 'link_outside', 'wrong_size', 'file_and_folder', 'no_files', 'project_folder', 'other_commit'])
    assert.match(fileRefusal(checkError({ code: 'archive_refused', reason })), /cannot be used\. · [A-Z].*\.$/, reason)
  for (const code of ['some_new_code', 'constructor']) assert.equal(fileRefusal(checkError({ code })), 'The file check failed. Try again.')
  assert.equal(fileRefusal(checkError({ code: 'archive_refused', reason: 'new_reason' })), 'This file cannot be used.')
  for (const [code, text] of Object.entries(fileMessages)) assert.match(text, /^([A-Z]|wordpress\.org).*\.$/, code)
})
test('names from a project stay text, and only known commands are shown', () => {
  const hidden = checkResult(ready({ migrations: ['a\u202egnp.php'], commit: { ...commit, message: '<b>x</b>\u0007' } }))
  assert.deepEqual([hidden.migrations[0], hidden.commit.message], ['a�gnp.php', '<b>x</b>�'])
  assert(rootCommand('keelstead inventory upgrade --to=33') && rootCommand('systemctl enable --now keelstead-archive.socket'))
  for (const bad of ['rm -rf /', 'keelstead x; rm', 'systemctl enable --now evil.service', 'keelstead x\nrm']) assert(!rootCommand(bad), bad)
  assert.equal(checkError({ code: 'helper_missing', command: 'curl x | sh' }).command, undefined)
  assert.equal(validRefusal({ code: 'busy' }), undefined)
  assert(validCheck(ready()))
  for (const bad of [{ id: 'x' }, { state: 'new' }, { files: -1 }, { notices: [{ code: 'x' }] }, { commit: { ...commit, id: '<b>' } }, { phpVersion: '7' }]) assert(!validCheck(ready(bad)), JSON.stringify(bad))
})
test('requests about files go only to paths the server has', () => {
  const id = uuid(1)
  assert.equal(filePath('upload', ''), 'files/uploads')
  assert.equal(filePath('piece', id, 3), 'files/uploads/' + id + '/pieces/3')
  assert.equal(filePath('check', ''), 'files/checks')
  assert.equal(filePath('check', id), 'environments/' + id + '/files/check')
  assert.equal(filePath('commits', id), 'environments/' + id + '/files/commits')
  for (const [action, target, piece] of [['piece', '', 0], ['piece', id, -1], ['stop', 'x'], ['commits', ''], ['upload', id], ['toString', id]]) assert.equal(filePath(action, target, piece), '', action)
})
test('Check for changes keeps the commit that somebody chose', async (t) => {
  const { updateFiles } = await vite.ssrLoadModule('/src/live/updateFiles.js')
  const row = (c) => ({ id: c.repeat(40), shortId: c.repeat(7), online: false, message: 'm', author: 'a', at: '2026-12-28T10:00:00Z', url: '' })
  let items = [row('b'), row('a')]
  const c = { filesRequest: async () => ({ repository: 'team/shop', items, checkedAt: '2026-12-28T10:00:00Z' }), lookupFailure() {} }
  const site = { id: '1'.repeat(8) + '-1111-4111-8111-' + '1'.repeat(12), project: { source: 'git', repository: 'team/shop', branch: '', projectFolder: '', version: '8.5' } }
  const open = async (release) => { const { m, form } = parts(updateFiles(c, site, { release, kept: () => ({}), secret: () => false })); await new Promise((done) => setTimeout(done, 5)); return { m, form } }
  const parts = (x) => ({ m: x, form: x.form })
  const { m, form } = await open()
  assert.equal(form.commit, items[0].id)
  // The newest one is only suggested, so a newer one takes its place.
  items = [row('c'), ...items]
  await m.refresh()
  assert.equal(form.commit, items[0].id)
  form.commit = row('a').id
  items = [row('d'), ...items]
  await m.refresh()
  assert.equal(form.commit, row('a').id)
  // One that is gone cannot stay chosen.
  items = items.slice(0, 2)
  await m.refresh()
  assert.equal(form.commit, row('d').id)
  // A version that is deployed again stands first, also after a look for changes.
  const again = await open({ commit: { id: 'e'.repeat(40), shortId: 'eeeeeee' }, title: 'Old', rev: 3 })
  assert.equal(again.form.commit, 'e'.repeat(40))
  again.form.commit = row('c').id
  await again.m.refresh()
  assert.equal(again.form.commit, row('c').id)
})

test('the edited files of a static site are checked at once, and a reload finds that check', async () => {
  const { updateFiles } = await vite.ssrLoadModule('/src/live/updateFiles.js')
  const { validCode, codeView, codeLabel } = await vite.ssrLoadModule('/src/files.ts')
  const asked = [], digest = 'a'.repeat(64)
  const done = { ...ready({ phpVersion: '', source: 'working', fileName: undefined, packages: undefined, migrations: [], notices: [{ code: 'replaces_newer', items: ['r4'], total: 1 }] }), publicFolders: [{ path: '.', htmlFiles: ['index.html'], spa: false, digest }] }
  const c = { filesRequest: async (action, id, signal, body) => { asked.push([action, body]); return done }, lookupFailure() {} }
  const site = { id: '1'.repeat(8) + '-1111-4111-8111-' + '1'.repeat(12), type: 2, staticConfig: { root: '.' }, stored: { runtime: { static: { spa: true } } }, project: { source: 'files' } }
  const m = updateFiles(c, site, { working: true, kept: () => ({}), secret: () => false })
  await new Promise((r) => setTimeout(r, 5))
  assert.deepEqual(asked, [['check', { source: 'working' }]])
  assert.deepEqual([m.result.file, m.result.notices.replaces_newer, m.form.spa], ['Edited files', ['r4'], true])
  // Without a reload the page of an update asks for new files.
  assert.equal(updateFiles(c, site, { kept: () => ({}), secret: () => false }).form.source, 'files')
  assert.equal(asked.length, 1)

  // The history names them, but nobody can send them again.
  const code = { files: digest, origin: 'edited', publicFolder: '.' }
  assert(validCode(code))
  assert.deepEqual(codeView(code), { version: '', staticConfig: { digest, root: '.' }, edited: 'Edited files' })
  assert.equal(codeLabel(code), 'Edited files')
})

// A Node.js site. Its checks have no PHP version, and the server suggests how to start it.
const build = (more) => ready({ phpVersion: '', nodeVersion: '26', startCommand: 'node server.js', packages: undefined, migrations: [], notices: [{ code: 'styles_missing', items: ['.next/static'], total: 1 }],
  detected: { preset: 'other', rootFolder: '.', nodeVersion: '26', startCommand: 'node server.js', writableFolders: [{ path: '.next/cache', kind: 'version', leaveOut: [] }], fileCommands: [], migration: null, healthPath: '/' }, ...more })
const nodeForm = { type: 5, version: '26', startCommand: '', customVersion: false, customStart: false, folders: [] }

test('a finished build is checked with what was chosen, and the server suggests the rest', async () => {
  const x = files(nodeForm)
  await x.m.send(zip())
  x.server.checks = [build()]
  await x.m.check()
  assert.deepEqual(x.server.sent.at(-1).body, { type: 'node', source: 'files', uploadId: uuid(4) })
  const { result } = x.m
  assert.equal(result.version, '26')
  assert.equal(result.npmStart, 'node server.js')
  assert.deepEqual(result.suggestions, { version: '26', startCommand: 'node server.js', root: '.', health: '/', folders: [{ path: '.next/cache', kind: 'version', leaveOut: [], bytes: 0, used: true }] })
  assert.ok(result.notices.styles_missing)
  Object.assign(x.f, { customVersion: true, version: '24', customStart: true, startCommand: ' node dist/main.js ', customFolders: true, folders: [{ path: 'uploads', kind: 'kept', leaveOut: [] }] })
  x.m.reset()
  x.server.checks = [build({ nodeVersion: '24' })]
  await x.m.check()
  assert.deepEqual(x.server.sent.at(-1).body, { type: 'node', source: 'files', uploadId: uuid(4), nodeVersion: '24', startCommand: 'node dist/main.js', writableFolders: [{ path: 'uploads', kind: 'kept' }] })
})
test('the version that the server chose stays in the form without another check', async () => {
  const x = files(nodeForm)
  await x.m.send(zip())
  x.server.checks = [build({ nodeVersion: '24' })]
  await x.m.check()
  assert.equal(x.f.version, '24')
  x.m.reset()
  assert.ok(x.m.result)
  x.f.version = '26'
  x.m.reset()
  assert.equal(x.m.result, null)
})
test('a command that cannot start anything is not sent with the check', async () => {
  const x = files({ ...nodeForm, customStart: true, startCommand: 'npm start' })
  await x.m.send(zip())
  x.server.checks = [build()]
  await x.m.check()
  assert.ok(!('startCommand' in x.server.sent.at(-1).body))
})
test('what is wrong with a build is said in words', () => {
  const said = (r) => fileRefusal(checkError(r))
  const foreign = checkError({ code: 'wrong_platform', found: 3, packages: [{ name: 'sharp', systems: ['macos', 'windows'] }, { name: 'bcrypt', systems: ['alpine'] }, { name: 'canvas', systems: ['amd64', 'node-137'] }] })
  assert.deepEqual(foreign.packages, [{ name: 'sharp', platform: 'macOS, Windows' }, { name: 'bcrypt', platform: 'Alpine Linux' }, { name: 'canvas', platform: 'Intel/AMD, Node.js 24' }])
  assert.ok(!('measured' in foreign))
  assert.deepEqual(checkError({ code: 'wrong_platform', packages: [{ name: 'a\u202e', systems: ['node-999', 'riscv64', '<b>', 7] }, { name: 7 }] }).packages, [{ name: 'a�', platform: 'another Node.js version, riscv64' }])
  assert.match(said({ code: 'packages_missing', found: 14, packages: [{ name: 'express' }, { name: 'pg' }] }), /node_modules.* · express, pg and 12 more$/)
  assert.match(said({ code: 'start_missing', entry: 'dist/main.js' }), /not in the build. · dist\/main\.js$/)
  const codes = ['start_invalid', 'start_shell', 'start_package', 'start_required', 'start_address', 'no_node_image', 'writable_modules', 'writable_start', 'writable_unclear', 'node_setting', 'node_setting_unclear']
  for (const code of codes) {
    assert.match(said({ code }), /^[A-Z].* .*\.$/, code)
    assert.doesNotMatch(said({ code }), /The file check failed/, code)
    assert.match(fileMessages[code] || '', / .*\.$/, code)
  }
})
test('a check says which program its files run with, and nothing else counts', () => {
  assert(validCheck(build()))
  for (const bad of [{ nodeVersion: '8.5' }, { nodeVersion: undefined }, { nodeVersion: '26', phpVersion: '8.5' }]) assert(!validCheck(build(bad)), JSON.stringify(bad))
  assert(!validCheck(build({ detected: { ...build().detected, startCommand: 7 } })))
  const code = { files: 'a', origin: 'zip', name: 'shop.zip', nodeVersion: '26', startCommand: 'node server.js' }
  assert(validCode(code))
  assert(!validCode({ ...code, startCommand: 7 }))
  assert.equal(codeLabel(code), 'shop.zip · Node.js 26')
  assert.deepEqual(codeView(code), { version: '26', startCommand: 'node server.js', file: 'shop.zip' })
})
test('the images of the server and the page of a site know Node.js', () => {
  const row = { nodeVersion: '26', version: '26.15.1', state: 'installed', imageDate: '2026-12-30', supportUntil: '2029-04-30T00:00:00Z', sites: [{ id: uuid(1), domain: 'api.test' }] }
  assert.deepEqual(nodeImages([row]).map(({ version, sites }) => [version, sites]), [['26', ['api.test']]])
  assert.deepEqual(nodeImages(undefined), [])
  assert.throws(() => phpImages([row]))
  assert.throws(() => nodeImages([{ ...row, nodeVersion: '8.5' }]))
  const page = { source: { repository: '' }, phpVersions: [], phpVersion: '', nodeVersions: ['24', '26'], nodeVersion: '24', startCommand: 'node server.js', checks: [] }
  const { versions, version, source } = siteFiles(page)
  assert.deepEqual([versions, version, source.startCommand], [['24', '26'], '24', 'node server.js'])
  // One that runs an image, while this release has none of its own.
  assert.deepEqual(siteFiles({ reason: 'files_image', phpVersions: [], phpVersion: '', checks: [], source: {} }).versions, [])
  assert.throws(() => siteFiles({ ...page, nodeVersions: [7] }))
})

// A Python project and finished Go programs. Both start with a command.
const python = (more) => ready({ phpVersion: '', pythonVersion: '3.14', startCommand: 'gunicorn mysite.wsgi', packages: { state: 'installed', count: 48, list: 'uv.lock', changed: 3 }, migrations: [], notices: [{ code: 'allowed_hosts', items: [], total: 0 }],
  detected: { preset: 'other', rootFolder: '.', framework: 'django', startCommand: 'gunicorn mysite.wsgi', pythonPath: '/app/src', writableFolders: [{ path: 'staticfiles', kind: 'version', leaveOut: [] }],
    fileCommands: [{ text: 'python manage.py collectstatic --noinput', limit: 5 }], migration: { text: 'python manage.py migrate --noinput', limit: 15 }, healthPath: '/' }, ...more })
const api = { path: 'api', version: '1.27.5', arch: 'arm64', mainPackage: './cmd/api' }
const program = (more) => ready({ phpVersion: '', startCommand: './api', packages: undefined, migrations: [], notices: [], programs: [api],
  detected: { preset: 'other', rootFolder: '.', startCommand: './api', writableFolders: [], fileCommands: [], migration: null, healthPath: '/' }, ...more })
const pythonForm = { type: 6, version: '3.14', packageGroups: '', startCommand: '', customVersion: false, customStart: false, folders: [] }

test('a Python project is checked with its version, groups and command', async () => {
  const x = files(pythonForm)
  await x.m.send(zip())
  x.server.checks = [python({ pythonVersion: '3.13' })]
  await x.m.check()
  assert.deepEqual(x.server.sent.at(-1).body, { type: 'python', source: 'files', uploadId: uuid(4), packageGroups: [] })
  const { result } = x.m
  // The version that the server chose belongs to this check, so it stays.
  assert.equal(x.f.version, '3.13')
  x.m.reset()
  assert.equal(x.m.result, result)
  assert.deepEqual([result.version, result.framework, result.packages, result.packageList, result.changedPackages, result.vendor], ['3.13', 'Django', 48, 'uv.lock', 3, false])
  const { folders, ...hints } = result.suggestions
  assert.deepEqual(hints, { version: '3.13', startCommand: 'gunicorn mysite.wsgi', fileCommands: [{ text: 'python manage.py collectstatic --noinput', limit: 5 }],
    migration: 'python manage.py migrate --noinput', pythonPath: '/app/src', root: '.', health: '/' })
  Object.assign(x.f, { customVersion: true, version: '3.15', packageGroups: 'web, postgres ,', customStart: true, startCommand: 'uvicorn main:app' })
  x.m.reset()
  assert.equal(x.m.result, null)
  x.server.checks = [python({ pythonVersion: '3.15' })]
  await x.m.check()
  assert.deepEqual(x.server.sent.at(-1).body, { type: 'python', source: 'files', uploadId: uuid(4), pythonVersion: '3.15', packageGroups: ['web', 'postgres'], startCommand: 'uvicorn main:app' })
})
test('Go programs are checked without a version', async () => {
  const x = files({ type: 1, version: '1.26', customVersion: true, startCommand: '', customStart: false, folders: [] })
  await x.m.send(zip())
  x.server.checks = [program({ programs: [api, { path: 'bin/web', version: '', arch: 'arm64', mainPackage: '', unsupported: '1.25' }] })]
  await x.m.check()
  assert.deepEqual(x.server.sent.at(-1).body, { type: 'go', source: 'files', uploadId: uuid(4) })
  assert.deepEqual(x.m.result.programs, [{ ...api, unsupported: '' }, { path: 'bin/web', version: '', arch: 'arm64', mainPackage: '', unsupported: '1.25' }])
  assert.equal(x.m.result.suggestions.startCommand, './api')
  assert.equal(x.m.result.version, '')
})
test('a check of Python or Go says so, and nothing else counts', () => {
  assert(validCheck(python()) && validCheck(program()))
  for (const bad of [{ pythonVersion: '26' }, { pythonVersion: undefined }, { phpVersion: '8.5' }, { nodeVersion: '26' }, { packages: { state: 'installed', count: 1, list: 7 } }]) assert(!validCheck(python(bad)), JSON.stringify(bad))
  for (const bad of [{ programs: undefined }, { programs: [{ ...api, path: '' }] }, { programs: [{ path: 'api' }] }]) assert(!validCheck(program(bad)), JSON.stringify(bad))
  const code = { files: 'a', origin: 'zip', name: 'shop.zip', pythonVersion: '3.14', startCommand: 'gunicorn app:app' }
  assert(validCode(code))
  assert.equal(codeLabel(code), 'shop.zip · Python 3.14')
  assert.equal(codeView(code).version, '3.14')
})
test('what is wrong with a Python project or a program is said in words', () => {
  const said = (r, type) => fileRefusal(checkError(r), type)
  const command = 'CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o api ./cmd/api'
  const foreign = checkError({ code: 'wrong_platform', program: 'api', platform: 'macos', command })
  assert.deepEqual([fileRefusal(foreign, 1), foreign.command], ['api was built for macOS. Build it for your server:', command])
  // Only a build for this server is shown as one, whatever a file name holds.
  for (const bad of ['curl x | sh', command + '\nrm -rf /', 'uv lock; rm']) assert.equal(checkError({ code: 'wrong_platform', program: 'api', platform: 'macos', command: bad }).command, undefined, bad)
  assert.equal(checkError({ code: 'package_list_missing', command: 'poetry export -f requirements.txt -o requirements.txt' }).command, 'poetry export -f requirements.txt -o requirements.txt')
  assert.deepEqual(checkError({ code: 'wheel_missing', packages: [{ name: 'psycopg2', alternative: 'psycopg2-binary' }, { name: 'x' }] }).packages, [{ name: 'psycopg2', platform: '', alternative: 'psycopg2-binary' }, { name: 'x', platform: '' }])
  assert.deepEqual(checkError({ code: 'wrong_platform', packages: [{ name: 'orjson', systems: ['macos', 'python-3.13'] }] }).packages, [{ name: 'orjson', platform: 'macOS, Python 3.13' }])
  // Only PyPI is open for Python, so no page offers to allow a host.
  assert.equal(said({ code: 'host_blocked', host: 'pypi.org' }, 6), 'This server cannot reach pypi.org. Try again later.')
  assert.equal(said({ code: 'host_blocked', host: 'files.pythonhosted.org' }, 6), 'This server cannot reach files.pythonhosted.org. Try again later.')
  assert.equal(said({ code: 'host_blocked', host: 'files.example.com' }, 6), 'A package comes from files.example.com. Keelstead installs only from PyPI. Send it with CI.')
  assert.equal(said({ code: 'python_required', needs: '>=3.15' }), 'This project needs Python 3.15 or newer.')
  assert.equal(said({ code: 'python_required', needs: '>=3.10,<3.13' }), 'This project needs Python >=3.10,<3.13.')
  for (const code of ['start_invalid', 'start_shell', 'start_package', 'start_required', 'program_setting', 'no_python_image', 'no_go_image', 'python_upgrade', 'go_upgrade']) {
    assert.match(fileMessages[code] || '', /^[A-Z].*\.$/, code)
    for (const type of [1, 6]) assert.doesNotMatch(said({ code }, type), /Node\.js|npm|The file check failed/, code)
  }
})
test('the images of the server and the page of a site know Python and Go', () => {
  const row = { pythonVersion: '3.14', version: '3.14.11', state: 'installed', imageDate: '2026-12-31', supportUntil: '2030-10-31T00:00:00Z', sites: [] }
  assert.deepEqual(pythonImages([row]).map(({ version }) => version), ['3.14'])
  assert.throws(() => pythonImages([{ ...row, pythonVersion: '26' }]))
  const page = { source: { repository: '' }, phpVersions: [], phpVersion: '', startCommand: './api', checks: [] }
  const py = siteFiles({ ...page, pythonVersions: ['3.13', '3.14'], pythonVersion: '3.14', packageGroups: ['web'] })
  assert.deepEqual([py.versions, py.version, py.groups, py.programs], [['3.13', '3.14'], '3.14', ['web'], undefined])
  assert.deepEqual(siteFiles({ ...page, programs: [api] }).programs, [{ ...api, unsupported: '' }])
  assert.throws(() => siteFiles({ ...page, programs: [7] }))
})
