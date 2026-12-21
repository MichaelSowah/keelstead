import test from 'node:test'
import assert from 'node:assert/strict'
import { validSettings } from '../src/api.ts'
import { validDetail, validCandidate, validCI, readCandidate, readRelease, readCI } from '../src/deployments.ts'
import samples from './fixtures/deployment-reads.json' with { type: 'json' }

const { release, candidate, empty, ci, settings } = samples
const id = release.environmentId

test('a private candidate and the committed release have independent identities', () => {
  assert(validDetail(release, id, 3))
  assert(validCandidate(candidate, id))
  assert(validCandidate(empty, empty.environmentId))
  assert.notEqual(candidate.candidate.digest, release.digest)
  assert(!validDetail(release, id, 2))
  assert(!validDetail(release, empty.environmentId, 3))
  assert(!validCandidate(candidate, empty.environmentId))
  for (const patch of [{ digest: 'private/app:latest' }, { runtime: 'PHP 8.5.2 extensions Core' },
    { address: 'private' }, { image: 'private' }, { kind: 'proxy' }, { digest: 'sha256:abc' }]) {
    assert(!validDetail({ ...release, ...patch }, id, 3))
    assert(!validCandidate({ ...candidate, candidate: { ...candidate.candidate, ...patch } }, id))
  }
  for (const kind of ['static', 'proxy', 'image']) assert(validDetail({ ...release, kind, runtime: '' }, id, 3))
  for (const runtime of ['Node.js v26.15.1', 'Node.js v24.24.0', 'Go 1.26.12']) assert(validDetail({ ...release, runtime }, id, 3))
  assert(!validCandidate({ ...candidate, candidate: { ...candidate.candidate, step: 'discarded' } }, id))
})

test('CI separates a committed switch during drain from a failed attempt', () => {
  assert(validCI(ci, ci.environmentId))
  assert(!validCI(ci, id))
  const [draining, failed] = ci.items
  assert.equal(draining.committedRevision, 4)
  assert.equal(failed.committedRevision, 0)
  for (const items of [Array(26).fill(draining), [null], [{ ...failed, actor: 'private' }],
    [{ ...failed, routeStep: 'private' }], [{ ...failed, startedAt: '2026-02-30T00:00:00Z' }]])
    assert(!validCI({ ...ci, items }, ci.environmentId))
})

test('configured memory remains distinct from observed and unknown limits', () => {
  assert(validSettings(settings))
  assert.notEqual(settings.memoryMiB, settings.liveMemoryMiB)
  assert(validSettings({ ...settings, liveMemoryMiB: null }))
  for (const liveMemoryMiB of [0, -1, '512', 0.5, undefined]) assert(!validSettings({ ...settings, liveMemoryMiB }))
})

test('deployment reads are GET only and reject late replies', async (t) => {
  const calls = []
  const controller = new AbortController()
  const bodies = [release, candidate, ci, empty]
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    calls.push([url, options.method || 'GET'])
    if (calls.length === 4) controller.abort()
    return Response.json(bodies.shift())
  })
  assert.deepEqual(await readRelease(id, 3, controller.signal), release)
  assert.deepEqual(await readCandidate(id, controller.signal), candidate)
  assert.deepEqual(await readCI(ci.environmentId, controller.signal), ci)
  await assert.rejects(readCandidate(empty.environmentId, controller.signal), { name: 'AbortError' })
  assert.deepEqual(calls, [id + '/releases/3', id + '/candidate', ci.environmentId + '/ci', empty.environmentId + '/candidate']
    .map(s => ['/api/v1/environments/' + s, 'GET']))
})

test('approved source reads accept only the selected environment and fixed fields', async () => {
  const { validSources } = await import('../src/deployments.ts')
  for (const s of [samples.sources, samples.proxy]) {
    assert(validSources(s, s.environmentId))
    assert(!validSources(s, empty.environmentId))
    assert(!validSources({ ...s, credentials: 'private' }, s.environmentId))
    assert(!validSources({ ...s, truncated: true }, s.environmentId))
  }
  for (const repository of ['registry.test/team:latest', 'user@registry.test/team', 'a/b\nc'])
    assert(!validSources({ ...samples.sources, repository }, id))
  const s = samples.proxy
  const origin = s.origins[0]
  assert(validSources({ ...s, active: origin }, s.environmentId))
  assert(!validSources({ ...s, active: { ...origin, address: '127.0.0.1:12001' } }, s.environmentId))
  assert(!validSources({ ...samples.sources, active: origin }, samples.sources.environmentId))
  for (const origins of [[{ ...origin, address: '127.0.0.1:12001' }], [origin, origin], Array(26).fill(origin)])
    assert(!validSources({ ...s, origins }, s.environmentId))
  assert(validSources({ ...s, origins: [{ url: 'https://origin.example.com', address: '1.1.1.1:443' }] }, s.environmentId))
})
