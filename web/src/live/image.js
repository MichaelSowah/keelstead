// What a typed image means in its registry right now. The digest shown is the
// one that is deployed, even if the tag moves later.
import { reactive } from 'vue'
import { Failure } from '../api'
import { imageProblem } from '../setup'

const image = /^[\w./:-]+(:[\w.-]+|@sha256:[a-f0-9]{64})$/
export function imageLookup(c) {
  let typed = '', timer, flight
  const state = reactive({ text: '', problem: false, found: null, type, resolve })
  // Wait until typing stops. A result for an older text is never shown.
  function type(text) {
    text = (text || '').trim()
    if (text === typed) return
    typed = text
    clearTimeout(timer)
    flight?.abort()
    Object.assign(state, { text: '', problem: false, found: null })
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
      Object.assign(state, { problem: false, found: x, text: (x.platform || 'Found') + ' · ' + x.digest.slice(0, 19) + '…' })
      return x
    } catch (e) {
      if (!control.signal.aborted && typed === text) Object.assign(state, { problem: true, text: imageProblem(e.code) || 'Could not check this image. It is checked again when you continue.' })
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
