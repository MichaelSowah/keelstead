// The page Files of a live site, run as the console runs it. The server is a
// small one in memory with the answers of docs/milestones/v0.4.7-api-files.md.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { nextTick, reactive, ref, shallowRef } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const store = new Map()
globalThis.document = { hidden: false }
globalThis.localStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)) }
const { siteDisk } = await vite.ssrLoadModule('/src/live/disk.js')
const { diskPath, diskProblem, diskTasks, workingView } = await vite.ssrLoadModule('/src/disk.ts')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [shop, blog, task] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const wait = (ms) => new Promise((done) => setTimeout(done, ms))
const until = async (check, what = 'timed out') => { for (let i = 0; i < 400 && !check(); i++) await wait(10); assert(check(), what) }

// Files by path. The first part names the place.
function server() {
  const files = new Map([['uploads', null], ['uploads/2026', null], ['uploads/2026/deep', null], ['uploads/a.txt', 'one\r\ntwo\r\n'], ['uploads/logo.png', 'PNG'], ['release', null], ['release/public', null], ['release/public/build', null], ['release/index.php', '<?php']])
  const versions = new Map()
  const x = { files, asked: [], tasks: [], trash: [], pieces: {}, busy: '', fail: () => {}, size: 4, page: 200, image: false, still: null }
  const top = (path) => path.split('/').slice(0, -1).join('/')
  const kids = (path) => [...files.keys()].filter((f) => top(f) === path)
  const version = (path) => 'v' + (versions.get(path) || 0)
  x.write = (path, text) => { files.set(path, text); versions.set(path, (versions.get(path) || 0) + 1) }
  const item = (path, more) => ({ id: 'id:' + path, parent: 'id:' + top(path), name: path.split('/').at(-1), size: files.get(path)?.length || 0, modified: '2026-12-28T10:00:00Z', version: version(path), mode: files.get(path) === null ? '0750' : '0640',
    kind: files.get(path) === null ? 'folder' : /png$/.test(path) ? 'image' : /zip$/.test(path) ? 'archive' : 'text', ...(files.get(path) === null && { items: kids(path).length }), ...(path.startsWith('release') && { owner: 'root' }), ...more })
  const at = (id) => { const path = id.slice(3); if (!files.has(path)) throw new Failure(404, 'not_found'); return path }
  const go = (from, to) => { for (const f of [...files.keys()]) if (f === from || f.startsWith(from + '/')) { files.set(to + f.slice(from.length), files.get(f)); files.delete(f) } return item(to) }
  // A static site: files online and, once somebody wants one, a copy of them.
  const online = () => [...files].filter(([f]) => f.startsWith('release')).map(([f, text]) => ['working' + f.slice(7), text])
  const begin = () => { for (const f of [...files.keys()]) if (f.startsWith('working')) files.delete(f); for (const [f, text] of online()) files.set(f, text); x.still.copy = true }
  const compared = () => {
    const copy = [...files].filter(([f]) => f.startsWith('working')), same = JSON.stringify(copy.sort()) === JSON.stringify(online().sort())
    return { state: !x.still.copy ? 'none' : same ? 'same' : x.still.online > 3 ? 'outdated' : 'changed', revision: 3, online: x.still.online, ...(copy.some(([f]) => f.endsWith('.php')) && { entry: 'x.php' }) }
  }
  const verbs = {
    working: () => compared(),
    edit() { if (!x.still.copy) begin(); return compared() },
    reset() { begin(); return compared() },
    places: () => x.still ? { ...verbs.known(), editable: true, places: [...(x.still.copy ? [{ id: 'id:working', kind: 'working', path: '', writable: true }] : []), { id: 'id:release', kind: 'release', path: '', writable: false }] } : verbs.known(),
    known: () => ({ places: [{ id: 'id:uploads', kind: 'uploads', path: '', writable: true }, ...(x.image ? [] : [{ id: 'id:release', kind: 'release', path: '', writable: false }])], image: x.image, uploadsOff: false, trash: 0, trashDays: 30, maxFile: 1000, maxText: 200, pieceSize: x.size, readSize: 2, ...(x.busy && { busy: x.busy }) }),
    list({ id, query, folders, from = 0, sort, descending }) {
      const path = at(id)
      let list = query ? [...files.keys()].filter((f) => f.startsWith(path + '/') && f.split('/').at(-1).includes(query)) : kids(path)
      if (folders) list = list.filter((f) => files.get(f) === null)
      list.sort((a, b) => (files.get(b) === null) - (files.get(a) === null) || (descending ? -1 : 1) * (sort === 'size' ? files.get(a)?.length - files.get(b)?.length : a.localeCompare(b)))
      const crumbs = path.split('/').map((name, i, all) => ({ id: 'id:' + all.slice(0, i + 1).join('/'), name: i ? name : name === 'uploads' ? 'Uploads' : name === 'working' ? 'Working copy' : 'Release' }))
      return { items: list.slice(from, from + x.page).map((f) => item(f, query && { path: '/' + top(f) })), total: list.length, next: from + x.page < list.length ? from + x.page : null, truncated: false, path: crumbs, ...(x.busy && { busy: x.busy }) }
    },
    open({ id }) { const path = at(id); return { item: item(path), text: /png$/.test(path) ? null : files.get(path), ...(/png$/.test(path) && { picture: 'image/png' }) } },
    read({ id, at: n }) { return new TextEncoder().encode(files.get(at(id)).slice(n, n + 2)).buffer },
    targets: () => ({ folders: [...files.keys()].filter((f) => files.get(f) === null && f.startsWith('uploads')).map((f) => ({ id: 'id:' + f, path: '/' + f })), truncated: false }),
    look: ({ ids }) => ({ items: ids.filter((id) => files.has(id.slice(3))).map((id) => item(id.slice(3), { path: '/' + top(id.slice(3)) })) }),
    tasks: () => ({ items: x.tasks }),
    'trash-list': () => ({ items: x.trash, total: x.trash.length, next: null }),
    'trash-open': () => ({ text: 'older' }),
    create({ to, name, kind }) { const path = at(to) + '/' + name; if (files.has(path)) throw new Failure(409, 'name_taken'); files.set(path, kind === 'folder' ? null : ''); return item(path) },
    rename({ id, name }) { const path = at(id); return go(path, top(path) + '/' + name) },
    move({ ids, to }) { const items = ids.map((id) => go(at(id), at(to) + '/' + id.split('/').at(-1))); return { changed: items.length, items, refused: [] } },
    trash({ ids }) { const good = ids.filter((id) => !id.endsWith('logo.png')); for (const id of good) for (const f of [...files.keys()]) if (f === id.slice(3) || f.startsWith(id.slice(3) + '/')) files.delete(f); return { changed: good.length, items: [], refused: ids.filter((id) => !good.includes(id)).map((id) => ({ id, name: 'logo.png', code: 'no_permission' })) } },
    copy({ to }) { const t = { id: task, kind: 'copy', name: 'a.txt', state: 'running', bytes: 10, done: 5, next: 0, folder: to }; x.tasks = [t]; return t },
    upload({ to, name, how, size, id, version: old }) {
      const path = at(to) + '/' + name
      if (how === 'new' && files.has(path)) throw new Failure(409, 'name_taken')
      if (how === 'edit' && version(at(id)) !== old) throw new Failure(409, 'file_changed')
      const t = { id: crypto.randomUUID(), kind: 'upload', name, state: 'running', bytes: size, done: 0, next: 0, folder: to }
      x.pieces[t.id] = { t, path: how === 'both' && files.has(path) ? path.replace(/(\.\w+)$/, ' (1)$1') : path, got: '' }
      x.tasks = [t, ...x.tasks]
      return { ...t }
    },
    async piece(body, { task, number }) {
      const p = x.pieces[task]
      if (number > p.t.next) throw new Failure(409, 'piece_order')
      if (number === p.t.next) { p.got += await body.text(); p.t.next++; p.t.done = p.got.length }
      return { ...p.t }
    },
    finish({ task }) { const p = x.pieces[task]; x.write(p.path, p.got); Object.assign(p.t, { state: 'done', item: item(p.path) }); return { ...p.t } },
    cancel({ task }) { const t = x.tasks.find((t) => t.id === task); if (t) t.state = 'cancelled'; return { ...t } },
    clear() { x.tasks = x.tasks.filter((t) => t.state === 'running'); return { items: x.tasks } }
  }
  x.ask = async (verb, id, signal, body, piece) => {
    x.asked.push([verb, body instanceof Blob ? piece.number : body, id])
    const wrong = await x.fail(verb, body, piece)
    if (wrong) throw wrong
    signal.throwIfAborted()
    const out = await verbs[verb](body, piece)
    return out instanceof ArrayBuffer ? out : structuredClone(out)
  }
  x.count = (verb) => x.asked.filter(([v]) => v === verb).length
  return x
}
async function page(t, { files = server(), type = 0, open: first = 'Files & SSH' } = {}) {
  const s = reactive({ login: false, area: 'site', page: first, sid: shop })
  const curr = ref({ id: shop, type, detailLoaded: true }), published = []
  const fsUI = reactive({ picking: false, limit: 200, dir: 1, query: '', checked: [], sort: 'name', desc: false, expanded: [1], tree: false })
  const modal = shallowRef(null), openFile = shallowRef(null), editing = ref(null), notes = []
  const c = { diskRequest: files.ask }
  const open = (m) => { (m.kind === 'text' ? openFile : modal).value = reactive({ values: {}, ...m }) }
  const dismiss = () => { const m = modal.value; modal.value = null; if (m?.kind === 'conflict') m.left?.() }
  const confirm = (title, text, label, run) => open({ kind: 'confirm', title, run })
  const form = (title, fields, values, run, label, text) => open({ kind: 'form', title, fields, values: { ...values }, run, label, text })
  const send = async (values = {}) => { const m = modal.value; Object.assign(m.values, values); assert(!m.validate?.(m.values), m.validate?.(m.values)); dismiss(); await m.run(m.values) }
  const x = siteDisk({ s, c, curr, fsUI, editing, note: (n) => notes.push(n), confirm, form, modal, open, openFile, dismiss, inlineAt: (key, fn) => fn(), publish: (site) => published.push(site.id) })
  t.after(async () => { s.login = true; await nextTick() })
  if (first === 'Files & SSH') await until(() => x.fm.list.length && !x.fm.loading)
  return { ...x, s, curr, fsUI, modal, openFile, editing, notes, published, files, send, dismiss, names: () => x.fm.list.map((f) => f.name) }
}
const visit = async (p, id) => { p.fm.visit(id); await until(() => !p.fm.loading && p.fm.dir?.id === id && p.fm.list.every((f) => f.parent === id)) }

test('the page opens in Uploads and the tree has the folders', async (t) => {
  const { fm, names, fsUI } = await page(t)
  assert.deepEqual(names(), ['2026', 'a.txt', 'logo.png'])
  assert.deepEqual(fm.path(fsUI.dir).map((x) => x.name), ['Uploads'])
  assert.deepEqual(fm.tree.map((x) => [x.f.name, x.depth, x.branch]), [['Uploads', 0, true], ['2026', 1, true], ['Release', 0, true]])
  const [folder, file] = fm.list
  assert.deepEqual([fm.full(file), fm.owner(file), fm.size(file), fm.size(folder), fm.write], ['/uploads/a.txt', 'site', '10 B', '1 item', true])
})
test('the release can be read and copied, and nothing else', async (t) => {
  const p = await page(t)
  await visit(p, 'id:release')
  const file = p.fm.list.find((f) => f.name === 'index.php')
  assert.deepEqual([p.fm.write, p.fm.locked(file), p.fm.owner(file)], [false, true, 'root'])
  assert.deepEqual(p.fm.actions(file).map(([n]) => n), ['Open', 'Star', 'Download', 'Copy', 'Compress'])
})
test('a search says where each file is, and Show more reads the next part', async (t) => {
  const p = await page(t)
  p.files.files.set('uploads/2026/a2.txt', 'x')
  p.fsUI.query = 'a'
  await until(() => p.names().includes('a2.txt'))
  const deep = p.fm.list.find((f) => f.name === 'a2.txt')
  assert.deepEqual([p.fm.where(deep), p.fm.full(deep)], ['/uploads/2026', '/uploads/2026/a2.txt'])
  p.files.page = 2
  p.files.files.set('uploads/z1.txt', '1')
  await visit(p, 'id:release')
  p.fm.visit('id:uploads')
  p.fsUI.limit = 2
  await until(() => p.names().join() === '2026,a.txt')
  assert(p.fm.more)
  p.fsUI.limit = 4
  await until(() => p.fm.list.length === 4)
  assert(!p.fm.more)
})
test('sorting by age asks for the last change', async (t) => {
  const p = await page(t)
  p.fm.sort('age')
  await until(() => p.files.asked.some(([v, b]) => v === 'list' && b.sort === 'modified' && b.descending === true))
  p.fm.sort('age')
  await until(() => p.files.asked.some(([v, b]) => v === 'list' && b.sort === 'modified' && b.descending === false))
})
test('a new file opens in the editor, and a star follows a new name', async (t) => {
  const p = await page(t)
  p.fm.create('text')
  assert.equal(p.modal.value.validate({ Name: 'a.txt' }), 'That name is already in use here.')
  assert.match(p.modal.value.validate({ Name: 'a/b' }), /single file name/)
  await p.send({ Name: 'todo.txt' })
  assert.deepEqual([p.openFile.value.kind, p.openFile.value.editing, p.openFile.value.file.name], ['text', true, 'todo.txt'])
  p.openFile.value = null
  p.fm.act('Star', p.fm.list.find((f) => f.name === 'a.txt'))
  p.fm.rename(p.fm.list.find((f) => f.name === 'a.txt'))
  await p.send({ Name: 'b.txt' })
  assert(p.fm.list.find((f) => f.name === 'b.txt').star)
  p.fm.visit('star')
  await until(() => p.names().join() === 'b.txt')
  assert.equal(p.fm.where(p.fm.list[0]), '/uploads')
  assert.equal(p.fm.locked(p.fm.list[0]), false)
})
test('the editor keeps the ends of lines, and a change of somebody else is a conflict', async (t) => {
  const p = await page(t)
  p.files.trash = [{ id: 't1', name: 'a.txt', kind: 'text', size: 5, oldPath: '/uploads/a.txt', reason: 'edited', deletedAt: '2026-12-29T10:00:00Z', expiresAt: '2027-01-28T10:00:00Z' }]
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  const m = p.openFile.value
  assert.deepEqual([m.values.content, m.locked, m.file.versions], ['one\ntwo\n', false, ['older']])
  assert.deepEqual(await m.save({ content: 'one\ntwo\nthree\n', original: m.original }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'one\r\ntwo\r\nthree\r\n')
  // It stays open: the next save follows, and the text before is one step back.
  assert.deepEqual([m.file.body, m.file.versions], ['one\ntwo\nthree\n', ['one\ntwo\n']])
  assert.deepEqual(await m.save({ content: 'four\n' }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'four\r\n')
  // An answer about the new version that is lost costs nobody's work.
  m.file.version = 'older'
  assert.deepEqual(await m.save({ content: 'five\n' }), { saved: true })
  p.files.write('uploads/a.txt', 'one\r\ntwo\r\nthree\r\n')
  const lost = await m.save({ content: 'mine\n', original: m.original })
  assert.deepEqual([lost.conflict, lost.error], [true, 'This file changed since you opened it.'])
  assert((await m.save({ content: 'mine\n' })).conflict, 'only Load the new one ends it')
  m.values.content = 'mine\n'
  m.reload(m)
  assert.deepEqual([m.values.content, m.draft, m.original], ['one\ntwo\nthree\n', 'mine\n', 'one\ntwo\nthree\n'])
  assert.deepEqual(await m.save({ content: 'mine\n' }), { saved: true })
  assert.deepEqual(await m.save({ content: 'copy', asCopy: true }), { saved: true })
  assert.equal(p.files.files.get('uploads/a (1).txt'), 'copy')
  // The editor says that it saved. Who comes back to the page does not read it again above the list.
  const reads = p.files.count('tasks')
  p.s.page = 'Logs'
  await nextTick()
  p.s.page = 'Files & SSH'
  await until(() => p.files.count('tasks') > reads)
  await wait(50)
  assert(p.files.tasks.length > 3)
  assert.deepEqual(p.fm.transfers, [])
  assert.deepEqual(await m.save({ content: 'x'.repeat(201) }), { error: 'Edit up to 1 MB of text.' })
})
const opened = async (p, text) => {
  if (text !== undefined) p.files.write('uploads/a.txt', text)
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  return p.openFile.value
}
test('an edit keeps every other line end and special character of a file', async (t) => {
  for (const text of ['one\r\ntwo\r\nthree\n', 'a\rb\nc\u2028d\te\nno final', 'a\rb\r\nc\r\n', 'one\r\r\ntwo\n']) {
    const p = await page(t)
    const m = await opened(p, text)
    const wide = text === 'a\rb\r\nc\r\n'
    assert.equal(m.values.content, wide ? 'a\rb\nc\n' : text)
    assert.deepEqual(await m.save({ content: m.values.content + 'X' }), { saved: true })
    assert.equal(p.files.files.get('uploads/a.txt'), text + 'X')
  }
})
test('a restored draft takes the line ends that the file has now', async (t) => {
  const p = await page(t)
  const m = await opened(p, 'one\r\ntwo\n')
  m.values.content += 'mine\n'
  p.files.write('uploads/a.txt', 'one\r\ntwo\r\n')
  assert((await m.save({ content: m.values.content })).conflict)
  m.reload(m)
  assert.deepEqual(await m.save({ content: m.fit(m.draft) }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'one\r\ntwo\r\nmine\r\n')
})
test('line ends that somebody else changed stay as they are now', async (t) => {
  const p = await page(t)
  const m = await opened(p)
  p.files.write('uploads/a.txt', 'one\ntwo\n')
  const answer = await m.save({ content: 'one\ntwo\nmine\n' })
  assert.deepEqual(answer, { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'one\ntwo\nmine\n')
})
test('a file that is gone can be saved as a new one', async (t) => {
  const p = await page(t)
  const m = await opened(p)
  p.files.files.delete('uploads/a.txt')
  assert.deepEqual(await m.save({ content: 'mine\n' }), { error: 'This is not there any more. Your edits are still here.', gone: true })
  assert.deepEqual(await m.save({ content: 'mine\n', asCopy: true }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'mine\r\n')
})
test('the opened text does not count as saved while the server has another one', async (t) => {
  const p = await page(t)
  const m = await opened(p)
  p.files.write('uploads/a.txt', 'theirs\r\n')
  assert((await m.save({ content: 'mine\n' })).conflict)
  assert((await m.save({ content: 'one\ntwo\n' })).conflict)
  assert.equal(p.files.files.get('uploads/a.txt'), 'theirs\r\n')
})
test('a text that waits on another site is given up only after a question', async (t) => {
  const p = await page(t)
  p.openFile.value = { site: blog, title: 'b.txt', of: 'blog.test', values: {} }
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  assert.equal(p.openFile.value.title, 'b.txt')
  assert.equal(p.modal.value.title, 'Discard unsaved edits?')
  await p.send()
  await until(() => p.openFile.value?.title === 'a.txt')
})
test('a lost answer to a save does not end as a conflict', async (t) => {
  const p = await page(t)
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  const m = p.openFile.value
  p.files.write('uploads/a.txt', 'same\r\n')
  assert.deepEqual(await m.save({ content: 'same\n' }), { saved: true })
})
test('a file that is loaded again is saved with its own line endings', async (t) => {
  const p = await page(t)
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  const m = p.openFile.value
  p.files.write('uploads/a.txt', 'new\nlines\n')
  assert((await m.save({ content: 'mine\n' })).conflict)
  m.reload(m)
  assert.deepEqual(await m.save({ content: 'mine\n' }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'mine\n')
})
test('an upload survives a lost piece, and a name that is taken is asked once for all', async (t) => {
  const p = await page(t)
  let lost = 1
  p.files.fail = (verb, body, piece) => verb === 'piece' && piece.number === 1 && lost-- > 0 ? new Failure() : undefined
  const file = (name, text) => new File([text], name)
  p.fm.upload([file('new.txt', 'hello world'), file('a.txt', 'A'), file('logo.png', 'B'), file('big.dat', 'x'.repeat(1001))])
  assert.equal(p.fm.transfers[0].state, 'Use SFTP for larger files.')
  await until(() => p.modal.value?.kind === 'conflict')
  assert.equal(p.files.files.get('uploads/new.txt'), 'hello world')
  assert.equal(p.modal.value.title, 'a.txt already exists')
  p.modal.value.choose('Keep both', true)
  await until(() => p.fm.transfers.every((x) => x.state !== 'running'))
  assert.deepEqual([p.files.files.get('uploads/a (1).txt'), p.files.files.get('uploads/logo (1).png'), p.files.files.get('uploads/a.txt')], ['A', 'B', 'one\r\ntwo\r\n'])
  await p.fm.clearFinished()
  assert.equal(p.fm.transfers.length, 0)
})
test('one answer without "for all" counts for one file, and leaving the page skips the rest', async (t) => {
  const p = await page(t)
  p.fm.upload([new File(['A'], 'a.txt'), new File(['B'], 'logo.png')])
  await until(() => p.modal.value?.title === 'a.txt already exists')
  p.modal.value.choose('Replace', false)
  await until(() => p.modal.value?.title === 'logo.png already exists')
  p.dismiss()
  await until(() => p.fm.transfers.every((x) => x.state !== 'running'))
  assert.deepEqual(p.fm.transfers.map((x) => x.state), ['Skipped', 'Done'])
  assert.equal(p.files.files.get('uploads/logo.png'), 'PNG')
})
test('Cancel ends an upload on the server too', async (t) => {
  const p = await page(t)
  p.files.fail = async (verb, body, piece) => { if (verb === 'piece' && piece.number === 1) await wait(50) }
  p.fm.upload([new File(['hello world'], 'new.txt')])
  await until(() => p.files.count('piece') === 2)
  p.fm.cancel(p.fm.transfers[0].id)
  await until(() => p.files.count('cancel') === 1)
  await until(() => p.fm.transfers[0].state === 'Cancelled')
  assert(!p.files.files.has('uploads/new.txt'))
})
test('moving offers no folder that is chosen or that has the files already', async (t) => {
  const p = await page(t)
  p.fsUI.checked = ['id:uploads/2026']
  await p.fm.transfer(false)
  assert.match(p.fm.error, /no other folder/)
  p.fsUI.checked = ['id:uploads/a.txt']
  await p.fm.transfer(false)
  assert.deepEqual(p.modal.value.fields[0][1], ['/uploads/2026', '/uploads/2026/deep'])
  await p.send()
  await until(() => p.fm.dir.id === 'id:uploads/2026' && p.names().includes('a.txt'))
  assert.equal(p.notes.at(-1), 'Moved 1 item to /uploads/2026')
})
test('a copy is followed, and its folder opens at the end', async (t) => {
  const p = await page(t)
  p.fsUI.checked = ['id:uploads/a.txt']
  await p.fm.transfer(true)
  await p.send({ Destination: '/uploads/2026' })
  assert.deepEqual(p.fm.transfers.map((x) => [x.name, x.state, x.progress]), [['Copy a.txt', 'running', 50]])
  p.files.tasks = [{ ...p.files.tasks[0], state: 'done', done: 10, skipped: 2 }]
  await until(() => p.fm.dir.id === 'id:uploads/2026')
  assert.equal(p.fm.transfers[0].state, 'Done. Left out 2 links or special files.')
})
test('what could not go to the trash is named, and a folder in a search counts once', async (t) => {
  const p = await page(t)
  p.files.files.set('uploads/2026/a2.txt', 'x')
  p.fsUI.query = '2'
  await until(() => p.names().join() === '2026,a2.txt')
  p.fsUI.checked = p.fm.list.map((f) => f.id)
  await p.fm.trash()
  assert.deepEqual(p.files.asked.find(([v]) => v === 'trash')[1], { ids: ['id:uploads/2026'] })
  p.fsUI.query = ''
  await until(() => p.names().join() === 'a.txt,logo.png')
  p.fsUI.checked = p.fm.list.map((f) => f.id)
  await p.fm.trash()
  assert.equal(p.fm.error, 'logo.png: The site has no right to this. Change its permissions first.')
  assert.deepEqual(p.names(), ['logo.png'])
})
test('while something else uses the files nothing can change, and the page notices the end', async (t) => {
  const files = server()
  files.busy = 'staging'
  const { fm } = await page(t, { files })
  assert.match(fm.busy, /staging copy is being made/)
  assert.deepEqual([fm.write, fm.modifiable, fm.actions(fm.list[1]).map(([n]) => n)], [false, false, ['Open', 'Star', 'Download']])
  files.busy = ''
  for (let i = 0; i < 700 && fm.busy; i++) await wait(10)
  assert.equal(fm.busy, '')
})
test('a folder that is gone leads back to the top, and says so', async (t) => {
  const p = await page(t)
  p.files.files.delete('uploads/2026')
  p.fm.visit('id:uploads/2026')
  await until(() => p.fm.dir?.id === 'id:uploads' && p.fm.list.length)
  assert.equal(p.fm.error, 'This is not there any more.')
})
test('Settings can choose a folder of the version', async (t) => {
  const p = await page(t, { open: 'Settings' })
  await until(() => p.picker.ready)
  assert.equal(p.picker.reason, '')
  p.s.page = 'Files & SSH'
  await nextTick()
  await p.picker.open('public/build')
  await until(() => p.picker.folder === 'public/build')
  assert(p.fsUI.picking)
  assert.deepEqual(p.fm.roots.map((x) => x.name), ['Release'])
  p.fm.visit('id:release/public')
  await until(() => p.picker.folder === 'public' && p.names().join() === 'build')
  p.s.page = 'Settings'
  await until(() => !p.fsUI.picking)
})
test('a site from an image says that the folder must be typed', async (t) => {
  const files = server()
  files.image = true
  const p = await page(t, { open: 'Settings', files })
  await until(() => p.picker.ready)
  assert.match(p.picker.reason, /runs from an image/)
})
test('another site has its own files, and nothing stays after sign-out', async (t) => {
  const p = await page(t)
  p.fsUI.checked = ['id:uploads/a.txt']
  p.curr.value = { id: blog, type: 0, detailLoaded: true }
  p.s.sid = blog
  await until(() => p.files.asked.some(([v, , id]) => v === 'list' && id === blog) && !p.fm.loading)
  assert.deepEqual([p.fsUI.checked, p.fm.path(p.fsUI.dir).map((x) => x.name)], [[], ['Uploads']])
  p.s.login = true
  assert.deepEqual([p.fm.list, p.fm.tree], [[], []])
})
const still = (files = server()) => {
  for (const f of [...files.files.keys()]) if (!f.startsWith('release')) files.files.delete(f)
  files.files.delete('release/index.php')
  files.files.set('release/index.html', 'home')
  files.still = { copy: false, online: 3 }
  return files
}
test('the files of a static site change in a copy, and go online only with Publish changes', async (t) => {
  const files = still(), p = await page(t, { files, type: 2 })
  assert.deepEqual([p.fm.editable, p.fm.working, p.fm.write], [true, null, false])
  assert.equal(files.count('working'), 0, 'there is nothing to compare')
  await p.fm.startEditing()
  await until(() => p.fm.dir?.name === 'Working copy' && p.fm.list.length && p.fm.list.every((f) => f.parent === 'id:working'))
  assert.deepEqual([p.fm.dir.at, p.fm.write, p.fm.working.changed], ['/site', true, false])
  assert.match(p.fm.working.text, /^The same files as r3\./)
  assert.deepEqual(p.fm.tree.filter((x) => !x.depth).map((x) => x.f.name), ['Working copy', 'Release'])
  assert.deepEqual(p.fm.places, ['/site'])

  await p.fm.inspect(p.fm.list.find((f) => f.name === 'index.html'), true)
  assert.deepEqual(await p.openFile.value.save({ content: 'new home' }), { saved: true })
  await until(() => p.fm.working.changed, 'the page did not notice the change')
  assert.equal(p.fm.working.text, 'Unpublished changes. Visitors still get r3.')
  assert.equal(files.files.get('release/index.html'), 'home')
  p.fm.publishEdits()
  assert.deepEqual(p.published, [shop])

  // Somebody deployed meanwhile, so publishing would replace that version.
  files.still.online = 4
  p.openFile.value = null
  p.fm.create('file')
  await p.send({ Name: 'x.php' })
  await until(() => p.fm.working.problem)
  assert.match(p.fm.working.text, /begun with r3\. Since then r4 went online\. Publishing replaces it\.$/)
  assert.equal(p.fm.working.problem, 'This cannot be published: x.php. Rename or remove it.')

  p.openFile.value = null
  p.fm.discardEdits()
  assert.equal(files.count('reset'), 0, 'it asks first')
  await p.send()
  await until(() => !p.fm.working.changed && !p.fm.loading && !p.names().includes('x.php'))
  assert.equal(files.files.get('working/index.html'), 'home')
})
test('changes made with SFTP are seen when the window is used again', async (t) => {
  const files = still(), before = globalThis.addEventListener, heard = {}
  globalThis.addEventListener = (name, fn) => { heard[name] = fn }
  t.after(() => { globalThis.addEventListener = before })
  files.still.copy = true
  files.files.set('working', null).set('working/index.html', 'home').set('working/public', null).set('working/public/build', null)
  const p = await page(t, { files, type: 2 })
  await until(() => p.fm.working?.state === 'same')
  files.write('working/about.html', 'about')
  heard.focus()
  await until(() => p.fm.working.changed && p.names().includes('about.html'))
  const asked = files.asked.length
  p.s.page = 'Overview'
  await nextTick()
  heard.focus()
  await wait(20)
  assert.equal(files.asked.length, asked, 'another page asks for nothing')
})
test('a copy that cannot be compared or begun says why', async (t) => {
  const files = still(), p = await page(t, { files, type: 2 })
  files.fail = (verb) => verb === 'edit' && new Failure(409, 'files_busy', 0, { refusal: { reason: 'work' } })
  await p.fm.startEditing()
  assert.match(p.fm.error, /working with the files/)
  assert.deepEqual([p.fm.working, p.fm.starting], [null, false])
  files.fail = (verb) => verb === 'working' && new Failure(503, 'unavailable')
  await p.fm.startEditing()
  p.fm.create('folder')
  await p.send({ Name: 'img' })
  await until(() => /^Could not compare/.test(p.fm.working.problem))
  assert.equal(p.fm.working.changed, false)
  for (const bad of [{}, { state: 'new', online: 1 }, { state: 'same' }, { state: 'same', online: 1, revision: -1 }]) assert.throws(() => workingView(bad), Failure)
  assert.doesNotMatch(workingView({ state: 'changed', online: 1, entry: 'a\u202eb' }).problem, /\u202e/)
})
test('answers and refusals become words', () => {
  assert.equal(diskPath('piece', shop, { task, number: 3 }), 'environments/' + shop + '/disk/pieces/' + task + '/3')
  assert.equal(diskPath('../x', shop) + diskPath('list', '..') + diskPath('piece', shop), '')
  const say = (code, refusal, command) => diskProblem(new Failure(409, code, 0, '', '', { refusal, command }))
  assert.equal(say('bad_archive', { reason: 'link', entry: 'a/b' }), 'This ZIP has a link: a/b. Nothing was extracted.')
  assert.equal(say('disk_full', { limit: 5e8, found: 2e9 }), 'This needs 2 GB and only 500 MB is free on the server.')
  assert.equal(say('helper_missing', undefined, 'systemctl enable --now keelstead-files.socket'), 'The part of Keelstead that reads files is not running. Run systemctl enable --now keelstead-files.socket on the server.')
  const [bad] = diskTasks({ items: [{ id: task, kind: 'extract', name: 'x\u202egnp.zip', state: 'failed', bytes: 0, done: 0, next: 0, folder: 'f', refusal: { code: 'bad_archive', reason: 'password' } }] })
  assert.deepEqual([bad.name, bad.text], ['x�gnp.zip', 'This ZIP has a password. Nothing was extracted.'])
})
test('a change of many files stays with the site where it began', async (t) => {
  const files = server()
  files.page = 1000
  for (let i = 0; i < 520; i++) files.files.set('uploads/m' + i, 'x')
  const p = await page(t, { files })
  p.fsUI.limit = 1000
  await until(() => p.fm.list.length > 500)
  p.fsUI.checked = p.fm.list.map((f) => f.id)
  files.fail = async (verb) => { if (verb === 'trash') { p.s.sid = blog; p.curr.value = { id: blog, type: 0, detailLoaded: true }; await until(() => files.asked.some((x) => x[0] === 'places' && x[2] === blog)) } }
  await p.fm.trash()
  if (p.modal.value) await p.send()
  await wait(50)
  assert.deepEqual(files.asked.filter((x) => x[0] === 'trash').map((x) => x[2]), [shop])
  assert.deepEqual(p.notes, [])
})
test('a slow list of one site does not become the list of another', async (t) => {
  const p = await page(t)
  let free
  p.files.fail = (verb, body, piece) => verb === 'list' && !free ? new Promise((done) => { free = done }) : undefined
  p.fm.visit('id:uploads/2026')
  await until(() => free)
  Object.assign(p.s, { page: 'Settings', sid: blog })
  p.curr.value = { id: blog, type: 0, detailLoaded: true }
  await until(() => p.picker.ready)
  free()
  await wait(30)
  assert.deepEqual(p.fm.items, [])
})
test('an open text can be saved while another site is still loading', async (t) => {
  const p = await page(t)
  await p.fm.inspect(p.fm.list.find((f) => f.name === 'a.txt'), true)
  const m = p.openFile.value
  p.files.fail = (verb) => verb === 'places' ? new Failure() : undefined
  p.s.sid = blog
  p.curr.value = { id: blog, type: 0, detailLoaded: true }
  await until(() => p.fm.error)
  assert.deepEqual(await m.save({ content: 'mine\n' }), { saved: true })
  assert.equal(p.files.files.get('uploads/a.txt'), 'mine\r\n')
})
