// SPDX-License-Identifier: AGPL-3.0-only
import test from 'node:test'
import assert from 'node:assert/strict'
import { codeLabel, codeView } from '../src/files.ts'
import { filesGone } from '../dashboard/project.js'
import { actionPath, Failure, refusalDetails, request, validRelease, validServing, validSettings, validCredential } from '../src/api.ts'
import { jobResult, releaseTitle } from '../src/presentation.ts'
import { needs, reviewed } from '../src/update.ts'

const id = '11111111-1111-4111-8111-000000000000'
const signal = () => new AbortController().signal
const answer = (t, status, body) => {
  const seen = [], before = globalThis.fetch
  globalThis.fetch = async (path, options) => {
    seen.push([path, options])
    return new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  }
  t.after(() => { globalThis.fetch = before })
  return seen
}

test('a saved login is changed on the server, never on a site', () => {
  assert.equal(actionPath('credential-add', ''), 'server/credential-add/preview')
  assert.equal(actionPath('credential-remove', '', id), 'server/credential-remove')
  assert.equal(actionPath('credential-add', id), '')
  assert.equal(actionPath('stage-runtime', id), 'environments/' + id + '/stage-runtime/preview')
})

test('a refusal carries only well-formed details', () => {
  assert.deepEqual(refusalDetails({ serverTime: 'soon', registry: 'https://x/<b>', command: 'rm -rf /', credentials: ['a\nb'], credential: { id: 'x' } }), {})
  assert.deepEqual(refusalDetails({ registry: 'ghcr.io', command: 'keelstead inventory upgrade --to=31', credentials: ['ghcr.io/acme'],
    credential: { id, registry: 'ghcr.io', lastCheck: 'ok', extra: 1 } }),
  { registry: 'ghcr.io', command: 'keelstead inventory upgrade --to=31', credentials: ['ghcr.io/acme'], credential: { id, registry: 'ghcr.io', owner: '', lastCheck: 'ok' } })
})

test('the code travels with the password, and both only in the body', async (t) => {
  const seen = answer(t, 409, { code: 'clock_wrong', serverTime: '2026-12-27T10:00:00Z' })
  await assert.rejects(request('login', signal(), { proof: 'p', password: 'word', code: '123456' }),
    (e) => e instanceof Failure && e.code === 'clock_wrong' && e.details.serverTime === '2026-12-27T10:00:00Z')
  assert.deepEqual(JSON.parse(seen[0][1].body), { password: 'word', code: '123456' })
  assert.doesNotMatch(seen[0][0], /123456|word/)
  await assert.rejects(request('login', signal(), { proof: 'p', password: 'word' }))
  assert.deepEqual(JSON.parse(seen[1][1].body), { password: 'word' })
})

test('turning two-factor login on and off has no answer body', async (t) => {
  answer(t, 204)
  for (const path of ['two-factor/confirm', 'two-factor/off'])
    assert.equal(await request(path, signal(), { proof: 'p', action: { body: {} } }), undefined)
})

test('too many wrong codes names both commands in the safe order', () => {
  const text = new Failure(429, 'code_throttled', 900).message
  assert(text.indexOf('keelstead operator reset') > 0)
  assert(text.indexOf('operator two-factor --remove') > text.indexOf('operator reset'))
})

test('a runtime change is a release like any other', () => {
  const release = { revision: 3, publishedAt: '2026-12-27T10:00:00Z', action: 'runtime', visibility: 'public', source: 'operator', live: true, folder: '', label: '' }
  assert(validRelease(release))
  assert.equal(releaseTitle(release), 'Runtime settings')
})

const settings = { port: 8080, healthPath: '/up', memoryMiB: 512, liveMemoryMiB: 256, uploads: false, spa: false, variables: [], savedConfig: 1, total: 0, pending: false,
  folder: { root: '', served: '', editable: false, reason: '' } }
test('a version from files names its ZIP or its commit', () => {
  const release = { revision: 3, publishedAt: '2026-12-27T10:00:00Z', action: 'deploy', visibility: 'public', source: 'operator', live: false, folder: 'public', label: '' }
  const zip = { files: 'f1', origin: 'zip', name: 'shop.zip', phpVersion: '8.5' }
  const git = { files: 'f2', origin: 'github', revision: 'a'.repeat(40), name: 'team/shop' }
  for (const more of [{ code: zip, kept: true }, { code: git, kept: false }]) assert(validRelease({ ...release, ...more }))
  for (const more of [{ code: null }, { code: { ...zip, origin: 'ftp' } }, { code: { ...zip, name: 5 } }, { code: { origin: 'zip' } }, { kept: 'yes' }]) assert(!validRelease({ ...release, ...more }))
  assert.deepEqual(codeView(zip), { version: '8.5', file: 'shop.zip' })
  assert.deepEqual(codeView({ ...zip, name: '' }).file, 'ZIP archive')
  assert.deepEqual(codeView(git), { version: '', commit: { id: 'a'.repeat(40), shortId: 'aaaaaaa' }, repository: 'team/shop' })
  assert.deepEqual(codeView({ ...git, origin: 'ci' }), { version: '' })
  assert.deepEqual(codeView(undefined), {})
  assert.deepEqual([codeLabel(zip), codeLabel(git)], ['shop.zip · PHP 8.5', 'team/shop · aaaaaaa'])
  assert.deepEqual([codeView(zip), codeView(git), {}].map(filesGone), ['Files no longer kept. Send this ZIP again.', 'Files no longer kept. Deploy this commit again.', 'Files no longer kept.'])
})

test('runtime settings are read as the server writes them', () => {
  const fixed = validSettings(settings)
  const runtime = { port: { active: null, saved: 8080, editable: true }, healthPath: { active: '/up', saved: '/up', editable: true },
    memory: { active: 256, saved: 512, editable: true }, grace: { active: 10, saved: 10, editable: false, reason: 'upgrade_required' }, workers: 2, scheduler: true, free: null }
  assert.equal(validSettings({ ...settings, runtime }), fixed)
  assert(!validSettings({ ...settings, runtime: { ...runtime, port: { active: 1, saved: 'x', editable: true } } }))
  assert(!validSettings({ ...settings, runtime: { ...runtime, free: -1 } }))
  // The server accepts a path of 1,024 characters, also from the command line.
  assert(validServing({ healthPath: '/' + 'a'.repeat(1023) }) && !validServing({ healthPath: '/' + 'a'.repeat(1024) }))
  assert(validServing({ port: 3000, healthPath: '/' }) && !validServing({ port: '3000' }) && !validServing({ other: 1 }))
})

test('a saved login never needs a token to be shown', () => {
  const row = { id, registry: 'ghcr.io', username: 'robot', createdAt: '2026-12-27T10:00:00Z', changedAt: '2026-12-27T10:00:00Z', lastCheck: 'none', sites: ['a.example.com'] }
  assert(validCredential(row))
  assert(!validCredential({ ...row, lastCheck: 'maybe' }))
})

test('a failed job says where or why', () => {
  assert.equal(jobResult('failed', 'checks_failed', 'runtime', { failure: { port: 3000, healthPath: '/health' } }), 'The application did not answer HTTP 200 on port 3000 at /health.')
  assert.equal(jobResult('failed', 'capacity', 'runtime', { failure: { needed: 1024, free: 300 } }), 'Not enough free memory: 1024 MiB needed, 300 MiB free.')
  assert.match(jobResult('failed', 'image_private', 'update', { registry: 'ghcr.io' }), /Add a credential for ghcr\.io/)
})

test('a review that needs a code is refused where none can be entered', async () => {
  assert.deepEqual(needs(['password', 'code'], true), { domain: false, password: true, code: true })
  assert.equal(needs(['password', 'code']), null)
  const plan = { action: 'credential-add', serverId: id, requires: ['password', 'code'], publish: false, planDigest: 'a'.repeat(64), draftId: id }
  const sent = []
  const send = async (action, target, _, body, key) => {
    sent.push([action, target, body, key])
    return action === 'reauth' ? undefined : key ? { jobId: id } : plan
  }
  const ask = { id: '', target: (p) => p.serverId, action: 'credential-add', selection: { token: 'secret' }, password: 'word', accept: () => true, body: () => ({ draftId: id }) }
  await assert.rejects(reviewed(send, ask).run(signal()), { code: 'review_required' })
  sent.length = 0
  await reviewed(send, { ...ask, code: '123456' }).run(signal())
  assert.deepEqual(sent.map(([action]) => action), ['credential-add', 'reauth', 'credential-add'])
  assert.deepEqual([sent[1][1], sent[1][2]], [id, { environmentId: id, operation: 'credential-add', planDigest: plan.planDigest, password: 'word', code: '123456' }])
  assert.equal(sent[1][3], sent[2][3])
  assert(!JSON.stringify(sent[2]).includes('secret'))
})
