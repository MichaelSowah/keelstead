// What the server finds behind an upstream address. The form asks while
// somebody types, so a request waits until that stops, and an answer for an
// older text is never shown. A check approves nothing.
import { reactive } from 'vue'
import { upstreamMessages } from '../appMessages'
import { upstreamError } from '../../dashboard/serving.js'
import { errors } from './refusals.js'

const unread = 'The server could not check this address. Try again in a moment.'

const text = (s) => typeof s === 'string'
export const validTarget = (x) => !!x && [x.upstream, x.address, x.healthPath].every(text) && [x.keepHost, x.follow, x.local, x.private, x.canFollow].every((v) => typeof v === 'boolean')
// The words of the screens for an answer of the server.
export const targetView = (x) => ({
  address: x.address, host: text(x.host) ? x.host : '', local: x.local, private: x.private, canFollow: x.canFollow,
  ...(x.code === 'upstream_status' ? { status: x.status, path: x.path } : x.code && { code: x.code, error: upstreamMessages[x.code] || unread })
})
export const upstreamRefusal = (e) => e.code === 'invalid' && e.field === 'healthPath' ? 'Check the health path. Use only letters, digits and . _ ~ / -'
  : e.code === 'upstream_address' && e.field === 'address' ? 'DNS does not give this address for this name.'
  : e.code === 'dns_unavailable' ? 'DNS did not answer. Try again in a moment.' : e.code === 'unavailable' ? unread : upstreamMessages[e.code] || errors[e.code] || (e.status === 429 && e.delay ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message)

export function upstreamCheck(c, wait = 600) {
  let wanted = '', timer, flight
  const state = reactive({ key: '', result: null })
  // About is the domain or the site, and the choice for the name that is sent.
  function check(upstream, healthPath, about = {}) {
    upstream = upstream.trim()
    const wrong = upstreamError(upstream)
    const key = wrong ? '' : JSON.stringify([upstream, healthPath, about])
    if (key !== wanted) {
      stop()
      wanted = key
      if (key) timer = setTimeout(() => look(key, { upstream, ...(healthPath && { healthPath }), ...about }), wait)
    }
    return wrong ? { error: wrong } : state.key === key ? state.result : { checking: true }
  }
  async function look(key, body) {
    const mine = flight = new AbortController()
    let result
    try {
      const x = await c.applicationRequest('upstream/check', '', mine.signal, body)
      result = validTarget(x) ? targetView(x) : { error: unread }
    } catch (e) {
      result = { error: upstreamRefusal(e) }
      // The limit is for all forms together. This one asks again by itself.
      if (e.status === 429 && e.delay && !mine.signal.aborted) timer = setTimeout(() => look(key, body), e.delay * 1000)
    }
    if (!mine.signal.aborted && wanted === key) Object.assign(state, { key, result })
  }
  function stop() {
    clearTimeout(timer)
    flight?.abort()
    wanted = ''
  }
  return { check, stop, again() { const key = state.key; state.key = ''; if (wanted === key) wanted = '' } }
}
