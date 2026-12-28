// Simulated actions for the design review. The installed console never imports this file.
import {setupPhp, applyPhp} from './php.js'
import {phpValues,phpFacts} from '../dashboard/php.js'
import {reviewCi} from './ci.js'
import {projects} from './projects.js'
import { filesGone } from '../dashboard/project.js'
import {setupOperations} from './operations.js'
import {reviewRuntime,stampRelease,current,applyRuntime,pendingLimits} from './runtime.js'
import {servingChanges,runtimeProblem,runtimeError} from '../dashboard/runtime.js'
import {sampleAccess} from './access.js'
import { reactive, ref, computed, nextTick, h, watch } from 'vue'
import { serviceSite, targetLabel, resolvedPath, destination, upstreamError } from '../dashboard/serving.js'
import { versions } from '../dashboard/data.js'
import { Icon, editorFields, calendarDay, clock, when, snapshot, enabled, yes, sl, stamp } from '../dashboard/model.js'
import { makeStage, newID } from './fixture.js'
import { stagingOnly, databaseBlock } from '../dashboard/database.js'
import { databaseActions, databaseSnapshot, applySaved } from './databases.js'
import { walkthrough } from './flow.js'

export function reviewActions(ctx) {
  const { act, active, add, centerActiveTab, choose, confirm, curr, dismiss, download, editing, exists, form, fsUI, health, host, inlineAt, jump, label, modal, note, open, s, serverNav, serverTabs, tab, tabs, validDomain } = ctx
  const uuid = (id) => '718a6210-75da-426a-b1cb-' + String(id).padStart(12, '0')
  const flow = walkthrough({ s, confirm, validDomain, exists, route, go, job, note, makeBackup, activate })
  s.flow = flow
  s.access=sampleAccess(s)
  s.runtime=reviewRuntime(s,activate)
  s.projects=projects(s,{go,clone,activate,job})
  for(const site of s.sites)setupOperations(site,s,exists)
  s.ci=reviewCi(s,route)
  const dbAction = databaseActions(s, flow, job)
  const create = flow.create
  let previousHash = location.hash
  function route() {
    const destination = location.hash
    if (s.ci.page && previousHash !== destination && !s.login &&
        s.ci.beforeLeave?.(() => {
          history.pushState(null, '', destination)
          route()
        })) {
      history.replaceState(null, '', previousHash)
      return
    }
    previousHash = destination
    s.ci.page=false
    s.ci.dialog=null
    fsUI.picking = false
    flow.variable = null
    flow.database = null
    const [, area, id, sub] = location.hash.split('/')
    if (area === 'sign-in' || area === 'create-account') {
      flow.page = ''
      flow.form.vars = []
      flow.form.keyValue = ''
      dismiss()
      s.mobile = false
      s.account = false
      s.login = true
      s.error = null
      s.expired = !!history.state?.expired
      readAdminSetup()
      s.register = area === 'create-account' && s.canCreateAdmin
      if (area === 'create-account' && !s.register) history.replaceState(history.state, '', '#/sign-in')
      s.scenario = s.expired ? 'expired' : 'login'
      document.title = (s.register ? 'Create account' : 'Sign in') + ' · Keelstead'
      window.scrollTo(0, 0)
      return
    }
    if (s.login) return logout(s.expired)
    const a = area === 'site' ? active.value.find((a) => String(a.id) === id) : null
    if (a) {
      setupOperations(a,s,exists)
      setupPhp(a,activate)
      s.ci.prepare(a)
      s.ci.page=sub==='deployments' && location.hash.split('/')[4]==='ci'
      s.ci.focus=location.hash.endsWith('/commands')
      a.disk ??= fileSet(a)

      if (s.sid !== a.id) {
        fsUI.dir = 1
        fsUI.expanded = [1]
        fsUI.checked = []
        fsUI.tree = false
        fsUI.query = ''
      }
    }
    s.sid = a?.id || 0
    s.area = a ? 'site' : area === 'server' ? 'server' : 'sites'
    s.page = a
      ? tabs.value.find((p) => sl(p) === sub) || 'Overview'
      : s.area === 'server'
        ? serverNav.find(([p]) => sl(p) === id)?.[0] || 'Overview'
        : 'Sites'
    flow.page = flow.resolve(area === 'sites' ? id : '', sub)
    if (flow.page) {
      s.area = 'walkthrough'
      s.page = { new: 'Add site', configure: 'Configure site', progress: 'Progress', update: 'Deploy update', visit: 'Preview' }[flow.page]
    }
    s.tab = serverTabs.value.find((t) => sl(t) === sub) || serverTabs.value[0] || ''
    s.mobile = false
    s.account = false
    s.notice = ''
    s.folder = '/'
    s.log = 'All'
    s.search = ''
    s.limit = '100'
    s.day = 'Today'
    document.title =
      (a ? a.name + ' · ' + s.page : s.page + (sub && s.tab ? ' · ' + s.tab : '')) + ' · Keelstead · Design review'
    window.scrollTo(0, 0)
    dismiss()
    nextTick(centerActiveTab)
  }
  function go(page = 'Sites', a = null, tab = '') {
    if (page === 'Applications') page = 'Sites'
    page =
      {
        Jobs: 'Activity',
        'Activity log': 'Activity',
        Monitoring: 'Overview',
        Workers: 'Workers & Cron',
        Files: 'Files',
        Databases: 'Database',
        Backups: a ? 'Backups' : 'Storage & backups'
      }[page] || page
    const hash =
      '#/' +
      (a ? 'site/' + a.id + '/' : '') +
      (a ? '' : page === 'Sites' ? '' : 'server/') +
      sl(page) +
      (!a && tab ? '/' + sl(tab) : '')
    if (location.hash !== hash) history.pushState(null, '', hash)
    route()
    if (a && tab) nextTick(() => jump(tab))
  }
  window.addEventListener('popstate', route)
  function expiry() {
    s.expiry = new Date(Date.now() + 1800000).toISOString().slice(11, 16) + ' UTC'
  }
  expiry()
  // The preview remembers only that initial setup finished, never the form values.
  const setupKey = 'keelstead-refined-admin-created'
  function readAdminSetup() {
    try {
      s.adminCreated ||= localStorage.getItem(setupKey) === '1'
    } catch {
      /* Storage unavailable. Keep in memory. */
    }
  }
  function syncAdminSetup() {
    readAdminSetup()
    if (s.register && s.adminCreated) route()
  }
  window.addEventListener('storage', (e) => {
    if (e.key === setupKey) syncAdminSetup()
  })
  window.addEventListener('pageshow', syncAdminSetup)

  // These routes simulate access to sample data. Only navigation state goes in history.
  function logout(expired = false) {
    const returnTo = history.state?.returnTo || location.hash
    history.replaceState({ returnTo, expired }, '', '#/sign-in')
    route()
  }
  function switchAuth() {
    history.replaceState(history.state, '', s.register ? '#/sign-in' : '#/create-account')
    route()
  }
  function leaveAuth() {
    const target = history.state?.returnTo || '#/sites'
    s.access.close()
    s.login = false
    s.register = false
    s.expired = false
    s.scenario = ''
    history.replaceState(null, '', target)
  }
  function login({ name, email, code }) {
    if(!name && !s.access.login(code))return
    if (name) {
      readAdminSetup()
      if (!s.register || !s.canCreateAdmin) return route()
      s.adminCreated = true
      try {
        localStorage.setItem(setupKey, '1')
      } catch {
        /* Keep setup closed for this page. */
      }
      s.settings['Display name'] = name
    }
    s.previewEmail = email
    leaveAuth()
    expiry()
    route()
    if (name) note('Main administrator created in preview')
  }
  let tick
  function cooldown(seconds) {
    clearInterval(tick)
    s.remaining = seconds
    tick = setInterval(() => {
      if (s.remaining <= 1) {
        clearInterval(tick)
        s.remaining = 0
        if (s.error?.key === '429') {
          const a = active.value.find((x) => x.id === s.error.site)
          if (a) a.age = 15
          s.error = null
          s.scenario = ''
          note('Cooldown ended. You can request a backup.')
        }
      } else s.remaining--
    }, 1000)
  }
  const problems = {
    429: [
      'Backup cooldown',
      'The last request was accepted less than 15 minutes ago. Wait before starting another backup.',
      ''
    ],
    507: [
      'Insufficient disk space',
      'No job was accepted. Check capacity with keelstead doctor and review keelstead backup history before trying again.',
      'Check disk again'
    ],
    409: [
      'Live revision changed',
      'The request was refused. Review the latest revision and confirm a new backup.',
      'Review new revision'
    ],
    offline: [
      'Connection lost',
      'The SSH tunnel closed before a response arrived. The backup may already be running. Reconnect to check the same request.',
      'Reconnect'
    ],
    down: [
      'Agent unavailable',
      'Keelstead cannot reach the server agent. Customer sites can continue serving. Check the agent before reconnecting.',
      'Check connection'
    ]
  }
  function simulate(key) {
    if (s.login) leaveAuth()
    clearInterval(tick)
    s.remaining = 0
    s.scenario = key
    s.error = null
    dismiss()
    if (!key) {
      if (curr.value?.capture?.done) curr.value.capture = null
      route()
      return
    }
    if (key === 'expired' || key === 'login') return logout(key === 'expired')
    const a = curr.value || active.value[0]
    s.notice = ''
    if (a.capture && !a.capture.done) a.capture.finish()
    a.capture = null
    go('Backups', a)
    s.error = { key, site: a.id, copy: problems[key], request: crypto.randomUUID() }
    if (key === '429') cooldown(45)
  }
  function resolveError() {
    const e = s.error
    s.error = null
    s.scenario = ''
    if (e.key === 'offline') {
      s.error = {
        ...e,
        key: 'retry',
        copy: [
          'Connection restored',
          'The backup outcome is unknown. Retry with the original request ID to retrieve or start the same job.',
          'Retry same request'
        ]
      }
      return
    }
    if (e.key === 'retry') {
      capture(curr.value, e.request)
      return
    }
    if (e.key === '409') return backup(curr.value)
    note(e.key === '507' ? 'Free space is now above the reserve.' : 'Agent reconnected.')
  }
  function capture(a, request) {
    if (a.capture && !a.capture.done) return
    const page = s.page
    const j = job('Capture backup', a.name, 'Waiting')
    s.notice = ''
    a.capture = { id: j.id, revision: a.rev, request, done: false, state: 'Waiting' }
    const c = a.capture
    c.finish = () => {
      if (c.done) return
      makeBackup(a)
      c.done = true
      c.state = 'Succeeded'
      j.state = 'Succeeded'
      record('Backup completed', a.name, false)
      flow.result(page === 'Sites' ? null : a, 'Backup completed for ' + a.name + '. Verification is separate.', page)
    }
    setTimeout(() => {
      if (!c.done) {
        c.state = 'Running'
        j.state = 'Running'
      }
    }, 1900)
    setTimeout(c.finish, 6500)
  }
  function startBackup(a) {
    if (databaseBlock(a)) return note(databaseBlock(a))
    const fromSites = s.area === 'sites'
    if (s.error?.site === a.id || (a.capture && !a.capture.done)) go('Backups', a)
    if (s.error?.site === a.id || (a.capture && !a.capture.done)) return
    const rev = a.rev
    confirm(
      'Back up ' + a.name + '?',
      'This backup can delay later changes to this site. It runs in the background, even if you sign out.' +
        (a.db.length>1?' Each database is copied separately, so their snapshots can be from different times.':''),
      'Start backup',
      () => {
        if (a.rev !== rev) {
          go('Backups', a)
          return simulate('409')
        }
        capture(a, crypto.randomUUID())
        flow.result(fromSites ? null : a, 'Backing up ' + a.name + '…')
      },
      {
        facts: [
          ['Domain', a.name],
          ['Environment ID', uuid(a.id)],
          ['Live revision', 'r' + rev],
          ['Scope', 'This site only']
        ]
      }
    )
  }
  function record(action, target = curr.value?.name || host, announce = true, operation) {
    s.activity.unshift({ action, target, age: 0, actor: 'Michael Sowah' })
    if (!announce) return
    if (curr.value && [curr.value.name, curr.value.stage?.name].includes(target)) flow.result(curr.value, action, s.page, operation)
    else if (s.area === 'sites') flow.result(null, action + ' · ' + target)
    else note(action + ' · ' + target)
  }
  function job(name, target, state = 'Succeeded', operation) {
    const j = { id: newID(), name, target, state, age: 0 }
    s.jobs.unshift(j)
    record(name, target, state === 'Succeeded', operation)
    return s.jobs[0]
  }
  function taskDetails(j) {
    if(j.code==='file_command_failed'&&j.recovery){
      s.projects.recovery=j.recovery
      return
    }
    const deployment = flow.runs.find(r => r.task.id === j.id)
    if (deployment) return flow.progress(deployment)
    const modes = {
      Review: 'Inspect the affected site before acknowledging this hold. A running migration must settle first.',
      Waiting: s.paused ? 'Waiting for the agent to resume.' : 'Waiting for an earlier operation.',
      Succeeded: 'The job finished in the sample environment.',
      Running: 'The capture is running. It will finish in a few seconds.',
      Cancelled: 'This request was withdrawn.'
    }
    const can = j.state === 'Review' || (j.state === 'Waiting' && j.capture)
    confirm(
      j.name,
      modes[j.state] || 'Inspect the operation before retrying.',
      can ? (j.state === 'Review' ? 'Acknowledge' : 'Cancel job') : 'Done',
      () => {
        if (can) {
          j.state = j.state === 'Review' ? 'Acknowledged' : 'Cancelled'
          record('Job ' + j.state.toLowerCase(), j.target)
        }
      },
      {
        commandResult:j.commandResult,commandSite:s.sites.find(a=>a.name===j.target),
        facts: [
          ['Job', '#' + j.id],
          ['Target', j.target],
          ['Status', j.state],
          ['Requested', when(j.age)]
        ]
      }
    )
  }
  function metricData(i, large = false) {
    let n = large ? 72 : 48,
      p = 0,
      pts = []
    const r = s.range
    for (let j = 0; j < n; j++) {
      const v =
        Math.sin((j + r * 9) * (0.45 + i * 0.021)) + Math.sin((j + i) * 0.87) * 0.46 + Math.cos(j * 0.14 + r) * 0.48
      const noise = Math.sin((j + 33) * (i + 5.74) * 1.913) * 0.37
      const y = [
        27 - (v + noise) * 7 - ((j + 5) % 18 === 0 ? 13 : 0),
        34 - (j / n) * 15 - 4 * v - 5 * noise,
        36 - (17 * Math.floor((j / n) * 7)) / 7 - 1.6 * v - 2 * noise,
        28 - v * 6 - 9 * noise - ((j + 3) % 24 === 0 ? 9 : 0)
      ][i]
      pts.push([(j * 240) / (n - 1), Math.min(44, Math.max(5, y))])
    }
    return pts.map(([x, y], i) => (i ? 'L' + x.toFixed(2) + ' ' + y.toFixed(2) : 'M0 ' + y.toFixed(2))).join(' ')
  }
  function metricVal(i) {
    return [
      [21.2, 23.8, 18.6, 20.7],
      [3.1, 3.42, 3.28, 3.62],
      [48.7, 48.6, 48.4, 46.5],
      [0.68, 0.82, 0.76, 0.73]
    ][i][s.range]
  }
  function clone(a, candidate = null, update = '', migration = false,serving={},image='',prepared=null) {
    if (databaseBlock(a)) return note(databaseBlock(a))
    const existing = a.stage
    const fields = [
      'Staging domain',
      ...(versions[a.kind] ? [['Runtime version', versions[a.kind]]] : []),
      ...(a.db.length ? [['Database', ['Masked copy', 'Empty database']]] : []),
      ['Uploads', ['Private copy', 'Empty directory']],
      ['Expiry', ['7 days', '14 days', '30 days', 'Manual']],
      ...(a.type === 4 && !candidate?.Upstream ? ['Separate upstream'] : [])
    ]
    form(
      existing ? 'Refresh staging' : 'Clone to staging',
      fields,
      {
        'Staging domain': existing?.name || 'stage.' + a.name,
        'Runtime version': prepared?.version||existing?.version || a.version,
        Database: a.db.length ? 'Masked copy' : 'None',
        Uploads: 'Private copy',
        Expiry: '7 days',
        'Separate upstream': 'https://sandbox.example'
      },
      (v) => {
        const stage = makeStage(a, v['Staging domain'], v['Runtime version'], v.Database)
        Object.assign(stage, {
          phpSettings:a.ops?.php?phpValues(a.ops.php.rows):undefined,
          serving:{...current(a),...v.serving},image,prepared,
          uploads: v.Uploads,
          expires: v.Expiry,
          checks: false,
          source: a.type === 4 ? candidate?.Upstream || v['Separate upstream'] : a.settings.Source,
          revision: (existing?.revision || 0) + 1
        })
        if (update) {
          stage.source = update
          stage.reviewUpdate = true
          if (migration) stage.migration = 'Additive migration'
        }
        if (candidate) {
          stage.pending = candidate
          delete a.pending
        }
        a.stage = stage
        job('Created private clone', stage.name)
        go('Staging', a)
        flow.result(a, 'Private copy ready at ' + stage.name + '. Run checks before promoting it.')
      },
      existing ? 'Replace private copy' : 'Create private copy',
      (existing ? 'This replaces the previous staging copy. ' : '') +
        'Each database gets new credentials. Added users stay in production. External integrations, workers and schedules start disabled.'
    )
    modal.value.validate = (v) =>
      !validDomain(v['Staging domain']) || (v['Staging domain'] !== existing?.name && exists(v['Staging domain']))
        ? 'Choose an unused staging hostname.'
        : a.type === 4 && !candidate?.Upstream
          ? upstreamError(v['Separate upstream']) ||
            (new URL(v['Separate upstream']).origin === a.settings.Upstream ? 'Choose a separate upstream.' : '')
          : ''
    const validate=modal.value.validate
    stageFields(a,current(a),serving)
    const validateStage=modal.value.validate
    modal.value.validate=v=>validate(v)||validateStage(v)
  }
  function testStage(a) {
    const st = a.stage
    st.checks = false
    st.testing = true
    const j = job('Staging checks', st.name, 'Running')
    setTimeout(() => {
      st.testing = false
      st.checks = true
      j.state = 'Succeeded'
      if (a.stage === st) flow.result(a, 'Staging checks passed.', 'Staging')
    }, 1400)
  }
  function stageFields(a,base,changes,image=false){
    if(!a.container && a.type!==4)return
    Object.assign(modal.value,{active:base,image,validate(v){
      if(image&&!s.access.allowed(v['Release image']))return 'Check access to the private image.'
      if(v.serving?.healthPath==='/missing')return runtimeError({code:'checks_failed',...base,...v.serving})
      return Object.entries(v.serving||{}).map(([k,x])=>runtimeProblem(k,x)).find(Boolean)
    }})
    modal.value.values.serving={...changes}
  }
  function changeStage(a) {
    const st = a.stage
    form(
      'Staging release',
      [
        ...(versions[a.kind] ? [['Runtime version', versions[a.kind]]] : []),
        ...(a.container && a.sourceKind!=='git'?['Release image']:[]),
        'Release label',
        ['Migration', ['No migration', 'Additive migration', 'Incompatible migration']],
        ['Outbound traffic', ['Blocked', 'Test services only']]
      ],
      {
        'Runtime version': st.version,
        'Release image':st.image||a.settings.Source,
        'Release label': st.source,
        Migration: st.migration,
        'Outbound traffic': st.egress
      },
      (v) => {
        Object.assign(st, {
          version: v['Runtime version'],
          source: v['Release label'],image:v['Release image'],
          serving:{...current(a),...st.serving,...v.serving},
          migration: v.Migration,
          checks: false,
          revision: st.revision + 1,
          egress: v['Outbound traffic']
        })
        job('Staging release changed', st.name)
      },
      'Update staging',
      'Settings apply only to the private environment. Rerun checks after changing the release.'
    )
    stageFields(a,st.serving||current(a),{},a.container && a.sourceKind!=='git')
  }
  function makeBackup(a) {
    const copy = {
      id: newID(),
      site: a?.id,
      name: a?.name || 'Full server',
      age: 0,
      rev: a?.rev,
      databases:a ? databaseSnapshot(a) : undefined,
      size: a ? '468 MB' : '6.3 GB',
      verified: false,
      remote: false
    }
    s.backups.unshift(copy)
    if (a) a.age = 0
    return copy
  }
  function activate(a, title, version = a.version, source = 'Michael Sowah', task, variablesCurrent = true) {
    if (title === 'Promoted from staging' && a.stage?.pending) {
      Object.assign(a.settings, a.stage.pending)
      a.runtime = a.stage.pending.Engine || a.runtime
    }
    if (a.restartRequired && variablesCurrent) {
      a.environmentMessage = 'The new release is using all saved variables.'
      applySaved(a)
    }
    if(variablesCurrent)pendingLimits(a)
    if(a.lastCommands?.keyName)a.lastCommands=null
    a.rev++
    a.version = version
    a.stopped = false
    a.releases.unshift({ ...(a.project?{file:a.releases[0]?.file,commit:a.releases[0]?.commit,folders:a.ops.folders.rows,kept:true}:{}),rev: a.rev, title, age: 0, version, by: source })
    if(a.ops?.php)a.releases[0].phpSettings=phpValues(a.ops.php.rows)
    stampRelease(a)
    a.logs.unshift(['Application', 'INFO', 'Activated r' + a.rev])
    if (!task) job(title, a.name)
  }
  function promote(a) {
    if (databaseBlock(a)) return note(databaseBlock(a))
    const st = a.stage
    if (!st || a.rev !== st.baseline || !st.checks || st.migration === 'Incompatible migration') return
    confirm(
      'Promote to production',
      'A safety backup runs first. The tested image replaces the live code. Production keeps its databases, users, passwords and uploads. Code rollback does not undo database changes.'+
        (stagingOnly(a).length?' Staging-only databases will not be promoted. Check that the new version works without them.':''),
      'Promote release',
      () => {
        makeBackup(a)
        if (st.migration !== 'No migration')
          a.migrations = [...(a.migrations || []), 'Expand schema · r' + (a.rev + 1)]
        applyPhp(a,st.phpSettings)
        applyRuntime(a,{port:st.serving?.port,healthPath:st.serving?.healthPath})
        if(st.image)a.settings.Source=st.image
        activate(a, 'Promoted from staging', st.version)
        if(st.prepared)Object.assign(a.releases[0],{commit:st.prepared.commit,file:st.prepared.file})
        if (st.reviewUpdate) a.updated = true
        a.stage = null
        flow.result(a, 'Promotion complete. Revision r' + a.rev + ' is serving traffic.')
      },
      {
        phpReview: phpFacts(a,st.phpSettings),
        facts: [
          ['Production', a.name],
          ...(a.ops?.commands.approved?[a.ops.commands.migration,...a.ops.commands.commands].filter(c=>c?.text).map(c=>['Command',c.text]):[]),
          ...servingChanges(current(a),st.serving),
          ['Live revision', 'r' + a.rev],
          ['Tested release', a.kind + ' ' + st.version + ' · s' + st.revision],
          ['Database', st.migration],
          ...(stagingOnly(a).length ? [['Only in staging',stagingOnly(a).join(', ')]]:[]),
          ['Workers', 'Drain and restart']
        ],
        match: a.name
      }
    )
  }
  function rollback(a, r = a.releases[1]) {
    if (!r || flow.pending(a)) return
    if(r.kept===false)return note(filesGone(r))
    const revision = a.rev
    function restore(){
      if (flow.pending(a)) return flow.result(a, flow.rollbackReason(a))
      if (a.rev !== revision) return flow.result(a, 'The release changed. Review it again before rolling back.')
      applyPhp(a,r.phpSettings)
      applyRuntime(a,r)
      activate(a, 'Rollback to r' + r.rev, r.version, undefined, undefined, false)
      if(a.project)Object.assign(a.releases[0],{commit:r.commit,file:r.file,folders:r.folders})
      flow.result(a, 'Rolled back to r' + r.rev + ' as r' + a.rev + '. Database and uploads were kept.')
    }
    confirm(
      'Roll back ' + a.name + '?',
      (a.project?'Rollback rebuilds missing folders with the old file commands. It runs no data commands.':'Rollback runs no commands.')+' The site keeps the variables it is using now. Changes saved for later stay pending. Database changes and uploads stay in place.',
      'Roll back',
      () => {
        if(a.project&&s.projects.failRollback)return s.projects.recover(a,r,restore)
        restore()
      },
      {
        phpReview: phpFacts(a,r.phpSettings),
        facts: [
          ['Current', 'r' + a.rev],
          ['Target', 'r' + r.rev + ' · ' + r.title],
          ...servingChanges(current(a),r,true),
          ...(r.changedVariables?.length ? [['Variables changed since then', r.changedVariables.join(', ')]] : [])
        ]
      }
    )
  }
  function deploy(a,release) {
    if (!a) {
      choose('Deploy an application', deploy)
      return
    }
    flow.update(a,release)
  }
  function backup(a) {
    if (a && !a.all) return startBackup(a)
    const blocked = active.value.find(databaseBlock)
    if (blocked) return note(databaseBlock(blocked))
    confirm(
      'Back up this server?',
      'Create one encrypted archive covering all sites. Each database is copied separately, so their snapshots can be from different times.',
      'Start server backup',
      () => {
        const j = job('Full backup', host, s.paused ? 'Waiting' : 'Running')
        if (s.paused) {
          j.capture = 'all'
          return taskDetails(j)
        }
        runCapture(j, null)
        open({ kind: 'progress', title: 'Server backup', job: j })
      }
    )
  }
  function runCapture(j, target) {
    j.state = 'Running'
    setTimeout(() => {
      makeBackup(target)
      j.state = 'Succeeded'
      record('Backup finished', j.target)
    }, 3500)
  }
  function pause() {
    if (s.paused) {
      s.paused = false
      s.jobs
        .filter((j) => j.state === 'Waiting' && j.capture)
        .forEach((j) =>
          runCapture(
            j,
            s.sites.find((a) => a.id === j.capture)
          )
        )
      record('Resumed dispatch')
    } else
      confirm(
        'Pause job dispatch',
        'Current operations can finish. New backup requests will wait for resume.',
        'Pause',
        () => {
          s.paused = true
          record('Dispatch paused')
        }
      )
  }
  function stopSite(a) {
    confirm(
      a.stopped ? 'Start site' : 'Stop site',
      a.name +
        ' will ' +
        (a.stopped ? 'receive' : 'stop receiving') +
        ' traffic. The release and data stay in place.',
      a.stopped ? 'Start site' : 'Stop site',
      () => {
        a.stopped = !a.stopped
        if (!a.stopped && a.restartRequired) {
          applySaved(a)
          a.environmentMessage = 'Site started with all saved variables.'
        }
        record(a.stopped ? 'Site stopped' : 'Site started', a.name, true, a.stopped ? 'stop' : 'start')
      }
    )
  }
  function retire(a) {
    if (databaseBlock(a)) return note(databaseBlock(a))
    confirm(
      'Retire application',
      'Traffic stops. Data, release history and recovery points stay available. A retired site is not permanently deleted.'+
        (a.db.length?' All database logins lose access and open connections close.':''),
      'Retire application',
      () => {
        a.retired = true
        job('Site retired', a.name)
        go()
        flow.result(null, a.name + ' retired. Its files and backups were kept.')
      },
      { match: a.name, danger: true, reviewPassword: () => true }
    )
  }
  function edit(title, obj, fields, after = () => {}, text = '') {
    form(
      title,
      fields,
      obj,
      (v) => {
        Object.assign(obj, v)
        after(v)
        record(title + ' saved')
      },
      'Save changes',
      text
    )
  }
  function editVariable(site, item, removing) {
    if (databaseBlock(site)) return note(databaseBlock(site))
    flow.variable = { site, item, removing }
  }
  function editList(label, list, fields, defaults = {}, item = null, after = () => {}) {
    form(
      (item ? 'Edit ' : 'Add ') + label,
      fields,
      item || defaults,
      (v) => {
        if (v.Type === 'Secret') v.Value = '••••••••'
        if (item) Object.assign(item, v)
        else list.push(v)
        after(item || v)
        record(label.charAt(0).toUpperCase() + label.slice(1) + (item ? ' updated' : ' added'))
      },
      item ? 'Save changes' : 'Add ' + label
    )
  }
  function remove(label, list, item) {
    confirm(
      'Remove ' + label + '?',
      'This removes the selected entry from the preview.',
      'Remove',
      () => {
        const i = list.indexOf(item)
        if (i >= 0) list.splice(i, 1)
        record('Removed ' + label)
      },
      { danger: true, reviewPassword: () => label === 'schedule' && item.Status === 'Enabled' }
    )
  }
  function editWorker(a, w) {
    if(!w)return a.ops.worker.open()
    form('Scale worker group',[['Replicas','number',1,32]],{Replicas:w.Replicas},values=>{
      w.Replicas=values.Replicas
      w.Running=Number(w.Replicas)
      record('Worker group scaled')
    },'Scale')
  }
  function manualSnapshot() {
    confirm(
      'Create server snapshot',
      'Save a sample provider snapshot of prod-01. Snapshots do not replace verified application backups.',
      'Create snapshot',
      () => {
        s.captures.unshift({ id: newID(), time: clock(0) })
        job('Snapshot created', host)
      }
    )
  }
  function editDomains(a, d) {
    editList(
      'domain',
      a.domains,
      ['Domain'],
      { Issuer: "Let's Encrypt", Expires: calendarDay(Date.now() + 90 * 86400000), Status: 'Issued' },
      d
    )
    modal.value.validate = (v) =>
      !validDomain(v.Domain) || (v.Domain !== d?.Domain && exists(v.Domain)) ? 'Enter a valid, unused hostname.' : ''
  }
  function fileAdd(a, folder, blank = false) {
    form(
      folder ? 'New folder' : blank ? 'New file' : 'Upload file',
      ['Name'],
      { Name: folder ? 'assets' : blank ? 'sample.txt' : 'sample.webp' },
      (v) => {
        a.files.push({
          Name: v.Name,
          Type: folder ? 'Folder' : 'File',
          Size: folder ? '—' : blank ? '0 KB' : '62 KB',
          Permissions: folder ? '0750' : '0640',
          Path: s.folder
        })
        record('File listing updated')
      },
      folder ? 'Create folder' : blank ? 'Create file' : 'Choose sample file',
      'Enter a sample name. No file is read from your device.'
    )
    modal.value.validate = (v) =>
      v.Name.includes('/') || a.files.some((f) => f.Name === v.Name && f.Path === s.folder)
        ? 'Enter a different name.'
        : ''
  }
  function newDB(a) {
    if (!a)
      return choose(
        'Choose an application',
        newDB,
        active.value.filter((x) => x.container && !databaseBlock(x))
      )
    if (databaseBlock(a)) return note(databaseBlock(a))
    dbAction('database-create', a)
  }
  function dbUser(a) {
    if (!a) return choose('Choose an application', dbUser, active.value.filter(x => x.db.some(d => d.status === 'ready')))
    dbAction('database-user-add', a)
  }
  function scheduleBackup(a, item) {
    editList(
      'schedule',
      s.schedules,
      [
        ['Scope', a ? [a.name] : ['Full server']],
        ['Frequency', ['Hourly', 'Daily', 'Weekly']],
        ['Time', 'time'],
        ['Retention', ['7 days', '14 days', '30 days', '90 days']],
        ['Destination', ['Local', ...s.destinations.map((x) => 'Local + ' + x.Provider)]],
        ['Status', enabled]
      ],
      {
        Scope: a?.name || 'Full server',
        Frequency: 'Daily',
        Time: '02:00',
        Retention: '14 days',
        Destination: 'Local',
        Status: 'Enabled'
      },
      item
    )
    modal.value.reviewPassword = (values) =>
      (item?.Status === 'Enabled' && values.Status === 'Disabled') ||
      (item?.Destination?.startsWith('Local + ') && values.Destination === 'Local')
  }
  function service(v, action) {
    confirm(
      action + ' ' + v.name,
      action === 'Stop'
        ? 'Applications using this service could become unavailable. This preview changes only the sample state.'
        : 'This simulates a service operation on ' + host + '.',
      action,
      () => {
        v.on = action !== 'Stop'
        job(v.name + ' · ' + action, host)
      },
      { danger: action === 'Stop' }
    )
  }
  function exportLogs(a) {
    download(
      'sample.log',
      logs(a)
        .map((x) => x.join(' '))
        .join('\n')
    )
  }
  function logs(a) {
    const lines = (
      s.day === 'Today'
        ? a.logs
        : [
            ['Application', 'INFO', 'Previous release ready'],
            ['Access', '200', 'GET /'],
            ['Caddy', '200', 'GET /health']
          ]
    )
      .filter(
        (l) => (s.log === 'All' || s.log === l[0]) && l.join(' ').toLowerCase().includes(s.search.toLowerCase())
      )
      .slice(0, +s.limit)
    return lines.map(([source, status, text], i) => [
      s.day === 'Today' ? clock(i * 2 + 1) : '21:0' + (9 - i),
      source,
      status,
      text
    ])
  }
  function runChecks(a) {
    a.workers.forEach((w) => (w.Running = Number(w.Replicas)))
    job('Reconciled worker slots', a.name)
  }
  function dropStage(a) {
    confirm(
      'Remove private copy',
      'Production stays online. The sample staging data will be discarded.',
      'Remove staging',
      () => {
        a.stage = null
        record('Staging removed', a.name)
      },
      { danger: true }
    )
  }
  function purge(a) {
    form(
      'Purge cache',
      [['Scope', ['All entries', 'URL', 'Tag']], 'Target'],
      { Scope: 'All entries', Target: '*' },
      () => record('Cache purged', a.name),
      'Purge cache'
    )
  }
  function drafts(a) {
    if (databaseBlock(a)) return note(databaseBlock(a))
    clone(a, a.pending)
    modal.value.values['Runtime version'] = a.pending['PHP version'] || a.version
  }
  function accountEdit() {
    edit('Operator profile', s.settings, [
      'Display name',
      ['Time zone', ['Africa/Accra', 'UTC', 'Europe/London']]
    ])
  }
  function serverReload() {
    s.updated = true
    note('Sample metrics refreshed')
    setTimeout(() => (s.updated = false), 2000)
  }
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
    add(11, 1, 'release-notes.md', 'text', 1, 3, '# Release notes\n\nCheck media uploads after each deployment.\n')
    add(12, 3, 'returns-policy.txt', 'text', 3, 1, 'Returns are accepted within 30 days.\n')
    add(13, 4, 'launch.svg', 'image', 413, 2)
    add(14, 6, 'notebook.svg', 'image', 125, 5)
    add(15, 5, 'orders.csv', 'text', 5, 7, 'month,orders\nOctober,256\nNovember,384\n')
    add(16, 7, 'index.html', 'text', 2, 8, '<!doctype html>\n<title>' + a.name + '</title>\n<h1>Welcome</h1>\n')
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
    items.find((x) => x.id === 11).star = true
    return items
  }
  const fm = reactive({
    get items() {
      return curr.value.disk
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
      return this.path(f.id)[0].id === 2
    },
    get dir() {
      return this.by(fsUI.dir)
    },
    get write() {
      return !!this.dir && !this.locked(this.dir)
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
      const q = fsUI.query.trim().toLowerCase()
      const data = this.items.filter((f) => {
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
      return fsUI.dir !== 'trash' && this.picked.every((f) => !this.locked(f))
    },
    get selectedRoots() {
      return this.picked.filter((x) => !this.path(x.parent).some((y) => fsUI.checked.includes(y.id)))
    },
    get places() {
      return this.folders
        .filter((x) => !this.locked(x) && !this.path(x.id).some((y) => fsUI.checked.includes(y.id)))
        .map((x) => this.full(x))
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
        archive: 'file-archive'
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
      fsUI.checked = this.picked.length === this.list.length ? [] : this.list.map((x) => x.id)
    },
    visit(id) {
      if (editing.value?.key.startsWith('rename')) editing.value = null
      fsUI.dir = id
      fsUI.checked = []
      fsUI.query = ''
      fsUI.tree = false
      for (const x of this.path(id)) if (!fsUI.expanded.includes(x.id)) fsUI.expanded.push(x.id)
    },
    toggle(id) {
      fsUI.expanded = fsUI.expanded.includes(id) ? fsUI.expanded.filter((n) => n !== id) : [...fsUI.expanded, id]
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
        this.children(parent).some((x) => x.id !== except && !x.trash && x.name.toLowerCase() === name.toLowerCase())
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
          if (!folder) this.inspect(this.by(x.id), true)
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
      modal.value.validate = (v) => (/^0[0-7]{3}$/.test(v.Mode) ? '' : 'Use a value between 0000 and 0777.')
    },
    pack(f) {
      const x = snapshot(f)
      x.sub = this.children(f.id)
        .filter((y) => !y.trash)
        .map((y) => this.pack(y))
      return x
    },
    unpack(x, id) {
      const item = { ...snapshot(x), id: newID(), parent: id, name: this.unique(x.name, id), age: 0, star: false }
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
          for (const x of batch) {
            if (copy) this.unpack(this.pack(x), dest.id)
            else if (x.parent !== dest.id) {
              x.name = this.unique(x.name, dest.id)
              x.parent = dest.id
            }
          }
          this.visit(dest.id)
          this.done(copy ? 'Copied to ' + dest.name : 'Moved to ' + dest.name)
        },
        copy ? 'Copy here' : 'Move here',
        'Existing names are kept. Conflicting copies receive a number.'
      )
    },
    compress() {
      const dest = this.write ? fsUI.dir : 1,
        batch = this.selectedRoots
      form(
        'Compress selection',
        ['Archive name'],
        { 'Archive name': 'archive.zip' },
        (v) => {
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
        },
        'Compress',
        'Creates a simulated ZIP in ' + this.full(this.by(dest)) + '.'
      )
      modal.value.validate = (v) =>
        this.invalid(v['Archive name'], dest) ||
        (!v['Archive name'].endsWith('.zip') ? 'Use the .zip extension.' : '')
    },
    extract(x) {
      confirm(
        'Extract archive?',
        x.payload.map((f) => f.name).join(', ') + ' · Existing files will be kept.',
        'Extract',
        () => {
          x.payload.forEach((y) => this.unpack(y, x.parent))
          this.visit(x.parent)
          this.done('Archive extracted')
        }
      )
    },
    trash() {
      const batch = this.selectedRoots
      confirm(
        'Move to trash?',
        batch.map((x) => x.name).join(', ') + '. You can restore these items from Trash.',
        'Move to trash',
        () => {
          for (const x of batch) x.trash = true
          this.done('Moved to trash')
        },
        { danger: true }
      )
    },
    restore() {
      const batch = this.picked
      for (const x of batch) {
        if (this.hidden(this.by(x.parent))) x.parent = 1
        x.name = this.unique(x.name, x.parent)
        x.trash = false
      }
      this.done('Restored ' + batch.length + ' items')
    },
    upload() {
      if (!this.write) return
      const samples = [
        ['campaign.svg', 'image', 214],
        ['catalog.csv', 'text', 14],
        ['announcement.txt', 'text', 1]
      ]
      open({
        kind: 'upload',
        title: 'Upload files',
        samples,
        values: { selection: ['campaign.svg'] },
        run: (v) => {
          for (const [name, kind, size] of samples.filter((x) => v.selection.includes(x[0]))) {
            this.items.push({
              id: newID(),
              name: this.unique(name, fsUI.dir),
              parent: fsUI.dir,
              kind,
              size,
              mode: '0640',
              age: 0,
              versions: [],
              body: name.endsWith('.csv') ? 'id,name\n01,Notebook' : 'Welcome to our new site.'
            })
          }
          this.done('Uploaded ' + v.selection.length + ' sample files')
        }
      })
    },
    view(f) {
      if (fsUI.dir === 'trash') return this.options(f)
      if (f.kind === 'folder') this.visit(f.id)
      else if (f.kind === 'archive') this.extract(f)
      else this.inspect(f)
    },
    inspect(f, editing = false) {
      open({
        kind: 'inspect',
        title: f.name,
        file: f,
        locked: this.locked(f),
        editing,
        values: { content: f.body },
        run: (v) => {
          if (v.content !== f.body) {
            f.versions.unshift(f.body)
            f.body = v.content
            f.age = 0
            f.size = Math.ceil(f.body.length / 1024)
            this.done('Saved ' + f.name)
          }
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
      if (name === 'Edit') this.inspect(f, true)
      if (name === 'Star' || name === 'Unstar') {
        f.star = !f.star
        this.done(f.star ? 'Added to starred' : 'Removed from starred')
      }
      if (name === 'Move') this.transfer(false)
      if (name === 'Copy') this.transfer(true)
      if (name === 'Compress') this.compress()
      if (name === 'Permissions') this.changeMode()
      if (name === 'Trash') this.trash()
      if (name === 'Restore') this.restore()
      if (name === 'Download') download(f.name, f.kind === 'image' ? this.art(f) : f.body)
    },
    art(f) {
      const x = 80 + ((f.id * 73) % 350)
      return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 300"><rect width="600" height="300" fill="#d9e4ff"/><circle cx="' +
        x +
        '" cy="95" r="49" fill="#ffa25e"/><path d="M0 220L130 94L300 241L470 109L600 210V300H0" fill="#7193f4"/><path d="M0 170L180 244L345 136L600 258V300H0" fill="#2949ad"/></svg>'
      )
    },
    picture(f) {
      return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(this.art(f))
    },
    actions(f) {
      if (fsUI.dir === 'trash') return [['Restore', 'undo-2']]
      const writable = !this.locked(f)
      return [
        ['Open', 'eye'],
        ...(writable && f.kind === 'text' ? [['Edit', 'pencil']] : []),
        [f.star ? 'Unstar' : 'Star', 'star'],
        ...(['text', 'image'].includes(f.kind) ? [['Download', 'download']] : []),
        ['Copy', 'copy'],
        ['Compress', 'archive'],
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

  // Only folders from the selected site's immutable release can be chosen.
  const rootPath = (folder) =>
    fm
      .path(folder.id)
      .slice(1)
      .map((x) => x.name)
      .join('/') || '.'
  const directory = reactive({
    get proxy() {
      return curr.value.type === 4
    },
    get service() {
      return serviceSite(curr.value)
    },
    get label() {
      return targetLabel(curr.value)
    },
    get key() {
      return this.proxy ? 'Upstream' : 'Root directory'
    },
    get saved() {
      return curr.value.pending?.[this.key] ?? curr.value.settings[this.key]
    },
    get draft() {
      return curr.value.rootDraft ?? this.saved
    },
    set draft(value) {
      curr.value.rootDraft = value
    },
    get savedPort() {
      return curr.value.pending?.['HTTP port'] ?? curr.value.settings['HTTP port']
    },
    get port() {
      return curr.value.portDraft ?? this.savedPort
    },
    set port(value) {
      curr.value.portDraft = String(value)
    },
    get changed() {
      return this.draft !== this.saved || (this.service && this.port !== this.savedPort)
    },
    get pending() {
      const p = curr.value.pending
      return !!(p?.[this.key] || (this.service && p?.['HTTP port']))
    },
    get folder() {
      return fm.folders.find((f) => fm.locked(f) && rootPath(f) === this.draft)
    },
    get error() {
      if (this.proxy) return upstreamError(this.draft)
      return this.folder ? '' : 'Choose an existing folder in Release. Use . for the top folder.'
    },
    get portError() {
      return this.service && (!/^[1-9]\d{0,4}$/.test(this.port) || Number(this.port) > 65535)
        ? 'Enter a port from 1 to 65535.'
        : ''
    },
    get resolved() {
      return resolvedPath(curr.value, this.draft)
    },
    get selected() {
      return resolvedPath(curr.value, rootPath(fm.dir))
    },
    reset() {
      delete curr.value.rootDraft
      delete curr.value.portDraft
    },
    browse() {
      const a = curr.value
      const id = this.folder?.id ?? 2
      go('Files & SSH', a)
      fsUI.picking = true
      fm.visit(id)
    },
    finish(select) {
      if (select && fm.dir && fm.locked(fm.dir)) this.draft = rootPath(fm.dir)
      go('Settings', curr.value)
      nextTick(() => document.getElementById('siteRoot')?.focus())
    },
    save() {
      const a = curr.value
      if (!this.changed || this.error || this.portError || editing.value) return
      const changes = { ...a.pending }
      const set = (key, value) => {
        if (value === a.settings[key]) delete changes[key]
        else changes[key] = value
      }
      set(this.key, this.proxy ? new URL(this.draft).origin : this.draft)
      if (this.service) set('HTTP port', this.port)
      if (Object.keys(changes).length) a.pending = changes
      else delete a.pending
      this.reset()
      record(this.pending ? 'Domain settings saved for staging' : 'Domain settings reset', a.name)
    }
  })
  function fileActions(f) {
    return fm.actions(f).map(([name, icon]) => ({
      label: name,
      icon: () => h(Icon, { name: icon, size: 16 }),
      color: name === 'Trash' ? 'error' : 'neutral',
      onSelect: () => {
        fsUI.checked = [f.id]
        setTimeout(() => fm.act(name, f), 10)
      }
    }))
  }

  function start() {
    if (!location.hash) history.replaceState(null, '', '#/sites')
    route()
  }
  return { accountEdit, activate, backup, capture, changeStage, clone, cooldown, create, dbAction, dbUser, deploy, directory, drafts, dropStage, edit, editDomains, editList, editVariable, editWorker, expiry, fileActions, fileAdd, fileSet, fm, go, job, leaveAuth, login, logout, logs, exportLogs, makeBackup, manualSnapshot, metricData, metricVal, newDB, pause, problems, promote, purge, readAdminSetup, record, remove, resolveError, retire, rollback, rootPath, route, runCapture, runChecks, scheduleBackup, serverReload, service, setupKey, simulate, startBackup, stopSite, switchAuth, syncAdminSetup, taskDetails, testStage, tick, uuid, start }
}
