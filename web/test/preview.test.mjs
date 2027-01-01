import test from 'node:test'
import assert from 'node:assert/strict'
import { openLogin, openPreview, openSite, previewName, privateName, reserveAddress, setPublicPreviews } from '../src/preview.ts'
import { Failure } from '../src/api.ts'

const id = '11111111-1111-4111-8111-111111111111'
const name = 'site-3f9a1c20.localhost'
const own = 'https://' + name + ':9443'
const challenge = 'a'.repeat(43)
const a = { id, name }
// A dashboard window, a new tab, and everything done to them in order.
function lab(reply = { address: name }) {
  const did = []
  const listeners = new Set()
  const tab = { closed: false, postMessage: (...x) => did.push(x) }
  const page = {
    open: (...x) => (did.push(['open', ...x]), tab),
    addEventListener: (type, f) => type === 'message' && listeners.add(f),
    removeEventListener: (type, f) => listeners.delete(f)
  }
  const say = (data, from = {}) => { for (const f of [...listeners]) f({ source: tab, origin: own, data, ...from }) }
  const send = async (...x) => { did.push(['send', x[0], x[1], x[3]]); if (reply instanceof Failure) throw reply; return reply }
  return { did, tab, page, say, send, listeners }
}
const soon = () => new Promise((r) => setTimeout(r, 5))

test('only a temporary address counts as private', () => {
  assert(privateName(name))
  for (const x of ['shop.test', name + ':9443', 'site-3f9a1c2.localhost', 'xsite-3f9a1c20.localhost', 'SITE-3f9a1c20.localhost', '', undefined]) assert(!privateName(x), x)
})

test('a copy opens at a name of its own', async () => {
  const copy = 'copy-' + id + '.localhost'
  assert.equal(previewName({ id, name: 'stage.test', staging: true }), copy)
  assert.equal(previewName({ id, name: 'copy.test', privateRecovery: true }), copy)
  assert.equal(previewName({ ...a, privatePreview: true }), name)
  assert.equal(previewName({ ...a, privatePreview: true, privateRecovery: true }), name)
  assert.equal(previewName({ id, name: 'shop.test' }), '')
  assert.equal(previewName({ id: 'x', name: 'stage.test', staging: true }), '')
  assert(!privateName(copy), 'a new site gets no such address')
  const x = lab({ address: copy })
  const done = openPreview(x.send, { id, name: copy }, x.page)
  x.say({ challenge }, { origin: 'https://' + copy + ':9443' })
  assert.equal(await done, '')
  assert.deepEqual(x.did.at(-1), ['open', 'https://' + copy + ':9443'])
})

test('each site opens where it answers', async () => {
  for (const [site, url] of [[{ id, name: 'shop.example.com' }, 'https://shop.example.com'], [{ id, name: 'shop.test' }, 'https://shop.test:8443']]) {
    const x = lab()
    assert.equal(await openSite(x.send, site, x.page), '')
    assert.deepEqual(x.did, [['open', url, '_blank', 'noopener,noreferrer']])
  }
  const admin = lab()
  assert.equal(await openSite(admin.send, { id, name: 'shop.example.com' }, admin.page, true), '')
  assert.deepEqual(admin.did, [['open', 'https://shop.example.com/wp-admin/', '_blank', 'noopener,noreferrer']])
  const x = lab()
  x.tab.closed = true
  openSite(x.send, { id, name: 'stage.test', staging: true }, x.page)
  assert.deepEqual(x.did, [['open', 'https://copy-' + id + '.localhost:9443/.well-known/keelstead-preview', '_blank']])
})

test('the page approves the browser it opened, and nothing it can hand on', async () => {
  const x = lab()
  const done = openPreview(x.send, a, x.page)
  // The tab opens during the click, or the browser would block it.
  assert.deepEqual(x.did, [['open', own + '/.well-known/keelstead-preview', '_blank']])
  x.say({ challenge })
  assert.equal(await done, '')
  assert.deepEqual(x.did.slice(1), [['send', 'open', id, { challenge }], ['open', own]])
  assert.equal(x.listeners.size, 0)
})

test('wp-admin of a private site opens the same way', async () => {
  const x = lab()
  const done = openPreview(x.send, a, x.page, 5, true)
  x.say({ challenge })
  assert.equal(await done, '')
  assert.deepEqual(x.did.at(-1), ['open wp-admin', own])
})

test('one login to WordPress, for the browser that showed its digest', async () => {
  const pass = '-_aB'.repeat(10) + 'xyz' // As long as the agent makes them.
  const x = lab({ pass })
  const done = openLogin(x.send, { id, name: 'shop.test' }, '', x.page, 5)
  assert.deepEqual(x.did, [['open', 'https://shop.test:8443/wp-login.php?keelstead=login', '_blank']])
  x.say({ challenge }, { origin: 'https://other.test' })
  await soon()
  assert.equal(x.did.length, 1)
  x.say({ challenge }, { origin: 'https://shop.test:8443' })
  assert.equal(await done, '')
  assert.deepEqual(x.did.slice(1), [['send', 'wordpress/login', id, { challenge }], [pass, 'https://shop.test:8443']])

  // A private address first lets this browser in. Its pass needs no digest.
  const own = 'https://copy-' + id + '.localhost:9443'
  const y = lab()
  y.send = async (action, _, __, more) => { y.did.push(['send', action, more]); return action === 'open' ? { address: 'copy-' + id + '.localhost' } : { pass } }
  const copy = openLogin(y.send, { id, name: 'stage.test', staging: true }, 'kofi', y.page, 5)
  y.say({ challenge }, { origin: own })
  assert.equal(await copy, '')
  assert.deepEqual(y.did, [['open', own + '/.well-known/keelstead-preview', '_blank'], ['send', 'open', { challenge }], ['send', 'wordpress/login', { user: 'kofi' }], ['login ' + pass, own]])

  // An answer that is no pass, or a refusal, closes the tab.
  for (const reply of [{ pass: 'x' }, { address: name }, new Failure(409, 'site_stopped')]) {
    const z = lab(reply)
    const failed = openLogin(z.send, { id, name: 'shop.test' }, 'ama', z.page, 5)
    z.say({ challenge }, { origin: 'https://shop.test:8443' })
    assert.match(await failed, reply instanceof Failure ? /stopped/ : /Could not log in to WordPress/)
    assert.deepEqual(z.did.at(-1), ['close', 'https://shop.test:8443'])
  }
})

test('only that tab, at that address, is heard, and only once', async () => {
  const x = lab()
  const done = openPreview(x.send, a, x.page)
  x.say({ challenge: 'b'.repeat(43) }, { source: {} })
  x.say({ challenge: 'c'.repeat(43) }, { origin: 'https://site-00000000.localhost:9443' })
  await soon()
  assert.equal(x.did.length, 1)
  x.say({ challenge })
  x.say({ challenge: 'd'.repeat(43) })
  assert.equal(await done, '')
  assert.deepEqual(x.did.filter((y) => y[0] === 'send'), [['send', 'open', id, { challenge }]])
})

test('a wrong answer opens nothing', async () => {
  for (const wrong of [undefined, null, 'a', {}, { challenge: 1 }, { challenge: 'a' }, { challenge: challenge + 'a' }, { challenge: challenge.slice(1) + '+' }]) {
    const x = lab()
    const done = openPreview(x.send, a, x.page)
    x.say(wrong)
    assert.match(await done, /Could not open/)
    assert.deepEqual(x.did.slice(1), [['close', own]])
  }
  for (const wrong of [undefined, {}, { address: 'site-00000000.localhost' }, { address: name + ':9443' }]) {
    const x = lab(wrong ?? null)
    const done = openPreview(x.send, a, x.page)
    x.say({ challenge })
    assert.match(await done, /Could not open/)
    assert.deepEqual(x.did.at(-1), ['close', own])
  }
  const x = lab()
  assert.match(await openPreview(x.send, { id, name: 'shop.test' }, x.page), /Could not open/)
  assert.deepEqual(x.did, [])
})

// Chromium and WebKit do not let this page close a tab that has let go of it.
test('a refusal has the empty tab close itself, and says why', async () => {
  for (const [failure, words] of [[new Failure(409, 'site_stopped'), /stopped/], [new Failure(409, 'deployment_required'), /not ready/], [new Failure(503, 'unavailable'), /Could not open/], [new Failure(0), /Could not open/]]) {
    const x = lab(failure)
    const done = openPreview(x.send, a, x.page)
    x.say({ challenge })
    assert.match(await done, words)
    assert.deepEqual(x.did.at(-1), ['close', own])
  }
  const x = lab()
  x.page.open = () => null
  assert.match(await openPreview(x.send, a, x.page), /blocked/)
  assert.equal(x.listeners.size, 0)
})

test('a tab the operator closes is no failure', async () => {
  const x = lab()
  const done = openPreview(x.send, a, x.page, 5)
  x.tab.closed = true
  assert.equal(await done, '')
  assert.equal(x.did.length, 1)
  assert.equal(x.listeners.size, 0)
})

test('the server names the temporary address', async () => {
  const signal = new AbortController().signal
  assert.equal(await reserveAddress(async (...x) => { assert.deepEqual(x, ['address', '', signal, {}]); return { address: name } }, signal), name + ':9443')
  for (const wrong of [undefined, {}, { address: 'shop.test' }, { address: name + ':9443' }])
    await assert.rejects(reserveAddress(async () => wrong, signal))
})

test('at the public address private sites open below it, or say why not', async (t) => {
  globalThis.location = { hostname: 'panel.example.com' }
  t.after(() => { setPublicPreviews(undefined); delete globalThis.location })
  setPublicPreviews(true)
  const own = 'https://site-3f9a1c20.panel.example.com'
  const x = lab({ address: 'site-3f9a1c20.panel.example.com' })
  const done = openPreview(x.send, a, x.page)
  x.say({ challenge }, { origin: own })
  assert.equal(await done, '')
  assert.deepEqual(x.did, [['open', own + '/.well-known/keelstead-preview', '_blank'], ['send', 'open', id, { challenge }], ['open', own]])
  for (const [code, text] of [['preview_tunnel', /\*\.panel\.example\.com/], ['preview_tunnel_wordpress', /WordPress/]]) {
    const y = lab(new Failure(409, code))
    const refused = openPreview(y.send, a, y.page)
    y.say({ challenge }, { origin: own })
    assert.match(await refused, text)
    assert.deepEqual(y.did.at(-1), ['close', own])
  }
  setPublicPreviews(false)
  const z = lab()
  assert.match(await openSite(z.send, { ...a, privatePreview: true }, z.page), /only through the tunnel until \*\.panel\.example\.com/)
  assert.deepEqual(z.did, [], 'no tab for a name that leads nowhere')
  setPublicPreviews(undefined)
  const back = lab()
  back.tab.closed = true
  openPreview(back.send, a, back.page)
  assert.deepEqual(back.did[0], ['open', 'https://' + name + ':9443/.well-known/keelstead-preview', '_blank'])
})
