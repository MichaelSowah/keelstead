import test from 'node:test'
import assert from 'node:assert/strict'
import { needs, releaseDigest, releaseLabel, updateView, validStages } from '../src/update.ts'
import { jobName, jobResult, waitReasons } from '../src/presentation.ts'
import { deploymentActions } from '../src/api.ts'

const digest = 'sha256:' + 'a'.repeat(64)
const stages = (...states) => ['backup', 'download', 'test', 'switch'].map((id, i) => ({ id, state: states[i] }))
const job = (state, resultCode, list, more) => ({ operation: 'update', state, resultCode, revision: 7, waitCode: 'none', stages: list, ...more })

test('the server alone decides what a review asks for', () => {
  assert.deepEqual(needs([]), { domain: false, password: false })
  assert.deepEqual(needs(['domain']), { domain: true, password: false })
  assert.deepEqual(needs(['password']), { domain: false, password: true })
  assert.deepEqual(needs(['domain', 'password']), { domain: true, password: true })
  // A missing or unknown list must stop the review, never lower the bar.
  for (const bad of [undefined, null, true, 'domain', ['consent'], ['domain', 'domain'], ['password', 'domain']])
    assert.equal(needs(bad), null, JSON.stringify(bad))
})

test('a release image names a digest from the approved repository', () => {
  const repo = 'ghcr.io/team/shop'
  assert.deepEqual(releaseDigest(digest, repo), { digest })
  assert.deepEqual(releaseDigest(' ' + repo + '@' + digest + ' ', repo), { digest })
  assert.deepEqual(releaseDigest(repo + ':1.4@' + digest, repo), { digest })
  assert.match(releaseDigest('', repo).error, /Enter the release image/)
  // A tag still needs its digest from the registry.
  assert.deepEqual(releaseDigest(' ' + repo + ':1.4', repo), { image: repo + ':1.4' })
  assert.match(releaseDigest(repo, repo).error, /tag or digest/)
  assert.match(releaseDigest('ghcr.io/team/other@' + digest, repo).error, /ghcr\.io\/team\/shop/)
  assert.match(releaseDigest('ghcr.io/team/shop-two@' + digest, repo).error, /ghcr\.io\/team\/shop/)
  assert.match(releaseDigest('ghcr.io/team/other:1', repo).error, /ghcr\.io\/team\/shop/)
  assert.match(releaseDigest('sha256:abc', repo).error, /digest/)
  assert.match(releaseDigest(digest, '').error, /Approve/)
})

test('stages keep the server’s fixed order and codes', () => {
  assert(validStages(stages('skipped', 'done', 'running', 'pending')))
  assert(!validStages(undefined))
  assert(!validStages(stages('done', 'done', 'done')))
  assert(!validStages(stages('done', 'done', 'done', 'finished')))
  assert(!validStages(stages('done', 'done', 'done', 'done').reverse()))
})

test('a running update shows each stage and why it waits', () => {
  const v = updateView(job('running', '', stages('done', 'running', 'pending', 'pending')), 'shop.test')
  assert.equal(v.kind, 'working')
  assert.equal(v.title, 'Updating shop.test')
  assert.deepEqual(v.steps.map(s => s.label),
    ['Backing up the site', 'Getting the new version', 'Testing the update privately', 'Switching visitors to the update'])
  assert.deepEqual(v.steps.map(s => s.note), ['Done', 'Working…', '', ''])
  assert.deepEqual(v.actions, [])
  const waiting = updateView(job('waiting', '', stages('pending', 'pending', 'pending', 'pending'), { waitCode: 'another_site' }), 'shop.test')
  assert.equal(waiting.text, 'Waiting for another site’s change to finish.')
  // A backup that was not asked for is not a stage.
  assert.equal(updateView(job('running', '', stages('skipped', 'running', 'pending', 'pending')), 'x').steps.length, 3)
})

test('a failed update reports what happened without guessing which revision is live', () => {
  const health = updateView(job('failed', 'readiness_failed', stages('skipped', 'done', 'failed', 'skipped'), { next: 'deploy' }), 'shop.test')
  assert.equal(health.title, 'The private health check failed')
  assert.equal(health.text, 'No traffic was switched.')
  assert.deepEqual(health.actions, ['again', 'overview'])
  const ready = updateView(job('failed', 'ready_to_continue', stages('done', 'done', 'done', 'failed'), { next: 'continue', candidateId: '22222222-2222-4222-8222-222222222222' }), 'shop.test')
  assert.deepEqual(ready.actions, ['continue', 'keep'])
  assert.doesNotMatch(ready.text, /still on revision|r7/)
  const pull = updateView(job('failed', 'image_pull_failed', stages('done', 'failed', 'skipped', 'skipped'), { next: 'deploy' }), 'shop.test')
  assert.doesNotMatch(pull.text, /still on revision|r7/)
  assert.match(pull.text, /pull or verify/)
  // Refused before the first stage: none of them failed.
  const early = updateView(job('failed', 'stale_plan', stages('skipped', 'skipped', 'skipped', 'skipped')), 'shop.test')
  assert.deepEqual([early.title, early.steps.map((x) => x.state)], ['The site changed during the update', ['skipped', 'skipped', 'skipped']])
  const changed = updateView(job('failed', 'stale_plan', stages('skipped', 'failed', 'skipped', 'skipped'), { next: 'deploy' }), 'shop.test')
  assert.equal(changed.title, 'The site changed during the update')
  assert.deepEqual(changed.actions, ['overview'])
  // The site moved on: neither the server nor the page offers a choice.
  const later = updateView(job('failed', 'ready_to_continue', stages('done', 'done', 'done', 'failed')), 'shop.test')
  assert.deepEqual(later.actions, ['overview'])
  assert.match(later.text, /no longer waiting/)
  assert.doesNotMatch(later.text, /Continue|Keep|still on revision|r7/)
})

test('an unproven result is never offered again', () => {
  for (const state of ['review', 'incompatible', 'unknown']) {
    const v = updateView(job(state, 'interrupted', stages('done', 'done', 'unknown', 'unknown')), 'shop.test')
    assert.equal(v.kind, 'review')
    assert.match(v.text, /Do not try again/)
    assert.deepEqual(v.actions, ['job'])
    assert.doesNotMatch(v.text, /still on revision/)
  }
  const switched = updateView(job('switched', 'start_failed', stages('done', 'done', 'done', 'done'), { committedRevision: 8 }), 'shop.test')
  assert.match(switched.text, /Revision r8 is online/)
  assert.deepEqual(switched.actions, ['job'])
  const done = updateView(job('succeeded', 'complete', stages('done', 'done', 'done', 'done'), { committedRevision: 8 }), 'shop.test')
  assert.equal(done.kind, 'done')
  assert.equal(done.text, 'Revision r8 is online.')
})

test('update jobs have words everywhere jobs are listed', () => {
  assert(deploymentActions.includes('update'))
  assert.equal(jobName({ operation: 'update', scope: 'site' }), 'Deploy update')
  assert.equal(waitReasons.another_site, 'Waiting for another site’s change to finish.')
  assert.match(jobResult('failed', 'ready_to_continue'), /Continue/)
})

test('one click reviews and submits once, and a retry repeats the same request', async () => {
  const { oneRequest } = await import('../src/update.ts')
  const site = { id: '11111111-1111-4111-8111-111111111111', name: 'shop.test', rev: 7 }
  const jobId = '22222222-2222-4222-8222-222222222222'
  const plan = { action: 'restart', domain: 'shop.test', revision: 7, candidateId: '', publish: false, requires: [], planDigest: 'b'.repeat(64) }
  const signal = new AbortController().signal
  const calls = []
  let replies = [plan, { jobId }]
  const send = async (...args) => {
    calls.push(args)
    const r = replies.shift()
    if (r instanceof Error) throw r
    return r
  }
  let ask = oneRequest(send, site, 'restart', {})
  assert.equal(await ask.run(signal), jobId)
  assert.deepEqual(calls[0].slice(0, 2).concat(calls[0].slice(3)), ['restart', site.id, {}])
  assert.deepEqual(calls[1][3], { expectedRevision: 7, planDigest: plan.planDigest })
  assert.match(calls[1][4], /^[0-9a-f-]{36}$/)

  // The reply was lost: the same key and body go out again, with no new review.
  calls.length = 0
  replies = [plan, Object.assign(new Error('lost'), { status: 0 }), { jobId }]
  ask = oneRequest(send, site, 'restart', {})
  await assert.rejects(ask.run(signal))
  assert.equal(ask.uncertain, true)
  assert.equal(await ask.run(signal), jobId)
  assert.equal(calls.length, 3)
  assert.deepEqual(calls[2].slice(3), calls[1].slice(3))

  // A definite refusal is not uncertain. The next click reviews again.
  calls.length = 0
  replies = [plan, Object.assign(new Error('changed'), { status: 409, code: 'stale_plan' }), plan, { jobId }]
  ask = oneRequest(send, site, 'restart', {})
  await assert.rejects(ask.run(signal))
  assert.equal(ask.uncertain, false)
  await ask.run(signal)
  assert.equal(calls.length, 4)
  assert.notEqual(calls[3][4], calls[1][4])

  // Anything that needs the operator, or names another site, is never submitted.
  for (const bad of [{ requires: ['password'] }, { requires: undefined }, { publish: true }, { domain: 'other.test' },
    { revision: 8 }, { action: 'stop' }, { planDigest: '' }, { candidateId: jobId }]) {
    calls.length = 0
    replies = [{ ...plan, ...bad }]
    await assert.rejects(oneRequest(send, site, 'restart', {}).run(signal), JSON.stringify(bad))
    assert.equal(calls.length, 1)
  }
})

test('only an explicit retry repeats a request whose reply was lost', async () => {
  const { openRequests } = await import('../src/update.ts')
  const site = { id: '11111111-1111-4111-8111-111111111111', name: 'shop.test', rev: 7 }
  const jobId = '22222222-2222-4222-8222-222222222222'
  const plan = { action: 'update', domain: 'shop.test', revision: 7, publish: false, requires: [], planDigest: 'b'.repeat(64) }
  const signal = new AbortController().signal
  const lost = () => Object.assign(new Error('lost'), { status: 0 })
  const calls = []
  let replies = []
  const requests = openRequests(async (...args) => {
    calls.push(args)
    const r = replies.shift()
    if (r instanceof Error) throw r
    return r
  })
  replies = [plan, lost(), lost(), { jobId }]
  await assert.rejects(requests.send(site, 'update', { digest: 'A' }, signal))
  assert.equal(requests.unanswered(site, 'update'), true)
  assert.equal(requests.unanswered(site, 'restart'), false)
  await assert.rejects(requests.send(site, 'update', { digest: 'A' }, signal, true))
  assert.equal(await requests.send(site, 'update', { digest: 'A' }, signal, true), jobId)
  assert.equal(calls.length, 4)
  assert.deepEqual(calls[3].slice(3), calls[1].slice(3))
  assert.equal(requests.unanswered(site, 'update'), false)

  // Leaving the form and choosing another version is a new request.
  calls.length = 0
  replies = [plan, lost(), plan, { jobId }]
  await assert.rejects(requests.send(site, 'update', { digest: 'A' }, signal))
  await requests.send(site, 'update', { digest: 'B' }, signal)
  assert.equal(calls.length, 4)
  assert.equal(calls[3][3].digest, 'B')
  assert.notEqual(calls[3][4], calls[1][4])
})

test('continuing and keeping the current version end with a clear result', () => {
  const run = (operation, state, more) => updateView({ operation, state, resultCode: 'complete', revision: 7, waitCode: 'none', ...more }, 'shop.test')
  assert.equal(run('activate', 'succeeded', { committedRevision: 8 }).text, 'Revision r8 is online.')
  assert.equal(run('discard', 'running').title, 'Keeping the current version')
  const kept = run('discard', 'succeeded')
  assert.equal(kept.kind, 'done')
  assert.equal(kept.text, 'Update cancelled. Revision r7 is unchanged.')
  assert.equal(run('restart', 'succeeded', { committedRevision: 8 }).text, 'Restarted. Revision r8 is online.')
  assert.equal(run('start', 'succeeded').text, 'shop.test is online again.')
  const failed = run('restart', 'failed', { resultCode: 'readiness_failed' })
  assert.equal(failed.title, 'The restart didn’t finish')
  assert.doesNotMatch(failed.text, /still on revision|r7/)
  assert.match(failed.text, /readiness checks/)
  assert.doesNotMatch(failed.text, /waiting copy/)
  assert.equal(run('restart', 'cancelled').text, 'The restart was cancelled.')
  assert.match(run('restart', 'failed', { resultCode: 'worker_drain_pending' }).text, /A worker is still finishing a job\. Nothing was switched\. Activate or discard the waiting copy/)
  assert.doesNotMatch(run('start', 'failed').text, /still on revision/)
})

test('a commit message becomes a label that the server takes', () => {
  assert.equal(releaseLabel('Fix the cart\n\nMore\u202e'), 'Fix the cart  More')
  assert.equal([...releaseLabel('é😀'.repeat(100))].length, 128)
})
