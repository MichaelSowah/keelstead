// The firewall and the restart of services on a live server. Only the API is a
// stand-in, and time runs faster.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { reactive, ref } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { firewallView, serverTools } = await vite.ssrLoadModule('/src/live/firewall.js')
const { Failure, validAudit, validServices } = await vite.ssrLoadModule('/src/api.ts')
const { auditAction } = await vite.ssrLoadModule('/src/presentation.ts')
const { restartable } = await vite.ssrLoadModule('/dashboard/server.js')

const rule = (more) => ({ id: 'a1', name: 'SSH', port: '22', protocol: 'TCP', family: 'Both', source: '', action: 'Allow', ...more })
const state = (more) => ({ enabled: false, ssh: [22], listeners: [], rules: [], ...more })
const pause = (ms = 5) => new Promise((done) => setTimeout(done, ms))
async function until(check) {
  for (let i = 0; i < 400; i++) { if (check()) return; await pause() }
  assert.fail('never: ' + check)
}
const times = { poll: 4, slow: 8, tick: 4, back: 300, restart: 300, again: 0 }

async function open(t, more) {
  const x = { state: state(more), sent: [], answer: null, list: { services: [] }, locked: 0, reads: 0 }
  const s = reactive({ login: false, area: 'sites', page: 'Sites', tab: '', sid: 0 })
  const c = {
    services: ref(null), idle: () => false, lookupFailure() { x.locked++ },
    async toolRequest(path, signal, body) {
      if (body) {
        x.sent.push([path, structuredClone(body)])
        const answer = x.answer?.(path, body)
        if (answer instanceof Error || answer instanceof Failure) throw answer
        return structuredClone(answer || x.state)
      }
      x.reads++
      if (x.state instanceof Failure) throw x.state
      return structuredClone(x.state)
    }
  }
  const m = serverTools({ s, c, t: times, read: async () => { if (x.list instanceof Failure) throw x.list; return structuredClone(x.list) } })
  t.after(() => { s.login = true })
  await until(() => !m.loading)
  return { x, s, c, m }
}
const proof = { password: 'long password', code: '123 456' }

test('the page has all rules, and which ones are from the terminal', async (t) => {
  const { m, s } = await open(t, { enabled: true, ssh: [22, 2022], transfer: 2222, listeners: [{ name: 'node', port: '3000' }, { name: 'wg', port: '51820/udp' }],
    rules: [rule(), rule({ id: 'b', name: '', port: '—', protocol: '—', action: 'Limit', terminal: true, readOnly: true }), rule({ id: 'c', port: '443', protocol: 'UDP' })] })
  assert.equal(s.tools, m)
  assert.deepEqual([m.firewall, m.ssh, m.transfer, m.listeners[1].port, m.pending], [true, '22, 2022', 2222, '51820/udp', null])
  assert.deepEqual(m.rules.map((r) => [r.id, r.Preset, r.terminal, r.readOnly]), [['a1', 'SSH', false, false], ['b', 'Custom', true, true], ['c', 'Custom', false, false]])
  assert.throws(() => firewallView(state({ rules: [{ id: 'a' }] })))
  assert.throws(() => firewallView(state({ pending: { seconds: -1 } })))
})

test('a server without a usable UFW says what to do', async (t) => {
  for (const [problem, text] of [['firewall_missing', /sudo apt install ufw/], ['firewall_other', /Another firewall/], ['firewall_broken', /ufw status verbose/]]) {
    const { m } = await open(t, { problem })
    assert.match(m.readError, text)
  }
  const { m, x, s } = await open(t)
  x.state = state({ problem: 'firewall_missing' })
  s.tab = 'Firewall'
  await until(() => m.readError)
  x.state = state()
  s.tab = 'Summary'
  await until(() => !m.readError)
})

test('somebody without the right sees no bar and keeps the session', async (t) => {
  const x = { s: reactive({ login: false }), locked: 0 }
  const m = serverTools({ s: x.s, t: times, read() {}, c: { services: ref(null), idle: () => false, lookupFailure() { x.locked++ }, toolRequest: async () => { throw new Failure(403, 'forbidden') } } })
  t.after(() => { x.s.login = true })
  await until(() => !m.loading)
  assert.match(m.readError, /Only an administrator/)
  assert.deepEqual([m.pending, x.locked], [null, 0])
})

test('each change sends what the server expects', async (t) => {
  const { m, x } = await open(t)
  const shown = { id: 'a1', Rule: 'App', Preset: 'Custom', Port: '8000-8010', Protocol: 'TCP', Family: 'IPv4', Source: '192.0.2.0/24', Action: 'Deny' }
  const sent = { name: 'App', port: '8000-8010', protocol: 'TCP', family: 'IPv4', source: '192.0.2.0/24', action: 'Deny' }
  const login = { password: 'long password', code: '123456' }
  for (const [action, data, body] of [
    ['Turn on', { rule: null, allowed: ['3000'] }, { action: 'on', allowed: ['3000'] }], ['Turn off', { rule: null, allowed: [] }, { action: 'off' }],
    ['Add rule', { rule: { ...shown, id: undefined } }, { action: 'add', rule: sent }], ['Edit', { rule: shown }, { action: 'edit', id: 'a1', rule: sent }], ['Remove', { rule: shown }, { action: 'remove', id: 'a1' }]]) {
    assert.equal(await m.save('Firewall', action, { ...data, ...proof }), true)
    assert.deepEqual(x.sent.at(-1), ['firewall', { ...body, ...login }])
    assert.deepEqual([m.done, m.error, m.busy, m.section], ['Saved.', '', '', 'Firewall'])
  }
  await m.save('Firewall', 'Turn off', { password: 'p' })
  assert.deepEqual(x.sent.at(-1)[1], { action: 'off', password: 'p' })
  assert(!JSON.stringify(m).includes('long password'))
})

test('a refusal stays in the form', async (t) => {
  const { m, x } = await open(t)
  for (const [status, code, text] of [[403, 'reauth_denied', /password or code is not correct/], [400, 'invalid', /port/], [409, 'firewall_exists', /already a rule/], [409, 'firewall_units', /nothing was changed/], [409, 'tool_busy', /running/], [409, 'code_required', /authenticator/]]) {
    x.answer = () => new Failure(status, code)
    assert(!await m.save('Firewall', 'Turn on', { allowed: [], ...proof }))
    assert.match(m.error, text)
    assert.deepEqual([m.busy, m.done], ['', ''])
  }
  m.reset()
  assert.equal(m.error, '')
  // The server began the change, and UFW refused it then.
  x.answer = () => state({ failed: 'firewall_failed' })
  assert(!await m.save('Firewall', 'Turn on', { allowed: [], ...proof }))
  assert.match(m.error, /UFW refused/)
})

test('a slow change is asked for until it is done', async (t) => {
  const { m, x } = await open(t, { rules: [rule()] })
  x.answer = () => state({ busy: true })
  x.state = state({ busy: true })
  const saving = m.save('Firewall', 'Turn on', { allowed: [], ...proof })
  await until(() => x.reads > 3)
  // An unfinished answer has no rules, so the list stays.
  assert.deepEqual([m.busy, m.rules.length], ['Turn on', 1])
  x.state = state({ enabled: true, pending: { seconds: 118 } })
  assert.equal(await saving, true)
  assert(m.pending && m.seconds > 110 && m.firewall)
})

test('a page that opens during the change of somebody else waits for its end', async (t) => {
  const { m, x, s } = await open(t, { rules: [rule()] })
  x.state = state({ busy: true })
  s.sid = 1
  await pause(20)
  assert.equal(m.rules.length, 1)
  x.state = state({ enabled: true })
  await until(() => m.firewall)
})

test('a change that cuts its own connection is undone, and the page comes back', async (t) => {
  const { m, x } = await open(t, { enabled: true })
  x.answer = () => { x.state = new Failure(); return new TypeError('network') }
  const saving = m.save('Firewall', 'Add rule', { rule: { Rule: 'x', Port: '443' }, ...proof })
  await until(() => x.reads > 3)
  assert.equal(m.busy, 'Add rule')
  x.state = state({ enabled: true })
  assert(!await saving)
  assert.match(m.error, /did not arrive.*how it is now/)
  // With a short break the change still waits, and the bar is there.
  x.answer = () => new TypeError('network')
  x.state = state({ enabled: true, pending: { seconds: 100 } })
  assert.equal(await m.save('Firewall', 'Add rule', { rule: {}, ...proof }), true)
  assert(m.pending)
})

test('the bar counts down, and goes when the server has undone the change', async (t) => {
  const { m, x, s } = await open(t)
  // Somebody else turned it on. Any page shows the bar.
  x.state = state({ enabled: true, pending: { seconds: 1 } })
  s.sid = 4
  await until(() => m.pending)
  const first = m.pending
  assert.equal(m.seconds, 1)
  const before = x.reads
  await until(() => x.reads > before + 1)
  assert.equal(m.pending, first)
  x.state = new Failure()
  await until(() => m.seconds === 0)
  assert.equal(m.pending, first)
  x.state = state()
  await until(() => !m.pending)
  assert.equal(m.firewall, false)
})

test('the bar also goes while somebody only watches it, but does not ask for ever', async (t) => {
  const { x, c, m, s } = await open(t, { enabled: true })
  c.idle = () => true
  x.state = state({ enabled: true, pending: { seconds: 0 } })
  s.tab = 'Firewall'
  await until(() => m.pending)
  const reads = x.reads
  await until(() => x.reads > reads + 2)
  x.state = state({ enabled: true })
  await until(() => !m.pending)
  // A server that never gets there is not asked all night.
  x.state = state({ enabled: true, pending: { seconds: 0 } })
  s.tab = 'Summary'
  await until(() => m.pending)
  await new Promise((done) => setTimeout(done, times.back + 60))
  const last = x.reads
  await new Promise((done) => setTimeout(done, 60))
  assert.equal(x.reads, last)
  c.idle = () => false
  await until(() => x.reads > last)
})

test('keep and undo send only the answer', async (t) => {
  const { m, x } = await open(t, { enabled: true, pending: { seconds: 90 } })
  x.answer = () => new Failure(409, 'firewall_reconnect')
  await m.settle(true)
  assert.match(m.settleError, /by SSH once more/)
  assert.deepEqual([x.sent.at(-1), m.settling, !!m.pending], [['firewall/settle', { keep: true }], false, true])
  x.answer = () => new TypeError('network')
  await m.settle(true)
  assert.match(m.settleError, /did not arrive/)
  x.answer = () => state({ enabled: true, pending: { seconds: 80 }, failed: 'firewall_failed' })
  await m.settle(false)
  assert.match(m.settleError, /UFW refused/)
  x.answer = () => x.state = state({ enabled: true })
  await m.settle(true)
  assert.deepEqual([m.pending, m.settleError, m.seconds], [null, '', 0])
  const before = x.sent.length
  await m.settle(false)
  assert.equal(x.sent.length, before)
  // Somebody else was faster.
  x.state = state({ enabled: true, pending: { seconds: 80 } })
  x.answer = null
  await m.save('Firewall', 'Remove', { rule: {}, password: 'p' })
  assert(m.pending)
  x.answer = () => { x.state = state(); return new Failure(409, 'firewall_gone') }
  await m.settle(true)
  assert.deepEqual([m.pending, m.settleError], [null, ''])
})

test('signing out forgets everything and stops asking', async (t) => {
  const { m, x, s } = await open(t, { enabled: true, rules: [rule()], pending: { seconds: 90 } })
  s.login = true
  assert.deepEqual([m.pending, m.rules, m.loading, m.firewall], [null, [], true, false])
  await pause(20)
  const before = x.reads
  await pause(40)
  assert.equal(x.reads, before)
  // So does a change that is still being made.
  s.login = false
  await until(() => m.pending)
  x.answer = () => state({ busy: true })
  x.state = state({ busy: true })
  const saving = m.save('Firewall', 'Turn off', proof)
  await pause(20)
  s.login = true
  await saving
  const later = x.reads
  await pause(40)
  assert.deepEqual([x.reads, m.done, m.error, m.busy], [later, '', '', ''])
  x.state = state({ pending: { seconds: 90 } })
  s.login = false
  await until(() => m.pending)
  await until(() => x.reads > before + 2)
})

const running = (more) => ({ services: [], runtimes: [], databaseEngines: [], ...more })
test('a restart waits for the jobs and finds the server again', async (t) => {
  const { m, x, s, c } = await open(t)
  assert.deepEqual(['Keelstead agent', 'Keelstead API', 'File transfer', 'Caddy'].map(restartable), [true, true, true, false])
  s.tab = 'System services'
  x.list = running({ running: [{ operation: 'update', domain: 'shop.test' }, { operation: 'backup', domain: '' }] })
  m.reset()
  await until(() => m.running)
  assert.match(m.running, / · shop\.test, Full backup$/)
  x.list = running({ restarting: 'agent', running: [{ operation: 'update', domain: 'shop.test' }] })
  let over = false
  const saving = m.save('Services', 'Restart', { service: 'Keelstead agent', code: '123 456' }).then((ok) => { over = true; return ok })
  await pause(20)
  assert.deepEqual([x.sent.at(-1), over, m.busy], [['services/restart', { service: 'agent', code: '123456' }], false, 'Restart'])
  // The server is away for a moment.
  x.list = new Failure(503)
  await pause(20)
  assert.equal(over, false)
  x.list = running()
  assert.equal(await saving, true)
  assert.deepEqual([m.done, m.error, m.section, c.services.value.restarting], ['Keelstead agent restarted.', '', 'Services', undefined])
})
test('a restart that did not happen says why', async (t) => {
  const { m, x } = await open(t)
  const restart = () => m.save('Services', 'Restart', { service: 'Keelstead API' })
  x.list = running({ restartFailed: 'restart_waited' })
  assert(!await restart())
  assert.match(m.error, /10 minutes, so nothing was restarted/)
  assert.deepEqual(x.sent.at(-1)[1], { service: 'api' })
  x.answer = () => new Failure(409, 'tool_busy')
  assert(!await restart())
  assert.match(m.error, /running/)
  x.answer = () => new TypeError('network')
  x.list = running()
  assert(!await restart())
  assert.match(m.error, /did not arrive/)
  x.answer = null
  x.list = new Failure(503)
  assert(!await restart())
  assert.match(m.error, /does not answer again/)
  x.list = new Failure(401)
  assert(!await restart())
  assert.equal(x.locked, 1)
})

test('the checks of answers know the new fields, and every event has a name', () => {
  const svc = (name, state = 'running') => ({ name, version: '', memoryBytes: null, state })
  const list = running({
    services: ['caddy', 'postgresql', 'docker', 'agent', 'api', 'sftp'].map((name) => svc(name)).concat(svc('network', 'active')),
    databaseEngines: [{ name: 'postgresql', engine: 'postgresql-16', version: '', available: true }, { name: 'mysql', engine: 'mysql-8.0', version: '', available: false, reason: 'not_installed' }],
    restarting: 'agent', restartFailed: 'restart_waited', running: [{ operation: 'update', domain: 'shop.test' }]
  })
  assert(validServices(list))
  assert(!validServices({ ...list, restarting: '<b>' }))
  assert(!validServices({ ...list, running: [{}] }))
  for (const event of ['firewall.on', 'firewall.off', 'firewall.add', 'firewall.edit', 'firewall.remove', 'firewall.keep', 'firewall.undo', 'service.agent', 'service.api', 'service.sftp']) {
    assert(validAudit({ items: [{ time: '2027-01-01T10:00:00Z', event, actor: 'operator', target: '', revision: 0, job: '', outcome: 'success', count: 0 }], people: [] }), event)
    assert(auditAction({ event, outcome: 'success' }), event)
  }
})
