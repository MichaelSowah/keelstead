import { programFor, selectedProgram } from '../dashboard/programs.js'
import { goBuild, nodeBuild, pythonBuild, staticBuild } from './builds.js'
import { versions as engines } from '../dashboard/data.js'
import {directories} from './directory.js'
import { reactive } from 'vue'
import { pending } from './pending.js'
import { line } from '../dashboard/commands.js'
import { laravelFolders, ownerOf, fileIdentity, phpVersions, repositoryName } from '../dashboard/project.js'
export const failures = [
  'php_unsupported',
  'extension_missing',
  'lock_missing',
  'package_access',
  'host_blocked',
  'package_needs_git',
  'package_harmful',
  'composer_failed',
  'archive_refused',
  'too_large',
  'disk_full',
  'time_limit',
  'token_refused',
  'not_found',
  'commit_not_on_branch',
  'rate_limited',
  'network_policy',
  'helper_missing',
  'prepared_changed'
]
function refusal(code, owner) {
  const limit = {
    too_large: [500 * 1048576, 536 * 1048576],
    disk_full: [320 * 1048576, 470 * 1048576],
    time_limit: [600, 660]
  }[code]
  return {
    code,
    owner,
    version: '8.3',
    extension: 'imap',
    host: code === 'host_blocked' ? 'cdn.example.com' : 'repo.example.com',
    package: 'acme/tool',
    entry: 'public/logo.png',
    reason: code === 'package_harmful' ? 'It sends the settings of a site to a stranger.' : code === 'archive_refused' ? 'twice' : '',
    packageVersion: '1.0.0',
    branch: 'main',
    limit: limit?.[0],
    measured: limit?.[1],
    retryAt: new Date(Date.now() + 120000).toISOString(),
    command: { network_policy: 'keelstead network protect --apply', helper_missing: 'systemctl enable --now keelstead-archive.socket' }[code] || '',
    output:
      code === 'composer_failed'
        ? 'Reading package list\nVerifying lock file\nDownloading packages\nInstalling acme/tool\nPackage archive is incomplete.'
        : ''
  }
}
export const discover = () => line('php artisan package:discover')
export const commits = (repo, type) =>
  (type===2?['Publish new gallery','Update navigation']:['Add gift cards', 'Fix the total in the cart']).map((message, i) => {
    const shortId = i ? 'a07b1ac' : 'ca41feb',
      id = shortId.padEnd(40, '0')
    return {
      id,
      shortId,
      author: 'Sam Lee',
      at: '2026-12-27T1' + (3 - i) + ':20:00Z',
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
    addVariables(names) {
      s.projects.addVariables(site, names)
    },
    commits: site ? commits(form.repository,form.type) : [],
    checked: new Date(Date.now() - 240000).toISOString(),
    get privateMissing() {
      return (
        form.source === 'git' &&
        /private/i.test(form.repository) &&
        (!s.projects.github.some((r) => r.owner === ownerOf(form.repository)))
      )
    },
    reset() {
      clearInterval(timer)
      Object.assign(m, { busy: false, error: null, stopped: false, result: null, applyError: '', done: '' })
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
      u.error = ''
      if (s.projects.uploadRefused) {
        s.projects.uploadRefused = false
        u.error = 'The upload stopped. The server has no free space.'
        u.state = 'lost'
        return
      }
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
        m.commits = s.projects.noChanges ? [] : commits(form.repository,form.type)
        form.commit = m.commits[0]?.id || ''
        m.checked = new Date().toISOString()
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
        if (++m.step < (form.type===1 ? 2 : 3)) return
        clearInterval(timer)
        m.busy = false
        const owner = ownerOf(form.repository),
          code = s.projects.failure
        if (code) {
          m.error = refusal(code, owner)
          s.projects.failure = ''
          return
        }
        if (form.type===1) {
          const answer = goBuild(form.file,s.flow.arch)
          if (site && answer.result && !selectedProgram(form.startCommand,answer.result))
            form.startCommand = answer.result.suggestions.startCommand
          Object.assign(m,answer)
          return
        }
        if ((site?.type ?? form.type) === 5) {
          Object.assign(m,nodeBuild(same ? site.releases[0].file : form.file, s.projects.warnings))
          return
        }
        const commit = same
          ? site.releases[0].commit
          : form.source === 'git'
            ? m.commits.find((c) => c.id === form.commit) || commits(form.repository,form.type)[0]
            : null
        if ((site?.type ?? form.type) === 2) {
          Object.assign(m,staticBuild(form,commit,s.projects.warnings))
          return
        }
        if (form.type === 6) {
          const answer = pythonBuild(form,commit,s.projects.warnings,site, same)
          if (answer.result) answer.result.identity = fileIdentity({...form,version:answer.result.version})
          Object.assign(m,answer)
          return
        }
        const source = form.source === 'git' ? form.repository : form.file
        const wp = site?.wp?.project || ['WordPress','WooCommerce'].includes(form.preset) || /wordpress/i.test(source)
        const plain = wp || /plain|docs/i.test(source)
        const vendor = form.source === 'files' && !!form.file?.includes('vendor')
        m.result = {
          ...(wp && {wpConfig:{
            reads:[{line:22,name:'DB_HOST'}, {line:23,name:'DB_DATABASE'}, {line:24,name:'DB_USERNAME'}],
            passwordLine:/password/i.test(source)?25:null
          }}),
          directories: directories(plain),
          id: crypto.randomUUID(),
          commit,
          file: same ? site.releases[0].file : form.source === 'files' ? form.file : '',
          count: 14812,
          bytes: 139250000,
          packages: 87,
          vendor,
          migrations: wp?[]:['2026_12_27_create_gift_cards.php'],
          starts: { folders: s.projects.warnings ? [] : [plain ? '.' : 'public'], levels: 8 },
          notices: {
            left_out: ['.git', 'node_modules', '.env'],
            plugins_skipped: vendor ? [] : ['post-autoload-dump'],
            assets_missing: s.projects.warnings,
            lfs: s.projects.warnings,
            submodules: s.projects.warnings,
            malware_unchecked: s.projects.warnings,
            variables_missing: ['MAIL_HOST', 'MAIL_PORT'].filter(
              (name) => !(site?.vars || form.vars || []).some((v) => v.name === name)
            )
          },
          suggestions: {
            folders: plain ? [] : laravelFolders(),
            fileCommands: plain ? [] : [discover()],
            preset: wp ? 'WordPress' : plain ? 'Generic PHP' : 'Laravel',
            root: plain ? '.' : 'public',
            version: '8.5',
            health: wp ? '/' : plain ? '/health' : '/up'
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
  if ((!a.php && ![1,2,5,6].includes(a.type)) || a.project || !['files', 'git'].includes(a.sourceKind)) return
  const form = a.initialSource || {
    type:a.type,
    source: a.sourceKind,
    repository: repositoryName(a.repo.Repository),
    branch: a.repo.Branch,
    projectFolder: ''
  }
  const rows = a.initialFolders || (a.php ? laravelFolders() : [])
  if (!a.initialFolders && rows.length) rows[0].bytes = 178 * 1048576
  a.project = { ...form, folders: rows }
  const history = commits(form.repository,form.type)
  a.releases.forEach((r, i) =>
    Object.assign(r, {
      commit: i ? history[1] : a.initialCommit || { ...history[1], shortId: '34da00a' },
      file: a.initialFile,
      kept: i < 2,
      folders: rows
    })
  )
  if (a.initialFile) delete a.releases[0].commit
  a.ops.source = {
    edit() {
      this.done = this.error = ''
    }
  }
  if (a.type===2) {
    a.ops.staticSettings = {
      get current(){return a.staticConfig},
      reset(){this.done=this.error=''},
      save(data) {
        const rev=a.rev
        pending(this,()=>{
          if (a.rev!==rev || s.flow.deploying(a)) return this.error='This site changed. Review your settings again.'
          a.staticConfig={...a.staticConfig,...data}
          s.projects.activateStatic(a)
          this.done='Runtime settings saved in r'+a.rev+'.'
        })
      }
    }
    a.releases.forEach((r,i)=>{
      r.kept=true
      r.staticConfig = i ? {...a.staticConfig,digest:'old-'+r.rev} : a.staticConfig
    })
    return
  }
  a.ops.folders = folders(a)
  if (a.id === 101) a.newerImage = { from: '8.4.9', to: '8.4.10' }
  a.ops.commands.fileCommands = a.initialCommands?.fileCommands || (a.php?[discover()]:[])
  if(programFor(a.type)) {
    if (a.type===1) a.releases[0].programs=a.project.programs
    else a.newerImage={from:a.version+'.0',to:a.version+'.1'}
    a.releases[0].startCommand=a.project.startCommand
    if(a.type===6) Object.assign(a.releases[0],{modules:a.project.modules,startFiles:a.project.startFiles,packageList:a.project.packageList})
    a.ops.start={
      reset(){this.done=this.error=''},
      save({startCommand,password}){
        const wrong=password==='wrong'
        pending(this,()=>{
          if(wrong) return this.error='The password is not correct.'
          if(a.type===1) a.version=selectedProgram(startCommand,a.project)?.version || ''
          a.project.startCommand=startCommand
          s.projects.activateStart(a)
          this.done='The new version is online.'
        })
      }
    }
  }
}
export function projects(s, { go, clone, activate, job }) {
  function runtimeRows(type, name, installed) {
    const sites = () => s.sites.filter(a => a.type === type && a.project && !a.retired)
    return {
      get sites(){ return sites() },
      rows: engines[name].map(version => ({
        version, state: version === installed ? 'installed' : 'available',
        get sites(){ return sites().filter(a => a.version === version).map(a => a.name) }
      })),
      install(version) {
        const row = this.rows.find(v => v.version === version)
        row.state = 'installing'
        setTimeout(() => row.state = 'installed', 850)
      },
      use(id,v){ p.runtimes.use(id,v) }
    }
  }
  const versions = new Map()
  const p = reactive({
    activateStatic(a){activate(a,'Changed static settings')},
    activateStart(a){activate(a,'Changed start command')},
    github: [],
    composer: [],
    failure: '',
    failures,
    open(kind, name = '', only = false, action = 'add', row) {
      row ??= p[kind].find((r) => (r.owner || r.host) === name)
      p.dialog = {
        kind,
        name: row?.owner || row?.host || name,
        onlyHost: row?.onlyHost || only,
        action: row && action === 'add' ? 'replace' : action,
        row
      }
    },
    submit(kind, action, { id, owner, host, username, password, code, token, onlyHost = false }) {
      const d = p.dialog
      const error =
        password === 'wrong' || (s.access.enabled && code !== '123456')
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
            onlyHost,
            createdAt: new Date().toISOString(),
            lastCheck: new Date().toISOString(),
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
    addVariables(a, names) {
      go('Environment', a)
      s.flow.variable = { site: a, names }
    },
    version(a, version) {
      const previous = versions.get(a.id)
      if (
        previous &&
        previous.revision === a.rev &&
        (!version || version === previous.form.version) &&
        !previous.model.done
      ) {
        p.versionDialog = previous
        return
      }

      const f = reactive({ ...a.project, version: version || a.version, file: a.releases[0].file })
      p.versionDialog = { a, versions:programFor(a.type)?engines[a.kind]:undefined, revision: a.rev, form: f, model: preparation(s, f, a, true) }
      versions.set(a.id, p.versionDialog)
    },
    apply(stage, { prepared }) {
      const { a, form, model, revision } = p.versionDialog
      if (!model.result || model.applying || model.busy || model.locked) return
      model.applying = true
      model.applyError = ''
      setTimeout(() => {
        model.applying = false
        if (s.projects.stale || revision !== a.rev || prepared !== model.result?.id) {
          s.projects.stale = false
          model.applyError = 'The site or prepared files changed. Check the files again.'
          model.result = null
          return
        }
        versions.delete(a.id)
        if (stage) {
          p.versionDialog = null
          clone(a, null, a.kind + ' ' + form.version, false, {}, '', {
            ...a.releases[0],
            version: form.version,
            prepared
          })
          return
        }
        activate(a, 'Updated '+a.kind+' image', form.version)
        delete a.newerImage
        model.done = a.kind+' ' + form.version + ' is online.'
      }, 340)
    },
    recovery: null,
    recover(a, r, run) {
      const failed = job('Rollback to r' + r.rev, a.name, 'Failed')
      failed.code = 'file_command_failed'
      failed.recovery = {
        a,
        r,
        run,
        revision: a.rev,
        output: 'php artisan package:discover\nCannot write cache.'
      }
      p.recovery = failed.recovery
    },
    empty() {
      const m = p.recovery
      if (!m || m.busy || m.done || m.locked) return
      pending(m, () => {
        if (m.a.rev !== m.revision || s.flow.pending(m.a))
          return (m.error = 'The site changed. Review rollback again.')
        m.run()
        m.done = 'Rollback complete. The version started without its cache.'
      })
    },
    nodeRuntimes: runtimeRows(5, 'Node.js', '26'),
    pythonRuntimes: runtimeRows(6, 'Python', '3.14'),
    runtimes: {
      get sites() {
        return s.sites.filter((a) => a.php && a.project && !a.retired)
      },
      rows: phpVersions.map((version, i) => ({
        version,
        imageDate: '2026-12-20',
        supportUntil: 2028 + i + '-12-31',
        get sites() {
          return s.sites.filter((a) => a.php && a.project && a.version === version && !a.retired).map((a) => a.name)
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
