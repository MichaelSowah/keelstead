// The PHP version of a site from files, and the PHP images on the server.
import { reactive, watch } from 'vue'
import { request } from '../api'
import { phpImages } from '../files'
import { preparation } from './files.js'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const again = 'The site or prepared files changed. Check the files again.'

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

  // The same files on another PHP image. A check that runs goes on while the
  // window is closed.
  p.version = (site, version) => {
    const source = site.ops?.source
    if (!source?.project) return
    const before = dialogs.get(site.id)
    if (before && before.revision === site.rev && (!version || version === before.form.version) && !before.model.done) return (p.versionDialog = before)
    before?.model.close()
    const form = reactive({ source: 'online', version: version || source.project.version })
    const model = Object.assign(preparation(c, form, { id: site.id, input: (f) => ({ source: 'online', phpVersion: f.version }), secret: p.secret }), { applying: false, applyError: '', done: '' })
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
      return p.tryInStaging(site, { prepared, commit: model.result.commit, file: model.result.file, version: form.version })
    }
    model.applying = true
    model.applyError = ''
    let omit
    try {
      // The files are the same, so their migration and data commands have run.
      // This window does not show them, and nothing runs that it does not show.
      const saved = await request('environments/' + site.id + '/commands', new AbortController().signal)
      omit = saved.upgrade ? [] : [...(saved.migration ? [0] : []), ...saved.commands.map((_, i) => i + 1)]
    } catch (e) {
      model.applying = false
      model.applyError = 'Could not read the saved commands. Try again.'
      return c.lookupFailure(e)
    }
    model.applying = false
    await change(site, state, {
      action: 'update', selection: { preparedId: prepared, label: 'Updated PHP image', ...(omit.length && { omit }) },
      accept: (plan) => plan.project?.id === prepared, done: 'PHP ' + form.version + ' is online.',
      failed(code, text) {
        if (!['stale_plan', 'prepared_changed', 'files_missing', 'writable_missing'].includes(code)) return text
        model.result = null
        return again
      }
    })
  }

  p.runtimes = reactive({
    loading: true, error: '', locked: '', rows: [],
    get sites() {
      return p.runtimes.rows.flatMap((r) => r.ids.map((id, i) => ({ id, name: r.sites[i] }))).filter(({ id }) => !s.sites.find((a) => a.id === id)?.staging)
    },
    async install(version) {
      const row = p.runtimes.rows.find((r) => r.version === version)
      if (!row || row.state !== 'available') return
      Object.assign(row, { state: 'installing', error: '' })
      try {
        await c.filesRequest('php', '', new AbortController().signal, { phpVersion: version })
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
  watch(() => [curr.value?.id, curr.value?.ops?.source?.loading], ([id, loading]) => {
    if (!wanted || loading !== false || wanted.id !== id) return
    const { version } = wanted
    wanted = null
    p.version(curr.value, version)
  }, { flush: 'post' })
  function show(x) {
    try {
      Object.assign(p.runtimes, { loading: false, error: '', rows: phpImages(x.phpVersions) })
    } catch { Object.assign(p.runtimes, { loading: false, error: 'Could not read the PHP runtimes. Refresh to try again.' }) }
    if (p.runtimes.rows.some((r) => r.state === 'installing')) void follow()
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
        p.runtimes.rows = phpImages(x.phpVersions)
        if (!p.runtimes.rows.some((r) => r.state === 'installing')) return installing.abort()
      } catch (e) {
        if (signal.aborted) return
        installing.abort()
        c.lookupFailure(e)
      }
    }
  }
}
