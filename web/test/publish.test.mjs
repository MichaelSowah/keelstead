import test from 'node:test'
import assert from 'node:assert/strict'
import { openRequests, updateView } from '../src/update.ts'
import { actionPath, auditEvents, deploymentActions, validRelease } from '../src/api.ts'
import { jobName, releaseTitle } from '../src/presentation.ts'
import { domainError } from '../dashboard/siteDraft.js'
import { publishDialog, publishProblem } from '../src/publish.ts'

const id = '11111111-1111-4111-8111-111111111111'
const jobId = '22222222-2222-4222-8222-222222222222'
const site = { id, name: 'site-3f9a1c20.localhost', rev: 2 }
const plan = { action: 'publish', domain: site.name, newDomain: 'shop.example.org', dns: 'here', revision: 2, publish: false, requires: [], planDigest: 'b'.repeat(64) }

function server(...replies) {
  const calls = []
  const requests = openRequests(async (...args) => {
    calls.push(args)
    const r = replies.shift()
    if (r instanceof Error) throw r
    return r
  })
  const send = (more = {}, retry) => requests.send(site, 'publish', { domain: 'shop.example.org' }, new AbortController().signal, retry, '', more)
  return { calls, send, requests }
}

test('one confirmation checks the domain and submits once', async () => {
  const { calls, send } = server(plan, { jobId })
  assert.equal(await send(), jobId)
  assert.deepEqual(calls.map((x) => [x[0], x[3]]), [['publish', { domain: 'shop.example.org' }],
    ['publish', { domain: 'shop.example.org', expectedRevision: 2, planDigest: plan.planDigest }]])
})

test('a domain without DNS, or for another name, is never submitted', async () => {
  for (const [reply, code] of [[{ ...plan, dns: 'missing' }, 'dns_missing'], [{ ...plan, newDomain: 'other.example.org' }, 'stale_plan'],
    [{ ...plan, dns: 'nearby' }, 'stale_plan'], [{ ...plan, dns: undefined }, 'stale_plan'], [{ ...plan, domain: 'other.test' }, 'stale_plan']]) {
    const { calls, send } = server(reply)
    await assert.rejects(send(), { code })
    assert.equal(calls.length, 1)
  }
})

test('a domain that points elsewhere warns once', async () => {
  const away = { ...plan, dns: 'elsewhere' }
  const { calls, send } = server(away, away, { jobId })
  await assert.rejects(send(), { code: 'dns_elsewhere' })
  assert.equal(calls.length, 1)
  assert.equal(await send({ elsewhere: true }), jobId)
  assert.equal(calls.length, 3)
})

test('a lost reply repeats the same request', async () => {
  const { calls, send, requests } = server(plan, Object.assign(new Error('lost'), { status: 0 }), { jobId })
  await assert.rejects(send())
  assert.equal(requests.unanswered(site, 'publish'), true)
  assert.equal(await send({}, true), jobId)
  assert.deepEqual(calls[2].slice(3), calls[1].slice(3))
})

test('the dialog is the approved one, and keeps what was typed', () => {
  const check = (name) => domainError(name, (x) => /^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(x), (x) => x === 'taken.example.org')
  const d = publishDialog(site, check)
  assert.equal(d.title, 'Put site online?')
  assert.equal(d.text, 'Point your domain to this server. It will replace the temporary address and anyone can visit over HTTPS. A .test domain stays local to this server.')
  assert.equal(d.label, 'Put online')
  assert.deepEqual(d.facts, [['Private preview', site.name], ['Release', 'r2']])
  assert.deepEqual(d.fields, [['Domain']])
  const values = { Domain: ' Shop.Example.org ' }
  assert.equal(d.validate(values), '')
  assert.equal(values.Domain, 'shop.example.org')
  for (const bad of ['', 'shop', 'https://shop.example.org', site.name, 'taken.example.org']) assert.ok(d.validate({ Domain: bad }), bad)
  const again = publishDialog(site, check, 'shop.example.org', 'dns_missing')
  assert.equal(again.values.Domain, 'shop.example.org')
  assert.match(again.error, /does not point to a server yet/)
  assert.equal(again.text, d.text)
  const away = publishDialog(site, check, 'shop.example.org', 'dns_elsewhere')
  assert.equal(away.error, undefined)
  assert.match(away.text, /shop\.example\.org points to another address.*Cloudflare.*stays private/)
  assert.equal(away.label, 'Put online')
})

test('only a problem with the domain brings the dialog back', () => {
  for (const code of ['dns_missing', 'dns_elsewhere', 'dns_unavailable', 'domain_taken', 'invalid']) assert.ok(publishProblem(code), code)
  for (const code of ['stale_plan', 'site_stopped', 'candidate_pending', '', undefined, 'toString']) assert.equal(publishProblem(code), '', code)
})

test('progress and results say who can open the site', () => {
  const run = (name, state, more) => updateView({ operation: 'publish', state, resultCode: 'complete', revision: 2, waitCode: 'none', ...more }, name)
  assert.equal(run('shop.example.org', 'running').title, 'Putting shop.example.org online')
  assert.equal(run('shop.example.org', 'succeeded', { committedRevision: 3 }).text, 'shop.example.org is online over HTTPS.')
  // A reload knows only the current name of the site.
  assert.equal(run(site.name, 'running').title, 'Putting the site online')
  assert.equal(run(site.name, 'succeeded', { committedRevision: 3 }).text, 'The site is online over HTTPS.')
  for (const [code, words] of [['https_failed', /certificate/], ['dns_missing', /does not point/], ['dns_unavailable', /look up/], ['readiness_failed', /readiness/],
    ['publish_failed', /Try again/], ['settings_pending', /settings/i], ['domain_taken', /Another site/]]) {
    const v = run('shop.example.org', 'failed', { resultCode: code })
    assert.equal(v.kind, 'stopped')
    assert.match(v.text, /^The site is still private\. /)
    assert.match(v.text, words)
  }
  assert.equal(run('shop.example.org', 'cancelled').text, 'The site is still private. Nothing was changed.')
  const review = run('shop.example.org', 'review')
  assert.equal(review.kind, 'review')
  assert.doesNotMatch(review.text, /still private|is online/)
  assert.equal(run('shop.example.org', 'switched', { committedRevision: 3 }).text, 'shop.example.org is online over HTTPS. Check workers, the scheduler and cleanup before acknowledging this job.')
})

test('jobs, history and audit know the action', () => {
  assert(deploymentActions.includes('publish'))
  assert.equal(actionPath('publish', id), 'environments/' + id + '/publish/preview')
  assert.equal(actionPath('publish', id, jobId), 'environments/' + id + '/publish')
  assert(auditEvents.includes('publish.accepted') && auditEvents.includes('publish.transition'))
  assert.equal(jobName({ operation: 'publish' }), 'Put site online')
  assert.equal(releaseTitle({ label: '', action: 'publish', source: 'operator' }), 'Put online')
})
