// Deploy update and the one-click actions. Every request goes through the same
// review and submission as the dialogs. Progress and results stay on the page
// where the action started, and a reload finds a running job again.
import { reactive, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Failure, request, validID, validSummary } from '../api'
import { finished } from '../backups'
import { readSources } from '../deployments'
import { pending } from '../presentation'
import { removedVersions } from '../files'
import { selectedProgram } from '../../dashboard/programs.js'
import { publicFolder, removingVersions } from '../../dashboard/staticSite.js'
import { imageProblem, setupProblem, setupUpgrade, setupView } from '../setup'
import { samePaths } from './docker.js'
import { describeImage, imageLookup } from './image.js'
import { leftCheck } from './leftChecks'
import { updateFiles } from './updateFiles.js'
import { upgradeStep } from './inventory.js'
import { publishDialog, publishProblem } from '../publish'
import { stopFirstNotice } from '../../dashboard/docker.js'
import { migrationNote, openRequests, releaseDigest, releaseLabel, updateView } from '../update'
import { commandResult } from '../commandResults'
import { commandMessages, upgradeNote } from '../siteMessages'
import { errors, refusal } from './refusals.js'
import { checkAgain, nothingNew } from './proxy.js'
import { servingChoice, servingNow, servingRefusal } from './runtimeSettings.js'

const followed = ['setup', 'setup-continue', 'update', 'activate', 'discard', 'restart', 'start', 'publish', 'runtime']
export const lost = 'The server may have accepted this request. Retry the same request, or check Recent activity.'
const unreadable = 'Could not read this change. It may still be running. Check Recent activity.'

export const sleep = (ms, signal) =>
  new Promise((done) => {
    const cancel = () => { clearTimeout(timer); done() }
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel)
      done()
    }, ms)
    signal.addEventListener('abort', cancel, { once: true })
  })

// Read one job until it ends. Hidden tabs wait. Never submits anything.
// A few failed reads in a row are only a slow or busy connection.
export async function followJob(id, signal, accept, toView, show) {
  let misses = 0
  for (let delay = 1000; !signal.aborted; delay = Math.min(delay * 1.5, 8000)) {
    if (!document.hidden) {
      let job
      try {
        job = await request('jobs/' + id, signal)
        misses = 0
      } catch (e) {
        if (signal.aborted) return
        if (++misses === 5 || e.status >= 400 && e.status < 500 && e.status !== 429) throw e
        // Give up in seconds, however long the job has been running.
        if (misses === 1) delay = 1000
      }
      if (signal.aborted) return
      if (job) {
        if (job.id !== id || !validSummary(job) || !accept(job)) throw new Failure(404)
        const view = toView(job)
        show(view, job)
        if (finished(job) || job.state === 'incompatible') return view
      }
    }
    await sleep(delay, signal)
  }
}

export function siteUpdates({ s, c, curr, go, note, openDialog, confirm, checkDomain }) {
  const route = useRoute()
  const router = useRouter()
  const requests = openRequests(c.applicationRequest)
  const { send, unanswered } = requests
  const acting = new Set()
  const flow = reactive({
    plan: null, view: null, job: '', from: '', problem: '', retry: '', busy: false, origin: 'Overview',
    deploy, stage, choose, migrationNote, imageText, describeImage: (text) => describeImage(flow.image, imageText(text)), checkUpstream, image: imageLookup(c), command: setupUpgrade,
    // Labels and migrations need the newer saved data on the server.
    get full() { return s.setup?.ready === true }, results: {}, recent: { site: '', items: [] }
  })
  s.update = flow

  const reason = (e, uncertain) => uncertain ? lost
    : imageProblem(e.code) || errors[e.code] || (e.status === 429 && e.delay ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message)

  const follow = (id, site, signal, show) => followJob(id, signal, (job) => job.environmentId === site.id,
    (job) => ({ ...(job.operation.startsWith('setup') ? setupView(job, site.name) : updateView(job, site.name, stopsFirst(site) ? stopFirstNotice : '')), commands: commandResult(job) }), show)

  // The four latest jobs of the open site, and the one still running.
  watch(() => [s.login, s.area, s.sid, c.site.value, curr.value?.detailLoaded], async (_, __, cleanup) => {
    const site = curr.value
    if (s.login) {
      Object.assign(flow, { plan: null, view: null, results: {}, recent: { site: '', items: [] } })
      requests.clear()
      return
    }
    if (s.area !== 'site' || !site?.detailLoaded || c.site.value?.id !== site.id) return
    const flight = new AbortController()
    cleanup(() => flight.abort())
    await recent(site, flight.signal)
  }, { immediate: true })
  // A later version makes what was said about this one wrong.
  watch([() => curr.value?.id, () => curr.value?.rev], ([id, rev]) => {
    const result = flow.results[id]
    if (result?.kind === 'done' && rev > result.revision) delete flow.results[id]
  })
  async function recent(site, signal) {
    try {
      const page = await request('environments/' + site.id + '/activity', signal)
      if (signal.aborted) return
      if (!Array.isArray(page.items) || !page.items.every(validSummary)) throw new Failure()
      flow.recent = { site: site.id, items: page.items }
      const open = page.items.find((j) => pending(j.state) && followed.includes(j.operation))
      if (open) await watchJob(open.id, site, signal)
      else if (unsettled(site)) {
        // It ended while this site was closed. Read how.
        const { job } = flow.results[site.id]
        if (job) await watchJob(job, site, signal)
        else delete flow.results[site.id]
      } else {
        // A setup that stopped stays open until its last step is done.
        const last = page.items.find((j) => j.operation.startsWith('setup'))
        if (last && ['failed', 'cancelled'].includes(last.state)) await follow(last.id, site, signal, (view) => {
          if (view.actions.includes('continue')) flow.results[site.id] = { kind: 'stopped', text: view.title + '.', job: last.id, update: true, setup: true }
        })
      }
    } catch (e) {
      if (signal.aborted) return
      if (unsettled(site)) flow.results[site.id] = { ...flow.results[site.id], kind: 'review', text: unreadable }
      c.lookupFailure(e)
    }
  }
  // Progress that nothing on this page follows any more.
  const unsettled = (site) => flow.results[site.id]?.kind === 'working' && !acting.has(site.id)
  async function watchJob(id, site, signal) {
    let end
    try {
      end = await follow(id, site, signal, (view, job) => {
        const setup = job.operation.startsWith('setup')
        flow.results[site.id] = { kind: view.kind, operation: job.operation, text: progress(view), job: id, update: setup || job.operation === 'update', setup, revision: job.committedRevision }
      })
    } catch (e) {
      // Never keep the buttons disabled for a change this page cannot see.
      flow.results[site.id] = { kind: 'review', operation: flow.results[site.id]?.operation, text: unreadable, job: id }
      return c.lookupFailure(e)
    }
    if (end && !signal.aborted) await c.refresh()
  }
  const progress = (view) => view.kind !== 'working' ? view.text
    : (view.steps.find((x) => x.state === 'running')?.label || view.title) + '…'

  // One click. Anything the server still wants to ask opens its dialog.
  async function act(site, action, selection = {}, retry = false, more = {}) {
    if (acting.has(site.id)) return
    acting.add(site.id)
    const here = () => s.area === 'site' && s.sid === site.id
    // Progress shown on a site must end there, even while it is closed.
    const say = (kind, text, more) => {
      if (here() || flow.results[site.id]?.kind === 'working') flow.results[site.id] = { kind, operation: action, text, ...more }
      if (!here()) note(site.name + ' · ' + text)
    }
    let id = '', later = ''
    if (action === 'publish') more = { ...more, check(plan) { if (plan.commandsChanged) later = ' The new commands run with the next deployment.'; return true } }
    // Its results name the domain the site is moving to.
    const named = selection.domain ? { ...site, name: selection.domain } : site
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    try {
      say('working', { restart: 'Restarting…', start: 'Starting…', publish: 'Checking ' + selection.domain + '…' }[action] || 'Working…')
      const { password = '', ...asked } = more
      id = await send(site, action, selection, flight.signal, retry, password, asked)
      if (here()) {
        const inner = new AbortController()
        const leave = watch(() => [s.login, s.sid, s.area], () => inner.abort(), { flush: 'sync' })
        try { await watchJob(id, named, inner.signal) } finally { leave() }
        if (later && flow.results[site.id]?.kind === 'done') flow.results[site.id].text += later
      } else {
        let revision
        const end = await follow(id, named, flight.signal, (_, job) => { revision = job.committedRevision })
        if (end) { say(end.kind, end.text + (end.kind === 'done' ? later : ''), { job: id, revision }); await c.refresh() }
      }
    } catch (e) {
      if (flight.signal.aborted) return
      if (id) return say('review', unreadable, { job: id })
      if (e.code === 'review_required') { delete flow.results[site.id]; return openDialog(site, action) }
      if (action === 'publish' && here() && !unanswered(site, action) && publishProblem(e.code)) {
        delete flow.results[site.id]
        return publish(site, selection.domain, e.code)
      }
      say('stopped', action === 'publish' && !unanswered(site, action) && publishProblem(e.code, selection.domain) || reason(e, unanswered(site, action)),
        unanswered(site, action) && { retry: () => act(site, action, selection, true) })
    } finally {
      stop()
      acting.delete(site.id)
    }
  }

  // One confirmation, where the domain is entered. It comes back only when the
  // server finds a problem with that domain.
  function publish(site, domain, code) {
    const { title, text, label, ...more } = publishDialog(site, checkDomain, domain, code)
    confirm(title, text, label, ({ Domain, 'Your password': password }) => act(site, 'publish', { domain: Domain }, false,
      { password, elsewhere: code === 'dns_elsewhere' && Domain === domain }), more)
  }

  // The form. Leaving the page drops it. Nothing is sent before Deploy update.
  let wanted
  function open(site, origin = s.area === 'site' && s.page === 'Deployments' ? 'Deployments' : 'Overview', given = {}) {
    flow.origin = origin
    dropPlan()
    wanted = { site: site.id, ...given }
    void router.push({ name: 'site', params: { id: site.id }, hash: '#deploy-update' })
  }
  function dropPlan() {
    flow.plan?.project?.close()
    flow.plan = null
  }
  // Only the form asks for it. A job that is followed is not read again for it.
  const source = () => route.hash.includes('/') ? undefined : curr.value?.ops?.source
  watch(() => [s.login, s.area, route.hash, curr.value, source()?.loading, source()?.unread], async (_, __, cleanup) => {
    const site = curr.value
    if (s.area !== 'update' || s.login) return dropPlan()
    if (!site?.detailLoaded) return
    const [, job, from] = route.hash.split('/')
    if (flow.job !== job) Object.assign(flow, { job, from: validID(from) ? from : '', view: null, problem: '', retry: '' })
    const flight = new AbortController()
    cleanup(() => flight.abort())
    if (job) return progressPage(job, site, flight.signal)
    if (!site.container && ![2, 4].includes(site.type) || site.staging || site.privateRecovery || !site.rev) return go('Deployments', site)
    if (flow.plan?.a.id === site.id) { flow.plan.a = site; return }
    // Only the server knows whether this site runs files or an image.
    if (source()?.loading) return
    flow.problem = source()?.unread ? 'Could not read the source of this site. Refresh to try again.' : ''
    if (flow.problem) return
    if (site.type === 2 && !site.project) return go('Deployments', site)
    const asked = wanted?.site === site.id ? wanted : undefined
    const { release, working, left = release || working ? null : leftCheck(site.id) } = asked || {}
    wanted = undefined
    dropPlan()
    flow.plan = {
      a: site, kind: site.project ? 'files' : site.type === 4 ? 'proxy' : 'image', origin: flow.origin, source: '', title: 'Release r' + (site.rev + 1),
      migrate: false, migration: false, password: '', backup: !!site.db.length, error: '', repository: '', retry: false,
      // Undefined until the server says which commands are saved.
      commands: undefined, approved: false, canSave: false, set: 0, commandNote: 'Reading the saved commands…', reading: true,
      // For files the one that was chosen, and until then that of their check.
      get version() { return this.project ? this.project.wanted || this.project.form.version : '' },
      set version(v) { if (this.project) this.project.wanted = v },
      // The kept folders of a Docker site, once they are read.
      kept: undefined,
      active: servingNow(site.stored).active, servingNote: servingNow(site.stored).note, serving: {}
    }
    const plan = flow.plan
    if (site.project) prepare(plan, release, working,
      // Deploy asks for new files. Only a reload goes on with the check of the edited ones.
      asked && left?.form.source === 'working' && left !== asked.left ? null : left)
    if (site.type === 4) {
      const { info, locked } = site.ops.proxy
      return Object.assign(plan, { reading: false, commandNote: '', source: info?.upstream || '', active: info && { healthPath: info.health }, error: locked })
    }
    // Nothing runs for a static site, so it has no commands.
    if (site.type === 2) Object.assign(plan, { reading: false, commandNote: '' })
    else void savedCommands(plan, flight.signal)
    if (site.project) return
    try {
      const sources = await readSources(site.id, flight.signal)
      plan.repository = sources.repository
      if (!sources.repository) plan.error = 'Approve an image repository on Deployments first.'
    } catch (e) {
      if (flight.signal.aborted) return
      plan.error = 'Could not read the approved repository. Refresh to try again.'
      c.lookupFailure(e)
    }
  }, { immediate: true })
  // The folders are read apart from the site. A choice in the form stays.
  watch(() => {
    const plan = flow.plan, docker = plan?.a.type === 3 && !plan.kept && plan.a.ops?.docker
    return docker && !docker.loading && !docker.locked ? plan : undefined
  }, (plan) => { if (plan) plan.kept = [...plan.a.ops.docker.paths] }, { flush: 'sync' })
  function stopsFirst(site) { return site.type === 3 && !!site.ops?.docker?.stopFirst }
  // What the registry is asked for. Only a Docker site needs to know what an
  // image says about itself, so only there a digest is looked up too.
  function imageText(text = flow.plan?.source || '') {
    const plan = flow.plan
    if (!plan || plan.kind !== 'image') return ''
    const { image, digest } = releaseDigest(text, plan.repository)
    return image || (digest && plan.a.type === 3 ? plan.repository + '@' + digest : '')
  }
  function checkUpstream(upstream, health) { return flow.plan?.a.ops?.proxy?.check({ upstream, health }) }
  // The folders that the form names are saved before a version uses them.
  async function saveKept(plan) {
    const docker = plan.kept && plan.a.ops.docker
    if (!docker || samePaths(plan.kept, docker.paths)) return true
    if (await docker.save({ paths: plan.kept })) return true
    plan.error = docker.error || 'Could not save the kept folders. Nothing was deployed.'
  }
  function prepare(plan, release, working, left) {
    const { a } = plan
    const { serving, backup, set, omit } = left?.form || {}
    if (serving && typeof serving === 'object') plan.serving = serving
    if (typeof backup === 'boolean') plan.backup = backup
    // The same set of commands with the same choice. Another one is shown anew.
    plan.omitted = Array.isArray(omit) ? { set, omit } : null
    plan.project = updateFiles(c, a, { release, working, left, secret: s.projects.secret, current: () => plan.a.project.startCommand, kept: () => ({ serving: plan.serving, backup: plan.backup,
      ...(plan.commands ? { set: plan.set, omit: omitted(plan.commands) } : plan.omitted) }) })
    plan.project.addVariables = (names) => s.projects.addVariables(a, names)
    void s.projects.load()
  }
  const omitted = (commands) => (commands || []).filter((x) => !x.include && !x.fileCommand).map((x) => x.position)
  // A data command that already finished with this version still runs again.
  // The form says so before it does, once for each command.
  function repeats(listed, reviewed) {
    const again = (listed || []).filter((row) => !row.fileCommand && row.include && !row.finished &&
      reviewed.some((x) => !x.fileCommand && x.position === row.position && x.finished === true))
    for (const row of again) row.finished = true
    return again.length > 0
  }
  const lineOf = (x) => [!!x.fileCommand, !!x.migration, x.text, x.limit]
  const folderOf = (x) => x.path + ' ' + x.kind
  const folders = (rows) => (rows || []).map(folderOf).sort().join('\n')
  // What runs before this version goes online. Everything that is approved is
  // ticked. Without a saved set the older choice for Laravel stays.
  async function savedCommands(plan, signal) {
    plan.reading = plan.unread = true
    try {
      const x = await upgradeStep(await request('environments/' + plan.a.id + '/commands', signal), signal)
      if (signal.aborted) return
      if (!Array.isArray(x.commands) || x.fileCommands && !Array.isArray(x.fileCommands)) throw new Failure()
      plan.unread = false
      plan.set = x.set || 0
      plan.canSave = !x.upgrade
      plan.commandNote = upgradeNote(x.upgrade) || 'No commands saved.'
      plan.approved = x.approved === true
      plan.database = x.database || ''
      plan.commands = x.upgrade || !plan.set ? undefined : [...(x.fileCommands || []).map((c, i) => ({ ...c, fileCommand: true, position: i + 1 })),
        ...(x.migration ? [{ ...x.migration, migration: true, position: 0 }] : []), ...x.commands.map((c, i) => ({ ...c, position: i + 1 }))]
        .map((c) => ({ ...c, include: plan.approved && (c.fileCommand || plan.omitted?.set !== plan.set || !plan.omitted.omit.includes(c.position)) }))
      if (plan.commands?.some((c) => c.migration && c.include)) plan.migrate = plan.backup = true
      else if (plan.commands) plan.migrate = false
    } catch (e) {
      if (signal.aborted) return
      plan.commandNote = 'Could not read the saved commands. Refresh to try again.'
      c.lookupFailure(e)
    } finally { if (!signal.aborted) plan.reading = false }
  }
  const unread = (what) => 'Could not read the ' + what + '. Nothing was done. Try again.'
  async function readFolders({ ops: { folders } }, signal) {
    let read
    do read = await folders.load()
    while (read === undefined && !signal.aborted)
    return read
  }
  // The digest that a tag means now. Another repository is a problem of the form.
  async function imageNow(plan, image, signal) {
    const found = await flow.image.resolve(image, signal)
    if (found.repository === plan.repository) return found.digest
    plan.error = 'This site only runs images from ' + plan.repository + '.'
  }
  // A version and a start command belong to the check of the files. If one of
  // them changed since, the same files are checked again first. Only then is
  // there anything to wait for: a second click must find the first one busy.
  async function fits(plan) {
    if (plan.project.gone()) return void (plan.error = 'Choose the ZIP again to use another start command or version.')
    flow.busy = true
    try { await plan.project.check() } finally { flow.busy = false }
    return flow.plan === plan && !!plan.project.result
  }
  // The folder and the choice of a static site, which are part of its version.
  const still = ({ a, project }) => {
    const found = a.type === 2 && publicFolder(project.form, project.result)
    return found ? { folder: found.path, spa: !!project.form.spa } : null
  }
  // Versions whose files go. The page counts from the history it has read. The
  // server knows more, and what it says is shown before anything is done.
  function losesMore(plan, x) {
    const rows = removedVersions(x), { digest } = publicFolder(plan.project.form, plan.project.result)
    const shown = plan.removes?.digest === digest ? plan.removes.rows : removingVersions(plan.a.releases, digest)
    if (rows.every((r) => shown.some((v) => v.rev === r.rev))) return false
    plan.removes = { digest, rows: rows.map((r) => plan.a.releases.find((v) => v.rev === r.rev) || r) }
    return true
  }
  // Try in staging, for an image or files with a start command. It sends nothing: the
  // review of the staging copy does. Other files come with their own check.
  async function stage() {
    const plan = flow.plan
    if (!plan || flow.busy) return
    if (plan.project) {
      if (!plan.project.result || plan.project.stale() && !await fits(plan)) return
      const { id, commit, file, startCommand } = plan.project.result, chosen = still(plan)
      const { version } = plan.a.type === 1 ? selectedProgram(startCommand, plan.project.result) || {} : plan.project.result
      if (plan.a.type === 2 && !chosen) return
      return s.projects.tryInStaging(plan.a, { prepared: id, commit, file, version, type: plan.a.type, ...chosen }, plan.serving)
    }
    const { digest, image, error } = releaseDigest(plan.source, plan.repository)
    plan.error = error || servingChoice(plan.serving).error || ''
    if (plan.error) return
    flow.busy = true
    const flight = new AbortController()
    const stop = watch(() => [s.login, s.area, s.sid], () => flight.abort(), { flush: 'sync' })
    try {
      const resolved = image ? await imageNow(plan, image, flight.signal) : digest
      if (resolved && !await saveKept(plan)) return
      stop()
      if (resolved && !flight.signal.aborted) await s.projects.tryInStaging(plan.a, { image: resolved }, plan.serving)
    } catch (e) {
      if (!flight.signal.aborted) plan.error = reason(e)
    } finally {
      stop()
      flow.busy = false
    }
  }
  // A reverse proxy has no files and no image. Its new version is another
  // destination or health path, and only the address that was shown is used.
  async function forward(plan, { password = '', approvedAddress }) {
    const { info, again } = plan.a.ops.proxy
    const { error, values } = servingChoice(plan.serving), label = releaseLabel(plan.title)
    plan.error = error || (plan.retry || label ? '' : 'Enter a release label.')
    if (plan.error) return
    const moved = plan.source !== info?.upstream
    const proxy = { ...(moved && { upstream: plan.source, address: approvedAddress }), ...values, label }
    flow.busy = true
    const flight = new AbortController()
    const stop = watch(() => [s.login, s.area, s.sid], () => flight.abort(), { flush: 'sync' })
    try {
      const id = await send(plan.a, 'runtime', { proxy }, flight.signal, plan.retry, password, {
        check: ({ proxy: x }) => !!x && x.next?.address === approvedAddress && x.next.upstream === plan.source && x.newVersion === true })
      stop()
      await router.replace({ hash: '#deploy-update/' + id })
    } catch (e) {
      if (flight.signal.aborted) return
      plan.retry = unanswered(plan.a, 'runtime')
      if (!plan.retry) again()
      if (e.code === 'stale_plan' && !plan.retry) {
        await c.refresh()
        if (flight.signal.aborted) return
      }
      plan.error = plan.retry ? lost : e.code === 'same_release' ? nothingNew : e.code === 'stale_plan' ? checkAgain
        : e.code === 'review_required' ? 'Enter your operator password.' : refusal(e, 'runtime')
    } finally {
      stop()
      flow.busy = false
    }
  }
  async function deploy({ password: entered, approvedAddress } = {}) {
    const plan = flow.plan
    if (!plan || flow.busy || plan.reading) return
    if (plan.kind === 'proxy') return forward(plan, { password: entered, approvedAddress })
    if (plan.project && !plan.project.result) return (plan.error = 'Check the files first.')
    if (!plan.retry && plan.project?.stale() && !await fits(plan)) return
    const listed = plan.commands
    const files = plan.project?.result, chosen = files ? still(plan) : null
    if (files && plan.a.type === 2 && !chosen) return (plan.error = 'Choose a public folder.')
    const { digest, image, error } = files ? {} : releaseDigest(plan.source, plan.repository)
    // The history names a version by its commit or ZIP.
    const label = files ? releaseLabel(files.commit?.message || files.file) : flow.full ? plan.title.trim() : ''
    const migrate = !listed && flow.full && plan.migrate
    const omit = omitted(listed)
    const serving = servingChoice(plan.serving)
    if (!plan.retry) {
      if (error) return (plan.error = error)
      if (!files && flow.full && !label) return (plan.error = 'Enter a release label.')
      if ([...label].length > 128) return (plan.error = 'Use up to 128 characters for the release label.')
      if (serving.error) return (plan.error = serving.error)
      if (migrate && !plan.password) return (plan.error = 'Enter your operator password to run migrations.')
    }
    flow.busy = true
    plan.error = ''
    const flight = new AbortController()
    const stop = watch(() => [s.login, s.area, s.sid], () => flight.abort(), { flush: 'sync' })
    try {
      // The review is compared with what the form lists, so that is read first.
      if (!plan.retry && plan.unread) {
        await savedCommands(plan, flight.signal)
        if (flight.signal.aborted) return
        if (plan.unread) return (plan.error = unread('saved commands'))
        if (plan.commands?.length) return (plan.error = 'The saved commands are listed now. Check them and try again.')
      }
      if (files && !chosen && !plan.retry && (plan.a.ops.folders.loading || plan.a.ops.folders.locked)) {
        const read = await readFolders(plan.a, flight.signal)
        if (flight.signal.aborted) return
        if (!read) return (plan.error = unread('writable folders'))
      }
      let resolved = digest
      if (image && !plan.retry && !(resolved = await imageNow(plan, image, flight.signal))) return
      if (!plan.retry && !await saveKept(plan)) return
      const password = plan.password || entered || ''
      plan.password = ''
      const id = await send(plan.a, 'update', { ...(files ? { preparedId: files.id, ...chosen } : { digest: resolved }), ...(label && { label }), ...serving.values,
        ...((plan.backup || migrate) && { backup: true }), ...(migrate && { migrate: true }), ...(omit.length && { omit }) }, flight.signal, plan.retry, password,
        // Nothing runs that this form does not show.
        { check(x) {
          if (chosen) {
            if (x.project?.id !== files.id || x.targetCode?.publicFolder !== chosen.folder || x.static?.spa !== chosen.spa) return false
            if (losesMore(plan, x)) throw new Failure(409, 'files_listed')
            return true
          }
          if (files && !plan.project.starts(x.startChange)) return false
          // The form lists the folders and says that the site stops first.
          if (plan.kept && (!samePaths((x.folders || []).map((f) => f.path), plan.kept) || x.interrupts && !stopsFirst(plan.a))) return false
          const same = (!files || x.project?.id === files.id && folders(x.writableFolders) === folders(plan.a.ops.folders.rows)) && JSON.stringify((x.commands || []).map(lineOf)) === JSON.stringify((listed || []).map(lineOf)) && (!listed || !x.set || x.set === plan.set)
          if (same && repeats(listed, x.commands || [])) throw new Failure(409, 'commands_finished')
          return same
        } })
      stop()
      if (files) {
        // The site has its own copy now. Try again finds the same check.
        flow.sent = { site: plan.a.id, left: { ...leftCheck(plan.a.id), upload: undefined } }
        plan.project.discard()
      }
      await router.replace({ hash: '#deploy-update/' + id })
      if (files && flow.plan === plan) flow.plan = null
    } catch (e) {
      if (flight.signal.aborted) return
      plan.retry = unanswered(plan.a, 'update')
      // The last migration failed or nobody knows how it ended. That is the
      // only reason why a saved command needs the password again.
      if (e.code === 'review_required' && e.plan?.retryMigration) return (plan.retryMigration = true)
      if (e.code === 'commands_finished') return
      if (e.code === 'files_listed') return (plan.error = 'The versions that lose their files are listed now. Check them and try again.')
      if (files && !plan.retry && ['prepared_changed', 'files_missing', 'writable_missing'].includes(e.code)) return plan.project.expire(e.code)
      if (e.code === 'stale_plan' && !plan.retry) {
        const [, read] = await Promise.all([chosen ? undefined : savedCommands(plan, flight.signal), !files || !!chosen || readFolders(plan.a, flight.signal), c.refresh()])
        if (flight.signal.aborted) return
        return (plan.error = plan.unread ? unread('saved commands') : !read ? unread('writable folders') : 'This site or its commands changed. Nothing was done. Check the form and try again.')
      }
      plan.error = servingRefusal(e) || (migrate && e.code === 'invalid'
        ? 'This site does not use its database yet. Deploy it once without migrations first.'
        : e.code === 'setup_upgrade' ? setupProblem(e) : listed && !plan.retry && Object.hasOwn(commandMessages, e.code) ? commandMessages[e.code] : reason(e, plan.retry))
    } finally {
      stop()
      flow.busy = false
    }
  }
  async function progressPage(id, site, signal) {
    try {
      let committed = 0, stopped = false
      const view = await follow(id, site, signal, (v, job) => {
        committed = job.committedRevision || 0
        stopped = job.operation === 'activate' && v.kind === 'stopped' && !!flow.from
        flow.view = { ...v, job: id, candidate: job.candidateId, code: job.resultCode, revision: job.revision, ...(stopped && { actions: [] }) }
      })
      if (stopped && !signal.aborted) {
        const waiting = await prepared(site, signal)
        if (!signal.aborted) flow.view = { ...flow.view, actions: ['overview'], ...waiting }
      }
      if (!view || signal.aborted || view.kind !== 'done') return
      // An old link must not announce a revision that has been replaced.
      if (committed && committed < site.rev) return go(flow.origin, site)
      await finish(site, view.text, committed || site.rev)
    } catch (e) {
      if (signal.aborted) return
      flow.problem = e.status === 404 ? 'This update does not belong to this site.' : 'Could not read this update. The job keeps running. Refresh to try again.'
      c.lookupFailure(e)
    }
  }
  // The release that did not go online can still wait. Only the update that
  // prepared it knows which one it is, and only the server knows if it waits.
  async function prepared(site, signal) {
    try {
      const job = await request('jobs/' + flow.from, signal)
      if (validSummary(job) && job.environmentId === site.id && job.operation === 'update' && job.next === 'continue' && validID(job.candidateId))
        return { candidate: job.candidateId, actions: ['continue', 'keep'] }
    } catch (e) { if (!signal.aborted) c.lookupFailure(e) }
  }
  // The site changed. Show what this update can still do, if anything.
  async function reread(site, signal) {
    await progressPage(flow.job, site, signal)
    if (!signal.aborted) await c.refresh()
  }
  async function finish(site, text, revision) {
    flow.results[site.id] = { kind: 'done', text, revision }
    await go(flow.origin, site)
    await c.refresh()
  }
  // Continue is Activate and Keep current version is Discard, both on the
  // release this update prepared. The server refuses if another one waits.
  async function choose(action) {
    const site = curr.value
    if (!site || flow.busy) return
    if (action === 'again') return open(site, flow.origin, flow.sent?.site === site.id && flow.sent.left.check ? flow.sent : {})
    if (action === 'job') return router.push('/jobs/' + flow.job)
    if (action === 'overview') return go(flow.origin, site)
    const op = action === 'continue' ? 'activate' : 'discard'
    // CI also deploys to a staging copy. Its dialog reviews both actions.
    if (site.staging) return openDialog(site, op, { id: flow.view.candidate })
    const retry = flow.retry === op
    Object.assign(flow, { busy: true, problem: '', retry: '' })
    const flight = new AbortController()
    const stop = watch(() => [s.login, s.sid, route.fullPath], () => flight.abort(), { flush: 'sync' })
    try {
      const id = await send(site, op, { candidateId: flow.view.candidate, ...(op === 'activate' && { visibility: site.visibility }) }, flight.signal, retry, '',
        { check(plan) { if (plan.commands?.length) throw new Failure(409, 'commands_listed'); return true } })
      stop()
      await router.replace({ hash: '#deploy-update/' + id + (op === 'activate' ? '/' + (flow.from || flow.job) : '') })
    } catch (e) {
      if (flight.signal.aborted) return
      if (unanswered(site, op)) flow.retry = op
      // Commands were saved after this version was prepared. Show them first.
      if (e.code === 'commands_listed') return openDialog(site, op, { id: flow.view.candidate })
      if (e.code !== 'stale_plan') return (flow.problem = reason(e, !!flow.retry))
      flow.problem = 'This site changed. Nothing was done.'
      await reread(site, flight.signal)
    } finally {
      stop()
      flow.busy = false
    }
  }
  return { open, act, publish }
}
