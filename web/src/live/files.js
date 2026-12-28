// The files of a site: a ZIP that is sent, commits, and the check that runs on
// the server. The components of Add site, Deploy update and PHP version read it.
import { reactive } from 'vue'
import { Failure, request } from '../api'
import { askedError, checkError, checkResult, checkStep, sendZip, validCheck } from '../files'
import { fileIdentity, fileRefusal, insideProject, repositoryName, writableRows } from '../../dashboard/project.js'
import { sleep } from './updates.js'

const uploadCodes = ['upload_limit', 'too_large', 'disk_full', 'two_factor_required', 'busy']
const unread = 'Could not read this check. It continues on the server. Check the files again.'

// What the check of a new site is asked. A site that exists has its source saved.
export function checkInput(f, upload) {
  const folder = insideProject(f.projectFolder)
  const from = f.source === 'files' ? { source: 'files', uploadId: upload.id }
    : { source: 'git', repository: repositoryName(f.repository), ...(f.branch && { branch: f.branch }) }
  // Without a list the server takes the one that it suggests.
  return { ...from, ...(folder && { projectFolder: folder }), phpVersion: f.version,
    ...((f.customFolders || f.customPreset) && { writableFolders: writableRows(f.folders) }) }
}

// input names what to check. known lists the variables that the site has.
export function preparation(c, form, { id = '', input = checkInput, known = () => [], secret = () => false } = {}) {
  let about = '', check = '', flight, sending, file
  const read = async (path, signal) => {
    try { return await request(path, signal) } catch (e) {
      if (!signal.aborted && e.status === 401) c.lookupFailure(e)
      throw e
    }
  }
  const m = reactive({
    form, busy: false, step: 0, stopped: false, error: null, result: null, upload: null, privateMissing: false,
    locked: '', lockCommand: '', commits: [], checked: '',
    // A changed form needs a new check. The one that goes on is of no use then.
    reset() { if (fileIdentity(form) !== about) clear() },
    check: begin, stop, show, expire, send, cancelUpload, close
  })
  const free = () => new AbortController().signal

  function clear() {
    if (m.busy && check) c.filesRequest('stop', check, free(), {}).catch(() => {})
    flight?.abort()
    about = check = ''
    Object.assign(m, { busy: false, step: 0, stopped: false, error: null, result: null, privateMissing: false })
  }
  function fail(error) {
    m.busy = false
    m.error = error
    m.privateMissing = form.source === 'git' && error.code === 'not_found' && !secret(error.owner)
  }
  async function begin() {
    if (m.busy || m.locked) return
    clear()
    about = fileIdentity(form)
    const mine = flight = new AbortController()
    m.busy = true
    try {
      await follow(await c.filesRequest('check', id, mine.signal, input(form, m.upload)), mine.signal)
    } catch (e) {
      if (!mine.signal.aborted) fail(askedError(e, form))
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
    check = x.id
    m.busy = true
    let misses = 0
    for (let delay = 700; ; delay = Math.min(delay * 1.3, 4000)) {
      m.step = checkStep(x)
      if (x.state !== 'running') return end(x)
      await sleep(delay, signal)
      if (signal.aborted) return
      try {
        const next = await read('files/checks/' + check, signal)
        if (!validCheck(next) || next.id !== check) throw new Failure()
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
    const result = checkResult(x), missing = result.notices.variables_missing
    // The form can already have some of them.
    if (Array.isArray(missing)) Object.defineProperty(result.notices, 'variables_missing', { enumerable: true, get: () => missing.filter((name) => !known().includes(name)) })
    m.result = result
  }
  async function stop() {
    const mine = flight, now = check
    if (!m.busy || !now) return clear()
    try {
      const x = await c.filesRequest('stop', now, free(), {})
      if (flight !== mine || check !== now || !m.busy || !validCheck(x) || x.state === 'running') return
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
  // The form closes. A check that goes on continues on the server.
  function close() {
    check = ''
    cancelUpload()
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
function uploadProblem(e, u, took) {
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
