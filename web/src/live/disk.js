// The page Files of a live site, with the names that the screens use. The
// server decides what can be read and changed. An id names one folder and path,
// so a file has another one after it was moved or renamed.
import { h, reactive, watch } from 'vue'
import { may } from '../rights'
import { Failure } from '../api'
import { diskPage, diskPlaces, diskProblem, diskTasks, diskTrash, validItem, workingView } from '../disk'
import { sleep } from './updates.js'

const page = 'Files & SSH'
const special = ['trash', 'star']
const most = 500 // One request names no more.
const parts = (list) => Array.from({ length: Math.ceil(list.length / most) }, (_, i) => list.slice(i * most, i * most + most))
const count = (n, one) => n + ' ' + one + (n === 1 ? '' : 's')

export function siteDisk({ s, c, curr, fsUI, editing, note, confirm, form, modal, open, openFile, dismiss, inlineAt, Icon, publish }) {
  const blank = () => ({
    site: '', ready: false, reading: false, readError: '', failed: '', busy: '', upgrade: '', image: false, uploadsOff: false, editable: false, working: null, starting: false, maxFile: 0, maxText: 0, pieceSize: 0, readSize: 0,
    places: [], known: {}, kids: {}, items: [], next: null, cut: false, stars: [], tasks: []
  })
  const m = reactive(blank())
  // The limits are those of the server, so an upload or an open text of the site
  // before still needs them.
  const empty = (site = '') => {
    const { maxFile, maxText, pieceSize, readSize } = m
    Object.assign(m, blank(), { site, maxFile, maxText, pieceSize, readSize })
  }
  const jobs = reactive([]) // Uploads and downloads of this page.
  let session = new AbortController(), reading = new AbortController(), polling = false

  const ask = (verb, body = {}, signal = session.signal, piece) => c.diskRequest(verb, m.site, signal, body, piece)
  const here = (site = m.site) => !s.login && s.area === 'site' && s.page === page && s.sid === site && m.site === site
  // Another site can be open when an answer arrives.
  const still = (site, work) => (x) => { if (!s.login && m.site === site) return work(x) }
  function wrong(e) {
    if (s.login || e?.name === 'AbortError') return
    m.failed = diskProblem(e)
    if (e instanceof Failure && ['not_found', 'folder_gone', 'files_busy'].includes(e.code)) void refresh()
  }
  // Runs one thing that somebody asked for, and says at the top why it failed.
  const run = (work) => async (...args) => {
    const site = m.site
    m.failed = ''
    try { return await work(...args) } catch (e) { still(site, wrong)(e) }
  }

  const place = (x) => m.places.find((p) => p.id === x.place)
  // A result of a search or a starred file says only its path.
  function placeOf(x, folder) {
    if (folder && !special.includes(fsUI.dir)) return m.known[fsUI.dir]?.place
    const inside = m.places.filter((p) => (x.owner !== undefined) === (p.kind === 'release') && (folder + '/').startsWith(p.at + '/'))
    return inside.sort((a, b) => b.at.length - a.at.length)[0]?.id
  }
  function take(x, dir) {
    const folder = x.path ?? dir?.at ?? ''
    const item = { ...x, folder, at: folder + '/' + x.name, place: dir?.place ?? placeOf(x, folder), star: m.stars.includes(x.id) }
    if (item.kind === 'folder') m.known[item.id] = { ...m.known[item.id], ...item }
    return item
  }
  function crumbs(path) {
    let above
    for (const { id, name } of path) {
      if (!above) above = m.known[id]
      else above = m.known[id] = { ...m.known[id], id, name, kind: 'folder', parent: above.id, place: above.place, folder: above.at, at: above.at + '/' + name }
      if (!above) return
    }
  }
  const setKids = (id, list) => { m.kids[id] = list.filter((x) => x.kind === 'folder').sort((a, b) => a.name.localeCompare(b.name)).map((x) => x.id) }

  // The folders in the tree, when somebody opens one.
  async function branch(id) {
    const site = m.site, found = []
    try {
      let from = 0
      do {
        const x = diskPage(await ask('list', { id, folders: true, from }))
        if (s.login || m.site !== site) return
        found.push(...x.items.map((item) => take(item, m.known[id])))
        from = x.next
      } while (from !== null && found.length < 1000)
      setKids(id, found)
    } catch { /* The list says what is wrong when the folder opens. */ }
  }

  // What the list shows depends on this.
  const wanted = () => JSON.stringify([m.site, fsUI.dir, fsUI.query.trim(), fsUI.sort, fsUI.desc, fsUI.picking])
  let shown = ''
  async function load(more = false) {
    if (!m.ready) return
    reading.abort()
    const flight = reading = new AbortController()
    const signal = AbortSignal.any([flight.signal, session.signal])
    const site = m.site, dir = fsUI.dir, query = fsUI.query.trim(), key = wanted()
    if (key !== shown) { m.items = []; m.next = null; m.cut = false; more = false }
    shown = key
    m.reading = !m.items.length
    try {
      let found = more ? [...m.items] : [], from = more ? m.next : 0, cut = false
      const ask = (verb, body) => c.diskRequest(verb, site, signal, body)
      const same = () => { signal.throwIfAborted(); if (m.site !== site) throw new DOMException('Another site is open.', 'AbortError') }
      if (dir === 'star') {
        for (const ids of parts(m.stars)) found.push(...(await ask('look', { ids })).items.filter(validItem))
        same()
        found = found.map((x) => take(x))
        if (query) found = found.filter((x) => x.name.toLowerCase().includes(query.toLowerCase()))
        from = null
      } else do {
        const x = dir === 'trash' ? diskTrash(await ask('trash-list', { ...(query && { query }), from }))
          : diskPage(await ask('list', { id: dir, ...(query && { query }), sort: fsUI.sort === 'age' ? 'modified' : fsUI.sort,
            // The youngest file was changed last.
            descending: (fsUI.sort === 'age') !== fsUI.desc, from, folders: fsUI.picking }))
        same()
        m.busy = x.busy
        if (x.path) crumbs(x.path)
        found.push(...(dir === 'trash' ? x.items : x.items.map((item) => take(item, m.known[dir]))))
        cut = cut || !!x.truncated
        from = x.next
      } while (from !== null && found.length < fsUI.limit)
      same()
      Object.assign(m, { items: found, next: from, cut, readError: '', reading: false })
      fsUI.checked = fsUI.checked.filter((id) => found.some((x) => x.id === id))
      if (m.known[dir] && !query) {
        // Folders come first, so a file after them says that these are all.
        if (from === null || found.some((x) => x.kind !== 'folder')) setKids(dir, found)
        else void branch(dir)
      }
      if (m.busy) void follow()
    } catch (e) {
      if (signal.aborted || s.login || m.site !== site) return
      m.reading = false
      const gone = e instanceof Failure && ['not_found', 'folder_gone'].includes(e.code)
      const top = m.places.find((p) => p.id === m.known[dir]?.place) || m.places[0]
      if (gone && top && top.id !== dir) {
        for (const id of Object.keys(m.kids)) if (m.kids[id].includes(dir)) m.kids[id] = m.kids[id].filter((x) => x !== dir)
        fm.visit(top.id)
        m.failed = diskProblem(e)
        return
      }
      Object.assign(m, { items: [], next: null, readError: diskProblem(e) })
    }
  }
  const refresh = () => load()
  // How the working copy compares with the version online. The server reads all
  // its files for that, so this asks after a change and not with every folder.
  let comparing, again
  async function compare() {
    if (!m.editable || !m.places.some((p) => p.kind === 'working')) return void (m.working = null)
    if (comparing === m.site) return void (again = true)
    const site = comparing = m.site
    try {
      do {
        again = false
        const x = workingView(await ask('working'))
        if (s.login || m.site !== site) return
        m.working = x
      } while (again)
    } catch (e) { still(site, (e) => { if (e?.name !== 'AbortError') m.working = { state: '', changed: false, text: '', problem: 'Could not compare the working copy. ' + diskProblem(e) } })(e) } finally { if (comparing === site) comparing = undefined }
  }

  // Somebody can come back from an SFTP program that changed the copy.
  globalThis.addEventListener?.('focus', () => {
    if (!here() || !m.ready || !m.editable) return
    // The first account also makes the copy.
    if (openFile.value || modal.value) void compare()
    else void enter(m.site)
  })

  // The folders of a site, once when the page opens and again after a while.
  async function start(site) {
    if (m.site !== site) {
      empty(site)
      try { m.stars = JSON.parse(localStorage.getItem('stars:' + site) || '[]').filter((x) => typeof x === 'string').slice(0, most) } catch {}
      Object.assign(fsUI, { limit: 200, dir: '', query: '', checked: [], expanded: [], tree: false })
      shown = ''
    }
    try {
      const x = diskPlaces(await ask('places'))
      if (s.login || m.site !== site) return
      Object.assign(m, x, { ready: true, readError: '' })
      for (const p of x.places) m.known[p.id] = { ...p, kind: 'folder', place: p.id, parent: '' }
      if (!special.includes(fsUI.dir) && !m.known[fsUI.dir]) {
        const first = (fsUI.picking && x.places.find((p) => p.kind === 'release')) || x.places[0]
        fsUI.dir = first?.id || 'trash'
        if (first) fsUI.expanded = [first.id]
      }
      return true
    } catch (e) { still(site, (e) => { m.readError = diskProblem(e) })(e) }
  }
  async function enter(site) {
    if (!await start(site) || !here(site)) return
    void compare()
    await load()
    void follow()
  }

  // Copies and ZIP files run on the server, and so does what files wait for.
  async function follow() {
    if (polling) return
    polling = true
    const site = m.site
    try {
      for (let wait = 0; here(site); ) {
        await sleep(wait, session.signal)
        if (!here(site)) break
        const before = m.tasks, known = begun
        const now = diskTasks(await ask('tasks'))
        if (m.site !== site) break
        wait = 0
        if (known !== begun) continue // One began meanwhile.
        m.tasks = now
        for (const t of now) if (t.state !== 'running' && before.some((x) => x.id === t.id && x.state === 'running') && !own(t)) ended(t)
        const runs = now.some((t) => t.state === 'running' && !own(t))
        if (m.busy) {
          const x = diskPlaces(await ask('places'))
          if (m.site !== site) break
          m.busy = x.busy
        }
        if (!runs && !m.busy) break
        wait = runs ? 1500 : 5000
      }
    } catch { /* The next visit reads them again. */ } finally {
      polling = false
      if (!s.login && m.site !== site && here(m.site)) void follow()
    }
  }
  // The editor says itself what became of a save.
  const edits = new Set()
  const own = (t) => edits.has(t.id) || jobs.some((j) => j.task === t.id)
  const started = {}
  let begun = 0
  // The page shows a finished copy if nobody does something else meanwhile.
  function ended(t) {
    delete m.kids[t.folder]
    if (!here()) return
    void compare()
    const idle = !modal.value && !openFile.value && !editing.value && !fsUI.checked.length && !fsUI.query && !fsUI.picking
    if (t.state === 'done' && idle && started[t.id] === fsUI.dir && t.folder !== fsUI.dir) fm.visit(t.folder)
    else void refresh()
  }
  async function begin(verb, body) {
    const site = m.site, [t] = diskTasks({ items: [await ask(verb, body)] })
    if (s.login || m.site !== site) return
    begun++
    started[t.id] = fsUI.dir
    m.tasks = [t, ...m.tasks.filter((x) => x.id !== t.id)]
    fsUI.checked = []
    void follow()
  }

  function keepStars(list) {
    m.stars = list.slice(-most)
    for (const x of m.items) x.star = m.stars.includes(x.id)
    try { localStorage.setItem('stars:' + m.site, JSON.stringify(m.stars)) } catch {}
  }
  // A changed file has a new id. The answer has the files in their order.
  function follows(ids, items, refused = []) {
    const done = ids.filter((id) => !refused.some((x) => x.id === id))
    if (done.length === items.length && done.some((id) => m.stars.includes(id)))
      keepStars(m.stars.map((id) => done.includes(id) ? items[done.indexOf(id)].id : id))
  }
  // One change of many entries, and what became of each.
  async function change(verb, ids, body = {}) {
    // Two sites can have entries with the same id.
    const site = m.site, signal = session.signal
    let changed = 0
    const refused = []
    for (const some of parts(ids)) {
      const x = await c.diskRequest(verb, site, signal, { ...body, ids: some })
      if (m.site !== site) throw new DOMException('Another site is open.', 'AbortError')
      changed += x.changed
      refused.push(...(x.refused || []))
      if (['mode', 'move'].includes(verb)) follows(some, x.items || [], x.refused)
    }
    if (refused.length) m.failed = refused.slice(0, 3).map((x) => x.name + ': ' + diskProblem({ code: x.code })).join(' ') +
      (refused.length > 3 ? ' And ' + count(refused.length - 3, 'other') + '.' : '')
    return changed
  }
  async function done(text, ...folders) {
    fsUI.checked = []
    for (const id of folders) delete m.kids[id]
    for (const id of folders) if (id !== fsUI.dir && fsUI.expanded.includes(id)) void branch(id)
    if (text) note(text)
    void compare()
    await refresh()
  }

  // One piece after the other. The last one can be sent again, so a lost answer
  // does not matter.
  async function send(site, t, blob, signal, progress = () => {}) {
    const ask = (verb, body, piece) => c.diskRequest(verb, site, signal, body, piece)
    for (let again = 0, next = t.next, size = m.pieceSize; next * size < blob.size;) {
      try {
        const [x] = diskTasks({ items: [await ask('piece', blob.slice(next * size, (next + 1) * size), { task: t.id, number: next })] })
        if (x.state !== 'running') throw new Failure(409, 'stopped')
        if (x.next <= next) throw new Failure()
        next = x.next
        again = 0
        progress(x.done)
      } catch (e) {
        if (!(e instanceof Failure || e?.name === 'TimeoutError' || e instanceof TypeError) || signal.aborted || ++again > 10) throw e
        if (e.code === 'piece_order') {
          const now = diskTasks(await ask('tasks', {})).find((x) => x.id === t.id)
          if (now?.state !== 'running') throw new Failure(409, 'stopped')
          next = now.next
        } else if (e.code === 'busy' || !e.status) await sleep(1000 * Math.max(1, e.delay || 0), signal)
        else throw e
      }
    }
    try { return diskTasks({ items: [await ask('finish', { task: t.id })] })[0] } catch (e) {
      if (e.status || signal.aborted) throw e
      const now = diskTasks(await ask('tasks', {})).find((x) => x.id === t.id)
      if (now?.state !== 'done') throw e
      return now
    }
  }
  async function upload(site, body, blob, signal, began, progress) {
    const [t] = diskTasks({ items: [await c.diskRequest('upload', site, signal, { ...body, size: blob.size })] })
    began?.(t.id)
    try { return await send(site, t, blob, signal, progress) } catch (e) {
      // Nothing waits for the rest of it.
      if (!s.login) c.diskRequest('cancel', site, session.signal, { task: t.id }).catch(() => {})
      throw e
    }
  }
  function job(name, bytes) {
    const flight = new AbortController()
    jobs.unshift({ site: m.site, id: crypto.randomUUID(), name, bytes, state: 'running', progress: 0, task: '', stop: () => flight.abort() })
    const j = jobs[0]
    return { j, signal: AbortSignal.any([flight.signal, session.signal]), progress: (n) => { j.progress = bytes ? Math.min(100, Math.floor(n * 100 / bytes)) : 0 } }
  }
  const over = 'Use SFTP for larger files.'
  // Asks about a name that is taken, when nothing else is open.
  async function clash(site, name, signal, all) {
    while (modal.value && !signal.aborted && here(site)) await sleep(300, signal)
    if (!here(site)) return ''
    return new Promise((resolve) => {
      let answered = false
      open({
        kind: 'conflict', title: name + ' already exists', values: { all: false },
        choose(action, every) { answered = true; if (every) all(action); resolve(action); dismiss() },
        // The page is gone, so nobody can answer for the files after this one.
        left() { if (!answered) { all('Skip'); resolve('Skip') } }
      })
    })
  }
  let queue = Promise.resolve()

  async function bytesOf(f, signal, progress = () => {}) {
    const site = m.site, out = []
    for (let at = 0; at < f.size;) {
      const part = await c.diskRequest('read', site, signal, { id: f.id, version: f.version, at })
      if (!part.byteLength) throw new Failure(409, 'file_changed')
      out.push(part)
      at += part.byteLength
      progress(at)
    }
    return out
  }
  // The version before the last change is in the trash.
  async function before(file) {
    try {
      const list = diskTrash(await ask('trash-list', { query: file.name }))
      const old = list.items.find((x) => x.reason === 'edited' && x.oldPath === file.at)
      const text = old && (await ask('trash-open', { id: old.id })).text
      if (typeof text === 'string') file.versions = [lines(text)]
    } catch { /* Only the button is missing then. */ }
  }
  // The editor ends a line with \n. A file with \r\n in every line keeps it, and
  // in a mixed file each \r stays where it is.
  const windows = (text) => /\r\n/.test(text) && !/(^|[^\r])\n/.test(text)
  const lines = (text) => windows(text) ? text.replace(/\r\n/g, '\n') : text

  // The page with the copy as its folder.
  async function openCopy(site) {
    const x = diskPlaces(await ask('places'))
    if (s.login || m.site !== site) return
    Object.assign(m, x, { kids: {} })
    for (const p of x.places) m.known[p.id] = { ...p, kind: 'folder', place: p.id, parent: '' }
    const copy = x.places.find((p) => p.kind === 'working')
    if (copy && here(site)) fm.visit(copy.id)
  }
  const fm = reactive({
    get items() { return m.items },
    get loading() { return !m.readError && (!m.ready || m.reading) },
    get error() { return m.readError || m.failed },
    get busy() { return m.upgrade ? 'Run ' + m.upgrade + ' on the server to change files here.' : m.busy },
    get image() { return m.image },
    // A static site. Its files change in a copy that visitors do not see.
    get editable() { return m.editable },
    get working() { return m.places.some((p) => p.kind === 'working') ? m.working || { state: '', changed: false, text: 'Comparing with the version online…', problem: '' } : null },
    get starting() { return m.starting },
    startEditing: run(async () => {
      if (m.starting) return
      const site = m.site
      m.starting = true
      try {
        const x = workingView(await ask('edit'))
        if (m.site === site) m.working = x
        await openCopy(site)
      } finally { if (m.site === site) m.starting = false }
    }),
    discardEdits() {
      confirm('Discard unpublished changes?', 'The working copy gets the files of the version online again. Your changes since then are lost.', 'Discard changes', run(async () => {
        const site = m.site, x = workingView(await ask('reset'))
        if (m.site === site) m.working = x
        await openCopy(site)
        note('Changes discarded')
      }), { danger: true })
    },
    publishEdits() { if (curr.value?.id === m.site) publish(curr.value) },
    get uploadsOff() { return m.uploadsOff },
    get transfers() {
      return [...jobs.filter((j) => j.site === m.site), ...m.tasks.filter((t) => !own(t)).map((t) => ({
        id: t.id, name: t.kind === 'upload' ? t.name : { copy: 'Copy', compress: 'Compress', extract: 'Extract' }[t.kind] + ' ' + t.name,
        bytes: t.bytes, state: t.text, progress: t.bytes ? Math.min(100, Math.floor(t.done * 100 / t.bytes)) : 0
      }))]
    },
    clearFinished: run(async () => {
      for (let i = jobs.length - 1; i >= 0; i--) if (jobs[i].site === m.site && jobs[i].state !== 'running') jobs.splice(i, 1)
      const site = m.site, left = diskTasks(await ask('clear'))
      if (m.site === site) m.tasks = left
    }),
    cancel: run(async (id) => {
      const mine = jobs.find((j) => j.id === id)
      if (mine) return mine.stop()
      const site = m.site, [t] = diskTasks({ items: [await ask('cancel', { task: id })] })
      if (m.site === site) m.tasks = m.tasks.map((x) => x.id === id ? t : x)
    }),
    by: (id) => m.items.find((x) => x.id === id) || m.known[id],
    path(id) {
      const out = []
      for (let f = m.known[id]; f && out.length < 100; f = m.known[f.parent]) out.unshift(f)
      return out
    },
    locked: (f) => !f.trash && !place(f)?.writable,
    owner: (f) => f.owner ?? 'site',
    mode: (f) => f.mode,
    get dir() { return m.known[fsUI.dir] },
    get write() { return !this.busy && !!this.dir && !this.locked(this.dir) },
    get roots() { return m.places.filter((p) => !fsUI.picking || p.kind === 'release').map((p) => m.known[p.id]) },
    get tree() {
      const out = []
      const walk = (f, depth) => {
        const kids = m.kids[f.id]?.map((id) => m.known[id]).filter(Boolean)
        out.push({ f, depth, branch: kids ? kids.length > 0 : f.items !== 0 })
        if (kids && fsUI.expanded.includes(f.id)) kids.forEach((x) => walk(x, depth + 1))
      }
      this.roots.forEach((f) => walk(f, 0))
      return out
    },
    get list() { return m.items },
    get more() { return m.next !== null },
    get truncated() { return m.cut },
    get picked() { return m.items.filter((f) => fsUI.checked.includes(f.id)) },
    get modifiable() { return !this.busy && fsUI.dir !== 'trash' && this.picked.every((f) => !this.locked(f)) },
    // A search can show a folder and what is in it.
    get selectedRoots() { return this.picked.filter((x) => !this.picked.some((y) => x.at.startsWith(y.at + '/'))) },
    get places() { return m.places.filter((p) => p.writable).map((p) => p.at) },
    // The trash has the newest first, and the server sorts the rest.
    get fixedOrder() { return special.includes(fsUI.dir) },
    full: (x) => x.at,
    where: (x) => x.folder,
    icon: (x) => ({ folder: 'folder', image: 'image', text: x.name.endsWith('.csv') ? 'sheet' : 'file-text', archive: 'file-archive', binary: 'file', special: 'lock' })[x.kind],
    size(x) {
      if (x.kind === 'folder') return x.items === undefined ? '' : x.items >= 1000 ? '1,000+ items' : count(x.items, 'item')
      const [scale, unit] = x.size >= 1e6 ? [1e6, 'MB'] : x.size >= 1000 ? [1000, 'KB'] : [1, 'B']
      return Math.round(x.size * 10 / scale) / 10 + ' ' + unit
    },
    age(x) {
      const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(x.modified).setHours(0, 0, 0, 0)) / 86400000)
      return days <= 0 ? 'Today' : days === 1 ? 'Yesterday' : days < 31 ? days + ' days ago' : x.modified.slice(0, 10)
    },
    sort(k) {
      if (this.fixedOrder) return
      if (fsUI.sort === k) fsUI.desc = !fsUI.desc
      else Object.assign(fsUI, { sort: k, desc: false })
    },
    all() {
      const every = m.items.filter((x) => x.kind !== 'special')
      fsUI.checked = this.picked.length === every.length ? [] : every.map((x) => x.id)
    },
    visit(id) {
      if (editing.value?.key.startsWith('rename')) editing.value = null
      const old = shown
      m.failed = ''
      Object.assign(fsUI, { limit: 200, dir: id, checked: [], query: '', tree: false })
      for (const x of this.path(id)) {
        if (!fsUI.expanded.includes(x.id)) fsUI.expanded.push(x.id)
        if (x.id !== id && !m.kids[x.id]) void branch(x.id)
      }
      if (wanted() === old) void refresh()
    },
    toggle(id) {
      const opens = !fsUI.expanded.includes(id)
      fsUI.expanded = opens ? [...fsUI.expanded, id] : fsUI.expanded.filter((n) => n !== id)
      if (opens && !m.kids[id]) void branch(id)
    },
    invalid(name, parent, except) {
      if (!name?.trim() || name.trim() !== name || ['.', '..'].includes(name) || /[/\\\p{Cc}]/u.test(name) || name.length > 120)
        return 'Use a single file name with up to 120 characters.'
      if (m.items.some((x) => x.parent === parent && x.id !== except && x.name === name)) return 'That name is already in use here.'
    },
    create(kind) {
      if (!this.write) return
      const folder = kind === 'folder', to = fsUI.dir
      form(folder ? 'New folder' : 'New file', ['Name'], { Name: folder ? 'untitled' : 'notes.txt' }, run(async (v) => {
        const x = await ask('create', { to, name: v.Name, kind: folder ? 'folder' : 'file' })
        await done('Created ' + v.Name)
        if (!folder && validItem(x) && here() && fsUI.dir === to) await fm.inspect(take(x, m.known[to]), true)
      }), 'Create', this.full(this.dir))
      modal.value.validate = (v) => fm.invalid(v.Name, to)
    },
    rename(f) {
      form('Rename', ['Name'], { Name: f.name }, run(async (v) => {
        if (v.Name === f.name) return
        const x = await ask('rename', { id: f.id, name: v.Name })
        follows([f.id], [x])
        await done('Item renamed', f.parent)
      }), 'Rename')
      modal.value.validate = (v) => fm.invalid(v.Name, f.parent, f.id)
    },
    changeMode() {
      const files = this.picked, ids = files.map((x) => x.id)
      form('Change permissions', ['Mode'], { Mode: files[0].mode }, run(async (v) => {
        const n = await change('mode', ids, { mode: v.Mode })
        await done('Permissions updated for ' + count(n, 'item'))
      }), 'Apply permissions', 'Enter four octal digits, for example 0640 for a file or 0750 for a folder. Changes apply to ' + files.length + ' selected items only.')
      modal.value.validate = (v) => !/^0[0-7]{3}$/.test(v.Mode) ? 'Use a value between 0000 and 0777.'
        : files.some((x) => x.kind === 'folder' ? v.Mode[1] !== '7' : !['6', '7'].includes(v.Mode[1])) ? 'Keep the owner’s read and write rights and folder access.' : ''
    },
    transfer: run(async (copy) => {
      const batch = fm.selectedRoots, ids = batch.map((x) => x.id), dir = fsUI.dir, site = m.site
      if (copy && ids.length > most) throw new Failure(409, 'too_many')
      const { folders, truncated } = await ask('targets')
      if (!here(site) || fsUI.dir !== dir || modal.value) return
      const free = folders.filter((x) => !batch.some((y) => (x.path + '/').startsWith(y.at + '/')) && (copy || batch.some((y) => y.folder !== x.path)))
      if (!free.length) { m.failed = 'There is no other folder for this.'; return }
      form(copy ? 'Copy to folder' : 'Move to folder', [['Destination', free.map((x) => x.path)]], { Destination: free[0].path }, run(async (v) => {
        const to = free.find((x) => x.path === v.Destination)
        if (copy) return begin('copy', { ids, to: to.id })
        const n = await change('move', batch.filter((x) => x.folder !== to.path).map((x) => x.id), { to: to.id })
        await done('Moved ' + count(n, 'item') + ' to ' + to.path, to.id, ...batch.map((x) => x.parent))
        if (here(site) && fsUI.dir === dir) fm.visit(to.id)
      }), copy ? 'Copy here' : 'Move here', 'Existing names are kept. Conflicting copies receive a number.' + (truncated ? ' Only the first 2,000 folders are listed.' : ''))
    }),
    compress() {
      const ids = this.selectedRoots.map((x) => x.id)
      if (ids.length > most) return void (m.failed = diskProblem({ code: 'too_many' }))
      const to = this.write ? this.dir : m.known[m.places.find((p) => p.writable).id]
      form('Compress selection', ['Archive name'], { 'Archive name': 'archive.zip' }, run((v) => begin('compress', { ids, to: to.id, name: v['Archive name'] })),
        'Compress', 'Creates a ZIP in ' + this.full(to) + '.')
      modal.value.validate = (v) => fm.invalid(v['Archive name'], to.id) || (!v['Archive name'].endsWith('.zip') ? 'Use the .zip extension.' : '')
    },
    extract: run((x) => begin('extract', { id: x.id })),
    erase(file) {
      confirm(file ? 'Delete ' + file.name + ' now?' : 'Empty trash?', 'These files cannot be restored.', file ? 'Delete now' : 'Empty trash', run(async () => {
        if (file) await change('delete', [file.id])
        else await ask('empty')
        await done(m.failed ? '' : 'Permanently deleted')
      }), { danger: true })
    },
    trash: run(async () => {
      const batch = fm.selectedRoots
      const n = await change('trash', batch.map((x) => x.id))
      await done('Moved ' + count(n, 'item') + ' to trash', ...batch.map((x) => x.parent))
    }),
    restore: run(async () => {
      const n = await change('restore', fm.picked.map((x) => x.id))
      m.kids = {}
      for (const id of fsUI.expanded) if (m.known[id]) void branch(id)
      await done('Restored ' + count(n, 'item'))
    }),
    upload(files) {
      if (!this.write) return
      const to = fsUI.dir, site = m.site
      let choice = ''
      for (const file of files) {
        const { j, signal, progress } = job(file.name, file.size)
        if (file.size > m.maxFile) { j.state = over; continue }
        const sendIt = async () => {
          signal.throwIfAborted()
          // A folder that is dropped here looks like a file.
          try { await file.slice(0, 1).arrayBuffer() } catch { j.state = 'This is a folder or cannot be read. Send a ZIP instead.'; return }
          const one = (how) => upload(site, { to, name: file.name, how }, file, signal, (id) => { j.task = id }, progress)
          let how = { Replace: 'replace', 'Keep both': 'both' }[choice] || 'new'
          try { await one(how) } catch (e) {
            if (e.code !== 'name_taken' || how !== 'new') throw e
            const answer = choice || await clash(site, file.name, signal, (every) => { choice = every })
            how = { Replace: 'replace', 'Keep both': 'both' }[answer]
            if (!how) { j.state = answer ? 'Skipped' : diskProblem(e); return }
            await one(how)
          }
          j.progress = 100
          j.state = 'Done'
          if (here(site)) void compare()
          if (here(site) && fsUI.dir === to) void refresh()
        }
        queue = queue.then(sendIt).catch((e) => { j.state = signal.aborted ? 'Cancelled' : diskProblem(e) })
      }
    },
    async download(f) {
      const { j, signal, progress } = job('Download ' + f.name, f.size)
      if (f.size > m.maxFile) { j.state = over; return }
      try {
        const link = document.createElement('a')
        // Never a type that a browser would open as a page.
        link.href = URL.createObjectURL(new Blob(await bytesOf(f, signal, progress), { type: 'application/octet-stream' }))
        link.download = f.name
        link.click()
        setTimeout(() => URL.revokeObjectURL(link.href), 5000)
        j.progress = 100
        j.state = 'Done'
      } catch (e) { j.state = signal.aborted ? 'Cancelled' : diskProblem(e) }
    },
    view(f) {
      if (fsUI.dir === 'trash') return this.options(f)
      if (f.kind === 'special') return
      if (f.kind === 'folder') return this.visit(f.id)
      if (f.kind === 'archive' && !this.busy && !this.locked(f)) return this.extract(f)
      if (['binary', 'archive'].includes(f.kind)) return this.download(f)
      return this.inspect(f)
    },
    inspect: run(async (f, edit = false) => {
      const site = m.site
      const x = await ask('open', { id: f.id })
      if (!validItem(x.item)) throw new Failure()
      const text = typeof x.text === 'string' ? x.text : null
      const item = { ...f, ...x.item }
      let blob
      if (text === null) {
        if (edit) { m.failed = 'Only a text up to 1 MB can be edited here. Use SFTP for this file.'; return }
        if (!/^image\/(png|jpeg|gif|webp)$/.test(x.picture) || item.size > m.maxFile) return fm.download(item)
        blob = new Blob(await bytesOf(item, session.signal), { type: x.picture })
      }
      if (!here(site) || modal.value) return
      if (openFile.value) {
        // One that is not saved can wait on another site.
        const { title, of, site: other } = openFile.value
        if (other !== site) confirm('Discard unsaved edits?', 'Your text in ' + title + ' of ' + of + ' is not saved.', 'Discard', () => {
          openFile.value = null
          void fm.inspect(f, edit)
        })
        return
      }
      const file = reactive({ ...item, kind: text === null ? 'image' : 'text', body: text === null ? '' : lines(text), versions: [], blob })
      const locked = !!fm.busy || fm.locked(f)
      let wide = text !== null && windows(text), newer
      // The next save names the version that this one made.
      async function kept(content, now) {
        const old = file.body
        try { now ??= await c.diskRequest('open', site, session.signal, { id: file.id }) } catch { /* The next save asks again. */ }
        const same = validItem(now?.item) && typeof now.text === 'string' && lines(now.text) === content
        Object.assign(file, same && now.item, { body: content, versions: [old] })
      }
      open({
        kind: file.kind === 'text' ? 'text' : 'inspect', site, of: curr.value.name, title: f.name, file, locked, original: file.body, editing: !locked, values: { content: file.body },
        // An earlier text can come from a file with other line ends.
        fit: (text) => wide ? text.replace(/\r\n/g, '\n') : text,
        reload(form) {
          Object.assign(file, newer.item)
          wide = newer.wide
          newer = undefined
          Object.assign(form, { draft: form.values.content, original: file.body, conflict: false, error: '' })
          form.values.content = file.body
        },
        async save({ content, asCopy, again }) {
          if (content === file.body && !asCopy && !newer) return { saved: true }
          const blob = new Blob([wide ? content.replace(/\n/g, '\r\n') : content])
          if (blob.size > m.maxText) return { error: 'Edit up to 1 MB of text.' }
          const signal = AbortSignal.any([session.signal, AbortSignal.timeout(180000)])
          try {
            const end = await upload(site, asCopy ? { to: file.parent, name: file.name, how: 'both' }
              : { to: file.parent, name: file.name, how: 'edit', id: file.id, version: file.version }, blob, signal, (id) => edits.add(id))
            if (end.state !== 'done') throw new Failure(409, 'stopped')
            if (m.site === site) void done(asCopy ? 'Saved as a new file' : 'Saved ' + file.name)
            if (!asCopy) await kept(content)
            return { saved: true }
          } catch (e) {
            if (e.code !== 'file_changed') return { error: diskProblem(e) + ' Your edits are still here.', gone: e.code === 'not_found' && !asCopy }
            const now = await c.diskRequest('open', site, signal, { id: file.id })
            if (!validItem(now.item) || typeof now.text !== 'string') return { error: 'This file was replaced by one that cannot be edited here. Your edits are still here.' }
            // The answer to an earlier save can be lost.
            if (lines(now.text) === content) {
              void done('Saved ' + file.name)
              wide = windows(now.text)
              newer = undefined
              kept(content, now)
              return { saved: true }
            }
            // The text is the one that this page knows, so nobody's work is lost.
            if (lines(now.text) === file.body && !again) {
              file.version = now.item.version
              wide = windows(now.text)
              newer = undefined
              return this.save({ content, again: true })
            }
            newer = { item: { ...now.item, body: lines(now.text) }, wide: windows(now.text) }
            return { conflict: true, error: 'This file changed since you opened it.' }
          }
        }
      })
      if (text !== null && !locked) await before(file)
    }),
    options(f) {
      fsUI.checked = [f.id]
      open({ kind: 'filemenu', title: f.name, file: f })
    },
    act(name, f) {
      dismiss()
      if (name === 'Open') this.view(f)
      if (name === 'Rename') inlineAt('rename' + f.id, () => this.rename(f))
      if (name === 'Edit') this.inspect(f, true)
      if (name === 'Star' || name === 'Unstar') {
        if (name === 'Star' && m.stars.length >= most) return void (m.failed = 'This browser remembers up to 500 starred files.')
        keepStars(name === 'Star' ? [...m.stars, f.id] : m.stars.filter((id) => id !== f.id))
        note(name === 'Star' ? 'Added to starred' : 'Removed from starred')
        if (fsUI.dir === 'star') void refresh()
      }
      if (name === 'Move') this.transfer(false)
      if (name === 'Copy') this.transfer(true)
      if (name === 'Compress') this.compress()
      if (name === 'Permissions') this.changeMode()
      if (name === 'Trash') this.trash()
      if (name === 'Restore') this.restore()
      if (name === 'Delete now') this.erase(f)
      if (name === 'Download') this.download(f)
    },
    actions(f) {
      if (fsUI.dir === 'trash') return this.busy ? [] : [['Restore', 'undo-2'], ['Delete now', 'trash-2']]
      const writable = !this.busy && !this.locked(f)
      return [
        ...(f.kind === 'binary' || f.kind === 'archive' && !writable ? [] : [['Open', 'eye']]),
        ...(writable && f.kind === 'text' ? [['Edit', 'pencil']] : []),
        [f.star ? 'Unstar' : 'Star', 'star'],
        ...(f.kind !== 'folder' ? [['Download', 'download']] : []),
        ...(!this.busy && this.places.length ? [['Copy', 'copy'], ['Compress', 'archive']] : []),
        ...(writable ? [['Rename', 'pencil-line'], ['Move', 'folder-input'], ['Permissions', 'lock'], ['Trash', 'trash-2']] : [])
      ]
    }
  })
  const fileActions = (f) => fm.actions(f).map(([name, icon]) => ({
    label: name, icon: () => h(Icon, { name: icon, size: 16 }), class: name === 'Trash' || name === 'Delete now' ? 'fileDanger' : undefined,
    onSelect: () => { fsUI.checked = [f.id]; setTimeout(() => fm.act(name, f), 10) }
  }))

  // Choosing the folder of the release that visitors reach.
  const release = () => m.site === curr.value?.id ? m.places.find((p) => p.kind === 'release') : undefined
  const picker = {
    get ready() { return m.ready && m.site === curr.value?.id },
    get reason() {
      return !this.ready || release() ? '' : m.image ? 'This site runs from an image. Type the folder.' : 'Deploy this site first. Then you can choose a folder of its version.'
    },
    get folder() {
      const top = release()?.at
      return fm.dir && top && fm.dir.place === release().id ? fm.dir.at.slice(top.length + 1) || '.' : '.'
    },
    // Opens the folder that is typed now, or the nearest one above it.
    async open(folder) {
      fsUI.picking = true
      let at = release()
      if (!at) return
      fm.visit(at.id)
      const visited = at.id
      for (const name of folder === '.' ? [] : folder.split('/').filter(Boolean)) {
        if (!m.kids[at.id]) await branch(at.id)
        const next = m.kids[at.id]?.map((id) => m.known[id]).find((x) => x?.name === name)
        if (!next) break
        at = next
      }
      if (fsUI.picking && fsUI.dir === visited && at.id !== visited) fm.visit(at.id)
    }
  }

  watch(() => s.login, (login) => {
    if (!login) return
    session.abort()
    session = new AbortController()
    queue = Promise.resolve()
    empty()
    jobs.splice(0)
    shown = ''
  }, { flush: 'sync' })
  watch([() => s.login, () => s.area, () => s.page, () => s.sid, () => curr.value?.detailLoaded], () => {
    if (s.page !== page) fsUI.picking = false
    const site = curr.value
    if (s.login || s.area !== 'site' || !site?.detailLoaded || site.id !== s.sid || !may('files.change')) return
    if (s.page === page) void enter(site.id)
    // Domain settings must know if there is a folder to choose from.
    else if (s.page === 'Settings' && site.type !== 4 && m.site !== site.id) void start(site.id)
  }, { immediate: true })
  let typing
  watch(wanted, (now, old) => {
    clearTimeout(typing)
    if (!here() || !m.ready || now === shown) return
    const typed = JSON.parse(now)[2] !== JSON.parse(old)[2] && JSON.parse(now)[2]
    typing = setTimeout(() => { if (here() && wanted() !== shown) void load() }, typed ? 300 : 0)
  })
  watch(() => fsUI.limit, (now, old) => { if (now > old && m.next !== null && wanted() === shown) void load(true) })

  return { fm, fileActions, picker }
}
