// The WordPress of a site: what it has, what wordpress.org has for it, and the
// changes that wait in this tab until they are deployed. In Managed they make a
// new version, in Standard they are made in the folders of the site.
import { reactive } from 'vue'
import { sendZip } from '../files'
import { releaseLabel } from '../update'
import { firstInfo, packageRows, wordpressInfo } from '../wordpress'
import { fileRefusal } from '../../dashboard/project.js'
import { wordpressMessages } from '../../dashboard/wordpressRefusals.js'
import { preparation, uploadProblem } from './files.js'
import { refusal } from './refusals.js'
import { deployAgain } from './sameFiles.js'
import { sleep } from './updates.js'

const kinds = { Plugins: 'plugin', Themes: 'theme', WordPress: 'core' }
const addresses = { Plugins: 'wordpress-plugins', Themes: 'wordpress-themes', update: 'wordpress-update' }
// The two pages of their own, which belong to Settings.
export const wordpressPage = (hash) => Object.keys(addresses).find((name) => addresses[name] === hash) || ''
const maxChanges = 50
const checkAgain = 'This site changed. Nothing was done. Check your changes and try again.'
const gone = ['stale_plan', 'prepared_changed', 'files_missing', 'writable_missing']

export function siteWordPress({ s, c, change, read }) {
  // Changes that somebody wants to try in the copy of a site first.
  const waiting = {}
  const show = (site, name) => s.projects.wordpressPage(site, addresses[name])
  const back = (site) => s.projects.wordpressPage(site, 'settings', 'WordPress')

  function create(site) {
    if (site.type !== 0) return
    let searching, sending, looking, unsure
    const about = () => ({ id: site.id, ...m.site })
    const m = reactive({
      loading: true, readError: '', info: undefined, changes: [], results: [], group: '', searched: false,
      busy: false, checking: false, checkProblem: '', done: '', error: '', uploadError: '',
      reset() { if (!m.busy) m.done = m.error = m.uploadError = '' },
      back: () => back(site),
      queue(row) { if (!m.busy) { m.reset(); add(row) } },
      remove(i) { m.changes.splice(i, 1) },
      activate(i, value) { m.changes[i].activate = value },
      open(group) { m.reset(); Object.assign(m, { group, results: [], searched: false }); show(site, group) },
      search, choose, upload,
      review(core) {
        if (core) m.queue({ group: 'WordPress', item: m.info, action: 'Update' })
        m.reset()
        show(site, 'update')
      },
      stage, action, fullCopy,
      // The site is read again, or somebody signs out.
      stop() { for (const flight of [searching, sending, looking]) flight?.abort() }
    })

    function add({ group, item, action }) {
      const { id, name, version, next, upload = '' } = item, key = group === 'WordPress' ? 'wordpress' : id
      const switches = ['Activate', 'Deactivate']
      m.changes = m.changes.filter((x) => {
        if (x.group !== group) return true
        if (group === 'Themes' && action === 'Activate' && x.action === 'Activate') return false
        return x.id !== key || !(action === 'Remove' || x.action === 'Remove' || x.action === action || switches.includes(action) && switches.includes(x.action))
      })
      if (m.changes.length >= maxChanges) return (m.error = 'Up to ' + maxChanges + ' changes can go together. Deploy these first.')
      m.changes.push({ group, id: key, upload, item: { id: key, name, version, next }, action, activate: false })
    }
    async function search(text) {
      const query = text.trim().slice(0, 200)
      searching?.abort()
      if (!query) return
      const mine = searching = new AbortController()
      Object.assign(m, { busy: true, error: '', uploadError: '' })
      try {
        const rows = packageRows(await c.filesRequest('wordpress/search', site.id, mine.signal, { kind: kinds[m.group], query }))
        if (!mine.signal.aborted) Object.assign(m, { results: rows, searched: true })
      } catch (e) {
        if (!mine.signal.aborted) Object.assign(m, { results: [], error: refusal(e, 'wordpress') })
      } finally { if (searching === mine && !mine.signal.aborted) m.busy = false }
    }
    // What it needs goes first. Its name is not known here, only its folder.
    function choose(item) {
      if (m.busy) return
      m.reset()
      for (const id of item.requires || []) add({ group: 'Plugins', item: m.results.find((x) => m.group === 'Plugins' && x.id === id) || { id, name: id, version: '' }, action: 'Add' })
      add({ group: m.group, item, action: 'Add' })
      back(site)
    }
    // The server opens the ZIP at the check, so nothing is known about it here.
    async function upload(file) {
      if (m.busy) return
      m.reset()
      if (!/\.zip$/i.test(file.name)) return (m.uploadError = wordpressMessages.wordpress_no_part)
      const mine = sending = new AbortController(), u = { id: '', sent: 0, size: file.size }, group = m.group, began = Date.now()
      m.busy = true
      try {
        await sendZip(c.filesRequest, (id, signal) => c.readUpload(id, signal), file, u, mine.signal, sleep)
        if (mine.signal.aborted) return
        add({ group, item: { id: u.id, upload: u.id, name: file.name.replace(/\.zip$/i, ''), version: '' }, action: 'Add' })
        m.busy = false
        back(site)
      } catch (e) {
        if (!mine.signal.aborted) m.uploadError = uploadProblem(e, u, Date.now() - began) || 'The upload stopped. Try again.'
      } finally { if (!mine.signal.aborted) m.busy = false }
    }

    // One review, one version or one change of the folders, and its result.
    async function apply(asked, { password = '', label } = {}) {
      if (m.busy) return
      Object.assign(m, { busy: true, error: '', done: '' })
      const key = JSON.stringify(asked)
      let result = unsure?.key === key && unsure.result
      unsure = undefined
      if (!result) {
        const check = preparation(c, reactive({ source: 'wordpress' }), { id: site.id, input: () => ({ source: 'wordpress', ...asked }) })
        await check.check()
        if (s.login) return check.close()
        if (!check.result) return Object.assign(m, { busy: false, error: fileRefusal(check.error || {}) }) && false
        result = check.result
      }
      const more = m.staging ? {} : { backup: true }
      const accept = (plan) => plan.project?.id === result.id && (plan.wordPressMode || '') === (asked.mode || '')
      // An answer that was lost can be asked for again, with the same check.
      const lost = () => { unsure = { key, result } }
      m.busy = false
      if (!result.wordPress?.direct) return deployAgain({ c, change }, about(), m, { prepared: result.id, label: label || releaseLabel(result.file), password, more, accept, done: 'The new version is online.', again: checkAgain, unsure: lost })
      return change(about(), m, { action: 'update', selection: { preparedId: result.id, ...more }, password, accept, done: 'The changes are online.',
        failed(code, text) { if (code === 'lost') lost(); return gone.includes(code) ? checkAgain : text } })
    }
    const wire = ({ group, id, upload, action, activate }) => ({ kind: kinds[group], ...(upload ? { uploadId: upload } : group !== 'WordPress' && { id }), action: action.toLowerCase(), ...(activate && { activate: true }) })
    async function action(name, { password = '', adminPassword = '', mode = '' } = {}) {
      if (name === 'check') return look()
      if (m.busy || !m.info) return
      if (name === 'automatic') await change(about(), m, { action: 'wordpress-updates', selection: { updates: !m.info.automatic }, password, done: 'Saved.' })
      else if (name === 'password') await setPassword(password, adminPassword)
      else if (name === 'mode') await apply({ mode: mode.toLowerCase() }, { password, label: 'Change to ' + mode })
      else if (name === 'apply' && m.changes.length) {
        const sent = [...m.changes]
        if (await apply({ changes: sent.map(wire) })) {
          m.changes = m.changes.filter((x) => !sent.includes(x))
          if (s.area === 'wordpress' && s.sid === site.id && !m.changes.length) back(site)
        }
      } else return
      if (!s.login) await load(site, m)
    }
    // The new password goes into one review, and the server keeps it for the
    // request that follows. It is in no other request and stays nowhere here.
    async function setPassword(password, adminPassword) {
      m.busy = true
      m.error = m.done = ''
      let plan
      try {
        plan = await c.applicationRequest('wordpress-password', site.id, new AbortController().signal, { adminPassword })
        if (!plan?.draftId) throw Object.assign(new Error(), { code: 'stale_plan' })
      } catch (e) {
        m.error = refusal(e, 'wordpress-password') || checkAgain
        return
      } finally { m.busy = false }
      let first = true
      await change(about(), m, { action: 'wordpress-password', selection: { draftId: plan.draftId }, password, done: 'The new password is set.',
        send: (action, id, signal, body, key) => action === 'wordpress-password' && !key && first ? (first = false, Promise.resolve(plan)) : c.applicationRequest(action, id, signal, body, key) })
    }
    // The look at wordpress.org takes a while. The page reads until it is over.
    async function look() {
      if (m.checking) return
      m.checking = true
      m.checkProblem = ''
      looking = new AbortController()
      try {
        take(await c.filesRequest('wordpress/check', site.id, looking.signal, {}))
      } catch (e) {
        if (!looking.signal.aborted) Object.assign(m, { checking: false, checkProblem: refusal(e, 'wordpress') })
        return
      }
      await follow()
    }
    async function follow() {
      const { signal } = looking ||= new AbortController()
      for (let n = 0; m.checking && n < 60; n++) {
        await sleep(2000, signal)
        if (signal.aborted || !await load(site, m, true)) break
      }
      m.checking = false
      looking = undefined
    }
    function take(x) {
      const info = { ...wordpressInfo(x), copy: m.staging }
      Object.assign(m, { info, loading: false, readError: '', checking: x.checking, checkProblem: x.checking || !x.checkError ? '' : wordpressMessages[x.checkError] || wordpressMessages.wordpress_unreachable })
    }
    Object.defineProperty(m, 'take', { enumerable: false, value: take })
    Object.defineProperty(m, 'follow', { enumerable: false, value: follow })

    // The changes go to the copy, which installs them itself. A new copy finds
    // them in its own settings, after its first version.
    function stage() {
      if (!m.changes.length || m.busy || !m.here) return
      waiting[site.id] = m.changes
      m.changes = []
      if (m.here.stage?.revision) return show({ id: m.here.stage.id, name: m.here.stage.name }, 'update')
      return s.projects.stageWordPress(m.here)
    }
    async function fullCopy({ stageDomain, baselineId, password }) {
      await change(about(), m, { action: 'stage-seed', selection: { stageDomain, baselineId, full: true }, password, done: 'Copy created.', accept: (plan) => plan.database === 'full' })
    }
    return m
  }

  async function load(site, m, again) {
    if (!m.info) return
    try {
      const x = await read(site, 'wordpress', 'wordpress')
      if (!x) return
      m.take(x)
      if (x.checking && !again) void m.follow()
      return true
    } catch (e) {
      const text = e.code === 'deployment_required' ? 'You can change this after the first deployment.' : 'Could not read the WordPress of this site. Refresh to try again.'
      // What is known stays on the page.
      Object.assign(m, m.loading ? { loading: false, readError: text } : {})
    }
  }
  // The settings of a site say whether it runs WordPress at all.
  function follow(site, m) {
    const mode = site.stored?.runtime?.wordpress
    Object.assign(m, { here: site, site: { name: site.name, rev: site.rev }, staging: !!site.staging })
    if (!mode) m.info = undefined
    else if (!m.info || m.info.project !== (mode === 'project')) m.info = firstInfo(mode)
    const from = site.stagingOf?.id
    if (m.info && from && site.rev && waiting[from] && !m.changes.length) {
      m.changes = waiting[from]
      delete waiting[from]
    }
  }
  return { create, load, follow, on: (area, page) => area === 'wordpress' || area === 'site' && ['Overview', 'Settings'].includes(page) }
}
