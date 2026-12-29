import test from 'node:test'
import assert from 'node:assert/strict'
import { delaySeconds, Failure, validID, validBackupList, validDatabase, validSettings, validStaging, validServer, validServices, validServerBackups, validDiskUsage, validAudit, validServerSettings, validLogPage, validRecovery, validHistory, validDomain, validWorker, validRelease, validSiteRelease } from '../src/api.ts'
import { age, utc, jobResult, schedulerDrainAdvice, statusLabel, pending, statusKind, typeName, releaseTitle } from '../src/presentation.ts'
import { bundledIcons } from '../src/icons.ts'
import { icons } from '@iconify-json/lucide'

test('use the longer retry interval, including an HTTP date', () => {
  assert.equal(delaySeconds(4, '1'), 4)
  assert.equal(delaySeconds(1, '5'), 5)
  assert.equal(delaySeconds(undefined, 'Thu, 01 Jan 1970 00:00:10 GMT', 500), 10)
  assert.equal(delaySeconds(undefined, null), 0)
  assert.match(new Failure(429, 'backup_limit').message, /outstanding/)
  assert.match(new Failure(429, 'throttled').message, /sign-in/)
  assert.match(new Failure(507).message, /No backup was accepted/)
})

test('navigation accepts canonical nonempty UUIDs only', () => {
  const id = '11111111-1111-4111-8111-11111111111a'
  assert(validID(id))
  for (const invalid of [id.toUpperCase(), '../'+id, id+'?x', '00000000-0000-0000-0000-000000000000']) assert(!validID(invalid))
})

test('distinguish missing receipts, invalid times and exact UTC', () => {
  const value = '2026-12-18T01:00:00Z'
  assert.equal(utc(value), '2026-12-18 01:00:00 UTC')
  assert.equal(age(value, Date.parse(value)+3600000), '1 hour ago')
  assert.notEqual(age(null, 0), age('invalid', 0))
})

test('only active jobs poll and all runtime glyphs exist locally', () => {
  for (const s of ['running','queued','waiting']) assert(pending(s))
  for (const s of ['failed','succeeded','cancelled','review','unknown','switched','incompatible']) assert(!pending(s))
  assert.equal(statusKind('unknown'), 'unknown')
  assert.equal(typeName('node'), 'Node.js')
  assert.equal(typeName('unknown'), 'Unknown')
  for (const s of bundledIcons) assert(Object.hasOwn(icons.icons,s.replace('i-lucide-', '')),s)
})

test('operator labels distinguish pending jobs and unknown outcomes', () => {
  for (const state of ['queued','waiting','running']) {
    for (const result of ['', 'pending', 'unknown']) assert.equal(jobResult(state, result), 'Not finished yet')
  }
  assert.equal(jobResult('unknown', ''), 'Unknown')
  assert.equal(statusLabel('public-active'), 'Live')
  assert.equal(statusLabel('local-active'), 'Private')
  assert.equal(statusLabel('stopped'), 'Stopped')
})

test('job history rows disclose a site only while it is active', async () => {
  const { validSummary } = await import('../src/api.ts')
  const { jobTarget, jobName, sourceName } = await import('../src/presentation.ts')
  const id = '11111111-1111-4111-8111-11111111111a'
  const base = { id, operation: 'backup', scope: 'site', environmentId: id, domain: 'one.test', siteActive: true }
  assert(validSummary(base))
  assert(validSummary({ ...base, environmentId: '', domain: '', siteActive: false }))
  for (const bad of [{ ...base, environmentId: '' }, { ...base, domain: '' }, { ...base, siteActive: false }, { ...base, id: 'x' }]) assert(!validSummary(bad))
  assert.equal(jobTarget({ scope: 'server', siteActive: false, domain: '' }), 'Whole server')
  assert.equal(jobTarget({ scope: 'site', siteActive: false, domain: '' }), 'Retired or removed site')
  assert.equal(jobTarget(base), 'one.test')
  assert.equal(jobName({ operation: 'promote', scope: 'site' }), 'Promote release')
  assert.equal(jobName({ operation: 'backup', scope: 'server' }), 'Full backup')
  assert.equal(jobName({ operation: 'backup', scope: 'site' }), 'Capture backup')
  assert.equal(jobName({ operation: 'toString', scope: 'site' }), 'Other job')
  assert.equal(sourceName('terminal'), 'Terminal')
  assert.equal(sourceName('other'), 'Unknown')
})

test('releases carry only fixed codes', () => {
  const r = { revision: 3, publishedAt: '2026-12-19T10:00:00Z', action: 'rollback', visibility: 'public', source: 'ci', live: true, folder: '', label: 'Release r3' }
  assert.equal(validRelease(r), true)
  for (const bad of [{ revision: 0 }, { revision: 1.5 }, { publishedAt: 'soon' }, { action: 'push' }, { visibility: 'private' }, { source: 'actor-1' }, { live: 'yes' }, { label: undefined }, { label: 'x'.repeat(129) }])
    assert.equal(validRelease({ ...r, ...bad }), false, JSON.stringify(bad))
  const site = { ...r, environmentId: '11111111-1111-4111-8111-111111111111', domain: 'one.test', type: 'php' }
  assert.equal(validSiteRelease(site), true)
  assert.equal(validSiteRelease({ ...site, environmentId: 'one.test' }), false)
  assert.equal(validSiteRelease({ ...site, action: 'push' }), false)
})

test('a release shows its label, and the action when it was not a plain deploy', () => {
  const r = { label: '', action: 'deploy', source: 'operator' }
  assert.equal(releaseTitle(r), 'Deploy')
  assert.equal(releaseTitle({ ...r, source: 'ci' }), 'Deploy (CI)')
  assert.equal(releaseTitle({ ...r, label: '1.4' }), '1.4')
  assert.equal(releaseTitle({ ...r, label: '1.4', source: 'ci' }), '1.4 · Deploy (CI)')
  assert.equal(releaseTitle({ ...r, label: '1.4', action: 'rollback' }), '1.4 · Rollback')
})

test('domains carry only fixed certificate codes', () => {
  const d = { domain: 'one.test', status: 'issued', issuer: 'letsencrypt', expiresAt: '2027-11-11T09:30:00Z' }
  assert.equal(validDomain(d), true)
  assert.equal(validDomain({ ...d, status: 'none', issuer: '', expiresAt: null }), true)
  for (const bad of [{ domain: '' }, { status: 'valid' }, { issuer: "Let's Encrypt" }, { expiresAt: 'soon' }, { expiresAt: 0 }])
    assert.equal(validDomain({ ...d, ...bad }), false, JSON.stringify(bad))
})

test('databases name their users and variables, never a password', () => {
  const user = { name: 'report_reader', permission: 'read', system: false, status: 'ready' }
  const d = { name: 'app', connectionDatabase: 'app', engine: 'postgresql-16', status: 'ready', sizeBytes: 358612992, main: true, owner: 'app_owner', variables: ['PGHOST', 'DB_URL'],
    users: [{ name: 'app_owner', permission: 'owner', system: true, status: 'ready' }, user] }
  assert(validDatabase({ ...d, engine: 'mysql-8.0', removing: true, applied: true, access: 'verified' }))
  // Databases made before names could be chosen keep their generated ones.
  assert(validDatabase({ ...d, connectionDatabase: 'ks_' + 'a1'.repeat(16), owner: 'ks_' + 'a1'.repeat(16) + '_ddl' }))
  for (const pendingAction of ['adding', 'removing', 'password']) assert(validDatabase({ ...d, users: [{ ...user, status: 'incomplete', pendingAction }] }))
  for (const bad of [{ name: 'a b' }, { permission: 'admin' }, { system: 1 }, { status: 'gone' }, { pendingAction: 'renaming' }, { password: 'x' }])
    assert.equal(validDatabase({ ...d, users: [{ ...user, ...bad }] }), false, JSON.stringify(bad))
  for (const bad of [{ connectionDatabase: 'x y' }, { owner: '' }, { main: 'yes' }, { variables: ['A B'] }, { variables: null }, { users: null }, { removing: 1 }])
    assert.equal(validDatabase({ ...d, ...bad }), false, JSON.stringify(bad))
  for (const migrations of [undefined, 'ready', 'own_connection', 'unverified']) assert(validDatabase({ ...d, migrations }))
  assert.equal(validDatabase({ ...d, migrations: 'maybe' }), false)
  assert.equal(validDatabase(d), true)
  assert.equal(validDatabase({ ...d, status: 'incomplete', sizeBytes: null }), true)
  for (const bad of [{ name: 'ks_3f2a_app' + 'x'.repeat(30) }, { name: 'App' }, { engine: 'mysql' }, { status: 'complete' }, { sizeBytes: -1 }, { sizeBytes: 1.5 }])
    assert.equal(validDatabase({ ...d, ...bad }), false, JSON.stringify(bad))
})

test('worker groups carry counts and a drain limit, never a command', () => {
  const w = { group: 'imports', desired: 2, running: 1, drainSeconds: 120 }
  assert.equal(validWorker(w), true)
  for (const bad of [{ group: 'php artisan queue:work' }, { group: '' }, { running: -1 }, { desired: 1.5 }, { drainSeconds: undefined }])
    assert.equal(validWorker({ ...w, ...bad }), false, JSON.stringify(bad))
})

test('backup lists carry no checksums and only fixed check codes', () => {
  const b = { id: '3f2a9c1e-0000-4000-8000-000000000001', completedAt: '2026-12-19T03:30:00Z', sizeBytes: 4096, offsite: true, check: 'passed' }
  const settings = { frequency: 'Daily', time: '03:30', minute: 0, weekday: '', retention: 0, enabled: true }
  const s = { daily: '03:30', offsite: false, active: true, installed: true, enabled: true, inconsistent: false, settings, health: 'active', healthText: '' }
  const scheduleStats = { lastBytes: null, freeBytes: 1, count: 0, scheduled: 0, capacity: 4096 }
  assert.equal(validBackupList({ items: [b], schedule: s, scheduleStats }), true)
  assert.equal(validBackupList({ items: [], schedule: null, scheduleStats: null, scheduleUpgrade: 'keelstead inventory upgrade --to=35' }), true)
  for (const good of [{ frequency: 'Hourly', time: '', minute: 59, retention: 7 }, { frequency: 'Weekly', weekday: 'Monday', retention: 14 }])
    assert.equal(validBackupList({ items: [], schedule: { ...s, daily: '', settings: { ...settings, ...good } }, scheduleStats }), true, JSON.stringify(good))
  for (const bad of [{ id: 'x' }, { completedAt: 'soon' }, { sizeBytes: -1 }, { offsite: 'yes' }, { check: 'verified' }])
    assert.equal(validBackupList({ items: [{ ...b, ...bad }], schedule: null, scheduleStats }), false, JSON.stringify(bad))
  for (const bad of [{ settings: { ...settings, time: '3:30' } }, { settings: { ...settings, time: '24:00' } }, { settings: { ...settings, retention: 5 } }, { settings: { ...settings, weekday: 'Monday' } }, { settings: { ...settings, frequency: '' } }, { health: 'late' }, { active: 1 }, { lastFailed: 'true' }, { enabled: 0 }])
    assert.equal(validBackupList({ items: [], schedule: { ...s, ...bad }, scheduleStats }), false, JSON.stringify(bad))
  assert.equal(validBackupList({ items: Array(51).fill(b), schedule: null, scheduleStats }), false)
})

test('settings carry the value of a setting and never of a secret', () => {
  const x = { port: 8080, healthPath: '/up', memoryMiB: 256, liveMemoryMiB: null, uploads: true, spa: false, variables: [{ name: 'APP_KEY', secret: true, value: null, hidden: false, pending: false }], total: 1, savedConfig: 3, pending: false,
    folder: { ready: false, active: '', base: '', files: null } }
  assert.equal(validSettings(x), true)
  assert.equal(validSettings({ ...x, port: 0, healthPath: '', memoryMiB: 0, variables: [], total: 0 }), true)
  const v = { name: 'APP_ENV', secret: false, value: 'production', hidden: false, pending: true }
  for (const ok of [v, { ...v, value: '' }, { ...v, value: null, hidden: true }]) assert.equal(validSettings({ ...x, variables: [ok] }), true, JSON.stringify(ok))
  // An answer that shows a secret is refused as a whole.
  for (const bad of [{ secret: true }, { value: 1 }, { value: undefined }, { value: null }, { hidden: 'no' }, { hidden: true }, { pending: undefined }])
    assert.equal(validSettings({ ...x, variables: [{ ...v, ...bad }] }), false, JSON.stringify(bad))
  for (const bad of [{ port: 70000 }, { healthPath: 'up' }, { healthPath: '/a b' }, { memoryMiB: -1 }, { pending: 1 },
    { variables: [{ ...v, name: 'APP KEY' }] }, { variables: [{ ...v, secret: 'yes' }] }, { total: -1 }, { total: undefined }])
    assert.equal(validSettings({ ...x, ...bad }), false, JSON.stringify(bad))
})

test('accept a staging copy only in its fixed shape', () => {
  const id = '11111111-1111-4111-8111-000000000006'
  const copy = { id, domain: 'stage.northline.test', type: 'php', revision: 2, clonedFrom: 36, productionChanged: false, database: 'separate', uploads: true }
  const prod = { id, domain: 'northline.app', type: 'php', revision: 36 }
  assert.equal(validStaging({ environment: 'production', copy, production: null }), true)
  assert.equal(validStaging({ environment: 'production', copy: null, production: null }), true)
  assert.equal(validStaging({ environment: 'staging', copy: null, production: prod }), true)
  assert.equal(validStaging({ environment: 'staging', copy: null, production: null }), true)
  for (const bad of [{ environment: 'preview', copy: null, production: null }, { environment: 'staging', copy, production: prod },
    { environment: 'production', copy: null, production: prod }, { environment: 'production', copy: { ...copy, database: 'masked' }, production: null },
    { environment: 'production', copy: { ...copy, clonedFrom: -1 }, production: null }, { environment: 'production', copy: { ...copy, id: 'x' }, production: null }])
    assert.equal(validStaging(bad), false, JSON.stringify(bad))
})

test('accept server facts only as codes and numbers', () => {
  const x = { hostname: 'vps-1.example.net', system: 'ubuntu-24.04', cpus: 4, cpuPercent: 23.8,
    memory: { usedBytes: 3, totalBytes: 8 }, disk: null, load1: 0.82 }
  assert.equal(validServer(x), true)
  assert.equal(validServer({ ...x, hostname: '', cpuPercent: null, memory: null, load1: null }), true)
  for (const bad of [{ hostname: 'Bad Host' }, { hostname: '10.0.0.1 ' }, { system: 'debian-12' }, { cpus: 0 }, { cpus: 1.5 },
    { cpuPercent: 101 }, { cpuPercent: -1 }, { load1: Infinity }, { memory: { usedBytes: 9, totalBytes: 8 } },
    { disk: { usedBytes: 0, totalBytes: 0 } }])
    assert.equal(validServer({ ...x, ...bad }), false, JSON.stringify(bad))
})

test('accept a chart range only as 60 points of numbers', () => {
  const point = { cpuPercent: 23.8, memoryPercent: 42.75, diskPercent: null, load1: 0.82 }
  const x = { range: '6h', end: '2026-12-19T12:00:00Z', stepSeconds: 360, points: Array(60).fill(point).map((p, i) => (i === 3 ? null : p)) }
  assert.equal(validHistory(x, '6h'), true)
  assert.equal(validHistory(x, '1h'), false)
  for (const bad of [{ stepSeconds: 60 }, { end: 'soon' }, { points: x.points.slice(1) }, { points: [...x.points.slice(1), { ...point, cpuPercent: 120 }] },
    { points: [...x.points.slice(1), { ...point, load1: -1 }] }, { points: [...x.points.slice(1), 'up'] }])
    assert.equal(validHistory({ ...x, ...bad }, '6h'), false, JSON.stringify(bad).slice(0, 80))
})

test('accept services only as the known services and fixed runtime codes', () => {
  const svc = (name, state, memoryBytes = null, version = '') => ({ name, version, memoryBytes, state })
  const x = {
    services: [svc('caddy', 'running', 100663296, '2.10.2'), svc('postgresql', 'failed', null, '16.11'), svc('docker', 'running', null, '29.1.3'),
      svc('agent', 'running', 42991616, '0.3.8'), svc('api', 'stopped', null, '0.3.8'), svc('network', 'active')],
    runtimes: [{ runtime: 'php', version: '8.4', sites: 2, template: true }, { runtime: 'go', version: '1.26', sites: 1, template: false }],
    databaseEngines: [{ name: 'postgresql', engine: 'postgresql-16', version: '16.11', available: true },
      { name: 'mysql', engine: 'mysql-8.0', version: '', available: false, reason: 'not_installed', command: 'keelstead database install mysql' }]
  }
  assert.equal(validServices(x), true)
  const [first, second, ...rest] = x.services
  const [pg, my] = x.databaseEngines
  // MySQL is a service once it is installed.
  assert.equal(validServices({ ...x, services: [first, second, svc('mysql', 'running', 4096, '8.0.46'), ...rest], databaseEngines: [pg, { name: 'mysql', engine: 'mysql-8.0', version: '8.0.46', available: true }] }), true)
  assert.equal(validServices({ ...x, databaseEngines: [pg, { ...my, reason: 'stopped', command: undefined }] }), true)
  for (const databaseEngines of [undefined, [pg], [my, pg], [pg, { ...my, reason: 'gone' }], [pg, { ...my, available: true, reason: undefined, command: undefined, engine: 'mysql-9' }], [pg, { ...my, reason: undefined }], [pg, { ...my, command: 'rm -rf /' }]])
    assert.equal(validServices({ ...x, databaseEngines }), false, JSON.stringify(databaseEngines))
  const bad = [
    { services: x.services.slice(1) },
    { services: [svc('redis', 'running'), ...x.services.slice(1)] },
    { services: [...x.services.slice(0, 5), svc('network', 'running')] },
    { services: [svc('caddy', 'running', null, 'v2 (beta)'), ...x.services.slice(1)] },
    { services: [svc('caddy', 'running', -1), ...x.services.slice(1)] },
    { runtimes: [{ runtime: 'python', version: '3.14', sites: 0, template: true }] },
    { runtimes: [{ runtime: 'go', version: '1.26', sites: 0, template: false }] }
  ]
  for (const b of bad) assert.equal(validServices({ ...x, ...b }), false, JSON.stringify(b).slice(0, 80))
})

test('accept server backups and disk usage only with fixed codes', () => {
  const id = '7b0c9a64-4c51-4f5e-9d4a-2f1f3a5b6c7d'
  const x = {
    items: [{ id, completedAt: '2026-12-19T02:15:04Z', sizeBytes: 4096, offsite: false, check: 'passed' }],
    schedule: { daily: '02:15', lastFailed: true, offsite: false, active: true, installed: true, enabled: true, inconsistent: false, health: 'failed', healthText: 'The last run ended with an error.',
      settings: { frequency: 'Daily', time: '02:15', minute: 0, weekday: '', retention: 0, enabled: true } },
    scheduleStats: null,
    offsite: 'missing',
    retired: [{ id, domain: 'old.test', type: 'static', environment: 'production', retiredAt: '2026-12-18T09:00:00Z', purgePending: false }]
  }
  assert.equal(validServerBackups(x), true)
  assert.equal(validServerBackups({ ...x, retired: [{ ...x.retired[0], kept: ['storage'] }] }), true)
  for (const bad of [{ offsite: 'https://store.example' }, { retired: [{ ...x.retired[0], kept: 'storage' }] }, { retired: [{ ...x.retired[0], kept: [1] }] }, { retired: [{ ...x.retired[0], environment: 'qa' }] },
    { retired: [{ ...x.retired[0], domain: 'Old Site' }] }, { items: [{ ...x.items[0], check: 'ok' }] }])
    assert.equal(validServerBackups({ ...x, ...bad }), false, JSON.stringify(bad).slice(0, 80))
  const names = ['images', 'backups', 'static', 'uploads', 'postgresql', 'other']
  const disk = { usedBytes: 8192, totalBytes: 16384, categories: names.map((name, i) => ({ name, sizeBytes: i === 5 ? null : 1024 })) }
  assert.equal(validDiskUsage(disk), true)
  assert.equal(validDiskUsage({ ...disk, categories: disk.categories.toSpliced(5, 0, { name: 'mysql', sizeBytes: 2048 }) }), true)
  assert.equal(validDiskUsage({ ...disk, categories: [{ name: 'mysql', sizeBytes: 2048 }, ...disk.categories] }), false)
  assert.equal(validDiskUsage({ ...disk, usedBytes: 20000 }), false)
  assert.equal(validDiskUsage({ ...disk, categories: disk.categories.slice(1) }), false)
  assert.equal(validDiskUsage({ ...disk, categories: [{ name: 'system', sizeBytes: 1 }, ...disk.categories.slice(1)] }), false)
})

test('accept audit events only as fixed codes and IDs', () => {
  const id = '7b0c9a64-4c51-4f5e-9d4a-2f1f3a5b6c7d'
  const e = { time: '2026-12-19T14:02:00Z', event: 'backup.transition', actor: 'operator', target: id, revision: 7, job: id, outcome: 'succeeded', count: 0 }
  assert.equal(validAudit({ items: [e, { ...e, event: 'denial', actor: 'anonymous', target: '', job: '', outcome: 'origin', count: 3 }] }), true)
  for (const bad of [{ actor: id }, { event: 'shell.run' }, { outcome: 'Done!' }, { target: 'northline.app' }, { revision: -1 }, { time: 'now' }])
    assert.equal(validAudit({ items: [{ ...e, ...bad }] }), false, JSON.stringify(bad))
  assert.equal(validAudit({ items: Array(101).fill(e) }), false)
})

test('accept server settings only as a version, schema numbers and a recovery code', () => {
  const x = { version: 'v0.3.7', inventorySchema: 27, queueSchema: 4, recovery: 'confirmed' }
  assert.equal(validServerSettings(x), true)
  assert.equal(validServerSettings({ ...x, version: 'v0.3.8-dev.1', recovery: 'mounted' }), true)
  for (const bad of [{ version: '0.3.7' }, { version: 'v0.3.7 <b>' }, { inventorySchema: 0 }, { queueSchema: 1.5 }, { recovery: 'pending' }])
    assert.equal(validServerSettings({ ...x, ...bad }), false, JSON.stringify(bad))
})

test('accept a log page only within its line and byte caps', () => {
  const line = { time: '2026-12-20T10:00:00.5Z', stream: 'out', text: 'ready' }
  const page = { status: 'ok', lines: [line, { ...line, stream: 'err', text: '[redacted]' }], nextCursor: '1766224800000000000.' + 'a'.repeat(43), truncated: false }
  assert.equal(validLogPage(page, 10), true)
  assert.equal(validLogPage({ ...page, status: 'container_only', lines: [], nextCursor: '' }, 10), true)
  assert.equal(validLogPage(page, 1), false)
  assert.equal(validLogPage({ ...page, status: 'missing' }, 10), false)
  for (const bad of [{ stream: 'stdin' }, { time: 'now' }, { text: 7 }])
    assert.equal(validLogPage({ ...page, lines: [{ ...line, ...bad }] }, 10), false, JSON.stringify(bad))
  assert.equal(validLogPage({ ...page, nextCursor: 'x' }, 10), false)
  assert.equal(validLogPage({ ...page, lines: [{ ...line, text: 'x'.repeat((1 << 20) + 1) }] }, 10), false)
})

test('accept restore state only with known codes and no commands', () => {
  const mail = { role: 'worker', group: 'mail', replicas: 2, drainSeconds: 30, state: 'suspended' }
  const cron = { role: 'scheduler', group: '', replicas: 0, drainSeconds: 30, state: 'manual-enable' }
  const r = { private: true, publicName: 'orders.example.com', cutover: 'stop_web', suspended: [mail, cron] }
  assert.equal(validRecovery(r), true)
  assert.equal(validRecovery(undefined), true)
  assert.equal(validRecovery(null), true)
  assert.equal(validRecovery({ ...r, suspended: null }), true)
  assert.equal(validRecovery({ private: false, publicName: '', cutover: '', suspended: [{ ...mail, state: 'name-in-use' }] }), true)
  for (const bad of [{ cutover: 'ready' }, { cutover: '' }, { publicName: 'orders example' }, { private: 'yes' }, { suspended: {} }])
    assert.equal(validRecovery({ ...r, ...bad }), false, JSON.stringify(bad))
  assert.equal(validRecovery({ private: false, publicName: 'orders.example.com', cutover: '', suspended: [] }), false)
  for (const bad of [{ group: 'Mail;rm' }, { replicas: 0 }, { replicas: 33 }, { state: 'inactive' }, { role: 'cron' }, { drainSeconds: -1 }])
    assert.equal(validRecovery({ ...r, suspended: [{ ...mail, ...bad }] }), false, JSON.stringify(bad))
  assert.equal(validRecovery({ ...r, suspended: [{ ...cron, group: 'x' }] }), false)
})

test('explain scheduler drain failures even on a held stop', () => {
  for (const state of ['failed', 'review']) {
    assert.match(jobResult(state, 'scheduler_drain_pending'), /scheduler did not stop/)
    assert.match(jobResult(state, 'scheduler_legacy'), /older container/)
  }
  assert.match(jobResult('failed', 'worker_drain_pending'), /worker is still finishing a job\. Nothing was switched/)
})

test('recommend CLI force review only as a last resort for a scheduler drain', () => {
  for (const op of ['activate', 'stop', 'scheduler-disable']) {
    const code = op === 'scheduler-disable' ? 'drain_pending' : 'scheduler_drain_pending'
    assert.match(schedulerDrainAdvice(op, code), /Wait for tasks.*site reconcile.*scheduler DOMAIN --force --check.*last resort/)
  }
  assert.equal(schedulerDrainAdvice('worker-disable', 'drain_pending'), '')
  assert.equal(schedulerDrainAdvice('scheduler-disable', 'start_failed'), '')
})
