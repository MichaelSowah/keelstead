// Two-factor login and registry logins, run as the console runs them. Only the
// API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { computed, nextTick, reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { siteAccess } = await vite.ssrLoadModule('/src/live/access.js')
const { imageLookup } = await vite.ssrLoadModule('/src/live/image.js')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

const [login, server, draft, job] = [1, 2, 3, 4].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const row = { id: login, registry: 'ghcr.io', username: 'robot', createdAt: '2026-12-27T10:00:00Z', changedAt: '2026-12-27T10:00:00Z', lastCheck: 'ok', sites: ['shop.test'] }
const until = async (check, what) => {
  for (let i = 0; i < 300; i++) {
    if (check()) return
    await new Promise((done) => setTimeout(done, 10))
  }
  assert.fail(what)
}
function openConsole(t, on = false) {
  const api = { sent: [], rows: [], result: ['succeeded', 'complete'], refuse: {}, lose: 0, keys: [] }
  globalThis.fetch = async (url) => {
    const path = url.replace('/api/v1/', '')
    const body = path === 'server/credentials' ? { items: api.rows } : { id: job, operation: api.operation, state: api.result[0], resultCode: api.result[1],
      waitCode: 'none', environmentId: '', siteActive: false, domain: '', revision: 0, scope: 'server' }
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  }
  const s = reactive({ login: false, area: 'server', page: 'Settings', tab: '' })
  const now = ref(Date.now()), retry = ref(0)
  const c = {
    twoFactor: ref(on), warning: ref(), refused: ref(''), refusedField: ref(''), firstAccount: ref(false), emailLogin: ref(false), serverTime: ref(''), notice: ref(''), now, cooldown: computed(() => retry.value), retry,
    lookupFailure() {},
    async twoFactorRequest(step, signal, body) {
      api.sent.push([step, JSON.stringify(body)])
      if (api.refuse[step]) throw api.refuse[step]
      if (step === 'enroll') return { key: 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ', address: 'otpauth://totp/Keelstead:vps?secret=X', serverTime: '2026-12-27T10:00:00Z' }
      c.twoFactor.value = step === 'confirm'
    },
    async readTwoFactor() { return c.twoFactor.value = api.reallyOn },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action + (key ? '' : '/preview'), JSON.stringify(body), id])
      if (action === 'images/lookup') { if (api.refuse.image) throw api.refuse.image; return { digest: 'sha256:' + 'a'.repeat(64), repository: 'ghcr.io/acme/app', platform: 'linux/amd64', credential: row } }
      if (api.refuse[action]) throw api.refuse[action]
      if (action === 'reauth') return
      if (!key) return { action, domain: 'SERVER', serverId: server, revision: 0, publish: false, planDigest: 'd'.repeat(64),
        ...(action === 'credential-remove' ? { requires: [] } : { requires: c.twoFactor.value ? ['password', 'code'] : ['password'], draftId: draft }) }
      api.operation = action
      api.keys.push(key)
      if (api.lose-- > 0) throw new Failure()
      return { jobId: job }
    }
  }
  s.setup = { image: imageLookup(c) }
  const commands = []
  const tools = siteAccess({ s, c, changePassword: () => commands.push('cli') })
  t.after(async () => { s.login = true; await nextTick() })
  return { s, c, api, commands, tools, a: s.access }
}
const form = { registry: 'ghcr.io', owner: 'acme', username: 'robot', token: 'secret-token', password: 'long password', code: '123456' }

test('turning it on shows the key once and forgets it', async (t) => {
  const { a, c, api, s } = openConsole(t)
  a.open('enable')
  await a.submit('enable', { password: 'long password' })
  assert.deepEqual([a.dialog.kind, a.dialog.serverTime.slice(0, 5), a.dialog.key.length], ['verify', '10:00', 32])
  api.refuse.confirm = new Failure(409, 'code_wrong')
  await a.submit('verify', { code: '000000' })
  assert.match(a.dialog.error, /not correct/)
  assert(a.dialog.key)
  api.refuse.confirm = undefined
  await a.submit('verify', { code: '123456' })
  assert.match(a.dialog.done, /is on/)
  assert(a.enabled && !a.dialog.key && !a.dialog.otpauth && c.twoFactor.value)
  a.open('enable')
  await a.submit('enable', { password: 'x' })
  const shown = a.dialog
  s.login = true
  await nextTick()
  assert.equal(a.dialog, null)
  assert(!shown.key && !shown.otpauth)
})

test('a lost answer is settled by asking, never by guessing', async (t) => {
  const { a, api } = openConsole(t)
  a.open('enable')
  await a.submit('enable', { password: 'x' })
  api.refuse.confirm = new Failure()
  api.reallyOn = false
  await a.submit('verify', { code: '123456' })
  assert.match(a.dialog.error, /did not reach/)
  api.reallyOn = true
  await a.submit('verify', { code: '123456' })
  assert.match(a.dialog.done, /is on/)
})

test('every refusal of the off switch has words', async (t) => {
  const { a, api, c } = openConsole(t, true)
  a.open('disable')
  for (const [e, want] of [[new Failure(403, 'reauth_denied', 2), 'login'], [new Failure(409, 'code_used', 20), 'code_used'],
    [new Failure(409, 'clock_wrong', 0, '', '', { serverTime: '2026-12-27T10:00:00Z' }), 'clock_wrong']]) {
    api.refuse.off = e
    await a.submit('disable', { password: 'x', code: '123456' })
    assert.equal(a.dialog.error, want)
  }
  api.refuse.off = new Failure(429, 'code_throttled', 900)
  await a.submit('disable', { password: 'x', code: '123456' })
  assert.match(a.dialog.error, /operator reset.*two-factor --remove.*15 minutes/)
  api.refuse.off = new Failure(409, 'code_used', 20)
  await a.submit('disable', { password: 'x', code: '123456' })
  assert.equal(a.dialog.seconds, 20)
  c.now.value = Date.now() + 21000
  await nextTick()
  assert.equal(a.dialog.error, '')
})

test('a credential is reviewed, confirmed and sent once, and its token travels once', async (t) => {
  const { a, api } = openConsole(t, true)
  a.open('add', { registry: 'ghcr.io', owner: 'acme' })
  api.rows = [row]
  await Promise.all([a.submit('add', form), a.submit('add', form)])
  assert.equal(a.dialog.done, 'Credential saved.')
  assert.deepEqual(api.sent.map(([path]) => path), ['credential-add/preview', 'reauth', 'credential-add'])
  assert.deepEqual(api.sent.map(([, body]) => body.includes('secret-token')), [true, false, false])
  assert.deepEqual(JSON.parse(api.sent[1][1]), { environmentId: server, operation: 'credential-add', planDigest: 'd'.repeat(64), password: 'long password', code: '123456' })
  assert.deepEqual(JSON.parse(api.sent[2][1]), { registry: 'ghcr.io', owner: 'acme', username: 'robot', draftId: draft, expectedRevision: 0, planDigest: 'd'.repeat(64) })
  await until(() => a.rows.length === 1, 'the list was not read again')
  assert.equal(a.rows[0].owner, '')
})

test('a lost answer repeats the same request with the same key', async (t) => {
  const { a, api } = openConsole(t, true)
  api.lose = 1
  a.open('add')
  await a.submit('add', form)
  assert.equal(a.dialog.done, 'Credential saved.')
  assert.equal(api.keys.length, 2)
  assert.equal(api.keys[0], api.keys[1])
  assert.equal(api.sent.filter(([path]) => path === 'reauth').length, 1)
})

test('what the registry refuses is shown where the token was typed', async (t) => {
  const { a, api } = openConsole(t, true)
  a.open('add')
  api.result = ['failed', 'credential_refused']
  await a.submit('add', form)
  assert.equal(a.dialog.error, 'credential_refused')
  api.result = ['failed', 'registry_unreachable']
  await a.submit('add', form)
  assert.match(a.dialog.error, /could not be reached/)
  api.refuse['credential-add'] = new Failure(400, 'invalid', 0, '', 'username')
  await a.submit('add', form)
  assert.match(a.dialog.error, /user name/)
  api.refuse['credential-add'] = new Failure(409, 'upgrade_required', 0, '', '', { command: 'keelstead inventory upgrade --to=31' })
  await a.submit('add', form)
  assert.deepEqual([a.dialog.error, a.dialog.command], ['upgrade_required', 'keelstead inventory upgrade --to=31'])
})

test('without two-factor login a credential is saved with the password alone', async (t) => {
  const { a, api, c } = openConsole(t)
  a.open('add')
  assert.equal(a.dialog.error, '')
  const { code: _, ...typed } = form
  await a.submit('add', typed)
  assert.equal(a.dialog.done, 'Credential saved.')
  assert(api.sent.every(([, body]) => !('code' in JSON.parse(body))))
  api.sent = []
  // Another window turned it on. The form then asks for the code.
  a.open('add')
  api.reallyOn = true
  api.refuse.reauth = new Failure(403, 'code_required')
  await a.submit('add', typed)
  assert.match(a.dialog.error, /code from your authenticator/)
  await until(() => a.enabled, 'the code field')
  c.twoFactor.value = false
  api.refuse = {}
  api.sent = []
  a.open('remove', { ...row, owner: '' })
  await a.submit('remove', { id: login })
  assert.equal(a.dialog.done, 'Credential removed.')
  assert.deepEqual(api.sent.map(([path]) => path), ['credential-remove/preview', 'credential-remove'])
})

test('a private image names the step that opens it, and is looked up again after it', async (t) => {
  const { a, api, s } = openConsole(t, true)
  api.refuse.image = new Failure(409, 'image_private', 0, '', '', { registry: 'ghcr.io' })
  s.setup.image.type('ghcr.io/acme/app:1')
  assert.equal(a.image('ghcr.io/acme/app:1'), null)
  await until(() => a.image('ghcr.io/acme/app:1'), 'no answer')
  assert.deepEqual({ ...a.image(' ghcr.io/acme/app:1 '), row: 0 }, { status: 'image_private', registry: 'ghcr.io', owner: 'acme', row: 0 })
  assert.equal(a.image('ghcr.io/acme/other:1'), null)
  a.open('add', a.image('ghcr.io/acme/app:1').row)
  api.refuse.image = undefined
  await a.submit('add', form)
  await until(() => a.image('ghcr.io/acme/app:1')?.status === 'ok', 'the image was not looked up again')
})

test('the sign-in form tells a used code from a wrong one', (t) => {
  const { a, c, tools } = openConsole(t, true)
  c.notice.value = 'Sign-in failed. Check your password.'
  c.refused.value = 'login'
  assert.equal(tools.signInProblem(), 'login')
  c.twoFactor.value = false
  assert.equal(tools.signInProblem(), 'Sign-in failed. Check your password.')
  c.refused.value = 'code_used'
  c.retry.value = 12
  assert.deepEqual([tools.signInProblem(), a.retryAfter], ['code_used', 12])
  c.refused.value = 'code_throttled'
  assert.match(tools.signInProblem(), /operator reset on the server first.*Try again in 12 s/)
  assert.equal(a.retryAfter, 0)
})

test('a dismissed warning comes back only for new wrong codes', (t) => {
  const { a, c, commands } = openConsole(t, true)
  c.warning.value = { code: 'wrong_codes', count: 1, lastAt: '2026-12-27T10:00:00Z' }
  assert(a.warning)
  a.warning = false
  c.warning.value = { ...c.warning.value }
  assert(!a.warning)
  c.warning.value = { ...c.warning.value, lastAt: '2026-12-27T11:00:00Z' }
  assert(a.warning)
  a.open('password')
  assert.deepEqual([commands, a.dialog], [['cli'], null])
})

test('a refused login opens its whole row, and a closed window stays closed', async (t) => {
  const { a, api } = openConsole(t, true)
  api.rows = [row]
  a.open('replace', { id: login, registry: 'ghcr.io', owner: '' })
  await until(() => a.dialog, 'no dialog')
  assert.equal(a.dialog.row.username, 'robot')
  a.close()
  a.rows = []
  a.open('replace', { id: login, registry: 'ghcr.io', owner: '' })
  a.close()
  await until(() => a.rows.length, 'the list was not read')
  await new Promise((done) => setTimeout(done, 20))
  assert.equal(a.dialog, null)
})

test('what the image line already says is not said twice', async (t) => {
  const { a, api, s } = openConsole(t, true)
  api.refuse.image = new Failure(409, 'credential_refused', 0, '', '', { credential: row })
  s.setup.image.type('ghcr.io/acme/app:1')
  await until(() => a.image('ghcr.io/acme/app:1'), 'no answer')
  assert.deepEqual([s.setup.image.text, s.setup.image.problem], ['', true])
})
