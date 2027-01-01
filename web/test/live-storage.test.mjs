// Destinations, limits and the details of the server, run as the console runs
// them. Only the API is a stand-in.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { nextTick, reactive, ref, shallowRef } from 'vue'
import { mount } from './fixtures/mount.mjs'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue()],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
globalThis.document = { hidden: false }
const { backupElsewhere, serverStorage } = await vite.ssrLoadModule('/src/live/storage.js')
const { backupPlaces, destinationForm, destinations, limitText, placeChoice, siteDisks, siteLimit, storageProblem } = await vite.ssrLoadModule('/src/storage.ts')
const { Failure, validBackupList, validServerSettings } = await vite.ssrLoadModule('/src/api.ts')
const { scheduleChoice, scheduleView } = await vite.ssrLoadModule('/src/live/schedules.js')
const { overLimit, size } = await vite.ssrLoadModule('/dashboard/server.js')
const { jobResult } = await vite.ssrLoadModule('/src/presentation.ts')
const { refusal } = await vite.ssrLoadModule('/src/live/refusals.js')
const { diskProblem } = await vite.ssrLoadModule('/src/disk.ts')

const [bucket, nas, trial, job, shop] = [1, 2, 3, 4, 5].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const rows = [
  { id: 'offsite.json', name: 'Off-site', type: 'WebDAV', address: 'dav.test', keepDays: 0, schedules: [], fixed: true },
  { id: bucket, name: 'Hetzner', type: 'S3', address: 'fsn1.test', keepDays: 7, lastCopyAt: '2027-01-01T02:00:00Z', schedules: ['Server', 'shop.test'], provider: 'Amazon', endpoint: 'fsn1.test', region: 'fsn1', bucket: 'b1' },
  { id: nas, name: 'NAS', type: 'SFTP', address: 'nas.test:22', keepDays: 0, failed: 'copy_full', schedules: [], server: 'nas.test', port: 22, user: 'u', auth: 'Public key', folder: 'k' }
]
const disk = (more = {}) => ({ id: shop, domain: 'shop.test', versions: 2e9, files: 1e9, database: null, backups: 0, images: 5e8, total: 3.5e9, ...more })
const settle = async (check, what = 'timed out') => {
  for (let i = 0; i < 600; i++) { if (check()) return; await new Promise((done) => setTimeout(done, 10)) }
  assert.fail(what)
}

function open(t, tab = 'Destinations', answers = {}) {
  const api = { sent: [], tasks: [], refuse: {}, disks: { items: [disk()], measuring: false, measuredAt: '2027-01-01T10:00:00Z' }, list: { items: rows, publicKey: 'ssh-ed25519 AAAA keelstead' }, started: [], ...answers }
  const s = reactive({ login: false, area: 'server', page: 'Storage & backups', tab })
  const c = {
    serverSettings: shallowRef(), refreshed: 0, refresh() { this.refreshed++ }, async readTwoFactor() {},
    async storageRequest(path, signal, body) {
      api.sent.push([path, body && JSON.parse(JSON.stringify(body))])
      if (api.refuse[path]) throw api.refuse[path]
      if (path === 'destinations') return { ...api.list, task: api.tasks.length > 1 ? api.tasks.shift() : api.tasks[0] }
      if (path === 'disk-limits' && !body) return api.disks
      if (path === 'destinations/host-key') return { fingerprint: 'SHA256:' + 'A'.repeat(43) }
      if (['destinations/save', 'destinations/test'].includes(path)) return { id: trial, step: '', state: 'running' }
    },
    async applicationRequest(action, id, signal, body, key) {
      api.sent.push([action + (key ? '!' : ''), body, id])
      if (api.refuse[action]) throw api.refuse[action]
      return key ? { jobId: job } : { action, domain: id ? 'shop.test' : 'SERVER', revision: 7, publish: false, requires: [], planDigest: 'd'.repeat(64) }
    }
  }
  const x = serverStorage({ s, c, started: (id) => api.started.push(id) })
  t.after(async () => { s.login = true; await nextTick() })
  return { s, c, api, ...x }
}
const typed = { password: 'long password', code: '123 456', accessKey: 'AK', secretKey: 'synthetic-secret' }
const form = { Name: 'Hetzner 2', Type: 'S3', keep: '30 days', provider: 'Amazon', endpoint: 's3.test', region: 'eu', bucket: 'b2', folder: '', Address: 's3.test' }

test('the list has the words of the screen and nothing to send again', async (t) => {
  const { s, places } = open(t)
  assert.equal(places.loading, true)
  await settle(() => !places.loading)
  assert.deepEqual(s.destinations.map((r) => [r.Name, r.Type, r.Address, r.keep, r.Status, r.fixed]), [
    ['Off-site', 'WebDAV', 'dav.test', 'Always', 'Configured', true], ['Hetzner', 'S3', 'fsn1.test', '7 days', 'Connected', false],
    ['NAS', 'SFTP', 'nas.test:22', 'Always', 'No space left there.', false]])
  assert.equal(places.inUse('Hetzner'), 'Server, shop.test')
  assert.equal(places.inUse('NAS'), '')
  assert.equal(places.publicKey, 'ssh-ed25519 AAAA keelstead')
})

test('Test and save follows the steps and then says what stays', async (t) => {
  const { api, c, places } = open(t)
  await settle(() => !places.loading)
  api.tasks = [{ id: trial, step: 'Write', state: 'running' }, { id: trial, step: 'Compare', state: 'done', left: true }]
  const seen = []
  const done = places.save('Destinations', 'Test and save', { ...typed, destination: form })
  assert.equal(places.busy, 'Test and save')
  assert.equal(await places.save('Destinations', 'Test', { destination: { id: bucket } }), false)
  await settle(() => { seen.push(places.step); return !places.busy })
  assert.equal(await done, true)
  assert(seen.includes('Write'))
  assert.match(places.done, /^Saved\. The small test file stays/)
  assert.equal(c.refreshed, 1)
  const [[, sent]] = api.sent.filter(([path]) => path === 'destinations/save')
  assert.deepEqual(sent, { password: 'long password', code: '123456', form: { name: 'Hetzner 2', type: 'S3', keepDays: 30, provider: 'Amazon', endpoint: 's3.test', region: 'eu', bucket: 'b2', folder: '', accessKey: 'AK', secretKey: 'synthetic-secret' } })
  assert(!JSON.stringify(places).includes('synthetic-secret') && !JSON.stringify(places).includes('long password'))
})

test('a failed step is named, and a lost test is never called saved', async (t) => {
  const { api, places } = open(t)
  await settle(() => !places.loading)
  api.tasks = [{ id: trial, step: 'Read back', state: 'failed', code: 'copy_denied' }]
  assert.equal(await places.save('Destinations', 'Test and save', { ...typed, destination: form }), false)
  assert.equal(places.error, 'Read back · Permission denied. Check the access and its rights.')
  assert.equal(places.step, 'Read back')
  assert.equal(places.done, '')
  api.tasks = [{ id: job, step: 'Write', state: 'done' }]
  assert.equal(await places.save('Destinations', 'Test and save', { ...typed, destination: form }), false)
  assert.match(places.error, /interrupted/)
  api.refuse['destinations/save'] = new Failure(400, 'invalid', 0, '', 'Bucket')
  await places.save('Destinations', 'Test and save', { ...typed, destination: form })
  assert.equal(places.error, 'Bucket · Check this field.')
  api.refuse['destinations/save'] = new Failure(403, 'reauth_denied')
  await places.save('Destinations', 'Test and save', { ...typed, destination: form })
  assert.equal(places.error, 'The password or code is not correct.')
})

test('the fingerprint request has only the server and the port', async (t) => {
  const { api, places } = open(t)
  await settle(() => !places.loading)
  await places.lookupFingerprint({ server: 'nas.test', port: 2222 })
  assert.deepEqual({ ...places.fingerprint }, { server: 'nas.test', port: 2222, value: 'SHA256:' + 'A'.repeat(43) })
  assert.deepEqual(api.sent.at(-1), ['destinations/host-key', { form: { server: 'nas.test', port: 2222 } }])
  api.refuse['destinations/host-key'] = new Failure(409, 'copy_unreachable')
  await places.lookupFingerprint({ server: 'nas.test', port: 2222 })
  assert.equal(places.fingerprint, null)
  assert.match(places.error, /No answer/)
  const sftp = { Name: 'N', Type: 'SFTP', keep: 'Always', server: 'nas.test', port: 22, user: 'u', auth: 'Public key', folder: 'k' }
  assert.deepEqual(destinationForm(sftp, { fingerprint: 'SHA256:x', remotePassword: 'left over' }),
    { name: 'N', type: 'SFTP', keepDays: 0, server: 'nas.test', port: 22, user: 'u', auth: 'Public key', folder: 'k', fingerprint: 'SHA256:x' })
})

test('removing and backing up name only the destination', async (t) => {
  const { api, places } = open(t)
  await settle(() => !places.loading)
  assert.equal(await places.save('Destinations', 'Remove', { password: 'p', destination: places.rows[2] }), true)
  assert.deepEqual(api.sent.find(([path]) => path === 'destinations/remove'), ['destinations/remove', { password: 'p', form: { id: nas } }])
  assert.equal(await places.save('Destinations', 'Back up now', { destination: places.rows[1] }), true)
  assert.deepEqual(api.sent.find(([path]) => path === 'host-backup')[1], { mode: 'offsite', destinationId: bucket })
  assert.deepEqual(api.started, [job])
  await places.save('Destinations', 'Back up now', { destination: places.rows[0] })
  assert.deepEqual(api.sent.filter(([path]) => path === 'host-backup').at(-1)[1], { mode: 'offsite' })
  api.refuse['host-backup'] = new Failure(507, 'insufficient_storage')
  assert.equal(await places.save('Destinations', 'Back up now', { destination: places.rows[1] }), false)
  assert(places.error)
})

test('an inventory from before says the command and sends nothing', async (t) => {
  const { api, places } = open(t, 'Destinations', { list: { items: [rows[0]], publicKey: 'k', upgradeCommand: 'keelstead inventory upgrade --to=40' } })
  await settle(() => !places.loading)
  assert.equal(await places.save('Destinations', 'Test and save', { ...typed, destination: form }), false)
  assert.match(places.error, /--to=40/)
  assert(!api.sent.some(([path]) => path === 'destinations/save'))
})

test('the space of a site, its limit and what is not measured yet', async (t) => {
  const { api, disks } = open(t, 'Disk usage', { disks: { items: [disk({ versions: null, files: null, backups: null, images: null, total: 0 })], measuring: true } })
  await settle(() => !disks.loading)
  assert.deepEqual([disks.storage.rows[0].Total, size(disks.storage.rows[0].Total)], [null, '—'])
  // It reads again while the server measures.
  api.disks = { items: [disk({ limit: 3e9 })], measuring: false }
  await settle(() => disks.storage.rows[0].Total === 3.5)
  const [row] = disks.storage.rows
  assert.deepEqual([row.Versions, row.Database, row.site.name, row.site.diskLimit, overLimit(row.site)], [2, null, 'shop.test', 3, true])
  assert.equal(await disks.save('Disk limits', 'Save', { limit: null, code: '123456', site: row.site }), true)
  assert.deepEqual(api.sent.find(([path, body]) => path === 'disk-limits' && body)[1], { code: '123456', form: { siteId: shop, limitGB: null } })
  api.refuse['disk-limits'] = new Failure(409, 'code_used', 20)
  assert.equal(await disks.save('Disk limits', 'Save', { limit: 5, site: row.site }), false)
  assert.match(disks.error, /already used/)
  assert.deepEqual(siteLimit({ usedBytes: 3e9, limitBytes: 2e9 }), { diskUsed: 3, diskLimit: 2 })
  assert.deepEqual(siteLimit(undefined), {})
})

test('the details of the server follow what was saved', async (t) => {
  const { api, c, server } = open(t, 'General')
  assert.equal(server.loading, true)
  c.serverSettings.value = { display: '', region: '', timeZone: '', hostname: 'vps-1', system: 'Ubuntu 24.04.3 LTS', addresses: ['203.0.113.7', '2001:db8::7'], hardware: '4 vCPUs · 8 GB RAM' }
  await nextTick()
  assert.deepEqual({ ...server.settings }, { 'Display name': 'vps-1', 'Server region': '', 'Time zone': 'UTC', Hostname: 'vps-1' })
  assert.deepEqual(server.facts[1], ['Address', '203.0.113.7, 2001:db8::7'])
  assert.equal(await server.save('Server settings', 'Save', { display: 'Web', region: undefined, zone: 'Europe/Berlin' }), true)
  assert.deepEqual(api.sent.at(-1), ['settings', { form: { display: 'Web', region: '', timeZone: 'Europe/Berlin' } }])
  assert.deepEqual([server.settings['Display name'], server.settings['Time zone'], c.refreshed], ['Web', 'Europe/Berlin', 1])
})

test('signing out forgets everything and stops a test', async (t) => {
  const { s, api, places, disks } = open(t)
  await settle(() => !places.loading)
  api.tasks = [{ id: trial, step: 'Write', state: 'running' }]
  const save = places.save('Destinations', 'Test and save', { ...typed, destination: form })
  await settle(() => places.step === 'Write')
  s.login = true
  assert.equal(await save, false)
  assert.deepEqual([places.rows, places.step, places.busy, places.publicKey, disks.storage.rows, places.loading], [[], '', '', '', [], true])
})

test('a schedule and a backup choose a destination by its name', () => {
  const list = [{ id: 'offsite.json', name: 'Off-site' }, { id: bucket, name: 'Hetzner' }]
  const settings = { frequency: 'Daily', time: '02:00', minute: 0, weekday: '', retention: 7, enabled: true }
  const view = scheduleView({ schedule: { settings, offsite: true, destinationId: bucket, health: 'active' }, destinations: list, scheduleStats: null })
  assert.deepEqual([view.saved.destination, view.destinations], ['Hetzner', ['Local', 'Off-site', 'Hetzner']])
  const choice = (destination) => { const { schedule, ...to } = scheduleChoice({ ...settings, status: 'Enabled', destination }, list); return to }
  assert.deepEqual([choice('Local'), choice('Off-site'), choice('Hetzner')], [{ mode: 'local' }, { mode: 'offsite' }, { mode: 'offsite', destinationId: bucket }])
  assert.deepEqual(backupPlaces(list), ['Only on this server', 'Off-site', 'Hetzner'])
  assert.deepEqual(backupPlaces(), ['Only on this server'])
  assert.deepEqual(placeChoice(list, 'Only on this server'), { mode: 'local' })
})

test('a backup of one site that also goes elsewhere is reviewed and sent once', async (t) => {
  const { c, api } = open(t)
  const list = [{ id: bucket, name: 'Hetzner' }]
  assert.equal(await backupElsewhere(c, { id: shop, domain: 'shop.test' }, list, 'Hetzner'), job)
  assert.deepEqual(api.sent.filter(([path]) => path.startsWith('site-backup')).map(([path, body, id]) => [path, body.destinationId, body.expectedRevision, id]),
    [['site-backup-offsite', bucket, undefined, shop], ['site-backup-offsite!', bucket, 7, shop]])
  api.refuse['site-backup-offsite'] = new Failure(409, 'change_pending')
  await assert.rejects(backupElsewhere(c, { id: shop, domain: 'shop.test' }, list, 'Hetzner'), (e) => /Another change/.test(e.text))
})

test('every refusal names the limit, and a failed copy says what to do', () => {
  const e = new Failure(409, 'site_limit', 0, '', '', { refusal: { code: 'site_limit', limit: 5e9, found: 6.25e9 } })
  const text = 'This site has a disk limit of 5 GB. With this it would have 6.25 GB.'
  assert.deepEqual([refusal(e, 'update'), diskProblem(e), limitText({ limit: 5e9, found: 6.25e9 })], [text, text, text])
  assert.match(jobResult('failed', 'site_limit'), /disk limit/)
  assert.match(jobResult('failed', 'copy_failed'), /saved on this server/)
  assert.match(storageProblem(new Failure(409, 'destination_used')), /schedule uses/)
})

test('answers with something unknown are refused', () => {
  const ok = { items: rows, publicKey: 'k' }
  assert.equal(destinations(ok).rows.length, 3)
  for (const bad of [{ items: [{ ...rows[1], id: 'x' }] }, { items: [{ ...rows[1], type: 'FTP' }] }, { items: [{ ...rows[1], keepDays: 8 }] }, { items: [{ ...rows[1], name: 'a\nb' }] }, { task: { id: 'x', step: '', state: 'running' } }, { publicKey: 5 }])
    assert.throws(() => destinations({ ...ok, ...bad }), Failure, JSON.stringify(bad))
  for (const bad of [{ items: [disk({ total: -1 })] }, { items: [disk({ files: 'x' })] }, { measuring: 1 }]) assert.throws(() => siteDisks({ items: [], measuring: false, ...bad }), Failure)
  const list = { items: [], schedule: null, scheduleStats: null }
  assert.equal(validBackupList({ ...list, destinations: [{ id: bucket, name: 'a' }, { id: 'offsite.json', name: 'Off-site' }] }), true)
  assert.equal(validBackupList({ ...list, destinations: [{ id: 'x', name: 'a' }] }), false)
  const release = { version: 'v0.8.1', inventorySchema: 40, queueSchema: 8, recovery: 'confirmed' }
  assert.equal(validServerSettings({ ...release, display: '', addresses: ['10.0.0.3'] }), true)
  assert.equal(validServerSettings({ ...release, addresses: 'x' }), false)
})

test('the backup dialog sends the destination that was chosen', async (t) => {
  const { default: dialog } = await vite.ssrLoadModule('/src/live/DeploymentDialog.vue')
  const places = [{ id: 'offsite.json', name: 'Off-site' }, { id: bucket, name: 'Hetzner' }]
  const ask = async (action, archive, more, choose) => {
    let sent
    const { state, close } = mount(dialog, { model: { action, archive, places, ...more, site: { id: '', name: 'SERVER', rev: 0 }, send: async (_, __, ___, body) => { sent = body; throw new Failure(409, 'stale_plan') }, failure() {} } })
    t.after(close)
    await new Promise((done) => setTimeout(done, 5))
    const first = state.place
    if (choose) state.place = choose
    await state.submit()
    return [first, [...state.choosable], sent]
  }
  const whole = { server: true }, one = { server: true, archiveId: trial }
  assert.deepEqual(await ask('host-backup', whole), ['Only on this server', ['Only on this server', 'Off-site', 'Hetzner'], { mode: 'local' }])
  assert.deepEqual((await ask('host-backup', whole, {}, 'Hetzner'))[2], { mode: 'offsite', destinationId: bucket })
  assert.deepEqual(await ask('host-backup', whole, { offsite: true }), ['Off-site', ['Only on this server', 'Off-site', 'Hetzner'], { mode: 'offsite' }])
  assert.deepEqual(await ask('host-push', one, {}, 'Hetzner'), ['Off-site', ['Off-site', 'Hetzner'], { archiveId: trial, destinationId: bucket }])
  assert.deepEqual(await ask('host-verify', one), ['', [], { archiveId: trial }])
})

test('the screens take the live models as they are', async (t) => {
  const { places, disks } = open(t)
  await settle(() => !places.loading)
  const load = async (name, props) => {
    const { default: screen } = await vite.ssrLoadModule('/dashboard/' + name + '.vue')
    const { state, close } = mount(screen, props)
    t.after(close)
    return state
  }
  const view = await load('BackupDestinations', { model: places, rows: places.rows })
  view.open('Edit', places.rows[1])
  assert.deepEqual([view.reuse, view.lookup, view.address], [true, false, 'fsn1.test'])
  view.open('Edit', places.rows[2])
  assert.deepEqual([view.reuse, view.lookup, view.d.port], [true, false, 22])
  view.d.server = 'other.test'
  assert.equal(view.lookup, true)
  const usage = await load('SiteDiskUsage', { model: disks })
  usage.edit({ id: shop, name: 'shop.test', diskLimit: 3 })
  assert.equal(usage.limit, 3)
})
