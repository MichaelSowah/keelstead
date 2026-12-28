// The form that makes a key, run as a component without a page. Its private key
// exists only there, so nothing may drop it while the server can hold the other
// half, and nothing else may get it.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, nextTick, reactive, ssrContextKey } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue()],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.window = new EventTarget()
const { default: screen } = await vite.ssrLoadModule('/dashboard/CiSetup.vue')
const nothing = () => {}
const { createApp } = createRenderer({ insert: nothing, remove: nothing, createElement: () => ({}), createText: () => ({}), createComment: () => ({}), setText: nothing, setElementText: nothing, patchProp: nothing, parentNode: () => null, nextSibling: () => null })
const settled = async () => { for (let i = 0; i < 6; i++) await nextTick() }

const waiting = ({ name, publicKey }) => ({ id: 'id-' + name, name, state: 'waiting', install: "keelstead ci install shop.test --key='" + publicKey + "'" })
function open(t, more = {}) {
  const model = reactive({ keys: [], busy: false, loading: false, error: '', host: '', port: 22, values: [], ...more })
  const x = { model, made: 0, sent: [], events: [], failed: null, leave: null }
  const heard = (name) => (...said) => { x.events.push([name, ...said.filter((v) => typeof v !== 'function')]) }
  const app = createApp({ ...screen, render: () => null, ssrRender: undefined }, {
    model, generate: async () => { x.made++; return { publicKey: 'ssh-ed25519 PUBLIC' + x.made, privateKey: 'PRIVATE' + x.made } },
    onMakeKey(payload, failed) { heard('makeKey')(payload, failed); x.sent.push(payload); x.failed = failed; model.busy = true },
    onAddKey: heard('addKey'), onClose: heard('close'), onDiscard: heard('discard'), onStop: heard('stop'), onAllow: heard('allow'), onSetAddress: heard('setAddress'), onSetRunCommands: heard('setRunCommands'),
    onGuard: (guard) => { x.leave = guard }
  })
  const form = x.form = app.provide(ssrContextKey, {}).mount({}).$.setupState
  x.press = async (name) => { if (name) form.name = name; await form.create(); await settled() }
  // What the page does with an answer: the list first, then the callback.
  x.answers = async (answer, keys, error = '') => { Object.assign(model, { busy: false, error, ...(keys && { keys }) }); if (answer !== true) x.failed(answer); await settled() }
  x.close = () => app.unmount()
  t.after(() => { try { x.close() } catch { /* closed already */ } })
  return x
}

test('the private key is shown when the server has the other half, and is in no event', async (t) => {
  const x = open(t)
  await x.press('github')
  assert.deepEqual(x.sent, [{ name: 'github', publicKey: 'ssh-ed25519 PUBLIC1' }])
  assert.equal(x.form.privateKey, '')
  await x.answers(true, [waiting(x.sent[0])])
  assert.deepEqual([x.form.privateKey, x.form.current, x.form.name, x.form.submitting], ['PRIVATE1', 'id-github', '', false])
  x.form.close()
  x.form.hide()
  assert(x.events.length > 1)
  assert(!JSON.stringify(x.events).includes('PRIVATE'), JSON.stringify(x.events))
})
test('a row with the same name or the same key alone is not this key', async (t) => {
  const x = open(t)
  await x.press('github')
  await x.answers(true, [waiting({ name: 'github', publicKey: 'ssh-ed25519 OTHER' }), waiting({ name: 'other', publicKey: 'ssh-ed25519 PUBLIC1' })])
  assert.equal(x.form.privateKey, '')
})
test('after an unknown answer Make key sends the same key again', async (t) => {
  const x = open(t)
  await x.press('github')
  await x.answers('unknown', undefined, 'Could not confirm the new key.')
  assert.deepEqual([x.form.submitting, x.form.failedName, x.form.privateKey], [false, 'Could not confirm the new key.', ''])
  // Nothing on the way, and still something to lose.
  assert.equal(x.leave(() => {}), true)
  x.form.stay()
  await x.press()
  assert.equal(x.made, 1)
  assert.deepEqual(x.sent[1], x.sent[0])
  // A refusal that says nothing about this key does not decide it.
  await x.answers(false, undefined, 'Start the site first.')
  assert.equal(x.leave(() => {}), true)
  x.form.stay()
  await x.press()
  assert.deepEqual([x.made, x.sent.length], [1, 3])
  await x.answers(true, [waiting(x.sent[0])])
  assert.equal(x.form.privateKey, 'PRIVATE1')
})
test('after an unknown answer a later read that has the key goes on by itself', async (t) => {
  const x = open(t)
  await x.press('github')
  await x.answers('unknown', undefined, 'Could not confirm the new key.')
  x.model.keys = [waiting(x.sent[0])]
  await settled()
  assert.deepEqual([x.form.privateKey, x.form.current, x.form.failedName], ['PRIVATE1', 'id-github', ''])
})
test('a key that was refused, or that only somebody else can have, is made new', async (t) => {
  for (const answers of [[false], ['unknown', 'known']]) {
    const x = open(t)
    await x.press('github')
    for (const [i, answer] of answers.entries()) {
      if (i) await x.press()
      await x.answers(answer, undefined, 'No.')
    }
    assert.equal(x.leave(() => {}), false)
    await x.press()
    assert.equal(x.made, 2)
    assert.equal(x.sent.at(-1).publicKey, 'ssh-ed25519 PUBLIC2')
  }
})
test('the error of another read does not refuse the key', async (t) => {
  const x = open(t)
  await x.press('github')
  x.model.error = 'Could not read the CI settings. Refresh to try again.'
  await settled()
  assert.equal(x.form.submitting, true)
  await x.answers(true, [waiting(x.sent[0])], 'Could not read the CI settings. Refresh to try again.')
  assert.equal(x.form.privateKey, 'PRIVATE1')
})
test('leaving asks while the request is on its way, also when the browser closes', async (t) => {
  const x = open(t)
  const closing = () => { const e = new Event('beforeunload', { cancelable: true }); window.dispatchEvent(e); return e.defaultPrevented }
  assert.equal(closing(), false)
  await x.press('github')
  assert.equal(closing(), true)
  let gone = 0
  assert.equal(x.leave(() => gone++), true)
  assert.deepEqual([gone, x.form.asking], [0, 'Leave page'])
  x.form.hide()
  assert.equal(gone, 1)
})
test('a page that is gone keeps no private key', async (t) => {
  const shown = open(t)
  await shown.press('github')
  await shown.answers(true, [waiting(shown.sent[0])])
  assert.equal(shown.form.privateKey, 'PRIVATE1')
  shown.close()
  assert.equal(shown.form.privateKey, '')
  const sent = open(t)
  await sent.press('github')
  sent.close()
  assert.equal(sent.form.submission, null)
  // Its answer finds nobody.
  sent.failed('unknown')
  assert.equal(sent.form.submission, null)
})
test('the name of a key has at most 32 characters, and says so', async (t) => {
  const x = open(t)
  await x.press('a'.repeat(33))
  assert.match(x.form.nameProblem, /32 characters/)
  assert.equal(x.sent.length, 0)
  await x.press('a'.repeat(32))
  assert.equal(x.form.nameProblem, '')
  assert.equal(x.sent.length, 1)
})
