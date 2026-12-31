// The version of PHP, Node.js or Python of a site from files, and the images for them on
// the server.
import { reactive, watch } from 'vue'
import { request } from '../api'
import { nodeImages, phpImages, pythonImages } from '../files'
import { preparation } from './files.js'
import { chosenVersion, languages } from './languages.js'
import { refusal } from './refusals.js'
import { deployAgain } from './sameFiles.js'
import { sleep } from './updates.js'

const program = (site) => languages[site.type]

export function sitePhp({ s, c, curr, go, change }) {
  const p = s.projects
  const dialogs = new Map()
  let installing, wanted
  p.versionDialog = null
  watch(() => s.login, (login) => {
    if (!login) return
    for (const { model } of dialogs.values()) model.close()
    dialogs.clear()
    installing?.abort()
    wanted = null
    p.versionDialog = null
  }, { flush: 'sync' })
  watch(() => [s.sid, s.area, s.page], () => { p.versionDialog = null })

  // The same files on another image. A check that runs goes on while the
  // window is closed.
  p.version = (site, version) => {
    const source = site.ops?.source
    if (!source?.project) return
    const before = dialogs.get(site.id)
    if (before && before.revision === site.rev && (!version || version === before.form.version) && !before.model.done) return (p.versionDialog = before)
    before?.model.close()
    const form = reactive({ source: 'online', type: site.type, version: version || source.project.version })
    const model = Object.assign(preparation(c, form, { id: site.id, input: (f) => ({ source: 'online', ...chosenVersion(site.type, f.version) }), secret: p.secret }), { applying: false, applyError: '', done: '' })
    p.versionDialog = { a: site, revision: site.rev, versions: source.versions, form, model }
    dialogs.set(site.id, p.versionDialog)
  }
  p.apply = async (stage, { prepared }) => {
    const { a, form, model } = p.versionDialog || {}
    if (!model?.result || model.result.id !== prepared || model.applying || model.busy || model.locked) return
    const site = curr.value?.id === a.id ? curr.value : a
    // What change() writes, in the words of this window.
    const state = {
      get busy() { return model.applying }, set busy(on) { model.applying = on },
      get error() { return model.applyError }, set error(text) { model.applyError = text },
      get done() { return model.done }, set done(text) { model.done = text }
    }
    if (stage) {
      p.versionDialog = null
      return p.tryInStaging(site, { prepared, commit: model.result.commit, file: model.result.file, version: form.version, ...(a.type && { type: a.type }) })
    }
    await deployAgain({ c, change }, site, state, {
      prepared, label: 'Updated ' + program(a) + ' image', done: program(a) + ' ' + form.version + ' is online.', expired() { model.result = null }
    })
  }

  // One list for each program. Its name in a request is the one of its version.
  const list = (key) => {
    const m = reactive({
      loading: true, error: '', locked: '', rows: [],
      get sites() {
        return m.rows.flatMap((r) => r.ids.map((id, i) => ({ id, name: r.sites[i] }))).filter(({ id }) => !s.sites.find((a) => a.id === id)?.staging)
      },
      async install(version) {
        const row = m.rows.find((r) => r.version === version)
        if (!row || row.state !== 'available') return
        Object.assign(row, { state: 'installing', error: '' })
        try {
          await c.filesRequest('php', '', new AbortController().signal, { [key]: version })
          void follow()
        } catch (e) { Object.assign(row, { state: 'available', error: refusal(e, '') }) }
      },
      // The site is opened first. Its page knows which files are online.
      async use(id, version) {
        const site = s.sites.find((a) => a.id === id) || { id }
        wanted = { id, version }
        await go('Settings', site, 'Runtime')
      }
    })
    return m
  }
  p.runtimes = list('phpVersion')
  p.nodeRuntimes = list('nodeVersion')
  p.pythonRuntimes = list('pythonVersion')
  const lists = [p.runtimes, p.nodeRuntimes, p.pythonRuntimes]
  watch(() => [curr.value?.id, curr.value?.ops?.source?.loading], ([id, loading]) => {
    if (!wanted || loading !== false || wanted.id !== id) return
    const { version } = wanted
    wanted = null
    p.version(curr.value, version)
  }, { flush: 'post' })
  const rows = (x) => [[p.runtimes, () => phpImages(x.phpVersions), 'PHP'], [p.nodeRuntimes, () => nodeImages(x.nodeVersions), 'Node.js'], [p.pythonRuntimes, () => pythonImages(x.pythonVersions), 'Python']]
  const downloading = () => lists.some((m) => m.rows.some((r) => r.state === 'installing'))
  function show(x) {
    for (const [m, read, name] of rows(x)) try {
      Object.assign(m, { loading: false, error: '', rows: read() })
    } catch { Object.assign(m, { loading: false, error: 'Could not read the ' + name + ' runtimes. Refresh to try again.' }) }
    if (downloading()) void follow()
  }
  watch(() => c.services.value, (x) => { if (x) show(x) }, { immediate: true })
  // One download takes minutes. The page looks until it ends.
  async function follow() {
    if (installing && !installing.signal.aborted) return
    const { signal } = installing = new AbortController()
    while (!signal.aborted) {
      await sleep(2000, signal)
      if (signal.aborted) return
      if (s.area !== 'server' || document.hidden) continue
      try {
        const x = await request('server/services', signal)
        if (signal.aborted) return
        for (const [m, read] of rows(x)) m.rows = read()
        if (!downloading()) return installing.abort()
      } catch (e) {
        if (signal.aborted) return
        installing.abort()
        c.lookupFailure(e)
      }
    }
  }
}
