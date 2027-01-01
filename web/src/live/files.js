// The files of a site: a ZIP that is sent, commits, and the check that runs on
// the server. The components of Add site, Deploy update and PHP version read it.
import { reactive, watch } from 'vue'
import { Failure, request } from '../api'
import { askedError, checkError, checkResult, checkStep, sendZip, validCheck } from '../files'
import { packageGroups } from '../../dashboard/programs.js'
import { fileIdentity, fileRefusal, insideProject, repositoryName, writableRows } from '../../dashboard/project.js'
import { chosenVersion, goodStart } from './languages.js'
import { leftCheck, keepCheck } from './leftChecks'
import { sleep } from './updates.js'

const uploadCodes = ['upload_limit', 'too_large', 'disk_full', 'busy']
const unread = 'Could not read this check. It continues on the server. Check the files again.'

// What the check of a new site is asked. A site that exists has its source saved.
export function checkInput(f, upload) {
  const own = f.customFolders || f.customPreset ? { writableFolders: writableRows(f.folders) } : {}
  // A finished build or program. What nobody chose, the server suggests.
  if ([1, 5].includes(f.type)) return { type: f.type === 5 ? 'node' : 'go', source: 'files', uploadId: upload.id, ...(f.customVersion && chosenVersion(f.type, f.version)), ...ownStart(f), ...own }
  const zip = f.source === 'files', still = f.type === 2
  // The form for a ZIP has no such field, but keeps what was typed for a repository.
  const folder = zip ? '' : insideProject(f.projectFolder)
  const from = zip ? { source: 'files', uploadId: upload.id }
    : { source: 'git', repository: repositoryName(f.repository), ...(f.branch && { branch: f.branch }) }
  // Without a list the server takes the one that it suggests.
  if (still) return { type: 'static', ...from, ...(folder && { projectFolder: folder }) }
  if (f.type === 6) return { type: 'python', ...from, ...(folder && { projectFolder: folder }), ...(f.customVersion && chosenVersion(6, f.version)), packageGroups: packageGroups(f.packageGroups), ...ownStart(f), ...own }
  return { ...from, ...(folder && { projectFolder: folder }), phpVersion: f.version, ...own }
}
const ownStart = (f) => f.customStart && goodStart(f.type, f.startCommand) ? { startCommand: f.startCommand.trim() } : {}

// input names what to check. known lists the variables that the site has.
// While a check runs or is ready, slot is where this tab remembers it with the
// values that kept returns.
export function preparation(c, form, { id = '', input = checkInput, known = () => [], secret = () => false, slot = '', kept = () => ({}) } = {}) {
  let about = '', flight, sending, file
  const read = async (path, signal) => {
    try { return await request(path, signal) } catch (e) {
      if (!signal.aborted && e.status === 401) c.lookupFailure(e)
      throw e
    }
  }
  const m = reactive({
    form, id: '', busy: false, step: 0, stopped: false, error: null, result: null, upload: null,
    // GitHub answers the same for a repository that is missing and for a private one.
    get privateMissing() { return form.source === 'git' && m.error?.code === 'not_found' && !secret(m.error.owner) },
    locked: '', lockCommand: '', commits: [], checked: '',
    // A changed form needs a new check. The one that goes on is of no use then.
    reset() { if (fileIdentity(form) !== about) clear() },
    check: begin, stop, show, resume, expire, send, cancelUpload, discard, close
  })
  const free = () => new AbortController().signal
  const stays = () => !!m.id && (m.busy || !!m.result || m.error?.code === 'connection')
  const unwatch = slot ? watch(() => stays() && JSON.stringify({ check: m.id, form: kept(), ...(form.source === 'files' && m.upload && { upload: { id: m.upload.id, size: m.upload.size } }) }),
    (x) => keepCheck(slot, x && JSON.parse(x)), { flush: 'sync' }) : () => {}

  function clear() {
    if (m.busy && m.id) c.filesRequest('stop', m.id, free(), {}).catch(() => {})
    flight?.abort()
    about = ''
    Object.assign(m, { id: '', busy: false, step: 0, stopped: false, error: null, result: null })
  }
  function fail(error) {
    m.busy = false
    m.error = error
  }
  async function begin() {
    if (m.busy || m.locked) return
    // Only the connection was lost. The check itself went on.
    if (m.id && m.error?.code === 'connection') return resume({ check: m.id, upload: form.source === 'files' && m.upload })
    clear()
    about = fileIdentity(form)
    const mine = flight = new AbortController()
    m.busy = true
    try {
      await follow(await c.filesRequest('check', id, mine.signal, input(form, m.upload)), mine.signal)
    } catch (e) {
      if (mine.signal.aborted) return
      if (form.source === 'files' && e.code === 'not_found') return noZip()
      fail(askedError(e, form))
    }
  }
  // The server removed the ZIP. Only the person has it.
  function noZip() {
    file = undefined
    m.upload = null
    form.file = ''
    about = fileIdentity(form)
    fail({ code: 'upload_missing' })
  }
  // Goes on with the check that this tab left, if there is one.
  async function resume(left = leftCheck(slot)) {
    if (!left) return
    const { check, upload } = left
    clear()
    about = fileIdentity(form)
    if (upload) m.upload = { id: upload.id, size: upload.size, sent: upload.size, state: 'done', error: '' }
    const mine = flight = new AbortController()
    Object.assign(m, { id: check, busy: true })
    try {
      const x = await read('files/checks/' + check, mine.signal)
      if (x?.id !== check) throw new Failure()
      await follow(x, mine.signal)
    } catch (e) {
      if (mine.signal.aborted) return
      if (e.status !== 404) return fail({ code: 'connection', message: unread })
      m.id = ''
      if (upload && await read('files/uploads/' + upload.id, mine.signal).then(() => false, (e) => e.status === 404)) return mine.signal.aborted || noZip()
      if (!mine.signal.aborted) fail({ code: 'check_gone' })
    }
  }
  // Shows a check that began earlier, on this page or on another one.
  async function show(x) {
    clear()
    about = fileIdentity(form)
    const mine = flight = new AbortController()
    try { await follow(x, mine.signal) } catch (e) {
      if (!mine.signal.aborted) fail(askedError(e, form))
    }
  }
  async function follow(x, signal) {
    if (!validCheck(x)) throw new Failure()
    m.id = x.id
    m.busy = true
    let misses = 0
    for (let delay = 700; ; delay = Math.min(delay * 1.3, 4000)) {
      m.step = checkStep(x)
      if (x.state !== 'running') return end(x)
      await sleep(delay, signal)
      if (signal.aborted) return
      try {
        const next = await read('files/checks/' + m.id, signal)
        if (!validCheck(next) || next.id !== m.id) throw new Failure()
        x = next
        misses = 0
      } catch (e) {
        if (signal.aborted) return
        if (e.status === 404) return fail({ code: 'interrupted' })
        if (++misses === 5) return fail({ code: 'connection', message: unread })
      }
    }
  }
  function end(x) {
    m.busy = false
    if (x.state === 'stopped') return (m.stopped = true)
    if (x.state === 'failed') return fail(checkError(x.refusal, x.repository ? x : form))
    if (x.changed) return fail({ code: 'prepared_changed' })
    // The files are checked with one version. If the server chose it, the form takes it.
    const version = x.nodeVersion || x.pythonVersion
    if (version && form.version !== version) {
      form.version = version
      about = fileIdentity(form)
    }
    // The page compares it, so that this version does not end its own check.
    const result = Object.assign(checkResult(x), x.pythonVersion && { identity: about }), missing = result.notices.variables_missing
    // The form can already have some of them.
    if (Array.isArray(missing)) Object.defineProperty(result.notices, 'variables_missing', { enumerable: true, get: () => missing.filter((name) => !known().includes(name)) })
    m.result = result
  }
  async function stop() {
    const mine = flight, now = m.id
    if (!m.busy || !now) return clear()
    try {
      const x = await c.filesRequest('stop', now, free(), {})
      if (flight !== mine || m.id !== now || !m.busy || !validCheck(x) || x.state === 'running') return
      mine.abort()
      end(x)
    } catch {} // The next look at the check says how it goes on.
  }
  // The server says that the reviewed files are no longer the ones to deploy.
  function expire(code = 'prepared_changed') {
    clear()
    m.error = { code }
  }

  function cancelUpload() {
    sending?.abort()
    if (m.upload?.id) c.filesRequest('cancel', m.upload.id, free(), {}).catch(() => {})
    file = undefined
    m.upload = null
    form.file = ''
    clear()
  }
  // The form is of no use any more.
  function discard() {
    cancelUpload()
    unwatch()
  }
  // The page is left. A check that runs or is ready stays on the server, with
  // its ZIP, and is found again. The server removes both after 24 hours.
  function close() {
    if (!slot || !stays()) return discard()
    unwatch()
    flight?.abort()
    sending?.abort()
  }
  function send(chosen) {
    if (chosen) {
      cancelUpload()
      file = chosen
      form.file = chosen.name
      m.upload = { id: '', sent: 0, size: chosen.size, state: 'sending', error: '' }
    }
    return m.upload && file && transfer(m.upload)
  }
  async function transfer(u) {
    const mine = sending = new AbortController()
    let since = Date.now()
    Object.assign(u, { state: 'sending', error: '' })
    try {
      await sendZip((...asked) => { since = Date.now(); return c.filesRequest(...asked) }, (upload, signal) => read('files/uploads/' + upload, signal), file, u, mine.signal, sleep)
      u.state = 'done'
    } catch (e) {
      if (mine.signal.aborted) return
      Object.assign(u, { state: 'lost', error: uploadProblem(e, u, Date.now() - since) })
      if (e.name === 'NotReadableError') u.state = 'failed'
    }
  }
  return m
}
// Empty for a lost connection: the page then only says so and offers to go on.
export function uploadProblem(e, u, took) {
  if (e.name === 'NotReadableError') return fileRefusal({ code: 'upload_changed' })
  if (['not_found', 'wrong_sum', 'wrong_size', 'not_ready'].includes(e.code)) {
    // The server has nothing of it that is of use. Continue begins again.
    Object.assign(u, { id: '', sent: 0 })
    return fileRefusal({ code: e.code === 'not_found' ? 'upload_gone' : 'upload_damaged' })
  }
  // The server gives a piece 30 seconds, and closes the connection after that.
  if (took > 25000) return fileRefusal({ code: 'upload_slow' })
  if (!(e instanceof Failure) || !e.code) return ''
  return uploadCodes.includes(e.code) ? fileRefusal(askedError(e)) : 'The upload stopped. Try again.'
}
