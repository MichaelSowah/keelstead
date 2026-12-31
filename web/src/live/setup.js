// Add site on the server. One click looks up the image, reviews the form and
// submits it. The page then follows the job, and a reload finds it again.
import { reactive, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Failure, request, validID, validServerSettings } from '../api'
import { reserveAddress } from '../preview'
import { engineMissing } from '../dataMessages'
import { commandResult } from '../commandResults'
import { appsReady, commandsReady, filesReady, nodeReady, setupProblem, setupsReady, setupUpgrade, staticReady, typesReady, setupView } from '../setup'
import { appsStep, filesStep, nextStep, nodeStep, staticStep, typesStep, upgradeNote } from '../siteMessages'
import { reviewed } from '../update'
import { programFor } from '../../dashboard/programs.js'
import { fromFiles, harmless, isWordPress, programNames, setupRequest, sourceName, suppliedNames } from '../../dashboard/siteDraft.js'
import { followJob, lost, sleep } from './updates.js'
import { preparation } from './files.js'
import { imageLookup } from './image.js'
import { startsItself } from './languages.js'
import { upstreamCheck } from './upstream.js'
import { wordpressLanguages } from './wordpressLanguages.js'
import { checkError, validCheck } from '../files'
import { fileRefusal } from '../../dashboard/project.js'
import { errors } from './refusals.js'
import { servingChoice, servingRefusal } from './runtimeSettings.js'

const isSetup = (operation) => operation === 'setup' || operation === 'setup-continue'
const rows = (list) => JSON.stringify((list || []).map((r) => [r.path, r.kind, [...(r.leaveOut || [])].sort()]).sort())
const same = (a, b) => [...(a || [])].sort().join() === [...b].sort().join()

// What the server gives the program itself. The review names only what is saved.
const givenNames = (type) => [...(programFor(type)?.managed || []), ...programNames, 'PYTHONUNBUFFERED', 'PYTHONDONTWRITEBYTECODE', 'GOMEMLIMIT']

const notRead = 'Could not read this server. Reload the page to try again.'
export function siteSetup({ s, c, go }) {
  const route = useRoute()
  const router = useRouter()
  let open, given, asked, fetched
  const upstream = upstreamCheck(c)
  const flow = reactive({
    // null until the server has said which saved data it runs on.
    ready: null, command: setupUpgrade, image: imageLookup(c),
    busy: false, problem: '', code: '', field: '', retry: false, name: '', job: '', site: '', view: null, needs: null, registered: false,
    // Where the application answers, if that is what was wrong.
    correct: null,
    // Saved commands need a newer inventory. Until then a site has none.
    commands: null, commandsNote: '',
    // The same for files. Null until the server said it.
    files: null, filesNote: '', filesCommand: '',
    // And for sites with Node.js.
    nodeReady: false, nodeNote: '',
    staticReady: false, staticNote: '',
    // The type of the form that is being sent.
    type: undefined,
    // Python sites and Go sites came together. A Go program is built for arch.
    pythonReady: false, pythonNote: '', goReady: false, goNote: '', arch: '',
    // WordPress, Docker sites and reverse proxies came together.
    wordpressReady: false, dockerReady: false, dockerNote: '', proxyReady: false, proxyNote: '', wpLanguages: wordpressLanguages,
    // What goes on before the site exists.
    note: '', upstream,
    // The files of a form, checked before the site exists.
    project: (f) => {
      void s.projects.load()
      return preparation(c, f, {
        slot: 'new', kept: () => harmless(f), secret: s.projects.secret,
        known: () => [...f.vars.map((v) => v.name), ...suppliedNames(f)]
      })
    },
    create, edited, choose, proceed, reserve, describe
  })
  s.setup = flow

  const reason = (e) => e.uncertain ? lost : e.told ? e.told
    : servingRefusal(e) || setupProblem(e, flow.type) || errors[e.code] || (e.status === 429 && e.delay ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message)

  watch(() => [s.login, s.area], async ([login, area], _, cleanup) => {
    if (login) {
      open = given = asked = fetched = undefined
      flow.image.type('')
      upstream.stop()
      Object.assign(flow, { ready: null, problem: '', retry: false, name: '', view: null, needs: null })
    }
    if (login || !['add-site', 'update'].includes(area)) return
    const flight = new AbortController()
    cleanup(() => flight.abort())
    try {
      const x = await request('server/settings', flight.signal)
      if (flight.signal.aborted || !validServerSettings(x)) return
      flow.ready = setupsReady(x.inventorySchema)
      flow.commands = commandsReady(x.inventorySchema) ? {} : null
      flow.commandsNote = flow.commands ? '' : upgradeNote(nextStep(x.inventorySchema))
      flow.files = filesReady(x.inventorySchema)
      flow.filesCommand = flow.files ? '' : nextStep(x.inventorySchema)
      flow.filesNote = upgradeNote(flow.filesCommand, filesStep)
      flow.nodeReady = nodeReady(x.inventorySchema)
      flow.nodeNote = flow.nodeReady ? '' : upgradeNote(nextStep(x.inventorySchema), nodeStep)
      flow.staticReady = staticReady(x.inventorySchema)
      flow.staticNote = flow.staticReady ? '' : upgradeNote(nextStep(x.inventorySchema), staticStep)
      flow.pythonReady = flow.goReady = typesReady(x.inventorySchema)
      flow.pythonNote = flow.goNote = flow.goReady ? '' : upgradeNote(nextStep(x.inventorySchema), typesStep)
      flow.wordpressReady = flow.dockerReady = flow.proxyReady = appsReady(x.inventorySchema)
      flow.dockerNote = flow.proxyNote = flow.dockerReady ? '' : upgradeNote(nextStep(x.inventorySchema), appsStep)
      flow.arch = x.arch || ''
    } catch (e) {
      // The server still refuses what it cannot save.
      if (flight.signal.aborted) return
      if (!flow.nodeReady) flow.nodeNote = notRead
      if (!flow.staticReady) flow.staticNote = notRead
      if (!flow.goReady) flow.pythonNote = flow.goNote = notRead
      if (!flow.dockerReady) flow.dockerNote = flow.proxyNote = notRead
      c.lookupFailure(e)
    }
  }, { immediate: true })

  // The job names only its site.
  const kindOf = (id) => { const site = (s.sites || []).find((a) => a.id === id); return site && ({ 2: 'static', 3: 'docker', 4: 'proxy' }[site.type] || startsItself(site.type)) }
  // Leaving the page never cancels an accepted request, only this view of it.
  async function submit(work) {
    if (flow.busy) return
    Object.assign(flow, { busy: true, problem: '', code: '', field: '' })
    const flight = new AbortController()
    const stop = watch(() => [s.login, s.area], () => flight.abort(), { flush: 'sync' })
    try {
      const { jobId } = await work(flight.signal)
      stop()
      open = undefined
      flow.retry = false
      await router.push({ path: '/environments', hash: '#add-site/progress/' + jobId })
    } catch (e) {
      if (flight.signal.aborted) return
      flow.retry = !!open?.uncertain
      if (e.plan) {
        const { missing = [], missingKey = false, missingAdminPassword = false, requires = [], migrationCannotUndo = false } = e.plan
        flow.needs = { variables: flow.needs?.variables || missing, key: flow.needs?.key || missingKey, ...((flow.needs?.admin || missingAdminPassword) && { admin: true }), password: requires.includes('password'), partial: migrationCannotUndo, ...(e.plan.type === 'proxy' && { address: e.plan.address, exposes: !!e.plan.proxy?.next?.private }), ...(e.plan.retryMigration && { again: true }) }
        return
      }
      flow.field = e.field || ''
      flow.code = e.code || ''
      flow.problem = reason({ ...e, message: e.message, uncertain: flow.retry })
    } finally {
      stop()
      flow.busy = false
      flow.note = ''
    }
  }

  // The server chooses a private site's address and keeps it for this session.
  async function reserve(f, signal) {
    const address = await reserveAddress(c.applicationRequest, signal)
    f.previewAddress ||= address
  }
  // The newest WordPress comes from wordpress.org to the server, and is checked
  // there. The same choices need it only once.
  async function getWordPress(f, signal) {
    const about = { source: 'wordpress', preset: f.preset.toLowerCase(), phpVersion: f.version, ...(f.wpLanguage !== 'en_US' && { language: f.wpLanguage }) }
    const key = JSON.stringify(about)
    if (fetched?.key === key) return fetched.id
    flow.note = 'Getting WordPress from wordpress.org…'
    let x = await c.filesRequest('check', '', signal, about)
    // Nobody waits for it any more.
    const leave = () => c.filesRequest('stop', x.id, new AbortController().signal, {}).catch(() => {})
    signal.addEventListener('abort', leave, { once: true })
    try {
      for (let delay = 700; validCheck(x) && x.state === 'running'; delay = Math.min(delay * 1.3, 4000)) {
        await sleep(delay, signal)
        signal.throwIfAborted()
        x = await request('files/checks/' + x.id, signal)
      }
    } finally { signal.removeEventListener('abort', leave) }
    if (!validCheck(x)) throw new Failure()
    if (x.state !== 'ready') throw Object.assign(new Failure(409, x.refusal?.code || 'stopped'), { told: x.state === 'stopped' ? 'Getting WordPress was stopped. Try again.' : fileRefusal({ ...checkError(x.refusal), type: 0 }) })
    flow.note = ''
    fetched = { key, id: x.id }
    return x.id
  }
  // What the image says about itself, for the form of a Docker site. Undefined
  // until there is an answer that a site can be made with.
  function describe(text) {
    const image = flow.image
    text = (text || '').trim()
    if (!text || image.about !== text) return
    if (image.found) return { platform: image.found.platform, port: image.found.port, folders: image.found.folders || [], startCommand: image.found.startCommand || '', administrator: !!image.found.administrator }
    if (!image.problem) return image.waiting ? { checking: true } : undefined
    // It is read again when the site is created.
    return image.unread ? { unread: true, platform: '', folders: [], startCommand: '', administrator: false } : undefined
  }
  // Prepared is the check of the files. Without it the image is looked up. The
  // administrator password of WordPress goes into one request and stays nowhere.
  function create(f, password = '', prepared = '', { adminPassword = '', approvedAddress = '' } = {}) {
    if (flow.ready === false) return (flow.problem = setupProblem(new Failure(409, 'setup_upgrade')))
    const newWordPress = f.source === 'wordpress'
    if (isWordPress(f) && f.database && s.flow?.mysql?.available === false) return (flow.problem = engineMissing(s.flow.mysql))
    flow.type = startsItself(f.type) ? f.type : undefined
    return submit(async (signal) => {
      if (!flow.retry) {
        if (f.private && !f.previewAddress) await reserve(f, signal)
        const name = f.private ? f.previewAddress.split(':')[0] : f.domain
        const proxy = f.type === 4, read = f.type === 3 && flow.image.found
        if (newWordPress) prepared = await getWordPress(f, signal)
        const files = newWordPress || fromFiles(f), found = files ? { digest: prepared } : proxy ? {} : await flow.image.resolve(sourceName(f), signal)
        // The form was filled in without the port and the folders of the image.
        if (f.type === 3 && !read) throw Object.assign(new Failure(409, 'image_read'), { told: 'The image was read just now. Check its port and kept folders, then create the site.' })
        const names = suppliedNames(f).filter((name) => !startsItself(f.type) || !givenNames(f.type).includes(name))
        const selection = setupRequest(f, found.digest)
        if (newWordPress) selection.wordpress.password = adminPassword
        const set = selection.commandSet
        const texts = set ? [...(set.fileCommands || []), set.migration, ...set.commands].filter(Boolean).map((x) => x.text) : []
        asked = {
          id: '', action: 'setup', selection, password,
          // A new site has no address yet, so its review names it.
          target: (p) => p.environmentId,
          accept: (p) => p.action === 'setup' && JSON.stringify((p.commands || []).map((x) => x.text)) === JSON.stringify(texts) && validID(p.draftId) && validID(p.environmentId) && p.domain === name &&
            (f.type !== 2 || p.targetCode?.publicFolder === selection.folder && p.static?.spa === selection.spa) &&
            (proxy ? p.type === 'proxy' && p.address === approvedAddress && p.proxy?.next?.upstream === selection.upstream && p.proxy.next.healthPath === selection.healthPath && p.proxy.next.follow === selection.follow && (selection.keepHost === undefined || p.proxy.next.keepHost === selection.keepHost)
              : newWordPress ? p.project?.id === prepared
                : files ? p.project?.id === prepared && rows(p.writableFolders) === rows(selection.writableFolders) : p.release === found.digest && p.repository === found.repository) &&
            (f.type !== 3 || rows(p.folders) === rows(selection.writableFolders) && !!p.startCommand === !!selection.startCommand) && same(p.supplied, names),
          body: (p) => ({ draftId: p.draftId, planDigest: p.planDigest })
        }
        open = reviewed(c.applicationRequest, asked)
        flow.name = name
      }
      try {
        return await open.run(signal)
      } catch (e) {
        if (f.private && ['address_expired', 'domain_taken'].includes(e.code)) {
          // Show the new address first: changing the form clears its message.
          f.previewAddress = await reserveAddress(c.applicationRequest, signal).catch(() => '')
          throw new Failure(e.status, 'address_expired')
        }
        // These files of WordPress are of no use any more.
        if (newWordPress && ['prepared_changed', 'files_missing', 'not_found'].includes(e.code)) fetched = undefined
        throw e
      } finally {
        if (asked) asked.password = ''
        if (asked?.selection.wordpress) asked.selection.wordpress.password = ''
      }
    })
  }
  // An edited form is a new request, never a repeat of the last one.
  function edited() {
    flow.problem = flow.field = ''
    flow.retry = false
  }

  watch(() => [s.login, s.area, route.hash], async (_, __, cleanup) => {
    const job = s.area === 'add-site' && !s.login && route.hash.match(/^#add-site\/progress\/(.+)$/)?.[1] || ''
    if (flow.job !== job) Object.assign(flow, { job, site: '', view: null, needs: null, correct: null, retry: false, problem: '', registered: false })
    if (!job) return
    if (!validID(job)) return (flow.problem = 'This is not the creation of a site.')
    const flight = new AbortController()
    cleanup(() => flight.abort())
    try {
      const view = await followJob(job, flight.signal, (j) => isSetup(j.operation), (j) => ({ ...setupView(j, j.domain || flow.name || 'your site', kindOf(j.environmentId)), commands: commandResult(j) }), (v, j) => {
        if (j.domain) flow.name = j.domain
        flow.site = j.environmentId
        flow.registered ||= j.siteActive
        flow.view = { ...v, job, code: j.resultCode }
        flow.correct = v.correct ? { ...v.correct } : null
      })
      if (!view || flight.signal.aborted) return
      const id = flow.site
      if (view.kind === 'done' && id) {
        s.update.results[id] = { kind: 'done', text: view.text }
        await go('Overview', { id })
      }
      await c.refresh()
    } catch (e) {
      if (flight.signal.aborted) return
      flow.problem = e.status === 404 ? 'This is not the creation of a site.' : 'Could not read this job. It keeps running. Refresh to try again.'
      c.lookupFailure(e)
    }
  }, { immediate: true })

  function choose(action) {
    if (action === 'continue') return proceed()
    if (action === 'job') return router.push('/jobs/' + flow.job)
    if (action === 'change') return router.push({ path: '/environments', hash: '#add-site/configure' })
    return go('Overview', { id: flow.site })
  }
  // The list of kept folders with one more. A review of nothing names the present ones.
  async function withFolder(id, path, signal) {
    const plan = await c.applicationRequest('setup/continue', id, signal, {})
    const now = (plan?.folders || []).map((r) => ({ path: r.path, kind: r.kind, leaveOut: r.leaveOut || [] }))
    return now.some((r) => r.path === path) ? now : [...now, { path, kind: 'kept', leaveOut: [] }]
  }
  // The first try sends nothing. The server then names the values it never
  // saved, and says whether it needs the password.
  function proceed(values) {
    const id = flow.site
    flow.type = undefined
    const { folder, keep, ...typed } = flow.correct || {}
    const moved = servingChoice(Object.fromEntries(Object.entries(typed).filter(([k, v]) => String(v) !== String(flow.view.correct[k]))))
    if (moved.error && !flow.retry) return (flow.problem = moved.error)
    return submit(async (signal) => {
      if (!flow.retry) {
        const { variables = [], key, admin } = flow.needs || {}
        given = {
          ...moved.values,
          ...(folder && keep && { writableFolders: await withFolder(id, folder, signal) }),
          ...(admin && { wordpress: { password: values.adminPassword } }),
          ...(variables.length && { variables: variables.map((name) => ({ name, value: values.values[name], secret: true })) }),
          ...(key && { encryptionKey: { mode: 'existing', value: values.key } })
        }
        open = reviewed(c.applicationRequest, {
          id, action: 'setup/continue', operation: 'setup-continue', selection: given, password: values?.password,
          accept: (p) => p.action === 'setup-continue' && validID(p.draftId) && p.environmentId === id && p.domain === flow.name,
          body: (p) => ({ draftId: p.draftId, planDigest: p.planDigest })
        })
        given = undefined
      }
      return open.run(signal)
    })
  }
}
