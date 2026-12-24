// Everything in this walkthrough lives in this tab. Never contact a repository,
// upload a file, retain a secret value or navigate to an operator-entered URL.
import { reactive } from 'vue'
import { types } from '../dashboard/data.js'
import { upstreamError } from '../dashboard/serving.js'
import { site, newID, certificate } from './fixture.js'

export const choices = [
  ['Laravel', 0, 'PHP with queues and schedules', 'layers'],
  ['PHP', 0, 'FrankenPHP or PHP-FPM'],
  ['Node.js', 5, 'JavaScript or TypeScript'],
  ['Go', 1, 'Compiled HTTP service'],
  ['Static', 2, 'HTML, CSS or a single-page app'],
  ['Docker', 3, 'A ready-to-run image'],
  ['Reverse proxy', 4, 'Forward to an existing service'],
  ['Python', 6, 'ASGI or WSGI application'],
  ['WordPress', 7, 'A site with MySQL']
]
export const sources = { git: 'Repository', files: 'Upload files', image: 'Docker image', proxy: 'Upstream' }

function defaults() {
  return {
    domain: '',
    previewAddress: 'site-' + newID() + '.preview.test',
    type: null,
    source: 'git',
    repo: '',
    branch: 'main',
    file: '',
    upstream: '',
    image: '',
    preset: 'Generic PHP',
    engine: 'FrankenPHP',
    health: '/health',
    root: '.',
    port: 8080,
    daily: true,
    private: false,
    database: false,
    memory: 512,
    workers: 0,
    scheduler: false,
    vars: [],
    spa: false,
    wpTitle: 'My site',
    wpAdmin: 'editor',
    wpEmail: 'editor@example.test',
    multi: false
  }
}

export function changes(a) {
  if (a.updated) return ['Update page layout', 'Improve mobile navigation']
  return a.container
    ? ['Add gift cards', 'Fix the total in the cart']
    : ['Refresh the home page', 'Improve mobile navigation']
}

export function sourceName(f) {
  return { git: f.repo, files: f.file, image: f.image, proxy: f.upstream }[f.source]?.trim()
}

function buildSite(f) {
  const a = site(f.private ? f.previewAddress : f.domain, f.type, 1, null, 0, 'First version')
  a.privatePreview = f.private
  if (f.private) {
    a.previewAddress = f.previewAddress
    a.domains = [{ Domain: a.name, Issuer: '—', Expires: '—', Status: 'Private preview' }]
  }
  a.sourceKind = f.source
  a.version = a.releases[0].version = f.version
  a.settings.Source = sourceName(f)
  a.repo.Repository = a.settings.Source
  a.repo.Branch = f.source === 'git' ? f.branch : '—'
  a.repo['Build method'] = sources[f.source]
  if (f.type === 7)
    a.wp = {
      Title: f.wpTitle,
      Administrator: f.wpAdmin,
      Email: f.wpEmail,
      Multisite: f.multi ? 'Enabled' : 'Disabled'
    }
  if (a.php) {
    a.runtime = f.engine
    a.settings['Build preset'] = f.preset
  }
  if (f.type === 4) a.settings.Upstream = new URL(f.upstream).origin
  else a.settings['Root directory'] = f.root
  if (f.type === 2) {
    a.settings['SPA fallback'] = f.spa ? 'Enabled' : 'Disabled'
    a.settings.Bundle = a.settings.Source
  }
  if (a.container) {
    a.settings['HTTP port'] = String(f.port)
    a.settings['Health path'] = f.health
    a.settings['Memory limit'] = f.memory + ' MB'
    if (f.database) {
      a.db.push({
        Database: 'app_' + a.id,
        Engine: f.type === 7 ? 'MySQL 8' : 'PostgreSQL 16',
        Owner: 'role_' + a.id,
        Size: '0 MB',
        Status: 'Ready'
      })
      a.vars.push(secret('DATABASE_URL'))
    }
    for (const v of f.vars) a.vars.push(secret(v.name))
    if (f.preset === 'Laravel' && f.type === 0) {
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
  return a
}
const secret = (Name) => ({ Name, Value: '••••••••', Type: 'Secret' })

export function walkthrough({ s, validDomain, exists, confirm, go, route, job, activate, makeBackup }) {
  // Exposing a local service is a separate decision from normal site publication.
  function localService(a, origin = a.settings.Upstream) {
    return a.type === 4 && /^(127\.|localhost$|\[::1\]$)/.test(new URL(origin).hostname)
  }
  function expose(a, origin, proceed, domain = a.name) {
    confirm(
      'Publish local service?',
      'Anyone visiting ' + domain + ' will reach this service on your server.',
      'Put online',
      proceed,
      { facts: [['Destination', origin]], match: domain }
    )
  }
  function resolve(page, id) {
    flow.variable = null
    flow.run = flow.runs.find((r) => r.task.id === Number(id))
    flow.target = s.sites.find((a) => a.id === Number(id) && !a.retired)
    if (page === 'new') return page
    if (page === 'configure') return flow.form.type == null ? 'new' : page
    if (page === 'progress' && flow.run) return page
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
    flow.form = defaults()
    flow.error = ''
    if (options?.runtime) choose(options.runtime, options.version)
    else show('new')
  }
  function choose(name, version) {
    const f = flow.form
    const type = choices.find((c) => c[0] === name)?.[1]
    if (type == null) return show('new')
    if (f.choice !== name) {
      const laravel = name === 'Laravel'
      Object.assign(f, {
        choice: name,
        type,
        version: version || (type === 5 ? '26' : types[type][3]),
        source: type === 4 ? 'proxy' : type === 3 ? 'image' : 'git',
        preset: laravel ? 'Laravel' : type === 7 ? 'WordPress' : 'Generic PHP',
        database: type === 7 || type === 0,
        root: type === 0 || type === 7 ? 'public' : '.'
      })
      if (!f.customPort) f.port = type === 5 ? 3000 : 8080
      if (!f.customHealth) f.health = laravel ? '/up' : '/health'
    }
    flow.error = ''
    show('configure')
  }
  function domainError(domain) {
    if (!validDomain(domain)) return 'Enter a domain like shop.example.com, without https:// or a path.'
    if (domain === 'preview.test' || domain.endsWith('.preview.test'))
      return 'Choose a domain outside the temporary preview addresses.'
    if (exists(domain) || flow.runs.some((r) => r.creating && r.status === 'running' && r.a.name === domain))
      return 'This domain is already in use. Choose another one.'
    return ''
  }
  function validate(f) {
    if (!f.private) {
      f.domain = f.domain.trim().toLowerCase()
      const error = domainError(f.domain)
      if (error) return error
    }
    if (!sourceName(f)) return 'Choose a source for your site.'
    if (f.source === 'proxy') return upstreamError(f.upstream)
    if (f.source === 'files' && !/\.zip$/i.test(f.file)) return 'Choose a ZIP archive.'
    if (f.source === 'git' && !/^(https:\/\/[^/@\s]+\/)?[\w.-]+\/[\w./-]+$/.test(sourceName(f)))
      return 'Enter a repository URL or owner/repository without credentials.'
    if (f.source === 'git' && !f.branch.trim()) return 'Enter a branch to deploy.'
    if (f.source === 'image' && !/^[\w./:-]+(:[\w.-]+|@sha256:[a-f0-9]{64})$/.test(sourceName(f)))
      return 'Include an image tag or SHA-256 digest.'
    if (!f.root || f.root.startsWith('/') || f.root.split('/').includes('..'))
      return 'Choose a folder inside the release.'
    if (f.type === 2) return ''
    if (!f.health.startsWith('/')) return 'Start the health path with /.'
    const names = new Set(['APP_ENV', 'APP_KEY', ...(f.database ? ['DATABASE_URL'] : [])])
    for (const v of f.vars) {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(v.name) || !v.value) return 'Give each variable a name and a sample value.'
      if (names.has(v.name)) return v.name + ' is already set.'
      names.add(v.name)
    }
    return ''
  }
  function submit() {
    const f = flow.form
    flow.error = validate(f)
    if (flow.error) return
    const a = buildSite(f)
    const steps = []
    if (f.source === 'git') steps.push(['Getting your code', f.repo + ' · ' + f.branch])
    if (f.source === 'files') steps.push(['Reading your files', f.file])
    if (f.source === 'image') steps.push(['Getting your image', f.image])
    if (['files', 'git'].includes(f.source)) steps.push(['Building your site', f.choice + ' · ' + f.version])
    if (a.db.length) steps.push(['Creating your database', a.db[0].Engine + ' · Private'])
    steps.push(
      ['Checking the site', 'GET ' + (a.container ? f.health : a.settings.Upstream || '/')],
      [
        f.private ? 'Opening your private preview' : 'Putting the site online',
        f.private ? a.name : 'HTTPS · ' + f.domain
      ]
    )
    const daily = f.daily
    function start() {
      flow.form = defaults()
      run({ a, steps, daily, creating: true })
    }
    if (!a.privatePreview && localService(a)) expose(a, a.settings.Upstream, start)
    else start()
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

  function update(a) {
    const existing = pending(a)
    if (existing) return progress(existing)
    const kind = a.sourceKind || (a.type === 4 ? 'proxy' : a.type === 2 ? 'files' : 'image')
    const git = kind === 'git'
    flow.plan = {
      a,
      kind,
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
      title: git ? changes(a)[0] : 'Release r' + (a.rev + 1),
      migration: git && !!a.db.length && !a.updated,
      backup: !!a.db.length,
      scenario: 'success',
      error: ''
    }
    show('update', a.id)
  }

  function deploy() {
    const p = flow.plan
    const { a, source, kind, backup } = p
    if (pending(a)) return progress(pending(a))
    if (!p.title.trim()) return (p.error = 'Enter a release label.')
    if (kind === 'proxy' && upstreamError(source)) return (p.error = upstreamError(source))
    if (kind === 'files' && !/\.zip$/i.test(source)) return (p.error = 'Choose the new ZIP archive.')
    if (!source.trim()) return (p.error = 'Choose the source for this release.')
    if (a.rev !== p.revision || a.stopped !== p.stopped || a.retired)
      return (p.error = 'The site changed. Open a fresh deployment review.')
    const steps = [['Getting the new version', kind === 'git' ? source + ' · ' + a.repo.Branch : source]]
    if (backup) steps.push(['Backing up the site', 'Safety backup · r' + a.rev])
    steps.push(
      ['Testing the update privately', 'GET ' + (a.container ? a.settings['Health path'] : '/')],
      [a.privatePreview ? 'Updating the preview' : 'Switching visitors to the update', 'Activate r' + (a.rev + 1)]
    )
    function start() {
      flow.plan = null
      run({ ...p, steps })
    }
    if (!a.privatePreview && source !== a.settings.Upstream && localService(a, source)) expose(a, source, start)
    else start()
  }

  function result(a, text, page = s.page) {
    flow.results[(a?.id || 0) + '/' + page] = text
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
    progress(r)
    function fail(status) {
      r.status = status
      task.state = 'Failed'
    }
    function tick() {
      if (r.status !== 'running') return
      if (!creating && (a.retired || a.rev !== r.revision || a.stopped !== r.stopped)) return fail('changed')
      if (r.backup && r.step === 1) makeBackup(a)
      if (r.scenario !== 'success' && !creating && r.step === steps.length - 2) {
        a.logs.unshift([
          'Application',
          'ERROR',
          r.scenario === 'missing' ? 'Missing STRIPE_KEY' : 'Health check failed'
        ])
        return fail(r.scenario)
      }
      if (++r.step < steps.length) return setTimeout(tick, 1050)
      if (creating) {
        if (exists(a.name)) return fail('changed')
        s.sites.unshift(a)
        if (r.daily)
          s.schedules.push({
            Scope: a.name,
            Frequency: 'Daily',
            Time: '02:00',
            Retention: '14 days',
            Destination: 'Local',
            Status: 'Enabled'
          })
      } else {
        if (r.kind === 'proxy') a.settings.Upstream = new URL(r.source).origin
        if (r.kind === 'files') a.settings.Bundle = r.source
        if (r.kind !== 'git') a.settings.Source = a.repo.Repository = r.source
        activate(a, r.title, r.version, sources[r.kind], task, a.variableRevision === variableRevision)
        if (r.migration) a.migrations = [...(a.migrations || []), 'Add gift cards · r' + a.rev]
        a.updated = true
      }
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
    if (r.status === 'missing' && !r.a.vars.some((v) => v.Name === 'STRIPE_KEY')) r.a.vars.push(secret('STRIPE_KEY'))
    run({ ...r, scenario: 'success' })
  }
  function publish(a) {
    const revision = a.rev
    const temporary = a.name
    const local = localService(a)
    function putOnline(domain) {
      if (!a.privatePreview || a.name !== temporary || a.rev !== revision || a.stopped || a.retired || pending(a))
        return result(a, 'The site changed. Review it again before publishing.')
      const error = domainError(domain)
      if (error) return result(a, error)
      a.name = domain
      a.domains[0] = { Domain: domain, ...certificate(74) }
      for (const schedule of s.schedules) {
        if (schedule.Scope === temporary) schedule.Scope = domain
      }
      if (a.routing) {
        for (const config of [a.routing.draft, a.routing.history[0].data]) {
          if (config.primary === temporary) config.primary = domain
          delete config['alias:' + temporary]
        }
      }
      a.privatePreview = false
      job('Site published', a.name)
      result(a, a.name + ' is online over HTTPS.')
    }
    confirm(
      'Put site online?',
      'Point your domain to this server. It will replace the temporary address and anyone can visit over HTTPS.',
      local ? 'Review public access' : 'Put online',
      ({ Domain }) => {
        if (local) expose(a, a.settings.Upstream, () => putOnline(Domain), Domain)
        else putOnline(Domain)
      },
      {
        facts: [
          ['Private preview', temporary],
          ['Release', 'r' + revision]
        ],
        fields: [['Domain']],
        values: { Domain: '' },
        validate(values) {
          values.Domain = values.Domain.trim().toLowerCase()
          return domainError(values.Domain)
        }
      }
    )
  }
  function restart(a) {
    if (!a.container || a.stopped || a.retired || deploying(a)) return
    const applying = a.restartRequired
    a.restartRequired = false
    a.environmentMessage = applying ? 'Restart complete. All saved variables are in use.' : ''
    a.logs.unshift(['Application', 'INFO', 'Restarted r' + a.rev])
    job(applying ? 'Restarted with saved variables' : 'Restart complete', a.name)
  }
  function visit(a) {
    show('visit', a.id)
  }
  const flow = reactive({
    page: '',
    form: defaults(),
    runs: [],
    run: null,
    target: null,
    error: '',
    plan: null,
    results: {},
    variable: null,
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
    rollbackReason,
    result,
    restart,
    job
  })
  return flow
}
