import { reactive } from 'vue'
import { pending } from './pending.js'
import { line } from '../dashboard/commands.js'
import { ownerOf, fileIdentity, phpVersions, repositoryName } from '../dashboard/project.js'
export const failures = [
  'php_unsupported',
  'extension_missing',
  'lock_missing',
  'package_access',
  'host_blocked',
  'package_needs_git',
  'composer_failed',
  'archive_refused',
  'too_large',
  'disk_full',
  'time_limit',
  'token_refused',
  'not_found',
  'rate_limited',
  'network_policy',
  'prepared_changed'
]
function refusal(code, owner) {
  const limit = {
    too_large: ['500 MiB', '536 MiB'],
    disk_full: ['320 MiB free', '470 MiB'],
    time_limit: ['10 minutes', '11 minutes']
  }[code]
  return {
    code,
    owner,
    version: '8.3',
    extension: 'imap',
    host: code === 'host_blocked' ? 'cdn.example.com' : 'repo.example.com',
    package: 'acme/tool',
    entry: 'public/logo.png',
    reason: 'Two entries have this name.',
    limit: limit?.[0],
    measured: limit?.[1],
    retryAt: '14:20',
    command: code === 'network_policy' ? 'keelstead network protect --apply' : '',
    output:
      code === 'composer_failed'
        ? 'Reading package list\nVerifying lock file\nDownloading packages\nInstalling acme/tool\nPackage archive is incomplete.'
        : ''
  }
}
export const laravelFolders = () => [
  {
    path: 'storage',
    kind: 'kept',
    leaveOut: ['framework/sessions', 'framework/cache', 'logs'],
    bytes: 0,
    used: true,
    public: true
  },
  { path: 'bootstrap/cache', kind: 'version', bytes: 0, leaveOut: [], used: true }
]
export const discover = () => line('php artisan package:discover')
export const commits = (repo) =>
  ['Add gift cards', 'Fix the total in the cart'].map((message, i) => {
    const shortId = i ? 'a07b1ac' : 'ca41feb',
      id = shortId.padEnd(40, '0')
    return {
      id,
      shortId,
      author: 'Sam Lee',
      at: '2026-12-27 1' + (3 - i) + ':20',
      url: 'https://github.com/' + repositoryName(repo) + '/commit/' + id,
      message,
      online: false
    }
  })
export function preparation(s, form, site, same = false) {
  let timer,
    uploadTimer,
    lost = false
  const m = reactive({
    form,
    commits: site ? commits(form.repository) : [],
    checked: 'Checked 4 minutes ago',
    get privateMissing() {
      return (
        form.source === 'git' &&
        /private/i.test(form.repository) &&
        (!s.access.enabled || !s.projects.github.some((r) => r.owner === ownerOf(form.repository)))
      )
    },
    reset() {
      clearInterval(timer)
      Object.assign(m, { busy: false, error: null, stopped: false, result: null })
    },
    stop() {
      m.reset()
      m.stopped = true
    },
    cancelUpload() {
      clearInterval(uploadTimer)
      m.upload = null
      form.file = ''
      lost = false
      m.reset()
    },
    send(file) {
      if (file) {
        m.cancelUpload()
        form.file = file.name
        m.upload = { sent: 0, size: file.size, state: 'sending' }
      }
      const u = m.upload
      if (!u) return
      u.state = 'sending'
      clearInterval(uploadTimer)
      uploadTimer = setInterval(() => {
        u.sent = Math.min(u.sent + Math.ceil(u.size / 14), u.size)
        if (u.sent === u.size) u.state = 'done'
        else if (!lost && s.projects.lose && u.sent > u.size * 0.4) {
          lost = true
          u.state = 'lost'
        }
        if (u.state !== 'sending') clearInterval(uploadTimer)
      }, 110)
    },
    refresh() {
      m.refreshing = true
      m.reset()
      setTimeout(() => {
        m.commits = s.projects.noChanges ? [] : commits(form.repository)
        form.commit = m.commits[0]?.id || ''
        m.checked = 'Checked just now'
        m.refreshing = false
      }, 380)
    },
    check() {
      m.reset()
      const id = fileIdentity(form)
      m.busy = true
      m.step = 0
      timer = setInterval(() => {
        if (fileIdentity(form) !== id) return m.reset()
        if (++m.step < 3) return
        clearInterval(timer)
        m.busy = false
        const owner = ownerOf(form.repository),
          code = s.projects.failure
        if (code) {
          m.error = refusal(code, owner)
          s.projects.failure = ''
          return
        }
        const commit = same
          ? site.releases[0].commit
          : form.source === 'git'
            ? m.commits.find((c) => c.id === form.commit) || commits(form.repository)[0]
            : null
        const plain = /plain|docs/i.test(form.source==='git'?form.repository:form.file)
        const vendor = form.source==='files' && !!form.file?.includes('vendor')
        m.result = {
          id,
          commit,
          file: same ? site.releases[0].file : form.source==='files'?form.file:'',
          count: 14812,
          bytes: 139250000,
          packages: 87,
          vendor,
          migrations: ['2026_12_27_create_gift_cards.php'],
          left_out: ['.git', 'node_modules', '.env'],
          plugins_skipped: vendor ? [] : ['post-autoload-dump'],
          assets_missing: s.projects.warnings,
          lfs: s.projects.warnings,
          submodules: s.projects.warnings,
          variables_missing: ['MAIL_HOST', 'MAIL_PORT'].filter(
            (name) => !(site?.vars || form.vars || []).some((v) => v.name === name)
          ),
          suggestions: {
            preset: plain ? 'Generic PHP' : 'Laravel',
            root: plain ? '.' : 'public',
            version: '8.5',
            health: plain ? '/health' : '/up'
          }
        }
      }, 330)
    }
  })
  if (site) form.commit = m.commits[0]?.id
  return m
}
function folders(a) {
  const state = reactive({
    rows: a.project.folders,
    unused: [{ path: 'old-media', bytes: 214 * 1048576, used: false }],
    close() {
      state.error = ''
      state.done = ''
    },
    save(rows) {
      pending(state, () => {
        if (rows.some((r) => r.path.endsWith('.php'))) {
          state.error = 'is_file'
          return
        }
        for (const r of state.rows)
          if (r.kind === 'kept' && !rows.some((v) => v.path === r.path && v.kind === 'kept'))
            state.unused.push({ ...r, used: false })
        state.rows = rows.map((r) => ({
          ...r,
          bytes: state.unused.find((x) => x.path === r.path)?.bytes ?? r.bytes
        }))
        state.unused = state.unused.filter((r) => !rows.some((v) => v.path === r.path && v.kind === 'kept'))
        state.done = 'Saved. Used with the next deployment.'
      })
    },
    deleteData({ path, password }) {
      const wrong = password === 'wrong'
      pending(state, () => {
        if (wrong) state.error = 'The password is not correct.'
        else if (
          a.releases.some(
            (r) => r.kept !== false && r.folders?.some((f) => f.path === path && f.kind === 'kept')
          )
        )
          state.error = 'in_use'
        else {
          state.unused = state.unused.filter((r) => r.path !== path)
          state.done = 'Folder data deleted.'
        }
      })
    }
  })
  return state
}
export function initProject(a, s) {
  if (!a.php || a.project || !['files', 'git'].includes(a.sourceKind)) return
  const form = a.initialSource || {
    source: a.sourceKind,
    repository: repositoryName(a.repo.Repository),
    branch: a.repo.Branch,
    projectFolder: ''
  }
  const rows = a.initialFolders || laravelFolders()
  if (!a.initialFolders) rows[0].bytes = 178 * 1048576
  a.project = { ...form, folders: rows }
  const history = commits(form.repository)
  a.releases.forEach((r, i) =>
    Object.assign(r, {
      commit: i ? history[1] : a.initialCommit || { ...history[1], shortId: '34da00a' },
      file: a.initialFile,
      kept: i < 2,
      folders: rows
    })
  )
  if (a.initialFile) delete a.releases[0].commit
  a.ops.source = {}
  a.ops.folders = folders(a)
  if (a.id === 101) a.newerImage = { from: '8.4.9', to: '8.4.10' }
  a.ops.commands.fileCommands = a.initialCommands?.fileCommands || [discover()]
}
export function projects(s, { go, clone, activate, confirm }) {
  const p = reactive({
    github: [],
    composer: [],
    failure: '',
    failures,
    open(kind, name = '', only = false, action = 'add', row) {
      row ??= p[kind].find((r) => (r.owner || r.host) === name)
      p.dialog = {
        kind,
        name: row?.owner || row?.host || name,
        only: row?.only || only,
        action: row && action === 'add' ? 'replace' : action,
        row
      }
    },
    submit(kind, action, { id, owner, host, username, password, code, token }) {
      const d = p.dialog,
        only = !!host && !token
      const error =
        !s.access.enabled || password === 'wrong' || code !== '123456'
          ? 'login'
          : token === 'pending'
            ? 'pending_approval'
            : token === 'refused'
              ? 'token_refused'
              : ''
      pending(d, () => {
        if (error) {
          d.error = error
          return
        }
        if (action === 'add' && p[kind].some((r) => (r.owner || r.host) === (owner || host))) {
          d.error = 'name_taken'
          return
        }
        p[kind] = p[kind].filter((r) => r.id !== id)
        if (action !== 'remove')
          p[kind].push({
            id: id || crypto.randomUUID(),
            owner,
            host,
            username,
            only,
            createdAt: new Date().toISOString(),
            lastCheck: 'OK',
            sites: s.sites
              .filter((a) => a.project && ownerOf(a.project.repository) === owner)
              .map((a) => a.name)
          })
        d.done = action === 'remove' ? 'Access removed.' : 'Access saved.'
      })
    },
    source(a, fields) {
      const { password, ...v } = fields,
        wrong = password === 'wrong'
      pending(a.ops.source, () => {
        if (wrong) {
          a.ops.source.error = 'The password is not correct.'
          return
        }
        Object.assign(a.project, v)
        a.sourceKind = v.source
        a.repo.Repository = v.repository
        a.repo.Branch = v.branch
        a.ops.source.done = 'Source saved. Your online version is unchanged.'
      })
    },
    version(a, version) {
      const f = reactive({ ...a.project, version: version || a.version, file: a.releases[0].file })
      p.versionDialog = { a, form: f, model: preparation(s, f, a, true) }
    },
    apply(stage) {
      const { a, form, model } = p.versionDialog
      if (!model.result) return
      if (stage) {
        p.versionDialog = null
        clone(a, null, 'PHP ' + form.version, false, {}, '', { ...a.releases[0], version: form.version })
        return
      }
      pending(model, () => {
        activate(a, 'Updated PHP image', form.version)
        delete a.newerImage
        model.done = 'PHP ' + form.version + ' is online.'
      })
    },
    recovery: null,
    recover(a, r, run) {
      p.recovery = {
        a,
        r,
        run,
        code: 'file_command_failed',
        output: 'php artisan package:discover\nCannot write cache.'
      }
    },
    empty() {
      const { run } = p.recovery
      p.recovery = null
      confirm(
        'Start with empty folders?',
        'The version starts without its cache.',
        'Start with empty folders',
        run
      )
    },
    runtimes: {
      get sites() {
        return s.sites.filter((a) => a.project && !a.retired)
      },
      rows: phpVersions.map((version, i) => ({
        version,
        imageDate: '2026-12-20',
        supportUntil: 2028 + i + '-12-31',
        get sites() {
          return s.sites.filter((a) => a.project && a.version === version && !a.retired).map((a) => a.name)
        },
        state: i === 2 ? 'available' : 'installed'
      })),
      install(version) {
        const r = p.runtimes.rows.find((v) => v.version === version)
        r.state = 'installing'
        setTimeout(() => (r.state = 'installed'), 900)
      },
      use(id, v) {
        const a = s.sites.find((a) => a.id === id)
        go('Settings', a, 'Runtime')
        p.version(a, v)
      }
    }
  })
  return p
}
