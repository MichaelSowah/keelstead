import {checkUpstream,proxyInfo,changeProxy} from './proxy.js'
import {proxyProblem} from '../dashboard/proxy.js'
import {describeImage,dockerSettings,setPaths} from './docker.js'
import {addressChange,english} from '../dashboard/wordpress.js'
import { programFor, reserved, selectedProgram } from '../dashboard/programs.js'
import { staticVersion,removingVersions } from '../dashboard/staticSite.js'
// Everything in this walkthrough lives in this tab. Never contact a repository,
// upload a file, retain a secret value or navigate to an operator-entered URL.
import {preparation} from './projects.js'
import { followWorking, publishWorking } from './workingCopy.js'
import {setupOperations,domains} from './operations.js'
import {execution,inspect,commandSteps,runCommand} from './commands.js'
import { dataMessages } from '../src/dataMessages.ts'
import { databaseBlock, databaseProblem, nameProblem, driverMessage } from '../dashboard/database.js'
import {current,stampRelease,applyRuntime,pendingLimits} from './runtime.js'
import {runtimeError} from '../dashboard/runtime.js'
import { sampleDatabase, applySaved } from './databases.js'
import { reactive, watch } from 'vue'
import {
  submissionDraft,
  namedDatabase,
  isLaravel,
  isWordPress,
  previewAddress,
  siteDraft,
  sources,
  sourceName,
  selectType,
  suppliedNames,
  domainError,
  validateDraft
} from '../dashboard/siteDraft.js'
import { upstreamError } from '../dashboard/serving.js'
import { site, certificate } from './fixture.js'

const defaults = () => ({
  ...siteDraft(previewAddress()),
  wpEmail: 'editor@example.test'
})

export function changes(a) {
  if (a.updated) return ['Update page layout', 'Improve mobile navigation']
  return a.container
    ? ['Add gift cards', 'Fix the total in the cart']
    : ['Refresh the home page', 'Improve mobile navigation']
}

function buildSite(f) {
  const a = site(f.private ? f.previewAddress : f.domain, f.type, 1, null, 0, 'First version')
  a.privatePreview = f.private
  if (f.private) {
    a.previewAddress = f.previewAddress
    a.domains = [{ Domain: a.name, Issuer: '—', Expires: '—', Status: 'Private preview' }]
  }
  a.sourceKind = f.source
  if(f.type===1) a.programRuntime=true
  if([0,1,2,5,6].includes(f.type)&&['git','files'].includes(f.source)){
    a.initialSource = {
      type:f.type, source:f.source, repository:f.repository, branch:f.branch, projectFolder:f.projectFolder,
      ...(programFor(f.type) && {startCommand:f.startCommand, pack:f.checked.pack}),
      ...(f.type===1 && {programs:f.checked.programs}),
      ...(f.type===6 && {packageGroups:f.packageGroups, packageList:f.checked.packageList, modules:f.checked.modules, startFiles:f.checked.startFiles})
    }
    a.initialFolders=f.folders
    a.initialCommit=f.checked?.commit
    a.initialFile=f.checked?.file
  }
  a.version = a.releases[0].version = f.type===1 && f.source==='files' ? selectedProgram(f.startCommand,f.checked)?.version || '' : f.version
  a.settings.Source = sourceName(f)
  if(f.type===3) a.docker=dockerSettings(a,f)
  a.repo.Repository = a.settings.Source
  a.repo.Branch = f.source === 'git' ? f.branch : '—'
  a.repo['Build method'] = sources[f.source]
  if (isWordPress(f))
    a.wp = {
      project: f.source!=='wordpress',
      mode: f.wpMode, language:f.wpLanguage,
      Title: f.source==='wordpress'?f.wpTitle:'—',
      Administrator: f.source==='wordpress'?f.wpAdmin:'—',
      Email: f.source==='wordpress'?f.wpEmail:'—',
      Multisite: f.multi ? 'Enabled' : 'Disabled'
    }
  if (a.php) {
    a.runtime = f.engine
    a.settings['Build preset'] = f.preset
  }
  if (f.type === 4) {
    a.preserve=f.preserve
    a.proxy=proxyInfo(new URL(f.upstream).origin,f.health,f.follow)
    changeProxy(a,{})
    a.releases[0].proxy={...a.proxy}
  }
  else a.settings['Root directory'] = f.root
  if (f.type === 2) {
    a.staticConfig=staticVersion(f,f.checked)
    a.settings['SPA fallback'] = f.spa ? 'Enabled' : 'Disabled'
    a.settings.Bundle = a.settings.Source
  }
  if (a.container) {
    a.settings['HTTP port'] = String(f.port)
    a.settings['Grace period'] = '15 seconds'
    a.settings['Health path'] = f.health
    a.settings['Memory limit'] = f.memory + ' MB'
    if (f.database) {
      a.db.push(
        sampleDatabase((namedDatabase(f) && !isWordPress(f) && f.databaseName) || 'app_' + a.id, {
          php: namedDatabase(f),
          engine: isWordPress(f) || (namedDatabase(f) && f.databaseEngine === 'mysql') ? 'mysql-8.0' : 'postgresql-16'
        })
      )
    }
    a.vars = [...suppliedNames(f), ...f.vars.map((v) => v.name)].map(secret)
    if (programFor(f.type) && f.source!=='image') for(const v of a.vars) {
      if(reserved(f.type,v.name)) v.managed=true
    }
    if (isLaravel(f)) {
      if (f.keyMode === 'existing') a.vars.push(secret('APP_KEY'))
      a.scheduler = f.scheduler
      if (+f.workers)
        a.workers.push({
          Group: 'default',
          Replicas: String(f.workers),
          Running: +f.workers,
          Command: 'php artisan queue:work',
          Timeout: '60'
        })
    }
  }
  stampRelease(a)
  return a
}
const secret = (name) => ({ name, value: null, secret: true, hidden: false, pending: false })

export function walkthrough({ s, validDomain, exists, confirm, go, route, job, activate, makeBackup }) {
  function resolve(page, id) {
    flow.variable = null
    if (page !== 'new' && page !== 'configure') {
      flow.form.vars = []
      flow.form.keyValue = ''
    }
    flow.run = flow.runs.find((r) => r.task.id === Number(id))
    flow.target = s.sites.find((a) => a.id === Number(id) && !a.retired)
    if (page === 'new') return page
    if (page === 'configure') return flow.form.type == null ? 'new' : page
    if (page === 'progress' && flow.run) return page
    if (['packages','wp-update'].includes(page) && flow.target?.ops?.wordpress) return page
    if (page === 'visit' && flow.target) return page
    if (page === 'update' && flow.target && flow.plan?.a === flow.target) return page
    return ''
  }
  function show(page, id) {
    const hash = '#/sites/' + page + (id ? '/' + id : '')
    if (location.hash !== hash) history.pushState(null, '', hash)
    route()
  }
  function create(options) {
    flow.project?.cancelUpload();flow.project=null;flow.form = defaults()
    flow.expanded = {}
    flow.error = ''
    if (options?.runtime) choose(options.runtime, options.version)
    else show('new')
  }
  function choose(name, version) {
    const previous=flow.form.type
    if (!selectType(flow.form, name, version)) return show('new')
    if(previous!==flow.form.type && (programFor(flow.form.type)||programFor(previous))) {
      delete flow.form.commandSet
      delete flow.form.savedFileCommands
    }
    if(previous!==flow.form.type&&flow.project){
      flow.project.cancelUpload()
      flow.project=null
      delete flow.form.repository
      delete flow.form.checked
      delete flow.form.commandSet
      for(const key of ['customPreset','customVersion','customFolders','customCommands','customRoot'])flow.form[key]=false
    }
    if([0,1,2,5,6].includes(flow.form.type)&&!flow.project){
      Object.assign(flow.form,{version:programFor(flow.form.type)?flow.form.version:flow.form.type===2?'Caddy':'8.5',repository:'',branch:'',projectFolder:'',folders:[]})
      flow.project=preparation(s,flow.form)
    }
    flow.error = ''
    show('configure')
  }
  function checkDomain(domain) {
    return domainError(
      domain,
      validDomain,
      (name) => exists(name) || flow.runs.some((r) => r.creating && r.status === 'running' && r.a.name === name)
    )
  }
  function submit({password,adminPassword,prepared,approvedAddress}={}) {
    if(flow.form.source==='wordpress' && !(adminPassword?.length>=12))return flow.error='At least 12 characters.'
    if(password==='wrong'||flow.form.type===4&&!password)return flow.error='The password is not correct.'
    const f = submissionDraft(flow.form)
    if([0,1,2,5,6].includes(f.type)&&['git','files'].includes(f.source)){
      if(!flow.project?.result||prepared!==flow.project.result.id)return flow.error='Check the files first.'
      f.checked=flow.project.result
    }
    flow.error = validateDraft(f, checkDomain)
    if (flow.error) return
    if(f.source==='image' && !s.access.allowed(f.image))return
    if(f.type===4){
      const answer=checkUpstream(f.upstream,f.health)
      flow.error=proxyProblem(answer)
      if(!flow.error && answer.address!==approvedAddress)flow.error='This site changed. Review your settings again.'
      if(flow.error)return
    }
    const a = buildSite(f)
    const db = a.db[0]
    if (db) {
      const databases = [
        ...s.sites,
        ...flow.runs.filter((r) => r.creating && r.status === 'running').map((r) => r.a)
      ].flatMap((site) => site.db)
      flow.error = nameProblem(db.name, true) || databaseProblem(db, databases)
      if (db.engine === 'mysql-8.0') {
        if (!flow.mysql.available)
          flow.error = 'MySQL is ' + flow.mysql.reason.toLowerCase() + '. Choose PostgreSQL or check Services.'
        else if (a.php && flow.driverMissing) flow.error = driverMessage
      }
      if (flow.error) {
        flow.expanded.advanced = true
        return
      }
    }
    const steps = []
    if (f.source === 'git') steps.push(['Getting your code', sourceName(f) + ' · ' + (f.branch||'Default branch')])
    if (f.source === 'files') steps.push(['Reading your files', f.file])
    if (f.source === 'image') steps.push(['Getting your image', f.image])
    if(f.type===2) steps.push(['Checking the public folder',f.root])
    else if([1,5].includes(f.type) && f.source==='files') steps.push(['Preparing the build',f.startCommand])
    else if (['files', 'git'].includes(f.source)) steps.push(['Building your site', f.choice + ' · ' + f.version])
    if (a.db.length)
      steps.push([
        'Creating your database',
        (a.db[0].engine === 'mysql-8.0' ? 'MySQL 8.0' : 'PostgreSQL 16') + ' · ' + db.name
      ])
    const commands=execution(a.container?f.commandSet:null)
    if(a.container){
      a.initialCommands=f.commandSet
      a.deployedSet=1
    }
    if(f.source==='wordpress')steps.push(['Installing WordPress',f.wpTitle])
    commandSteps(steps,commands,true)
    steps.push(['Checking the site', 'GET ' + (a.container || a.type===4 ? f.health : '/')])
    commandSteps(steps,commands)
    steps.push([
      f.private ? 'Opening your private preview' : 'Putting the site online',
      f.private ? a.name : 'HTTPS · ' + f.domain
    ])
    const daily = f.daily
    function start() {
      flow.project=null
      flow.form = defaults()
      flow.expanded = {}
      run({ a, steps, commands, daily, creating: true })
    }
    start()
    return true
  }
  function pending(a) {
    return flow.runs.find((r) => r.a.id === a.id && r.status !== 'done')
  }
  function deploying(a) {
    return pending(a)?.status === 'running'
  }
  function rollbackReason(a) {
    const run = pending(a)
    if (!run) return ''
    return run.status === 'running'
      ? 'Wait for this deployment to finish before rolling back.'
      : 'Resolve the stopped update before rolling back.'
  }

  function update(a,release,working) {
    if(a.sourceKind==='wordpress') {
      if(a.ops?.wordpress?.changes.length)return a.ops.wordpress.review()
      return go('Settings',a,'WordPress')
    }
    setupOperations(a,s,exists)
    const existing = pending(a)
    if (existing) return progress(existing)
    const kind = a.sourceKind || (a.type === 4 ? 'proxy' : a.type === 2 ? 'files' : 'image')
    const git = kind === 'git'
    flow.plan = {
      a,
      kind,
      ...(a.type===3 && {kept:[...a.ops.docker.paths]}),
      active:current(a),serving:{},
      revision: a.rev,
      stopped: a.stopped,
      origin: s.page,
      version: a.version,
      source: git
        ? a.repo.Repository
        : kind === 'proxy'
          ? a.settings.Upstream
          : kind === 'files'
            ? ''
            : a.settings.Source,
      changes: git ? changes(a) : [],
      title: git ? changes(a)[0] : 'Release r' + (a.rev + 1),
      ...a.container&&a.ops?{
        approved:a.ops.commands.approved,
        set:a.ops.commands.set,
        commands:execution(a.ops.commands).map(c=>({...c,include:a.ops.commands.approved}))
      }:{},
      migrate: !!(a.container&&a.ops?.commands.approved&&a.ops.commands.migration?.text),
      migration: git && !!a.db.length && !a.updated,
      backup: a.container||!!a.db.length,
      scenario: 'success',
      error: ''
    }
    if(a.project){
      const f=reactive({...a.project,type:a.type,file:'',version:a.version})
      if(a.type===2) Object.assign(f,{root:'',spa:a.staticConfig.spa})
      if(working)Object.assign(f,{source:'working',file:'Edited files'})
      else if(release?.file)f.source='files'
      else if(release?.commit)f.source='git'
      if(programFor(a.type)) flow.plan.approveStart=({password})=>{
        if(!password || password==='wrong'){flow.plan.error='The password is not correct.';return false}
        return true
      }
      flow.plan.kind=f.source
      flow.plan.project=preparation(s,f,a)
      if(working)flow.plan.project.check()
      if(release?.commit && !release.file){
        f.commit=release.commit.id
        const m=flow.plan.project
        m.commits=[{...release.commit,online:false},...m.commits.filter(c=>c.id!==f.commit)]
      }
    }
    show('update', a.id)
  }

  function deploy({password,prepared,approvedAddress}={}) {
    const p = flow.plan
    if(programFor(p.a.type) && p.project && p.project.form.startCommand!==p.a.project.startCommand && !password)
      return p.error='Confirm your password to change the start command.'
    if(p.migrate&&p.a.retryMigration&&!password)return p.error='Confirm your password before retrying the migration.'
    if(password==='wrong')return p.error='The password is not correct.'
    if(p.commands&&p.set!==p.a.ops.commands.set)return p.error='The commands changed. Open a fresh deployment review.'
    if(p.project){
      const r=p.project.result
      if(!r)return p.error='Check the files first.'
      if(s.projects.stale||prepared!==r.id){s.projects.stale=false;p.project.result=null;p.project.error={code:'prepared_changed'};return}
      if(p.a.type===1) p.version=selectedProgram(p.project.form.startCommand,r)?.version || ''
      p.title=r.file||r.commit.message
      p.source=r.file||p.project.form.repository
    }
    const { a, source, kind, migrate } = p
    if(kind==='image' && !s.access.allowed(source))return
    if(p.serving.healthPath==='/missing')return p.error=runtimeError({code:'checks_failed',...p.active,...p.serving})
    const backup = migrate || p.backup
    if (backup && databaseBlock(a)) return (p.error = databaseBlock(a))
    if (a.php && flow.driverMissing && a.db.some((d) => d.engine === 'mysql-8.0')) return (p.error = driverMessage)
    if (pending(a)) return progress(pending(a))
    if (!p.title.trim()) return (p.error = 'Enter a release label.')
    if(kind==='proxy'){
      if(!password)return p.error='The password is not correct.'
      const answer=checkUpstream(source,p.serving.healthPath || a.proxy.health)
      p.error=proxyProblem(answer)
      if(!p.error && answer.address!==approvedAddress)p.error='This site changed. Review your settings again.'
      if(p.error)return
    }
    if (kind === 'files' && !/\.zip$/i.test(source)) return (p.error = 'Choose the new ZIP archive.')
    if (!source.trim()) return (p.error = 'Choose the source for this release.')
    if (a.rev !== p.revision || a.stopped !== p.stopped || a.retired)
      return (p.error = 'The site changed. Open a fresh deployment review.')
    const steps = []
    if (backup) steps.push(['Backing up the site', 'Safety backup · r' + a.rev])
    steps.push(['Getting the new version', kind === 'git' ? source + ' · ' + a.repo.Branch : source])
    commandSteps(steps,p.commands||[],true)
    steps.push(['Testing the update privately', 'GET ' + (p.serving.healthPath || a.settings['Health path'] || '/')])
    commandSteps(steps,p.commands||[])
    steps.push([
      a.privatePreview ? 'Updating the preview' : 'Switching visitors to the update',
      'Activate r' + (a.rev + 1)
    ])
    function start() {
      flow.plan = null
      run({ ...p, backup, steps })
    }
    start()
  }

  function result(a, text, page = s.page, operation) {
    flow.results[(a?.id || 0) + '/' + page] = { text, operation, kind: text.endsWith('…') ? 'working' : 'info' }
  }
  function progress(r) {
    show('progress', r.task.id)
  }
  function run(spec) {
    const { a, creating, steps } = spec
    // The release only picks up variables saved before this attempt started.
    const variableRevision = a.variableRevision
    const task = job(creating ? 'Create site' : 'Deploy update', a.name, 'Running')
    // Each timer owns its job. Finishing one can never navigate away from another.
    flow.runs = flow.runs.filter((r) => r.a.id !== a.id)
    flow.runs.unshift({ ...spec, step: 0, status: 'running', task })
    const r = flow.runs[0]
    task.commandResult={commands:r.commands,creating}
    a.lastCommands=task.commandResult
    progress(r)
    const missing=r.commands?.find(c=>c.include&&c.missing)
    if(missing){
      for(const c of r.commands)c.state=c===missing?'program_missing':'skipped'
      return fail('commands')
    }
    function fail(status) {
      for(const c of r.commands||[])if(['running','waiting'].includes(c.state))c.state='skipped'
      r.status = status
      task.state = 'Failed'
    }
    function tick() {
      if (r.status !== 'running') return
      if (!creating && (a.retired || a.rev !== r.revision || a.stopped !== r.stopped)) return fail('changed')
      if (r.backup && r.step === 0) {
        const backup = makeBackup(a)
        backup.verified = true
        task.commandResult.backupID=r.backupID = backup.id
      }
      const failed=runCommand(r)
      if(failed==='commands')return fail('commands')
      if (failed==='migration') {
        r.message = 'MySQL migration stopped. Check the database and verified backup #' + r.backupID + '.'
        return fail('migration')
      }
      if (['missing', 'health'].includes(r.scenario) && !creating && r.step === (r.backup ? 2 : 1)) {
        a.logs.unshift([
          'Application',
          'ERROR',
          r.scenario === 'missing' ? 'Missing STRIPE_KEY' : 'Health check failed'
        ])
        return fail(r.scenario)
      }
      const next=r.commands?.find(c=>c.index===r.step+1)
      if(next)next.state='running'
      if (++r.step < steps.length) return setTimeout(tick, 1050)
      if(r.set)a.deployedSet=r.set
      if (creating) {
        if (exists(a.name)) return fail('changed')
        s.sites.unshift(a)
        setupOperations(a,s,exists)
        s.ci.prepare(a)
        if (r.daily)
          s.schedules.push({
            Scope: a.name,
            Frequency: 'Daily',
            Time: '02:00',
            Retention: 'Manual',
            Destination: 'Local',
            Status: 'Enabled'
          })
      } else {
        if(r.kept) {
          setPaths(a.ops.docker,r.kept)
          a.ops.docker.image=describeImage(r.source)
        }
        if(r.kind==='proxy')changeProxy(a,{upstream:new URL(r.source).origin,health:r.serving.healthPath || a.proxy.health})
        if (r.kind === 'files') a.settings.Bundle = r.source
        if (r.kind !== 'git') a.settings.Source = a.repo.Repository = r.source
        if(a.type===2 && r.project) {
          a.staticConfig=staticVersion(r.project.form,r.project.result,a.staticConfig)
          for(const old of removingVersions(a.releases,a.staticConfig.digest)) old.kept=false
        }
        if(a.type===1 && r.project) a.project.programs=r.project.result.programs
        if(a.type===6 && r.project) Object.assign(a.project,{
          modules:r.project.result.modules, startFiles:r.project.result.startFiles, packageList:r.project.result.packageList
        })
        if(programFor(a.type) && r.project) Object.assign(a.project,{startCommand:r.project.form.startCommand,pack:r.project.result.pack})
        applyRuntime(a,r.serving)
        const edited=r.project?.form.source==='working'
        followWorking(a,()=>{if(edited)publishWorking(a)})
        activate(a, r.title, r.version, sources[r.kind], task, a.variableRevision === variableRevision)
        if (r.migrate) a.migrations = [...(a.migrations || []), 'Database migrations · r' + a.rev]
        if(r.project){
          const result=r.project.result
          Object.assign(a.releases[0],edited?{edited:result.file,file:undefined,commit:undefined}:{file:result.file,commit:result.commit})
          const kept=new Set()
          if(a.type!==2)for(const v of a.releases){kept.add(v.file||v.commit?.id);if(kept.size>2)v.kept=false}
        }
        a.updated = true
      }
      if(a.sourceKind==='image'||r.kind==='image')s.access.use(a.settings.Source,a)
      task.state = 'Succeeded'
      r.status = 'done'
      r.message = creating
        ? a.privatePreview
          ? 'Your private preview is ready.'
          : 'Your site is online.'
        : 'Revision r' + a.rev + (a.privatePreview ? ' is ready in your private preview.' : ' is online.')
      if (flow.page === 'progress' && flow.run === r) openResult(r)
    }
    setTimeout(tick, 1050)
  }
  function openResult(r) {
    flow.runs = flow.runs.filter((other) => other !== r)
    if (r.a.retired) return go()
    const page = r.origin === 'Deployments' ? 'Deployments' : 'Overview'
    const message = r.message || 'Update cancelled. Revision r' + r.a.rev + ' is unchanged.'
    if (r.origin === 'Sites') {
      go()
      result(null, r.a.name + ' · ' + message)
    } else {
      go(page, r.a)
      result(r.a, message, page)
    }
  }
  function retry() {
    const r = flow.run
    if (!['missing', 'health'].includes(r.status)) return
    if (r.a.retired || r.a.stopped !== r.stopped || r.a.rev !== r.revision) {
      r.status = 'changed'
      return
    }
    if (r.status === 'missing' && !r.a.vars.some((v) => v.name === 'STRIPE_KEY'))
      r.a.vars.push(secret('STRIPE_KEY'))
    run({ ...r, scenario: 'success' })
  }
  function publish(a) {
    const revision = a.rev
    const temporary = a.name
    function putOnline(domain) {
      if (!a.privatePreview || a.name !== temporary || a.rev !== revision || a.stopped || a.retired || pending(a))
        return result(a, 'The site changed. Review it again before publishing.')
      const error = checkDomain(domain)
      if (error) return result(a, error)
      if(a.wp) makeBackup(a)
      a.name = domain
      a.domains[0] = { Domain: domain, ...certificate(74) }
      for (const schedule of s.schedules) {
        if (schedule.Scope === temporary) schedule.Scope = domain
      }
      a.privatePreview = false
      for (const key of a.ci?.keys || []) {
        if (key.state !== 'stopped') Object.assign(key, { state: 'stopped', reason: 'went_online' })
      }
      if(a.ops)a.ops.domains=domains(a,s,exists)
      job('Site published', a.name)
      result(a, a.name + ' is online over HTTPS.')
    }
    confirm(
      'Put site online?',
      (a.wp?addressChange+' ':'')+
      'Point your domain to this server. It will replace the temporary address and anyone can visit over HTTPS. Put online runs no commands.'+
      (a.ops?.commands&&a.deployedSet!==a.ops.commands.set?' The new commands run with the next deployment.':''),
      'Put online',
      ({ Domain }) => putOnline(Domain),
      {
        facts: [
          ['Private preview', temporary],
          ['Release', 'r' + revision]
        ],
        fields: [['Domain']],
        values: { Domain: '' },
        validate(values) {
          values.Domain = values.Domain.trim().toLowerCase()
          return checkDomain(values.Domain)
        }
      }
    )
  }
  function saveVariable(a, item, input) {
    const removing = !input.kind
    const secret = input.kind === 'secret'
    const next = { name: input.name, secret, value: secret ? null : input.value, hidden: false, pending: true }
    const restartNow = input.restart
    const waiting = deploying(a)
    const summary = (removing ? 'Removed ' : 'Saved ') + next.name
    const fail = restartNow && a.failNextRestart
    const task = job(
      summary + (restartNow ? ' and restarted' : ''),
      a.name,
      waiting ? 'Waiting' : fail ? 'Failed' : 'Succeeded'
    )
    a.variableRevision = (a.variableRevision || 0) + 1
    a.restartRequired = true
    function saved() {
      if (removing) {
        a.vars.splice(a.vars.indexOf(item), 1)
        a.removedVariables ??= []
        a.removedVariables.push(next.name)
      } else if (item) Object.assign(item, next)
      else a.vars.push(next)
      if (fail) {
        a.failNextRestart = false
        task.name = summary + ' · Restart failed'
        a.environmentMessage = dataMessages.restart_failed
        return
      }
      task.state = 'Succeeded'
      a.environmentMessage =
        summary +
        '.' +
        (a.stopped
          ? ' Changes apply when you start the site.'
          : ' The running site still uses the previous settings.')
      if (restartNow) restart(a, true)
    }
    if (waiting) {
      a.variableWaiting = true
      a.environmentMessage = 'Waiting for the deployment to finish.'
      const stop = watch(
        () => deploying(a),
        (busy) => {
          if (busy) return
          stop()
          a.variableWaiting = false
          saved()
        }
      )
    } else saved()
  }
  // Several variables at once, from a .env file.
  function saveVariables(a, variables, restartNow) {
    const names = variables.length === 1 ? variables[0].name : variables.length + ' variables'
    const waiting = deploying(a)
    const task = job('Saved ' + names + (restartNow ? ' and restarted' : ''), a.name, waiting ? 'Waiting' : 'Succeeded')
    a.variableRevision = (a.variableRevision || 0) + 1
    a.restartRequired = true
    function saved() {
      for (const { name, kind, value, link } of variables) {
        const secret = kind === 'secret'
        const next = { name, secret, value: secret ? null : value, hidden: false, pending: true, from: link }
        const old = a.vars.find((v) => v.name === name)
        if (old) Object.assign(old, next)
        else a.vars.push(next)
      }
      a.vars.sort((x, y) => (x.name < y.name ? -1 : 1))
      task.state = 'Succeeded'
      a.environmentMessage = 'Saved ' + names + '.' + (a.stopped ? ' Changes apply when you start the site.' : ' The running site still uses the previous settings.')
      if (restartNow) restart(a, true)
    }
    if (!waiting) return saved()
    a.variableWaiting = true
    a.environmentMessage = 'Waiting for the deployment to finish.'
    const stop = watch(() => deploying(a), (busy) => {
      if (busy) return
      stop()
      a.variableWaiting = false
      saved()
    })
  }
  function restart(a, combined = false) {
    if (!a.container || a.stopped || a.retired || deploying(a)) return
    pendingLimits(a)
    const applying = a.restartRequired
    applySaved(a)
    a.environmentMessage = applying ? 'Restart complete. All saved variables are in use.' : ''
    a.logs.unshift(['Application', 'INFO', 'Restarted r' + a.rev])
    if (!combined)
      job(applying ? 'Restarted with saved variables' : 'Restart complete', a.name, 'Succeeded', 'restart')
  }
  function visit(a,admin=false) {
    flow.admin=admin
    show('visit', a.id)
  }
  const flow = reactive({
    arch: 'arm64',
    driverMissing: false,
    mysqlMissing: false,
    get mysql() {
      if (this.mysqlMissing)
        return { available: false, reason: 'Not installed', command: 'keelstead database install mysql' }
      if (!s.services.find((v) => v.name === 'MySQL')?.on) return { available: false, reason: 'Stopped' }
      return { available: true }
    },
    describeImage,checkUpstream,
    wpLanguages:[english,{label:'Français',value:'fr_FR'},{label:'Deutsch',value:'de_DE'},{label:'Español',value:'es_ES'}],
    page: '',
    commands:{inspect},form: defaults(),
    expanded: {},
    runs: [],
    run: null,
    target: null,
    error: '',
    plan: null,
    results: {},
    variable: null,
    database: null,
    resolve,
    show,
    create,
    choose,
    submit,
    update,
    deploy,
    retry,
    publish,
    visit,
    openResult,
    progress,
    pending,
    deploying,
    changeWaiting: (a) => !!a.variableWaiting,
    rollbackReason,
    result,
    restart,
    saveVariable,
    saveVariables,
    job
  })
  return flow
}
