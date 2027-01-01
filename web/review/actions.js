import {panelAccess} from './panelAccess.js'
import {notifications} from './notifications.js'
import {sampleAccounts} from './team.js'
import {proxyModel,changeProxy} from './proxy.js'
import {describeImage,setPaths} from './docker.js'
import {wordpress, applyChanges, wordpressCode} from './wordpress.js'
import {dockerRollback} from '../dashboard/docker.js'
import {wordpressRollback,wordpressPromotion,fullCopy} from '../dashboard/wordpress.js'
import { programFor } from '../dashboard/programs.js'
// Simulated actions for the design review. The installed console never imports this file.
import {explorer} from './files.js'
import {setupPhp, applyPhp} from './php.js'
import {phpValues,phpFacts} from '../dashboard/php.js'
import {reviewCi} from './ci.js'
import {projects} from './projects.js'
import { filesGone } from '../dashboard/project.js'
import {serverTools} from './server.js'
import {localOnly} from '../dashboard/server.js'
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
import { addressOf, pageNamed, pageOf } from '../dashboard/sitePages.js'

export function reviewActions(ctx) {
  const { act, active, add, centerActiveTab, choose, confirm, curr, dismiss, download, editing, exists, form, fsUI, health, host, inlineAt, jump, label, leaveFile, modal, note, open, openFile, s, unsaved, serverNav, serverTabs, tab, tabs, validDomain } = ctx
  const uuid = (id) => '718a6210-75da-426a-b1cb-' + String(id).padStart(12, '0')
  const flow = walkthrough({ s, confirm, validDomain, exists, route, go, job, note, makeBackup, activate })
  s.flow = flow
  s.access=sampleAccess(s)
  s.notifications=notifications(s)
  s.panelAccess=panelAccess(validDomain)
  s.endPanelStep = () => {
    s.panelStep = false
    if (location.hash === '#/panel-domain') {
      history.replaceState(null, '', '#/sites')
      route()
    } else flow.create()
  }
  s.accounts=sampleAccounts(s,{logout,record,go})
  s.legacyAccount=location.hash.startsWith('#/sign-in/legacy')
  s.runtime=reviewRuntime(s,activate)
  s.projects=projects(s,{go,clone,activate,job})
  for(const site of s.sites)setupOperations(site,s,exists)
  s.tools=serverTools(s,makeBackup,record)
  s.ci=reviewCi(s,route)
  const dbAction = databaseActions(s, flow, job)
  const create = flow.create
  let previousHash = location.hash
  function route() {
    const destination = location.hash
    if (unsaved() && previousHash !== destination && !s.login) {
      leaveFile(() => {
        history.pushState(null, '', destination)
        route()
      })
      history.replaceState(null, '', previousHash)
      return
    }
    openFile.value = null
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
    s.panelStep = area === 'panel-domain' && !s.login && s.rights?.server !== false
    s.accountOpen=area==='account'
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
      s.authFailure=''
      s.register = area === 'create-account' && s.canCreateAdmin
      if (area === 'create-account' && !s.register) history.replaceState(history.state, '', '#/sign-in')
      s.scenario = s.expired ? 'expired' : 'login'
      document.title = (s.register ? 'Create account' : 'Sign in') + ' · Keelstead'
      window.scrollTo(0, 0)
      return
    }
    if(s.completeAccount)return
    if (s.login) return logout(s.expired)
    if ((area==='server' && !s.rights.server && !(id==='activity' && s.rights.audit)) ||
      (area==='sites' && ['new','configure'].includes(id) && !s.rights.add))return go()
    s.accountOpen=area==='account'
    const a = area === 'site' ? active.value.find((a) => String(a.id) === id) : null
    if (area==='site'&&!a)return go()
    if (a) {
      setupOperations(a,s,exists)
      if(a.proxy)a.ops.proxy??=proxyModel(a,activate)
      if(a.wp)a.ops.wordpress??=wordpress(a,{flow,go,makeBackup,activate,clone})
      if(a.php) setupPhp(a,activate)
      s.ci.prepare(a)
      s.ci.page=s.rights.manage && sub==='deployments' && location.hash.split('/')[4]==='ci'
      s.ci.focus=location.hash.endsWith('/commands')
      a.disk ??= fileSet(a)

      if (s.sid !== a.id) {
        fsUI.dir = a.disk.find(x=>!x.parent)?.id??1
        fsUI.limit=200
        fsUI.expanded = [1]
        fsUI.checked = []
        fsUI.tree = false
        fsUI.query = ''
      }
    }
    s.sid = a?.id || 0
    s.area = a ? 'site' : area === 'server' ? 'server' : 'sites'
    s.page = a
      ? pageOf(sub, a).page
      : s.area === 'server'
        ? serverNav.find(([p]) => sl(p) === id)?.[0] || 'Overview'
        : 'Sites'
    flow.page = flow.resolve(area === 'sites' ? id : '', sub)
    if (flow.page) {
      s.area = 'walkthrough'
      s.page = { new: 'Add site', configure: 'Configure site', progress: 'Progress', update: 'Deploy update', visit: 'Preview', packages:'WordPress', 'wp-update':'Deploy update' }[flow.page]
    }
    s.part = a ? pageOf(sub, a).part : ''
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
      (a ? addressOf(page) : sl(page)) +
      (!a && tab ? '/' + sl(tab) : '')
    if (location.hash !== hash) history.pushState(null, '', hash)
    route()
    if (a) tab ||= pageNamed(page).part
    if (a && tab) nextTick(() => jump(tab))
  }
  window.addEventListener('popstate', route)
  function expiry() {
    s.expiresAt=Date.now()+1800000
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
  function signInBack() {
    s.codeStep = false
    s.authFailure = ''
  }
  function login({ name, email = s.previewEmail, code, password,setupCode }) {
    if(s.completeAccount){
      Object.assign(s.accounts.me,{Name:name,Email:email})
      s.previewEmail=email
      s.legacyAccount=s.completeAccount=false
      leaveAuth()
      return go()
    }
    if(s.register && setupCode!=='ABCDEFGHJKLM'){
      s.authFailure=setupCode==='EXPIRED12345'?'setup_expired':'setup_invalid'
      return
    }
    if(!name&&!s.codeStep){
      const member=s.legacyAccount?s.roles[0]:s.roles.find(u=>u.Email.toLowerCase()===email.toLowerCase())
      if(!member||member.Status==='Disabled'||password==='wrong')return s.authFailure='login'
      s.accounts.select(member)
    }
    if (!name && s.access.enabled && !s.codeStep) {
      s.previewEmail = email
      s.authFailure = ''
      s.codeStep = true
      return
    }
    if(!name && !s.access.login(code))return
    s.codeStep = false
    s.authFailure=''
    if(s.legacyAccount&&!name){s.completeAccount=true;return}
    if (name) {
      readAdminSetup()
      if (!s.register || !s.canCreateAdmin) return route()
      s.adminCreated = true
      try {
        localStorage.setItem(setupKey, '1')
      } catch {
        /* Keep setup closed for this page. */
      }
      Object.assign(s.roles[0],{Name:name,Email:email})
      s.accounts.select(s.roles[0])
    }
    s.previewEmail = email
    leaveAuth()
    expiry()
    route()
    if (name) s.panelStep = true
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
  function capture(a, request, destination) {
    if (a.capture && !a.capture.done) return
    const page = s.page
    const j = job('Capture backup', a.name, 'Waiting')
    s.notice = ''
    a.capture = { id: j.id, revision: a.rev, request, done: false, state: 'Waiting' }
    const c = a.capture
    c.finish = () => {
      if (c.done) return
      makeBackup(a,destination)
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
  function backupChoices(){
    return {fields:[['Destination',[localOnly,...s.destinations.map(d=>d.Name)]]],values:{Destination:localOnly}}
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
      ({Destination}) => {
        if (a.rev !== rev) {
          go('Backups', a)
          return simulate('409')
        }
        capture(a, crypto.randomUUID(),Destination)
        flow.result(fromSites ? null : a, 'Backing up ' + a.name + '…')
      },
      {
        ...backupChoices(),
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
    s.activity.unshift({ action, target, age: 0, actor: s.accounts.me.Name,actorId:s.accounts.me.id })
    if (!announce) return
    if (curr.value && [curr.value.name, curr.value.stage?.name].includes(target)) flow.result(curr.value, action, s.page, operation)
    else if (s.area === 'sites') flow.result(null, action + ' · ' + target)
    else note(action + ' · ' + target)
  }
  function job(name, target, state = 'Succeeded', operation) {
    const j = { id: newID(), name, target, state, age: 0,actor:s.accounts.me.Name,actorId:s.accounts.me.id }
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
      ...(a.db.length && !a.wp ? [['Database', ['Masked copy', 'Empty database']]] : []),
      ['Uploads', ['Private copy', 'Empty directory']],
      ['Expiry', ['7 days', '14 days', '30 days', 'Manual']],
      ...(a.type === 4 && !candidate?.Upstream ? ['Separate upstream'] : [])
    ]
    form(
      existing ? 'Refresh staging' : 'Clone to staging',
      fields,
      {
        'Staging domain': existing?.name || 'stage.' + a.name,
        'Runtime version': prepared?.version ?? existing?.version ?? a.version,
        Database: a.wp ? 'Full copy' : a.db.length ? 'Masked copy' : 'None',
        Uploads: 'Private copy',
        Expiry: '7 days',
        'Separate upstream': 'https://sandbox.example'
      },
      (v) => {
        const stage = makeStage(a, v['Staging domain'], v['Runtime version'], v.Database)
        Object.assign(stage, {
          phpSettings:a.ops?.php?phpValues(a.ops.php.rows):undefined,
          serving:{...current(a),...v.serving},image,prepared,
          ...(a.ops?.docker && {kept:[...(prepared?.kept || a.ops.docker.paths)]}),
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
        (a.wp ? fullCopy+' ' : '') +
        'Each database gets new credentials. Added users stay in production. External integrations, workers and schedules start disabled.'
    )
    if(a.wp) {
      modal.value.reviewPassword=()=>true
      modal.value.facts=[['Database','Full copy']]
    }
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
        ...(a.container && !a.project && a.sourceKind!=='git'?['Release image']:[]),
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
    stageFields(a,st.serving||current(a),{},a.container && !a.project && a.sourceKind!=='git')
  }
  function makeBackup(a,destination) {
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
    const remote=s.destinations.find(d=>d.Name===destination)
    if(remote){copy.remote=true;copy.destination=remote.Name;remote.last=Date.now()}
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
    const previous = a.releases[0]
    a.releases.unshift({
      ...(a.project && {
        file:previous?.file, commit:previous?.commit, folders:a.ops.folders?.rows, kept:true,
        ...(programFor(a.type) && {startCommand:a.project.startCommand, pack:a.project.pack}),
        ...(a.type===1 && {programs:a.project.programs}),
        ...(a.type===6 && {modules:a.project.modules, startFiles:a.project.startFiles, packageList:a.project.packageList})
      }),
      rev:a.rev, title, age:0, version, by:source,actor:source==='CI'?'CI':s.accounts.me.Name,actorId:source==='CI'?null:s.accounts.me.id
    })
    if(a.type===2 && a.staticConfig){
      a.releases[0].staticConfig=a.staticConfig
      a.settings['Root directory']=a.staticConfig.root
      a.settings['Index file']=a.staticConfig.indexFile
      a.settings['SPA fallback']=a.staticConfig.spa?'Enabled':'Disabled'
    }
    if(a.proxy)a.releases[0].proxy={...a.proxy}
    if(a.type===3)a.releases[0].image=a.settings.Source
    if(a.wp)a.releases[0].wp=wordpressCode(a.wp)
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
      (a.wp?wordpressPromotion+' ':'')+
      'A safety backup runs first. The tested image replaces the live code. Production keeps its databases, users, passwords and uploads. Code rollback does not undo database changes.'+
        (stagingOnly(a).length?' Staging-only databases will not be promoted. Check that the new version works without them.':''),
      'Promote release',
      () => {
        const backup=makeBackup(a)
        if(st.prepared?.wp){
          applyChanges(a.wp,st.prepared.wp)
          a.ops.wordpress.changes=[]
        }
        if (st.migration !== 'No migration')
          a.migrations = [...(a.migrations || []), 'Expand schema · r' + (a.rev + 1)]
        if(st.prepared?.staticConfig) a.staticConfig=st.prepared.staticConfig
        if(a.type===1 && a.project && st.prepared?.programs) a.project.programs=st.prepared.programs
        if(a.type===6 && a.project && st.prepared?.modules) {
          const {modules,startFiles,packageList}=st.prepared
          Object.assign(a.project,{modules,startFiles,packageList})
        }
        if(programFor(a.type) && a.project && st.prepared?.startCommand)Object.assign(a.project,{startCommand:st.prepared.startCommand,pack:st.prepared.pack})
        applyPhp(a,st.phpSettings)
        applyRuntime(a,{port:st.serving?.port,healthPath:st.serving?.healthPath})
        if(st.image)a.settings.Source=st.image
        if(a.type===3 && st.image) {
          a.ops.docker.image=describeImage(st.image)
          setPaths(a.ops.docker,[...new Set([...a.ops.docker.paths,...(st.prepared?.kept||[])])])
        }
        activate(a, 'Promoted from staging', st.version)
        if(a.wp)a.releases[0].wpBackup=backup.id
        if(st.prepared)Object.assign(a.releases[0],{commit:st.prepared.commit,file:st.prepared.file})
        if (st.reviewUpdate) a.updated = true
        a.stage = null
        flow.result(a, 'Promotion complete. Revision r' + a.rev + ' is serving traffic.')
      },
      {
        phpReview: phpFacts(a,st.phpSettings),
        facts: [
          ['Production', a.name],
          ...(a.ops?.commands?.approved?[a.ops.commands.migration,...a.ops.commands.commands].filter(c=>c?.text).map(c=>['Command',c.text]):[]),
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
      if(a.type===1 && a.project) a.project.programs=r.programs
      if(a.type===6 && a.project) Object.assign(a.project,{modules:r.modules,startFiles:r.startFiles,packageList:r.packageList})
      if(a.proxy && r.proxy)changeProxy(a,r.proxy)
      if(r.image && a.type===3) {
        a.settings.Source=r.image
        a.ops.docker.image=describeImage(r.image)
      }
      if(r.wp && a.wp) {
        const code=snapshot(r.wp)
        if(a.wp.mode==='Standard'){delete code.Plugins;delete code.Themes}
        Object.assign(a.wp,code)
      }
      if(r.staticConfig)a.staticConfig=r.staticConfig
      if(programFor(a.type) && a.project)Object.assign(a.project,{startCommand:r.startCommand,pack:r.pack})
      applyPhp(a,r.phpSettings)
      applyRuntime(a,r)
      activate(a, 'Rollback to r' + r.rev, r.version, undefined, undefined, false)
      if(a.project)Object.assign(a.releases[0],{commit:r.commit,file:r.file,folders:r.folders})
      flow.result(a, 'Rolled back to r' + r.rev + ' as r' + a.rev + '. Database and uploads were kept.')
    }
    confirm(
      'Roll back ' + a.name + '?',
      (a.type===3?dockerRollback+' ':'')+
      (a.wp?wordpressRollback+' ':'')+
      (a.type===2?'The previous files and page settings will go online.':a.project?'Rollback rebuilds missing folders with the old file commands. It runs no data commands.':'Rollback runs no commands.')+(a.type===2?'':' The site keeps the variables it is using now. Changes saved for later stay pending. Database changes and uploads stay in place.'),
      'Roll back',
      () => {
        if(a.project&&s.projects.failRollback)return s.projects.recover(a,r,restore)
        restore()
      },
      {
        phpReview: phpFacts(a,r.phpSettings),
        facts: [
          ['Current', 'r' + a.rev],
          ...(a.wp && a.releases[0].wpBackup ? [['Backup','Backup #'+a.releases[0].wpBackup]] : []),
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
      ({Destination}) => {
        const j = job('Full backup', host, s.paused ? 'Waiting' : 'Running')
        j.destination=Destination
        if (s.paused) {
          j.capture = 'all'
          return taskDetails(j)
        }
        runCapture(j, null)
        open({ kind: 'progress', title: 'Server backup', job: j })
      },backupChoices()
    )
  }
  function runCapture(j, target) {
    j.state = 'Running'
    setTimeout(() => {
      makeBackup(target,j.destination)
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
      a.type===2 ? a.name + (a.stopped?' will receive traffic again.':' · Visitors see an error until you start it again. The files stay.') : a.name +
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
        flow.result(null, a.name + ' retired. Its data and backups were kept.')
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
    s.accounts.reset()
    history.pushState(null,'','#/account')
    route()
  }
  function serverReload() {
    s.updated = true
    note('Sample metrics refreshed')
    setTimeout(() => (s.updated = false), 2000)
  }
  const {fm,fileSet,fileActions}=explorer({...ctx,record,publish:a=>flow.update(a,null,true)})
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
    get browseReason(){return !curr.value.disk.some(f=>f.id===2)?'This site runs from an image. Type the folder.':''},
    get folder() {
      return fm.folders.find((f) => fm.path(f.id)[0].id===2 && rootPath(f) === this.draft)
    },
    get error() {
      if (this.proxy) return upstreamError(this.draft)
      if(this.browseReason)return this.draft?"":"Enter a folder."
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
  function start() {
    if (!location.hash) history.replaceState(null, '', '#/sites')
    route()
  }
  return { accountEdit, activate, backup, capture, changeStage, clone, cooldown, create, dbAction, dbUser, deploy, directory, drafts, dropStage, edit, editDomains, editList, editVariable, editWorker, expiry, fileActions, fileAdd, fileSet, fm, go, job, leaveAuth, login, logout, logs, exportLogs, makeBackup, manualSnapshot, metricData, metricVal, newDB, pause, problems, promote, purge, readAdminSetup, record, remove, resolveError, retire, rollback, rootPath, route, runCapture, runChecks, serverReload, service, setupKey, signInBack, simulate, startBackup, stopSite, switchAuth, syncAdminSetup, taskDetails, testStage, tick, uuid, start }
}
