// What a typed image means in its registry right now. The digest shown is the
// one that is deployed, even if the tag moves later.
import { reactive } from 'vue'
import { Failure, registryUse } from '../api'
import { imageProblem, registryOf } from '../setup'

const image = /^[\w./:-]+(:[\w.-]+|@sha256:[a-f0-9]{64})$/
// A refusal that a registry login can settle.
export function refusedAccess(e, text) {
  if (!['image_private', 'credential_refused'].includes(e.code)) return null
  const at = registryOf(text), used = e.details?.credential
  const registry = used?.registry || e.details?.registry || at.registry, owner = used?.owner ?? at.owner
  return { status: e.code, registry, owner, row: used || { registry, owner } }
}
// What the image says about itself, for the form of a Docker site. Undefined
// until there is an answer that a site can be made with.
export function describeImage(image, text) {
  text = (text || '').trim()
  if (!text || image.about !== text) return
  if (image.found) return { platform: image.found.platform, port: image.found.port, ...(image.found.ports && { ports: image.found.ports }), folders: image.found.folders || [], startCommand: image.found.startCommand || '', administrator: !!image.found.administrator }
  if (!image.problem) return image.waiting ? { checking: true } : undefined
  // It is read again when the image is used.
  return image.unread ? { unread: true, platform: '', folders: [], startCommand: '', administrator: false } : undefined
}
export function imageLookup(c) {
  let typed = '', timer, flight
  // About is the text that access belongs to: null for a public image, or how
  // the saved login for it did.
  const state = reactive({ text: '', problem: false, found: null, about: '', access: null,
    // The registry was not reached, so nothing is known about the image yet.
    unread: false, waiting: false, type, resolve, again })
  function again() {
    const text = typed
    typed = ''
    type(text)
  }
  // Wait until typing stops. A result for an older text is never shown.
  function type(text) {
    text = (text || '').trim()
    if (text === typed) return
    typed = text
    clearTimeout(timer)
    flight?.abort()
    Object.assign(state, { text: '', problem: false, found: null, about: text, access: null, unread: false, waiting: image.test(text) })
    if (!image.test(text)) return
    timer = setTimeout(() => look(text, new AbortController()).catch(() => {}), 600)
  }
  async function look(text, control) {
    flight = control
    state.text = 'Checking the image…'
    try {
      const x = await c.applicationRequest('images/lookup', '', control.signal, { image: text })
      control.signal.throwIfAborted()
      if (!/^sha256:[a-f0-9]{64}$/.test(x?.digest) || typeof x.repository !== 'string' || typeof x.platform !== 'string') throw new Failure()
      const used = registryUse(x.credential)
      Object.assign(state, { about: text, access: used ? { status: 'ok', registry: used.registry, owner: used.owner, row: used } : null, problem: false, unread: false, waiting: false, found: x, text: (x.platform || 'Found') + ' · ' + x.digest.slice(0, 19) + '…' })
      return x
    } catch (e) {
      // Next to the image, the login says this itself.
      const said = e.code === 'credential_refused'
      if (!control.signal.aborted && typed === text) Object.assign(state, { about: text, access: refusedAccess(e, text), problem: true, waiting: false, unread: !said && !imageProblem(e.code), text: said ? '' : imageProblem(e.code) || 'Could not check this image. It is checked again when you continue.' })
      throw e
    }
  }
  async function resolve(text, signal) {
    text = text.trim()
    if (state.found && text === typed) return state.found
    typed = text
    clearTimeout(timer)
    flight?.abort()
    state.found = null
    const control = new AbortController()
    signal.addEventListener('abort', () => control.abort(), { once: true })
    return look(text, control)
  }
  return state
}
