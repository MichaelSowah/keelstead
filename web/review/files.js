import { reactive, h } from 'vue'
import { newID } from './fixture.js'
import { snapshot, Icon } from '../dashboard/model.js'
import { beginWorking, changedWorking, workingRoot } from './workingCopy.js'
export function explorer({ curr, fsUI, editing, record, confirm, form, modal, open, dismiss, inlineAt, publish }) {
  function fileSet(a) {
    const items = []
    function add(id, parent, name, kind = 'folder', size = 0, age = 1, body = '') {
      items.push({
        id,
        parent,
        name,
        kind,
        size,
        age,
        body,
        mode: kind === 'folder' ? '0750' : '0640',
        star: false,
        versions: []
      })
    }
    add(1, 0, 'Uploads')
    add(2, 0, 'Release')
    add(3, 1, 'documents', 'folder', 0, 2)
    add(4, 1, 'media', 'folder', 0, 0)
    add(5, 1, 'reports', 'folder', 0, 4)
    add(6, 4, 'products')
    add(7, 2, 'public')
    add(8, 2, 'assets')
    add(9, 1, 'brand-cover.svg', 'image', 82, 1)
    add(10, 1, 'inventory.csv', 'text', 4, 0, 'sku,product,stock\nNL001,Notebook,151\nNL002,Desk lamp,73\n')
    add(
      11,
      1,
      'release-notes.md',
      'text',
      1,
      3,
      '# Release notes\n\nCheck media uploads after each deployment.\n'
    )
    add(12, 3, 'returns-policy.txt', 'text', 3, 1, 'Returns are accepted within 30 days.\n')
    add(13, 4, 'launch.svg', 'image', 413, 2)
    add(14, 6, 'notebook.svg', 'image', 125, 5)
    add(15, 5, 'orders.csv', 'text', 5, 7, 'month,orders\nOctober,256\nNovember,384\n')
    add(
      16,
      7,
      'index.html',
      'text',
      2,
      8,
      '<!doctype html>\n<title>' + a.name + '</title>\n<h1>Welcome</h1>\n'
    )
    if (a.php) add(22, 7, 'index.php', 'text', 1, 2, '<?php echo "Welcome";')
    if (a.type === 2) {
      add(23, 2, 'dist')
      add(24, 23, 'index.html', 'text', 2, 2, '<h1>Production build</h1>')
    }
    add(17, 8, 'screen.css', 'text', 8, 8, 'body { color: #182538; }\n')
    if (a.container) {
      add(19, 2, 'web')
      add(20, 19, 'public')
      add(
        21,
        20,
        a.php ? 'index.php' : 'index.html',
        'text',
        1,
        2,
        a.php ? '<?php echo "Welcome";' : '<h1>Welcome</h1>'
      )
    }
    add(
      18,
      2,
      'README.md',
      'text',
      1,
      8,
      '# ' + a.name + '\n\nBuilt in CI. Change source files in your repository.\n'
    )
    add(25, 1, 'large.dat', 'binary', 108000)
    add(26, 1, 'shortcut', 'special')
    for (let n = 1; n <= 205; n++) add(10000 + n, 5, 'report-' + n + '.txt', 'text', 1, 0, 'Report ' + n)
    for (const [i, row] of (a.ops.folders?.rows || []).entries())
      items.push({ ...items[0], id: 30 + i, name: row.path, locked: row.kind !== 'kept' })
    const files = items.filter((x) => {
      let root = x
      while (root.parent) root = items.find((y) => y.id === root.parent)
      return a.type === 2 ? root.id === 2 : root.id === 2 ? !!a.project : a.id !== 105
    })
    for (const x of files) {
      if (/\.(svg|html?)$/i.test(x.name)) x.kind = 'binary'
      try {
        x.star = localStorage.getItem('star:' + a.id + ':' + x.id) === 'yes'
      } catch {}
    }
    return files
  }
  const jobs = reactive([])
  function start(name, work, bytes = 0) {
    const site = curr.value
    jobs.unshift({ site: site.id, id: newID(), name, bytes, state: 'running', progress: 0 })
    const job = jobs[0]
    if (bytes > 100000000) {
      job.state = 'Use SFTP for larger files.'
      return
    }
    const timer = setInterval(() => {
      if (site !== curr.value || job.state !== 'running') {
        clearInterval(timer)
        job.state = 'Cancelled'
        return
      }
      job.progress += 10
      if (job.progress === 100) {
        clearInterval(timer)
        try {
          job.state = work() || 'Done'
        } catch {
          job.state = 'Could not complete this operation.'
        }
      }
    }, 130)
  }
  const fm = reactive({
    get items() {
      return curr.value?.disk || []
    },
    get busy() {
      return (
        curr.value.filesBusy ||
        (curr.value.id === 104 ? 'A staging copy is being made. Files can be changed when it is done.' : '')
      )
    },
    get transfers() {
      return jobs.filter((j) => j.site === curr.value.id)
    },
    clearFinished() {
      for (let i = jobs.length - 1; i >= 0; i--) {
        if (jobs[i].site === curr.value.id && jobs[i].state !== 'running') jobs.splice(i, 1)
      }
    },
    cancel(id) {
      const j = jobs.find((x) => x.id === id)
      if (j) j.state = 'Cancelled'
    },
    get editable() {
      return curr.value.type === 2 && !curr.value.staging
    },
    get working() {
      if (!this.by(workingRoot)) return null
      const online = 'r' + curr.value.rev, changed = changedWorking(curr.value)
      const program = this.items.find((x) => !x.trash && x.name.endsWith('.php') && this.path(x.id)[0].id === workingRoot)
      return {
        changed,
        text: changed ? 'Unpublished changes. Visitors still get ' + online + '.' : 'The same files as ' + online + '. Visitors see a change after you publish it.',
        problem: program ? 'This cannot be published: ' + program.name + '. Rename or remove it.' : ''
      }
    },
    startEditing() {
      beginWorking(curr.value)
      this.visit(workingRoot)
    },
    publishEdits() {
      publish(curr.value)
    },
    discardEdits() {
      confirm(
        'Discard unpublished changes?',
        'The working copy gets the files of the version online again. Your changes since then are lost.',
        'Discard changes',
        () => this.startEditing(),
        { danger: true }
      )
    },
    get image() {
      return curr.value.type !== 2 && !this.by(2)
    },
    get uploadsOff() {
      return this.image && !this.by(1)
    },
    by(id) {
      return this.items.find((x) => x.id === id)
    },
    children(id) {
      return this.items.filter((x) => x.parent === id)
    },
    path(id) {
      const arr = []
      let f = this.by(id)
      while (f) {
        arr.unshift(f)
        f = this.by(f.parent)
      }
      return arr
    },
    hidden(f) {
      return this.path(f.id).some((x) => x.trash)
    },
    locked(f) {
      const root = this.path(f.id)[0]
      return root?.id === 2 || !!root?.locked
    },
    get dir() {
      return this.by(fsUI.dir)
    },
    get write() {
      return !this.busy && !!this.dir && !this.locked(this.dir)
    },
    get folders() {
      return this.items.filter((x) => x.kind === 'folder' && !this.hidden(x))
    },
    get roots() {
      return this.folders.filter((x) => !x.parent && (!fsUI.picking || x.id === 2))
    },
    get tree() {
      const lines = []
      const walk = (f, depth) => {
        const sub = this.folders.filter((x) => x.parent === f.id)
        lines.push({ f, depth, branch: sub.length > 0 })
        if (fsUI.expanded.includes(f.id)) sub.forEach((x) => walk(x, depth + 1))
      }
      this.roots.forEach((f) => walk(f, 0))
      return lines
    },
    get list() {
      return this.matches.slice(0, fsUI.limit)
    },
    get more() {
      return this.matches.length > this.list.length
    },
    get truncated() {
      return !!fsUI.query && this.items.length > 10000
    },
    get matches() {
      const q = fsUI.query.trim().toLowerCase()
      const data = (q ? this.items.slice(0, 10000) : this.items).filter((f) => {
        if (!f.parent) return false
        if (fsUI.dir === 'trash') return f.trash && f.name.toLowerCase().includes(q)
        if (this.hidden(f)) return false
        if (fsUI.dir === 'star' && !f.star) return false
        if (this.dir && (q ? !this.path(f.parent).some((x) => x.id === fsUI.dir) : f.parent !== fsUI.dir))
          return false
        return f.name.toLowerCase().includes(q)
      })
      const k = fsUI.sort
      return data.sort(
        (a, b) =>
          Number(b.kind === 'folder') - Number(a.kind === 'folder') ||
          (fsUI.desc ? -1 : 1) * (k === 'name' ? a.name.localeCompare(b.name) : a[k] - b[k])
      )
    },
    get picked() {
      return this.list.filter((f) => fsUI.checked.includes(f.id))
    },
    get modifiable() {
      return !this.busy && fsUI.dir !== 'trash' && this.picked.every((f) => !this.locked(f))
    },
    get selectedRoots() {
      return this.picked.filter((x) => !this.path(x.parent).some((y) => fsUI.checked.includes(y.id)))
    },
    get places() {
      return this.folders
        .filter((x) => !this.locked(x) && !this.path(x.id).some((y) => fsUI.checked.includes(y.id)))
        .map((x) => this.full(x))
    },
    owner(f) {
      return this.locked(f) ? 'release' : curr.value.user
    },
    mode(f) {
      return this.locked(f) ? (f.kind === 'folder' ? '0550' : '0440') : f.mode
    },
    where(x) {
      return this.full(this.by(x.parent))
    },
    full(x) {
      return (
        '/' +
        this.path(x.id)
          .map((y) => y.name)
          .join('/')
      )
    },
    icon(x) {
      return {
        folder: 'folder',
        image: 'image',
        text: x.name.endsWith('.csv') ? 'sheet' : 'file-text',
        archive: 'file-archive',
        binary: 'file',
        special: 'lock'
      }[x.kind]
    },
    size(x) {
      return x.kind === 'folder'
        ? this.children(x.id).filter((y) => !y.trash).length +
            ' item' +
            (this.children(x.id).filter((y) => !y.trash).length === 1 ? '' : 's')
        : x.size + ' KB'
    },
    age(x) {
      return x.age === 0 ? 'Today' : x.age === 1 ? 'Yesterday' : x.age + ' days ago'
    },
    sort(k) {
      if (fsUI.sort === k) fsUI.desc = !fsUI.desc
      else {
        fsUI.sort = k
        fsUI.desc = false
      }
    },
    all() {
      fsUI.checked =
        this.picked.length === this.list.filter((x) => x.kind !== 'special').length
          ? []
          : this.list.filter((x) => x.kind !== 'special').map((x) => x.id)
    },
    visit(id) {
      if (editing.value?.key.startsWith('rename')) editing.value = null
      fsUI.limit = 200
      fsUI.dir = id
      fsUI.checked = []
      fsUI.query = ''
      fsUI.tree = false
      for (const x of this.path(id)) if (!fsUI.expanded.includes(x.id)) fsUI.expanded.push(x.id)
    },
    toggle(id) {
      fsUI.expanded = fsUI.expanded.includes(id)
        ? fsUI.expanded.filter((n) => n !== id)
        : [...fsUI.expanded, id]
    },
    invalid(name, parent, except) {
      if (
        !name?.trim() ||
        name.trim() !== name ||
        name === '.' ||
        name === '..' ||
        name.includes('/') ||
        name.includes('\\') ||
        name.length > 120
      )
        return 'Use a single file name with up to 120 characters.'
      if (
        this.children(parent).some(
          (x) => x.id !== except && !x.trash && x.name.toLowerCase() === name.toLowerCase()
        )
      )
        return 'That name is already in use here.'
    },
    unique(name, parent) {
      let alt = name,
        n = 1
      while (this.children(parent).some((x) => x.name.toLowerCase() === alt.toLowerCase() && !x.trash))
        alt = name + ' (' + n++ + ')'
      return alt
    },
    done(text) {
      fsUI.checked = []
      fsUI.query = ''
      record(text)
    },
    create(kind) {
      if (!this.write) return
      const folder = kind === 'folder',
        target = fsUI.dir
      form(
        folder ? 'New folder' : 'New file',
        ['Name'],
        { Name: folder ? 'untitled' : 'notes.txt' },
        (v) => {
          const x = {
            id: newID(),
            name: v.Name,
            parent: target,
            kind,
            mode: folder ? '0750' : '0640',
            size: 0,
            age: 0,
            versions: [],
            body: ''
          }
          this.items.push(x)
          this.done('Created ' + v.Name)
          if (!folder) this.inspect(this.by(x.id))
        },
        'Create',
        this.full(this.dir)
      )
      modal.value.validate = (v) => this.invalid(v.Name, target)
    },
    rename(f) {
      form(
        'Rename',
        ['Name'],
        { Name: f.name },
        (v) => {
          f.name = v.Name
          this.done('Item renamed')
        },
        'Rename'
      )
      modal.value.validate = (v) => this.invalid(v.Name, f.parent, f.id)
    },
    changeMode() {
      const files = this.picked
      form(
        'Change permissions',
        ['Mode'],
        { Mode: files[0].mode },
        (v) => {
          for (const x of files) x.mode = v.Mode
          this.done('Permissions updated')
        },
        'Apply permissions',
        'Enter four octal digits, for example 0640 for a file or 0750 for a folder. Changes apply to ' +
          files.length +
          ' selected items only.'
      )
      modal.value.validate = (v) =>
        /^0[0-7]{3}$/.test(v.Mode)
          ? files.some((x) => (x.kind === 'folder' ? v.Mode[1] !== '7' : !['6', '7'].includes(v.Mode[1])))
            ? 'Keep the owner’s read and write rights and folder access.'
            : ''
          : 'Use a value between 0000 and 0777.'
    },
    pack(f) {
      const x = { ...snapshot(f), blob: f.blob, payload: f.payload }
      x.sub = this.children(f.id)
        .filter((y) => !y.trash)
        .map((y) => this.pack(y))
      return x
    },
    unpack(x, id) {
      const item = {
        ...snapshot(x),
        blob: x.blob,
        payload: x.payload,
        id: newID(),
        parent: id,
        name: this.unique(x.name, id),
        age: 0,
        star: false
      }
      delete item.sub
      this.items.push(item)
      x.sub?.forEach((y) => this.unpack(y, item.id))
    },
    transfer(copy) {
      const batch = this.selectedRoots,
        paths = this.places
      form(
        copy ? 'Copy to folder' : 'Move to folder',
        [['Destination', paths]],
        { Destination: paths[0] },
        (v) => {
          const dest = this.folders.find((x) => this.full(x) === v.Destination)
          start(copy ? 'Copy' : 'Move', () => {
            for (const x of batch) {
              if (copy) this.unpack(this.pack(x), dest.id)
              else if (x.parent !== dest.id) {
                x.name = this.unique(x.name, dest.id)
                x.parent = dest.id
              }
            }
            this.visit(dest.id)
            this.done(copy ? 'Copied to ' + dest.name : 'Moved to ' + dest.name)
          })
        },
        copy ? 'Copy here' : 'Move here',
        'Existing names are kept. Conflicting copies receive a number.'
      )
    },
    compress() {
      const dest = this.write ? fsUI.dir : this.roots.find((x) => !this.locked(x)).id,
        batch = this.selectedRoots
      form(
        'Compress selection',
        ['Archive name'],
        { 'Archive name': 'archive.zip' },
        (v) => {
          start('Compress', () => {
            const payload = batch.map((x) => this.pack(x))
            this.items.push({
              id: newID(),
              parent: dest,
              name: v['Archive name'],
              mode: '0640',
              kind: 'archive',
              payload,
              age: 0,
              size: Math.max(1, Math.round(JSON.stringify(payload).length / 1000))
            })
            this.visit(dest)
            this.done('Archive created')
          })
        },
        'Compress',
        'Creates a simulated ZIP in ' + this.full(this.by(dest)) + '.'
      )
      modal.value.validate = (v) =>
        this.invalid(v['Archive name'], dest) ||
        (!v['Archive name'].endsWith('.zip') ? 'Use the .zip extension.' : '')
    },
    extract(x) {
      start('Extract', () => {
        const id = newID()
        this.items.push({
          id,
          parent: x.parent,
          name: this.unique(x.name.slice(0, -4), x.parent),
          kind: 'folder',
          mode: '0750',
          age: 0
        })
        x.payload.forEach((y) => this.unpack(y, id))
        this.visit(x.parent)
        this.done('Archive extracted')
      })
    },
    binCopy(copy, f) {
      this.items.push({
        ...copy,
        oldPath: this.full(f),
        trash: true,
        expiresAt: new Date(Date.now() + 30 * 86400000).toISOString().slice(0, 10)
      })
    },
    bin(x) {
      x.oldPath = this.full(x)
      x.expiresAt = new Date(Date.now() + 30 * 86400000).toISOString().slice(0, 10)
      x.trash = true
    },
    erase(file) {
      const batch = file ? [file] : this.items.filter((x) => x.trash)
      confirm(
        file ? 'Delete ' + file.name + ' now?' : 'Empty trash?',
        'These files cannot be restored.',
        file ? 'Delete now' : 'Empty trash',
        () => {
          const ids = new Set(batch.map((x) => x.id))
          curr.value.disk = this.items.filter((x) => !this.path(x.id).some((y) => ids.has(y.id)))
          this.done('Permanently deleted')
        },
        { danger: true }
      )
    },
    trash() {
      for (const x of this.selectedRoots) this.bin(x)
      this.done('Moved to trash')
    },
    restore() {
      const batch = this.picked
      for (const x of batch) {
        if (!this.by(x.parent) || this.hidden(this.by(x.parent)))
          x.parent = this.roots.find((y) => !this.locked(y)).id
        x.name = this.unique(x.name, x.parent)
        x.trash = false
      }
      this.done('Restored ' + batch.length + ' items')
    },
    async upload(files) {
      if (!this.write) return
      const parent = fsUI.dir,
        site = curr.value
      let choice
      for (const file of files) {
        const name = file.name
        if (file.size > 100000000) {
          start(name, () => {}, file.size)
          continue
        }
        const kind =
          /\.(png|webp|gif|jpe?g)$/i.test(name) && /^image\/(png|webp|gif|jpeg)$/.test(file.type)
            ? 'image'
            : file.size <= 1000000 && /\.(txt|csv|js|css|md|php|json|log)$/i.test(name)
              ? 'text'
              : 'binary'
        const body = kind === 'text' ? await file.text() : ''
        if (site !== curr.value) return
        const prior = this.children(parent).find(
          (x) => !x.trash && x.name.toLowerCase() === name.toLowerCase()
        )
        let how = choice
        if (prior && !how) {
          let answered = false
          how = await new Promise((resolve) =>
            open({
              kind: 'conflict',
              title: name + ' already exists',
              values: { all: false },
              choose(action, all) {
                answered = true
                if (all) choice = action
                resolve(action)
                dismiss()
              },
              left() {
                if (answered) return
                // The page is gone, so no further question can be answered.
                choice = 'Skip'
                resolve('Skip')
              }
            })
          )
          if (site !== curr.value) return
        }
        if (prior && how === 'Skip') continue
        start(
          name,
          () => {
            if (this.busy || !this.by(parent) || this.hidden(this.by(parent))) return 'Folder unavailable.'
            const next = how === 'Keep both' ? this.unique(name, parent) : name
            const error = this.invalid(next, parent, how === 'Replace' ? prior?.id : undefined)
            if (error) return error
            if (prior && how === 'Replace') this.bin(prior)
            this.items.push({
              parent,
              name: next,
              id: newID(),
              mode: '0640',
              age: 0,
              kind,
              body,
              versions: [],
              blob: file,
              size: Math.ceil(file.size / 1000)
            })
          },
          file.size
        )
      }
    },
    download(f) {
      start(
        'Download ' + f.name,
        () => {
          const link = document.createElement('a')
          link.href = URL.createObjectURL(f.blob || new Blob([f.body || JSON.stringify(f.payload) || '']))
          link.download = f.name
          link.click()
          setTimeout(() => URL.revokeObjectURL(link.href), 5000)
        },
        f.blob?.size ?? f.size * 1000
      )
    },
    view(f) {
      if (fsUI.dir === 'trash') return this.options(f)
      if (f.kind === 'special') return
      if (f.kind === 'binary' || (f.kind === 'archive' && this.busy)) return this.download(f)
      if (f.kind === 'folder') this.visit(f.id)
      else if (f.kind === 'archive') this.extract(f)
      else this.inspect(f)
    },
    inspect(f) {
      const site = curr.value
      open({
        kind: f.kind === 'text' ? 'text' : 'inspect',
        site: site.id,
        title: f.name,
        file: f,
        locked: this.busy || this.locked(f),
        original: f.body,
        reload(m) {
          m.draft = m.values.content
          m.original = m.values.content = f.body
          m.conflict = false
          m.error = ''
        },
        editing: !(this.busy || this.locked(f)),
        values: { content: f.body },
        save: async ({ content, original, asCopy }) => {
          await new Promise((resolve) => setTimeout(resolve, 500))
          const bytes = new Blob([content]).size
          if (bytes > 1000000) return { error: 'Edit up to 1 MB of text.' }
          if (site !== curr.value || !this.items.includes(f) || this.hidden(f) || this.locked(f) || this.busy)
            return { error: 'The folder is no longer available for changes.' }
          if (asCopy) {
            this.items.push({
              ...f,
              id: newID(),
              name: this.unique(f.name, f.parent),
              versions: [],
              body: content,
              blob: null,
              size: Math.ceil(bytes / 1000)
            })
            this.done('Saved as a new file')
            return { saved: true }
          }
          if (f.id === 12 && !f.changed) {
            f.body += 'Updated by the site.'
            f.changed = true
          }
          if (original !== f.body) return { conflict: true, error: 'This file changed since you opened it.' }
          if (content !== f.body) {
            const previous = { ...f, id: newID(), versions: [] }
            fm.binCopy(previous, f)
            f.versions.unshift(f.body)
            f.blob = null
            f.body = content
            f.age = 0
            f.size = Math.ceil(bytes / 1000)
            this.done('Saved ' + f.name)
          }
          return { saved: true }
        }
      })
    },
    options(f) {
      fsUI.checked = [f.id]
      open({ kind: 'filemenu', title: f.name, file: f })
    },
    act(name, f) {
      dismiss()
      if (name === 'Open') this.view(f)
      if (name === 'Rename') inlineAt('rename' + f.id, () => this.rename(f))
      if (name === 'Edit') this.inspect(f)
      if (name === 'Star' || name === 'Unstar') {
        f.star = !f.star
        try {
          localStorage.setItem('star:' + curr.value.id + ':' + f.id, f.star ? 'yes' : 'no')
        } catch {}
        this.done(f.star ? 'Added to starred' : 'Removed from starred')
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
      if (fsUI.dir === 'trash')
        return this.busy
          ? []
          : [
              ['Restore', 'undo-2'],
              ['Delete now', 'trash-2']
            ]
      const writable = !this.busy && !this.locked(f)
      return [
        ...(f.kind === 'binary' ? [] : [['Open', 'eye']]),
        ...(writable && f.kind === 'text' ? [['Edit', 'pencil']] : []),
        [f.star ? 'Unstar' : 'Star', 'star'],
        ...(f.kind !== 'folder' ? [['Download', 'download']] : []),
        ...(!this.busy && this.places.length
          ? [
              ['Copy', 'copy'],
              ['Compress', 'archive']
            ]
          : []),
        ...(writable
          ? [
              ['Rename', 'pencil-line'],
              ['Move', 'folder-input'],
              ['Permissions', 'lock'],
              ['Trash', 'trash-2']
            ]
          : [])
      ]
    }
  })

  function fileActions(f) {
    return fm.actions(f).map(([name, icon]) => ({
      label: name,
      icon: () => h(Icon, { name: icon, size: 16 }),
      class: name === 'Trash' || name === 'Delete now' ? 'fileDanger' : undefined,
      onSelect: () => {
        fsUI.checked = [f.id]
        setTimeout(() => fm.act(name, f), 10)
      }
    }))
  }

  return { fm, fileSet, fileActions }
}
