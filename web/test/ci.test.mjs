// CI and the settings of PHP: what the server may say, and the words for it.
import test from 'node:test'
import assert from 'node:assert/strict'
import { actionPath, auditEvents, refusalDetails, validAudit, validSettings } from '../src/api.ts'
import { ciPath, validCiAccess, validCiKeys, validPush } from '../src/ci.ts'
import { validDetail, validCandidate } from '../src/deployments.ts'
import { auditAction, jobName, jobResult, sourceName, unnamed } from '../src/presentation.ts'
import { updateView } from '../src/update.ts'
import { commandResult } from '../src/commandResults.ts'

const [site, job, candidate] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const hash = 'ab'.repeat(32), print = 'SHA256:' + 'A'.repeat(43), publicKey = 'ssh-ed25519 ' + 'AAAA'.repeat(17)
const key = { id: hash, name: 'github', fingerprint: print, state: 'waiting', endsAt: '2026-12-29T10:00:00Z', install: "keelstead ci install shop.test --key='" + publicKey + "'" }
const push = { jobId: job, environmentId: site, domain: 'shop.test', commit: 'a'.repeat(40), state: 'failed', reason: 'not_switched', message: 'The new version did not go online.', code: 'commands_off', command: 'php artisan migrate', sentAt: '2026-12-28T10:00:00Z' }
const form = { values: [{ name: 'DEPLOY_HOST', kind: 'variable', value: '192.0.2.1' }, { name: 'DEPLOY_KEY', kind: 'secret', value: '' }], workflow: 'name: x\n', workflowPath: '.github/workflows/keelstead-shop.test.yml' }
const access = { kind: 'files', host: '192.0.2.1', port: 22, keys: [key], ...form, environment: 'shop.test', repository: form, branch: '', runCommands: false, last: push }

test('the requests of CI go to their own addresses', () => {
  for (const action of ['add', 'discard', 'stop', 'address', 'commands-off']) assert.equal(ciPath(action, site), 'environments/' + site + '/ci/' + action)
  for (const [action, id] of [['allow', site], ['toString', site], ['add', ''], ['add', '../x']]) assert.equal(ciPath(action, id), '')
  // What gives a right is reviewed and queued.
  for (const action of ['ci-allow', 'ci-commands-on']) {
    assert.equal(actionPath(action, site), 'environments/' + site + '/' + action + '/preview')
    assert.equal(actionPath(action, site, job), 'environments/' + site + '/' + action)
  }
})
test('the page of CI is checked, and a command for root can hold nothing else', () => {
  assert(validCiAccess(access))
  assert(validCiAccess({ ...access, values: [], repository: undefined, workflow: '', workflowPath: '', host: '', port: 0, reason: 'upgrade_needed', upgradeCommand: 'keelstead inventory upgrade --to=34' }))
  assert(validCiKeys({ items: [{ ...key, environmentId: site, domain: 'shop.test' }] }))
  for (const wrong of [{ install: key.install + '; reboot' }, { install: "keelstead ci install $(x) --key='" + publicKey + "'" }, { remove: "keelstead ci remove shop.test --key='SHA256:x'" }, { state: 'new' }, { id: 'x' }, { fingerprint: 'x' }])
    assert(!validCiAccess({ ...access, keys: [{ ...key, ...wrong }] }), JSON.stringify(wrong))
  for (const wrong of [{ upgradeCommand: 'keelstead inventory upgrade --to=34; reboot' }, { workflowPath: '../x.yml' }, { values: [{ name: 'a b', kind: 'secret', value: '' }] }, { keys: null }, { last: { ...push, state: 'x' } }, { runCommands: 'yes' }, { reason: '<b>' }])
    assert(!validCiAccess({ ...access, ...wrong }), JSON.stringify(wrong))
  assert(!validPush({ ...push, jobId: 'x' }) && validPush({ ...push, jobId: undefined }))
  assert(!validPush({ ...push, environmentId: 'x' }) && !validPush({ ...push, domain: 7 }))
  // Every code that the server can send is allowed, also one from a newer server.
  for (const code of ['needs_32', 'a'.repeat(48), '', undefined]) assert(validPush({ ...push, code, reason: code }), String(code))
  for (const code of ['a'.repeat(49), 'A', 'a b', '<b>', 7, null]) assert(!validPush({ ...push, code }), String(code))
  assert(validPush({ ...push, keyName: 'github' }) && !validPush({ ...push, keyName: 7 }) && !validPush({ ...push, keyName: 'a\u202eb' }))
})
test('the log knows every event of CI, its fingerprint and who did it', () => {
  const event = { time: '2026-12-28T10:00:00Z', event: 'ci.key_add', actor: 'operator', target: site, revision: 0, job: '', outcome: 'accepted', count: 0, fingerprint: print }
  assert(validAudit({ people: [], items: [event, { ...event, event: 'ci-allow.accepted', job }, { ...event, event: 'update.transition', actor: 'ci', fingerprint: undefined }] }))
  assert(!validAudit({ people: [], items: [{ ...event, fingerprint: 'x' }] }))
  for (const e of ['ci.key_add', 'ci.key_discard', 'ci.key_stop', 'ci.address', 'ci.commands_off', 'ci.install', 'ci.remove', 'ci.key', 'ci-allow.accepted', 'ci-commands-on.transition']) {
    assert(auditEvents.includes(e), e)
    assert.match(auditAction({ event: e, outcome: 'accepted' }), /^[A-Z].*(CI|key|data commands)/, e)
  }
})
test('a job says that it came from CI and why it stopped', () => {
  assert.equal(sourceName('ci'), 'CI')
  assert.equal(jobName({ operation: 'ci-allow', scope: 'site' }), 'Allow CI key')
  assert.equal(jobResult('failed', 'commands_off'), 'CI may no longer run commands that can change data. The commands that were left did not start.')
  assert.equal(jobResult('failed', 'backup_missing'), 'Keelstead found no finished backup of this deployment. No command was started.')
  assert.equal(jobResult('failed', 'copy_not_ready'), 'This staging copy is being promoted, restored or deleted, or its database is not complete. No further command was started.')
  for (const code of ['stopped_key', 'commands_finished', 'migration_doubt', 'insufficient_storage', 'needs_review', 'key_missing', 'address_changed']) assert.notEqual(jobResult('failed', code), unnamed, code)
})
test('a push shows the stages of Deploy update, for a copy without a backup', () => {
  const stage = (id, state = 'done') => ({ id, state })
  const base = { id: job, operation: 'update', state: 'failed', resultCode: 'commands_off', source: 'ci', push }
  const rows = ['download', 'test', 'migrate', 'switch'].map((id) => stage(id, id === 'switch' ? 'failed' : 'done'))
  assert.deepEqual(updateView({ ...base, stages: [stage('backup'), ...rows] }, 'shop.test').steps.map((s) => s.id), ['backup', 'download', 'test', 'migrate', 'switch'])
  const copy = updateView({ ...base, stages: rows }, 'shop.test')
  assert.deepEqual(copy.steps.map((s) => s.id), ['download', 'test', 'migrate', 'switch'])
  // The sentence of the server comes first, and nothing here sends it again.
  assert.match(copy.text, /^The new version did not go online\./)
  assert(!copy.actions.includes('again'))
  assert.deepEqual(updateView({ ...base, next: 'continue', candidateId: candidate, stages: rows }, 'shop.test').actions, ['continue', 'keep'])
  // Only a push may leave the backup out.
  assert.deepEqual(updateView({ ...base, push: undefined, stages: rows }, 'shop.test').steps, [])
})
test('the result of a push is shown also without a command, and its texts stay text', () => {
  const said = commandResult({ operation: 'update', revision: 3, push: { ...push, command: 'a\u202eb' } })
  assert.deepEqual([said.commands, said.push.code, said.push.command, said.push.commit], [[], 'commands_off', 'a�b', 'aaaaaaa'])
  assert.equal(commandResult({ operation: 'update', revision: 3, push: { ...push, keyName: 'github', code: 'needs_32' } }).push.keyName, 'github')
  assert.equal(commandResult({ operation: 'update', revision: 3, push: { ...push, state: 'other' } }), null)
})

const php = { threads: 2, scriptMemory: 64, executionTime: 30, inputTime: 60, inputVars: 1000, uploadLimit: 2, postLimit: 8, opcache: true, directives: [] }
const number = (active, min, max, unit) => ({ name: 'x', kind: 'number', min, max, unit, active, editable: true })
export const model = { rows: { threads: number(2, 1, 32), scriptMemory: number(64, 32, 2048, 'MiB'), executionTime: number(30, 1, 900, 's'), inputTime: number(60, 1, 900, 's'), inputVars: number(1000, 100, 100000),
  uploadLimit: number(2, 1, 1024, 'MiB'), postLimit: number(8, 2, 2048, 'MiB'), opcache: { kind: 'switch', active: true, editable: true }, directives: { kind: 'list', active: [{ name: 'precision', value: 14 }], editable: true } },
allowed: [{ name: 'precision', kind: 'number', min: -1, max: 17 }], serverMemory: 48, opcacheMemory: 128, tmpMemory: 32, siteMemory: 256, routePath: '/', routeLimitBytes: null }
const settings = { port: 8080, healthPath: '/', memoryMiB: 256, liveMemoryMiB: 256, uploads: false, spa: false, variables: [], savedConfig: 1, total: 0, pending: false,
  folder: { ready: true, active: '', base: '', files: null }, runtime: { workers: 0, scheduler: false, free: null, php: model } }
test('the settings of PHP belong to the settings of the site', () => {
  assert(validSettings(settings))
  const other = (more) => validSettings({ ...settings, runtime: { ...settings.runtime, php: { ...model, ...more } } })
  assert(other({ rows: undefined, allowed: undefined, reason: 'image' }) && other({ routeLimitBytes: 10000000 }))
  assert(!other({ rows: { ...model.rows, threads: { ...model.rows.threads, active: '2' } } }) && !other({ rows: { threads: model.rows.threads } }) && !other({ siteMemory: '256' }))
})
test('a version can say how its PHP was set', () => {
  const digest = 'sha256:' + 'a'.repeat(64)
  const artifact = { kind: 'image', runtime: '', digest, folder: '', files: null, phpSettings: php }
  const release = { environmentId: site, revision: 3, action: 'deploy', visibility: 'public', publishedAt: '2026-12-28T10:00:00Z', live: true, source: 'ci', label: '', ...artifact }
  assert(validDetail(release, site, 3))
  assert(!validDetail({ ...release, phpSettings: { ...php, threads: 'x' } }, site, 3))
  assert(validCandidate({ environmentId: site, candidate: { id: candidate, step: 'ready', ...artifact } }, site))
})

test('the list of a Node.js workflow holds only what the server would write', async () => {
  const { packPath } = await import('../src/ci.ts')
  for (const name of ['dist', '.output/', 'node_modules', '.next/standalone/', '@scope/a b', 'pages/[id].js', 'a#1(2)+~=,:x']) assert(packPath(name), name)
  for (const name of ['', '/', '/dist', 'a//b', '.', 'a/..', '../a', './a', '-r', 'a/-r', 'a ', "a'b", 'a"b', 'a$b', 'a\\b', 'a\nb', '${{ x }}', 'dist//', '.env', '.git/config', 'a/.npmrc']) assert(!packPath(name), name)
  assert(validCiAccess({ ...access, pack: ['dist', 'node_modules/'] }))
  for (const pack of [null, 'dist', [1], ['a\nb'], Array(201).fill('a')]) assert(!validCiAccess({ ...access, pack }))
})
