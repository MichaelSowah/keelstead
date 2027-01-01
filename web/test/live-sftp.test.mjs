// SFTP accounts of a live site. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import { reactive } from 'vue'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { sftpView, siteSftp } = await vite.ssrLoadModule('/src/live/sftp.js')
const { Failure, actionPath, validAudit } = await vite.ssrLoadModule('/src/api.ts')
const { jobResult } = await vite.ssrLoadModule('/src/presentation.ts')

const shop = '11111111-1111-4111-8111-111111111111'
const print = 'SHA256:' + 'a'.repeat(43)
const row = (more) => ({ username: 'media', label: 'Laptop', fingerprint: print, home: '/uploads', lastUsed: '', on: true, ...more })
const answer = (more) => ({ host: '203.0.113.5', port: 2222, fingerprint: print, suggested: 'shop-files', first: false, homes: ['/uploads'], rows: [row()], ...more })
async function form(more) {
  const x = { page: answer(more), sent: [], changes: [], refuse: null }
  const s = reactive({ login: false })
  const part = siteSftp({
    s, use: () => () => true, read: async () => structuredClone(x.page),
    c: { async applicationRequest(action, id, signal, body) { x.sent.push([action, body]); if (x.refuse) throw x.refuse; return structuredClone(x.page) } },
    async change(site, m, what) { x.changes.push(what); if (x.refuse) { m.error = what.failed(x.refuse.code, 'refused', x.refuse); return false } m.done = what.done; return true }
  })
  const site = { id: shop, type: 0, name: 'shop.test', rev: 3 }, m = part.create(site)
  part.follow(site, m)
  await part.load(site, m)
  return { ...x, x, m }
}

test('the page has the accounts and why one does not work', async () => {
  const { m } = await form({ rows: [row({ problem: 'sftp_failed' })], leftOut: ['photos'], problem: 'sftp_port_taken' })
  assert.deepEqual([m.loading, m.host, m.port, m.rows[0].username, m.leftOut], [false, '203.0.113.5', 2222, 'media', ['photos']])
  assert.match(m.problem, /port 2222/)
  assert.match(m.rows[0].problem, /does not run/)
  assert.throws(() => sftpView(answer({ rows: [row({ fingerprint: 'x' })] })))
  assert.match(sftpView({ upgradeCommand: 'keelstead inventory upgrade --to=35' }).locked, /--to=35 on the server/)
})
test('a new key and an account that is turned on have a review, the rest happens at once', async () => {
  const { m, x } = await form()
  const all = { username: 'media', home: '/uploads', label: 'Laptop', publicKey: 'ssh-ed25519 AAAA', password: 'long password' }
  await m.save({ action: 'Add account', ...all })
  await m.save({ action: 'Edit', ...all })
  await m.save({ action: 'Turn on', username: 'media', password: 'long password' })
  assert.deepEqual(x.changes.map((c) => [c.action, Object.keys(c.selection.sftp), c.password]), [
    ['sftp-add', ['username', 'label', 'home', 'publicKey'], 'long password'], ['sftp-key', ['username', 'label', 'home', 'publicKey'], 'long password'], ['sftp-on', ['username'], 'long password']])
  await m.save({ action: 'Edit', ...all, publicKey: '', password: undefined })
  await m.save({ action: 'Turn off', username: 'media' })
  await m.save({ action: 'Remove', username: 'media' })
  assert.deepEqual(x.sent, [['sftp/edit', { username: 'media', label: 'Laptop', home: '/uploads' }], ['sftp/off', { username: 'media' }], ['sftp/remove', { username: 'media' }]])
  assert.deepEqual([m.done, m.busy], ['media removed.', false])
})
test('a name that is taken is said beside the name', async () => {
  const { m, x } = await form()
  x.refuse = new Failure(409, 'username_taken', 0, '', 'username')
  await m.save({ action: 'Add account', username: 'root', home: '/uploads', label: 'x', publicKey: 'k', password: 'p' })
  assert.deepEqual([m.nameError, m.error], ['refused', ''])
  x.refuse = new Failure(409, 'account_missing')
  await m.save({ action: 'Remove', username: 'media' })
  assert.deepEqual([m.nameError, m.error], ['', 'This account does not exist any more.'])
})
test('a static site has accounts too, and its staging copy has none', async () => {
  const made = (site) => siteSftp({ s: {}, c: {}, change() {}, use: () => () => true, read: async () => ({ upgradeCommand: 'keelstead inventory upgrade --to=36' }) }).create(site)
  assert(made({ id: '1', type: 2 }))
  assert.equal(made({ id: '1', type: 2, staging: true }), undefined)
  assert.equal(made({ id: '1', type: 4 }), undefined)
  // Such a site needs one more step than the others.
  assert.match(sftpView({ upgradeCommand: 'keelstead inventory upgrade --to=36' }, true).locked, /Another upgrade follows/)
  assert.doesNotMatch(sftpView({ upgradeCommand: 'keelstead inventory upgrade --to=36' }).locked, /Another/)
})

test('the paths, the audit log and the result of a job know these actions', () => {
  assert.equal(actionPath('sftp/off', shop), 'environments/' + shop + '/sftp/off')
  assert.equal(actionPath('sftp-add', shop), 'environments/' + shop + '/sftp-add/preview')
  const event = { time: '2026-12-29T10:00:00Z', event: 'sftp.off', actor: 'operator', target: shop, revision: 0, job: '', outcome: 'accepted', count: 0, account: 'media' }
  assert(validAudit({ people: [], items: [event, { ...event, event: 'disk.open', account: undefined }] }))
  assert(!validAudit({ people: [], items: [{ ...event, account: '../x' }] }))
  assert.match(jobResult('failed', 'sftp_port_taken', 'sftp-add'), /port 2222/)
})
