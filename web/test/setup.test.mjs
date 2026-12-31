import test from 'node:test'
import assert from 'node:assert/strict'
import { creates, imageProblem, setupProblem, setupsReady, setupUpgrade, setupView } from '../src/setup.ts'
import { migrationNote, reviewed, updateView } from '../src/update.ts'
import { auditEvents, Failure } from '../src/api.ts'
import { jobName, jobTarget } from '../src/presentation.ts'
import { previewAddress, selectPreset, selectType, setupBytes, setupRequest, siteDraft, suppliedNames, validateDraft } from '../dashboard/siteDraft.js'

const digest = 'sha256:' + 'a'.repeat(64)
const [job, draft, site] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const names = ['register', 'repository', 'database', 'variables', 'check', 'migrate', 'online', 'workers', 'schedule']
const stages = (...states) => names.map((id, i) => ({ id, state: states[i] || states.at(-1) }))
const setup = (state, resultCode, list, more) =>
  ({ id: job, operation: 'setup', state, resultCode, revision: 0, waitCode: 'none', stages: list, siteActive: true, domain: 'shop.test', ...more })
function form(type = 'Laravel') {
  const f = siteDraft(previewAddress())
  selectType(f, type === 'Laravel' ? 'PHP' : type)
  if (type === 'Laravel') selectPreset(f, type)
  return Object.assign(f, { source: 'image', image: ' ghcr.io/team/shop:1.0 ', domain: 'shop.test' })
}

test('only sites that the server can run are created', () => {
  assert(creates(form()) && creates(form('PHP')))
  assert(creates({ ...form(), private: true }))
  assert(creates({ ...form(), source: 'git' }) && creates({ ...form('PHP'), source: 'files' }))
  assert(!creates({ ...form('PHP'), preset: 'Symfony', source: 'git' }))
  assert(!creates({ ...form('PHP'), preset: 'Symfony' }))
  assert(!creates({ ...form('PHP'), preset: 'WordPress' }))
  assert(!creates({ ...form('PHP'), preset: 'WooCommerce' }))
  assert(creates({ ...form('Go'), source: 'image' }) && creates({ ...form('Go'), source: 'files' }) && !creates({ ...form('Go'), source: 'git' }))
  for (const source of ['image', 'git', 'files']) assert(creates({ ...form('Python'), source }), source)
})

test('the request holds exactly what the form shows', () => {
  const f = form()
  f.vars = [{ name: 'MAIL_PASSWORD', value: 'é"' }]
  assert.deepEqual(setupRequest(f, digest), {
    type: 'php', preset: 'laravel', access: 'public', domain: 'shop.test', image: 'ghcr.io/team/shop:1.0', digest,
    port: 8080, healthPath: '/up', folder: 'public', memoryMiB: 512, database: true, migrate: true,
    encryptionKey: { mode: 'generate' }, variables: [{ name: 'MAIL_PASSWORD', value: 'é"', secret: true }],
    workers: 0, scheduler: false, dailyBackup: '02:00'
  })
  // The limit is checked on the same text that is sent.
  assert.equal(setupBytes(f), new TextEncoder().encode(JSON.stringify(setupRequest(f, digest))).length)
  const plain = form('PHP')
  Object.assign(plain, { workers: 3, scheduler: true, daily: false })
  const sent = setupRequest(plain, digest)
  assert.equal('encryptionKey' in JSON.parse(JSON.stringify(sent)), false)
  assert.deepEqual([sent.preset, sent.migrate, sent.workers, sent.scheduler, sent.dailyBackup], ['generic php', false, 0, false, ''])
})

test('the engine and name are sent only when they were chosen', () => {
  const sent = (more) => setupRequest({ ...form(), ...more }, digest)
  const keys = (x) => ['databaseEngine', 'databaseName'].filter((k) => k in x).map((k) => x[k])
  assert.deepEqual(keys(sent()), [])
  assert.deepEqual(keys(sent({ databaseEngine: 'mysql', databaseName: ' shop ' })), ['mysql', 'shop'])
  assert.deepEqual(keys(sent({ databaseName: 'shop' })), ['shop'])
  assert.deepEqual(keys(sent({ databaseEngine: 'mysql', databaseName: 'shop', database: false })), [])
  const checked = (databaseName, more) => validateDraft({ ...form(), databaseName, ...more }, () => '')
  assert.match(checked('Shop-1'), /Database name.*lowercase/)
  assert.match(checked('postgres'), /Database name/)
  assert.equal(checked('Shop-1', { database: false }), '')
  assert.deepEqual([checked(''), checked(' shop ')], ['', ''])
})

test('a setup that cannot use its database says why', () => {
  const text = (code) => setupView(setup('failed', code, stages('done', 'done', 'failed', 'skipped')), 'shop.test').text
  assert.match(text('engine_missing'), /keelstead database install mysql/)
  assert.match(text('mysql_driver_missing'), /pdo_mysql/)
})

test('a private site is sent with its address instead of a domain', () => {
  const sent = setupRequest({ ...form(), private: true, previewAddress: 'site-3f9a1c20.localhost:9443' }, digest)
  assert.deepEqual([sent.access, sent.address, 'domain' in sent], ['private', 'site-3f9a1c20.localhost', false])
  assert.match(setupProblem(new Failure(409, 'address_expired')), /temporary address expired.*try again/i)
})

test('a private site is never said to be online', () => {
  const name = 'site-3f9a1c20.localhost'
  const view = (state, code, list, more) => setupView(setup(state, code, list, { domain: name, ...more }), name)
  const done = view('succeeded', 'complete', stages('done'))
  assert.equal(done.text, 'Your private preview is ready.')
  assert.equal(done.steps[6].label, 'Opening your private preview')
  const at = (i, code) => view('failed', code, names.map((id, n) => ({ id, state: n < i ? 'done' : n === i ? 'failed' : 'skipped' })), { next: 'continue' })
  assert.equal(at(4, 'readiness_failed').title, 'Your private preview isn’t ready')
  assert.match(at(4, 'readiness_failed').text, /Finished steps are kept/)
  assert.equal(at(7, 'start_failed').title, 'Your private preview is ready, but setup isn’t finished')
  assert.match(at(6, 'switch_failed').text, /private preview could not be opened/)
  const update = (operation, state, more) => updateView({ operation, state, resultCode: 'complete', revision: 7, committedRevision: 8, waitCode: 'none', ...more }, name)
  assert.equal(update('update', 'succeeded').text, 'Revision r8 is ready in your private preview.')
  assert.equal(update('restart', 'succeeded').text, 'Restarted. Revision r8 is ready in your private preview.')
  assert.equal(update('start', 'succeeded').text, 'Your private preview is running again.')
  const run = update('update', 'running', { stages: ['backup', 'download', 'test', 'switch'].map((id) => ({ id, state: 'pending' })) })
  assert.equal(run.steps.at(-1).label, 'Updating the preview')
  for (const x of [done, ...[4, 5, 6, 7, 8].map((i) => at(i, 'start_failed')), update('update', 'succeeded'), update('update', 'switched'), update('update', 'failed'), update('start', 'running')])
    assert.doesNotMatch([x.title, x.text, ...x.steps.map((s) => s.label)].join(' '), /online|visitors|traffic/i)
})

test('a refusal names the limit and the variable, never a value', () => {
  const say = (code, variable = '') => setupProblem(new Failure(400, code, 0, variable))
  assert.match(say('value_too_large', 'CERT'), /CERT.*16 KiB/)
  assert.match(say('too_many_variables'), /500/)
  assert.match(say('setup_too_large'), /64 KiB/)
  assert.match(say('managed_setting', 'PGHOST'), /PGHOST/)
  assert.match(say('migration_target', 'DB_HOST'), /DB_HOST.*turn off/)
  assert.match(say('draft_expired'), /Try again/)
  assert.match(say('setup_upgrade'), /keelstead inventory upgrade --to=29/)
  assert.match(say('domain_taken'), /domain/)
  for (const code of ['image_not_found', 'image_private', 'wrong_platform', 'registry_unreachable']) assert(imageProblem(code), code)
  assert.match(imageProblem('image_private'), /does not exist or is private/)
  assert.equal(setupsReady(28), false)
  assert.equal(setupsReady(29), true)
  assert.equal(setupUpgrade, 'keelstead inventory upgrade --to=29')
})

test('creation shows its own stages in order', () => {
  const v = setupView(setup('running', '', stages('done', 'done', 'running', 'pending')), 'shop.test')
  assert.equal(v.kind, 'working')
  assert.equal(v.title, 'Creating shop.test')
  assert.equal(v.done, 2)
  assert.deepEqual(v.steps.slice(1, 4).map((x) => [x.label, x.note]),
    [['Approving the source', 'Done'], ['Creating your database', 'Working…'], ['Saving your variables', '']])
  assert.match(setupView(setup('waiting', '', stages('pending'), { waitCode: 'paused' }), 'x').text, /paused/)
  const done = setupView(setup('succeeded', 'complete', stages('done')), 'shop.test')
  assert.deepEqual([done.kind, done.text], ['done', 'Your site is online.'])
  // A list this page cannot read is not shown as progress.
  assert.deepEqual(setupView(setup('running', '', [{ id: 'other', state: 'done' }]), 'x').steps, [])
})

test('a stopped setup says what is kept and how to go on', () => {
  const at = (i, code, more) => setupView(setup('failed', code,
    names.map((id, n) => ({ id, state: n < i ? 'done' : n === i ? 'failed' : 'skipped' })), { next: 'continue', ...more }), 'shop.test')
  const health = at(4, 'readiness_failed')
  assert.equal(health.title, 'The site didn’t go online')
  assert.match(health.text, /did not answer its health check/)
  assert.match(health.text, /finished steps are kept/i)
  // Every usual cause is named, because the server cannot tell them apart.
  for (const cause of [/port/, /0\.0\.0\.0/, /without root/, /\/tmp/]) assert(health.hints.some((x) => cause.test(x)), cause)
  assert.match(health.hints.join(' '), /Deployments/)
  assert.deepEqual(health.actions, ['continue', 'overview'])
  assert.equal(health.check, 'Check the image')
  assert.equal(health.hints.length, 4)
  // A site from files has no image of its own. Only the server knows it, and an
  // older one does not say it.
  for (const code of ['readiness_failed', 'start_failed']) for (const i of [4, 6]) {
    // The form for a ZIP has no Project folder.
    for (const filesFrom of ['github', 'zip', 'ci']) {
      const files = at(i, code, { filesFrom })
      assert.equal(files.check, 'Check the files')
      assert.deepEqual(files.hints, [
        'The served folder must hold the start page, usually index.php.',
        ...(filesFrom === 'github' ? ['Project folder must name the folder that holds your project, if it is not at the top.'] : []),
        'The health path must answer without a sign-in or a redirect.',
        'To change the folders, retire this site and create it again.'
      ])
      assert.deepEqual({ ...files, check: '', hints: [] }, { ...at(i, code), check: '', hints: [] })
    }
    for (const filesFrom of [true, '', 'somewhere', undefined]) assert.deepEqual(at(i, code, { filesFrom }), at(i, code))
  }
  assert.deepEqual(at(5, 'migration_failed', { filesFrom: 'zip' }).hints, [])
  assert.match(at(4, 'pdo_pgsql_missing').text, /pdo_pgsql/)
  const tables = at(5, 'migration_failed')
  assert.match(tables.text, /some tables may have changed/)
  assert.match(tables.text, /Nothing was put online/)
  assert.doesNotMatch(tables.text, /backup/)
  assert.match(at(5, 'migration_failed', { safetyBackup: draft }).text, new RegExp('The backup made before it is ' + draft))
  // It is online from here on, whatever failed later.
  const late = at(7, 'start_failed')
  assert.equal(late.title, 'Your site is online, but setup isn’t finished')
  assert.doesNotMatch(late.text, /Nothing was put online/)
  assert.deepEqual(late.hints, [])
  // Another setup took over, so this page offers nothing.
  assert.deepEqual(at(7, 'start_failed', { next: '' }).actions, ['overview'])
})

test('a health page that failed can be corrected where the setup continues', () => {
  const at = (stage, more, code = 'readiness_failed') => setupView(setup('failed', code,
    names.map((id, n) => ({ id, state: n < names.indexOf(stage) ? 'done' : id === stage ? 'failed' : 'skipped' })), { next: 'continue', filesFrom: 'zip', ...more }), 'shop.test')
  const failure = { port: 8080, healthPath: '/status', status: 500 }
  for (const stage of ['check', 'migrate', 'online']) {
    const v = at(stage, { failure })
    assert.match(v.text, /answered HTTP 500 on port 8080 at \/status/)
    // The port of Keelstead's own image is no choice.
    assert.deepEqual(v.correct, { healthPath: '/status' })
    assert.deepEqual(v.hints, ['The application reported an error. Check its variables and its writable folders.'])
  }
  assert.deepEqual(at('check', { failure, filesFrom: '' }).correct, { healthPath: '/status', port: 8080 })
  assert.match(at('check', { failure: { ...failure, status: 404 } }).hints[0], /no page at this health path/)
  assert.match(at('check', { failure: { ...failure, status: 302 } }).hints[0], /without a sign-in or a redirect/)
  assert.equal(at('check', { failure: { ...failure, status: undefined } }).hints.length, 3)
  assert.equal(at('check', { failure, next: '' }).correct, undefined)
  assert.equal(at('check', {}).correct, undefined)
  assert.equal(at('migrate', { failure }, 'migration_failed').correct, undefined)
})

test('a setup that never registered its site can be changed and sent again', () => {
  const v = setupView(setup('failed', 'domain_taken', undefined, { siteActive: false, domain: '' }), 'shop.test')
  assert.match(v.text, /Nothing was created/)
  assert.deepEqual(v.actions, ['change'])
  const refused = setupView(setup('failed', 'stale_plan', undefined, { operation: 'setup-continue', next: 'continue' }), 'shop.test')
  assert.doesNotMatch(refused.text, /Nothing was created/)
  assert.deepEqual(refused.actions, ['continue', 'overview'])
  for (const state of ['review', 'unknown', 'incompatible']) {
    const x = setupView(setup(state, 'interrupted', stages('done', 'unknown')), 'shop.test')
    assert.equal(x.kind, 'review')
    assert.match(x.text, /Do not try again/)
    assert.deepEqual(x.actions, ['job'])
  }
})

test('a request is reviewed, checked and sent once with the same key', async () => {
  const plan = { action: 'setup', draftId: draft, planDigest: 'b'.repeat(64), publish: false, requires: [] }
  const signal = new AbortController().signal
  const calls = []
  let replies = []
  const send = async (...x) => {
    calls.push(x)
    const r = replies.shift()
    if (r instanceof Error || r instanceof Failure) throw r
    return r
  }
  const ask = (more) => reviewed(send, { id: '', action: 'setup', selection: { form: 1 }, accept: (p) => p.action === 'setup',
    body: (p) => ({ draftId: p.draftId, planDigest: p.planDigest }), ...more })
  replies = [plan, new Failure(0), { jobId: job, environmentId: site }]
  const one = ask()
  await assert.rejects(one.run(signal))
  assert(one.uncertain)
  assert.equal((await one.run(signal)).jobId, job)
  assert.deepEqual(calls[1].slice(3), calls[2].slice(3))
  assert.deepEqual(calls[1][3], { draftId: draft, planDigest: plan.planDigest })

  // A password is asked for by the server, sent apart and never repeated.
  calls.length = 0
  replies = [{ ...plan, requires: ['password'] }]
  await assert.rejects(ask().run(signal), (e) => e.code === 'review_required' && e.plan.requires[0] === 'password')
  replies = [{ ...plan, requires: ['password'] }, undefined, new Failure(502), { jobId: job }]
  calls.length = 0
  const locked = ask({ id: site, operation: 'setup-continue', password: 'typed' })
  await assert.rejects(locked.run(signal))
  await locked.run(signal)
  assert.deepEqual(calls.map((x) => x[0]), ['setup', 'reauth', 'setup', 'setup'])
  assert.deepEqual(calls[1][3], { environmentId: site, operation: 'setup-continue', planDigest: plan.planDigest, password: 'typed' })
  assert.equal(calls[1][4], calls[2][4])
  assert(!JSON.stringify([calls[0], calls[2], calls[3]]).includes('typed'))

  // A wrong password is a clear refusal. The next try reviews again.
  replies = [{ ...plan, requires: ['password'] }, new Failure(403, 'reauth_denied')]
  const wrong = ask({ id: site, operation: 'setup-continue', password: 'wrong' })
  await assert.rejects(wrong.run(signal), { code: 'reauth_denied' })
  assert.equal(wrong.uncertain, false)

  // Missing values, a public service, or another plan are never submitted.
  for (const [bad, code] of [[{ missing: ['MAIL_PASSWORD'] }, 'review_required'], [{ missingKey: true }, 'review_required'],
    [{ publish: true }, 'review_required'], [{ requires: ['domain'] }, 'review_required'], [{ action: 'other' }, 'stale_plan'], [{ planDigest: 'x' }, 'stale_plan']]) {
    calls.length = 0
    replies = [{ ...plan, ...bad }]
    await assert.rejects(ask({ password: 'x' }).run(signal), { code })
    assert.equal(calls.length, 1)
  }
})

test('an update that runs migrations shows that stage and names its backup', () => {
  const list = (...states) => ['backup', 'download', 'test', 'migrate', 'switch'].map((id, i) => ({ id, state: states[i] }))
  const base = { operation: 'update', revision: 7, waitCode: 'none' }
  const run = updateView({ ...base, state: 'running', stages: list('done', 'done', 'done', 'running', 'pending') }, 'shop.test')
  assert.equal(run.steps[3].label, 'Running database migrations')
  const failed = updateView({ ...base, state: 'failed', resultCode: 'migration_failed', next: 'deploy', safetyBackup: draft,
    stages: list('done', 'done', 'done', 'failed', 'skipped') }, 'shop.test')
  assert.equal(failed.title, 'The database update failed')
  assert.doesNotMatch(failed.text, /still on revision|r7/)
  assert.match(failed.text, /some tables may have changed/)
  assert(failed.text.includes(draft))
  assert.deepEqual(failed.actions, ['again', 'overview'])
  // The tables did change, so a later stop must say so too.
  const later = updateView({ ...base, state: 'failed', resultCode: 'worker_drain_pending', next: 'deploy', safetyBackup: draft,
    stages: list('done', 'done', 'done', 'done', 'failed') }, 'shop.test')
  assert.match(later.text, /migrations finished/)
  assert(later.text.includes(draft))
})

test('migrations that cannot run say why and never look like a success', () => {
  const list = (...states) => ['backup', 'download', 'test', 'migrate', 'switch'].map((id, i) => ({ id, state: states[i] }))
  for (const [resultCode, words] of [['artisan_missing', /no artisan file/], ['migration_target', /No migration ran.*database Keelstead created/]]) {
    const stopped = updateView({ operation: 'update', revision: 7, waitCode: 'none', state: 'failed', resultCode, next: 'deploy',
      stages: list('done', 'done', 'done', 'failed', 'skipped') }, 'shop.test')
    assert.match(stopped.text, words)
    assert.doesNotMatch(stopped.text, /still on revision|r7/)
    const site = setupView(setup('failed', resultCode, names.map((id, n) => ({ id, state: n < 5 ? 'done' : n === 5 ? 'failed' : 'skipped' })), { next: 'continue' }), 'shop.test')
    assert.match(site.text, words)
    assert.deepEqual(site.actions, ['continue', 'overview'])
  }
  assert.equal(migrationNote('ready'), '')
  assert.match(migrationNote('own_connection'), /own database settings/)
  assert.match(migrationNote('unverified'), /could not check/)
})

test('creation has words in jobs and the audit list', () => {
  assert.equal(jobName({ operation: 'setup', scope: 'site' }), 'Create site')
  assert.equal(jobName({ operation: 'setup-continue', scope: 'site' }), 'Continue site setup')
  assert.equal(jobTarget({ operation: 'setup', state: 'failed', scope: 'site', siteActive: false, domain: '' }), 'New application')
  for (const op of ['setup', 'setup-continue']) for (const step of ['accepted', 'transition']) assert(auditEvents.includes(op + '.' + step))
  assert(auditEvents.includes('preview.open'))
  assert(suppliedNames(form()).includes('DATABASE_URL'))
})

test('each request goes to its own address and only names a real site', async () => {
  const { actionPath } = await import('../src/api.ts')
  assert.equal(actionPath('images/lookup', ''), 'images/lookup')
  assert.equal(actionPath('address', ''), 'environments/address')
  assert.equal(actionPath('address', site), '')
  assert.equal(actionPath('open', site), 'environments/' + site + '/open')
  assert.equal(actionPath('open', ''), '')
  assert.equal(actionPath('setup', ''), 'environments/setup/preview')
  assert.equal(actionPath('setup', '', job), 'environments/setup')
  assert.equal(actionPath('setup/continue', site), 'environments/' + site + '/setup/continue/preview')
  assert.equal(actionPath('setup/continue', site, job), 'environments/' + site + '/setup/continue')
  assert.equal(actionPath('register', ''), 'environments/preview')
  assert.equal(actionPath('reauth', site, job), 'reauth')
  assert.equal(actionPath('job-cancel', site), 'jobs/' + site + '/cancel')
  assert.equal(actionPath('env-set/cancel', site), 'environments/' + site + '/env-set/cancel')
  assert.equal(actionPath('host-backup', '', job), 'server/host-backup')
  assert.equal(actionPath('update', site), 'environments/' + site + '/update/preview')
  for (const bad of [['setup', site], ['setup/continue', ''], ['update', ''], ['update', '../x'], ['host-backup', site], ['login', ''], ['setup', '', 'key']])
    assert.equal(actionPath(...bad), '', bad.join())
})
