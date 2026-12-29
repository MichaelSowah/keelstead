// What the console and the server must read the same way: a command line, a
// schedule, the answers of the site operations and their refusals.
import test from 'node:test'
import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { commandForm, databaseNote, finishedNote, lineError, line, words } from '../dashboard/commands.js'
import { failingJobs, nextRuns, reasonText, runLabel } from '../dashboard/cron.js'
import { certificateEnd, certificateIssue, certificateIssues, domainErrors, certificateStatus } from '../dashboard/domainReview.js'
import { routeMessage } from '../dashboard/rules.js'
import { actionPath, auditEvents, refusalDetails, validDomain, validLogPage, validSiteItem } from '../src/api.ts'
import { validCI } from '../src/deployments.ts'
import { auditAction, jobName, jobResult, unnamed } from '../src/presentation.ts'

const id = '11111111-1111-4111-8111-111111111111'
const key = '22222222-2222-4222-8222-222222222222'

test('a command line splits as the server splits it', () => {
  for (const [text, want] of [
    ['php artisan  migrate\t--force', ['php', 'artisan', 'migrate', '--force']],
    ['sh -c "echo \\"a\\" \\$HOME \\` \\\\ \\n"', ['sh', '-c', 'echo "a" $HOME ` \\ \\n']],
    ["a '\\n' \\'b", ['a', '\\n', "'b"]],
    ['a\\ b c""d \'\'', ['a b', 'cd', '']],
    ['echo überall 日本', ['echo', 'überall', '日本']]
  ]) assert.deepEqual(words(text), want, text)
  // Separators that look like a space, line ends, invisible and
  // direction-changing characters are no part of a command.
  for (const bad of ['a\u00a0b', 'a\nb', 'a\u200bb', 'a\u202eb', 'a\u0000b', 'a\u2003b', 'a\ud800b', '"open', 'end\\', "'x"])
    assert.equal(words(bad), null, JSON.stringify(bad))
  assert.equal(words('a '.repeat(128)).length, 128)
  assert.equal(words('a '.repeat(129)), null)
})
test('a refused line says what to change', () => {
  assert.match(lineError(line('php\u00a0artisan'), 30), /special spaces/)
  assert.match(lineError(line('a '.repeat(129)), 30), /128 words/)
  assert.match(lineError(line("php 'x"), 30), /quote/)
  assert.match(lineError(line("' ' x"), 30), /program/)
  assert.match(lineError(line('a\nb'), 30), /one line/)
  assert.equal(lineError(line('php -v'), 30), '')
})
test('a step needs a star or a range, as on the server', () => {
  assert.equal(nextRuns('5/15 * * * *').field, 0)
  assert.equal(nextRuns('0 0 * jan/2 *').field, 3)
  assert(nextRuns('5-59/15 * * * *').times)
  assert(nextRuns('0 0 * jan-dec/2 *').times)
  assert(nextRuns('00005 * * * *').error)
})
test('every state and reason of a run has a sentence, also an unknown one', () => {
  for (const state of ['running', 'waiting', 'ok', 'failed', 'timed_out', 'stopped', 'interrupted', 'skipped']) assert(runLabel[state], state)
  const known = ['overlap', 'busy', 'offline', 'deployment', 'operator', 'rollback', 'start_failed', 'program_missing'].map(reasonText)
  assert.equal(new Set(known).size, 8)
  for (const text of known) assert.match(text, /^[A-Z].*\.$/)
  assert.match(reasonText('clock_back'), /clock/)
  assert.equal(reasonText('something_new'), 'The server gave no known reason. Check the Keelstead logs.')
  assert.equal(reasonText(''), '')
})
test('names, certificates and rules each have one sentence', () => {
  for (const code of ['name_taken', 'domain_taken', 'invalid', 'not_found', 'dns_missing', 'dns_unavailable', 'certificate_waiting', 'not_covered', 'still_listed',
    'domain_limit', 'draft_expired', 'domain_failed', 'https_failed', 'needs_32', 'stale_plan', 'value_too_large',
    'key_mismatch', 'expired', 'chain_broken', 'key_protected', 'covers_other_site']) assert.match(domainErrors[code] || '', /^[A-Z].*(\.|--to=32)$/, code)
  for (const code of ['draft_changed', 'rule_health', 'rule_overlap', 'rule_loop', 'route_failed', 'not_connected', 'needs_32', 'stale_plan', 'routing_too_large', 'invalid'])
    assert.match(routeMessage({ code }, '/up'), /^[A-Z].*(\.|--to=32)$/, code)
  assert.equal(routeMessage({ code: 'new_code' }), 'The server refused this change. Nothing was applied.')
  assert.equal(certificateStatus({ status: 'invalid', source: 'imported', expiresAt: '2020-01-02T00:00:00Z' }), 'Expired 2 January')
})
test('requests go only to paths the server has', () => {
  for (const action of ['domain-add', 'domain-edit', 'domain-remove', 'domain-main', 'certificate-install', 'certificate-automatic', 'routing-apply',
    'commands-save', 'cron-save', 'cron-remove', 'cron-pause', 'cron-resume', 'worker-save']) {
    assert.equal(actionPath(action, id), 'environments/' + id + '/' + action + '/preview')
    assert.equal(actionPath(action, id, key), 'environments/' + id + '/' + action)
    assert.notEqual(jobName({ operation: action, scope: 'site' }), 'Other job')
    assert(auditEvents.includes(action + '.accepted'))
  }
  assert.equal(actionPath('routing/draft', id), 'environments/' + id + '/routing/draft')
  assert.equal(actionPath('cron/stop', id), 'environments/' + id + '/cron/stop')
  assert.equal(actionPath('cron/run', id, key), 'environments/' + id + '/cron/run')
  assert.equal(actionPath('cron/run', id), '', 'never without a key')
  assert.equal(auditAction({ event: 'cron.run', outcome: 'ok' }), 'Cron job started by hand')
  assert.equal(auditAction({ event: 'cron.stop', outcome: 'ok' }), 'Cron job stopped')
})
test('the reads accept what v0.4.4 adds and nothing malformed', () => {
  const row = { domain: 'a.test', status: 'issued', issuer: 'letsencrypt', expiresAt: '2027-01-01T00:00:00Z' }
  assert(validDomain(row))
  assert(validDomain({ ...row, name: 'a.test', main: true, mode: 'serve', source: 'imported', issuer: 'My own CA', status: 'renew_by_hand', dns: 'elsewhere', fingerprint: 'ab'.repeat(32) }))
  assert(validDomain({ ...row, status: 'waiting', issuer: '', expiresAt: null, mode: 'redirect', source: 'automatic', dns: 'unknown' }))
  for (const bad of [{ mode: 'x' }, { source: 'x' }, { status: 'x' }, { dns: 'x' }, { issuer: 'a\nb' }, { fingerprint: '<b>' }, { main: 1 }]) assert(!validDomain({ ...row, ...bad }), JSON.stringify(bad))
  const site = { id, domain: 'a.test', state: 'public-active', lastBackupAt: null, workers: 'none', environment: 'production' }
  assert(validSiteItem({ ...site, cronFailing: ['Report'] }))
  assert(!validSiteItem({ ...site, cronFailing: 'Report' }))
  const page = { status: 'ok', lines: [{ time: '2027-01-01T00:00:00Z', stream: 'cron', text: '[Report] done' }], nextCursor: '', truncated: false }
  assert(validLogPage(page, 100))
  const ci = { startedAt: '2027-01-01T00:00:00Z', visibility: 'local', expectedRevision: 1, committedRevision: 2, candidateStep: 'ready', routeStep: 'complete', digest: 'sha256:' + 'a'.repeat(64) }
  assert(validCI({ environmentId: id, items: [{ ...ci, code: 'ci_skipped_commands' }, ci] }, id))
  assert(!validCI({ environmentId: id, items: [{ ...ci, code: 'x' }] }, id))
})
test('a refusal can point at a row, and keeps nothing else', () => {
  assert.deepEqual(refusalDetails({ area: 'rules', row: 2, field: 'path', other: 'x' }), { area: 'rules', row: 2 })
  assert.deepEqual(refusalDetails({ area: '<b>', row: -1 }), {})
})
// The build of a release holds only this folder. The whole checkout runs it.
const alone = !existsSync(new URL('../../go.mod', import.meta.url))
test('every reason that the server names for a job has its sentence', { skip: alone && 'needs the server code' }, async () => {
  const go = (path) => readFile(new URL('../../internal/' + path, import.meta.url), 'utf8')
  const list = (await go('agent/reads.go')).split('switch reason {')[1].split('if migrated {')[0]
  const codes = [...list.matchAll(/"([a-z_0-9]+)"/g), ...(await go('site/tree.go')).matchAll(/F(?:ile|older)sError = "([a-z_]+)"/g)].map((m) => m[1])
  assert(codes.length > 90)
  for (const code of codes) {
    const said = jobResult('failed', code, '')
    assert(said !== unnamed && / .*[.:]/.test(said) && !(code.includes('_') && said.includes(code)), code + ': ' + said)
  }
})
test('the result of a job names what happened', () => {
  for (const code of ['command_failed', 'command_timeout', 'command_unknown', 'program_missing', 'commands_unapproved', 'migration_untested', 'migration_needs_deployment', 'job_running',
    'cron_unapproved', 'cron_limit', 'domain_failed', 'needs_32', 'domain_limit', 'certificate_waiting', 'key_mismatch', 'not_covered', 'expired', 'chain_broken', 'key_protected',
    'covers_other_site', 'still_listed', 'draft_changed', 'route_failed', 'rule_health', 'rule_overlap', 'rule_loop', 'not_connected', 'routing_too_large', 'definition_missing', 'not_online', 'not_running'])
    assert.match(jobResult('failed', code, 'update'), /^[A-Z`].* .*\.$|--to=32$/, code)
  assert.equal(jobResult('failed', 'some_new_code', 'update'), unnamed)
  // The same code means another thing on another screen.
  assert.match(jobResult('failed', 'name_taken', 'domain-add'), /domain/)
  assert.match(jobResult('failed', 'name_taken', 'cron-save'), /job/)
  assert.match(jobResult('failed', 'name_taken', 'database-create'), /database/)
})

test('a promotion that stopped after its migration says what stays and why', () => {
  for (const operation of ['update', 'rollback', 'stage-promote', 'restart']) assert.match(jobResult('failed', 'removal_pending', operation), /^Docker has not yet removed a version that failed\./)
  // The files of a promotion were checked for its staging copy.
  assert.match(jobResult('failed', 'prepared_changed', 'stage-promote'), /staging copy changed\. Nothing was promoted/)
  assert.match(jobResult('failed', 'file_command_failed', 'stage-promote'), /nothing was promoted/)
  assert.match(jobResult('failed', 'prepared_changed', 'update'), /Check the files again/)
  const said = (more) => jobResult('failed', 'migrated_not_switched', 'stage-promote', more)
  const main = 'The saved migration already ran on the production database, and its changes stay there. The old version is still online. No other command of the new version will run. '
  const backup = 'A verified backup was made before the migration. Find it under Backups.'
  assert.equal(said(), main + backup)
  assert.equal(said({ cause: 'readiness_failed' }), main + 'The new version did not pass its health check. ' + backup)
  assert.equal(said({ cause: 'checks_failed', failure: {} }), main + 'The new version did not pass its health check. ' + backup)
  assert.equal(said({ cause: 'readiness_failed', failure: { port: 3000, healthPath: '/up' } }), main + 'No answer on port 3000 at /up. ' + backup)
  assert.match(said({ cause: 'image_pull_failed' }), /Could not pull or verify/)
  // The word covers memory and network addresses.
  assert.match(said({ cause: 'capacity' }), /not enough memory or network addresses/)
  // Nothing may say that nothing was changed, and an unknown reason stays out.
  for (const cause of ['start_failed', 'storage', 'credential_refused', 'image_private', 'registry_unreachable', 'worker_drain_pending', 'job_running', 'program_missing', 'route_failed', 'newer_code', 'toString', '', 7, null]) {
    assert.doesNotMatch(said({ cause }), /nothing was|settings|_|draft|try again/i, String(cause))
    assert(said({ cause }).startsWith(main) && said({ cause }).endsWith(backup), String(cause))
  }
  assert.equal(said({ cause: 'newer_code' }), said())
})
test('a change that waited in vain for a cron job says so on its own screen', () => {
  for (const op of ['', 'update', 'restart', 'stop', 'publish', 'worker-save']) {
    assert.match(jobResult('failed', 'job_running', op), /^A cron job of this site was still running, so this change did not go through\. Stop the job or wait until it ends, then try again\.$/, op)
  }
  for (const op of ['activate', 'stage-activate']) assert.match(jobResult('failed', 'job_running', op), /cron job of this site was still running.*private release was kept.*try again/, op)
  assert.match(jobResult('failed', 'job_running', 'cron-remove'), /^This job is running/)
})
test('needs attention names an imported certificate before and after its end', () => {
  const row = (more) => ({ name: 'a.test', source: 'imported', status: 'issued', expiresAt: '2099-01-01', ...more })
  assert.equal(certificateIssue(row()), '')
  assert.equal(certificateIssue(row({ status: 'renew_by_hand' })), 'Replace certificate · a.test · 2099-01-01')
  assert.equal(certificateIssue(row({ status: 'invalid', expiresAt: '2026-01-02' })), 'Certificate expired · a.test · 2026-01-02')
  // Keelstead renews these itself, and this end may have another reason.
  assert.equal(certificateIssue(row({ status: 'invalid', expiresAt: '2026-01-02', source: 'automatic' })), '')
  assert.equal(certificateIssue(row({ status: 'invalid' })), '')
})
test('the list tells the end of a certificate of a site that was not opened', () => {
  const now = Date.parse('2026-12-27T12:00:00Z')
  const listed = (end, more) => certificateIssues({ certificateExpiresAt: certificateEnd(end), listedAt: 1, ...more }, now)
  assert.deepEqual(listed('2027-01-26T12:00:00Z'), ['Replace certificate · 2027-01-26'])
  assert.deepEqual(listed('2027-01-26T12:00:01Z'), [])
  assert.deepEqual(listed('2026-12-27T11:59:59Z'), ['Certificate expired · 2026-12-27'])
  for (const wrong of [undefined, null, '', 'soon', 7, {}, '2026', '2026-13-40T00:00:00Z']) {
    assert.deepEqual(listed(wrong), [])
    assert(validSiteItem({ id, domain: 'a.test', state: 'public-active', lastBackupAt: null, workers: 'none', environment: 'production', certificateExpiresAt: wrong }))
  }
  const row = (name, more) => ({ name, source: 'imported', status: 'renew_by_hand', expiresAt: '2027-01-05', fingerprint: 'ab', ...more })
  const page = (rows, more) => ({ ops: { domains: { loading: false, readAt: 2, rows, ...more } } })
  // An opened site has the names, and says each certificate once.
  const names = [row('a.test'), row('www.a.test'), row('b.test', { fingerprint: 'cd', expiresAt: '2027-01-09' })]
  const said = ['Replace certificate · a.test · 2027-01-05', 'Replace certificate · b.test · 2027-01-09']
  assert.deepEqual(listed('2027-01-05T00:00:00Z', page(names)), said)
  assert.deepEqual(listed('2027-01-05T00:00:00Z', { ...page(names), listedAt: 3 }), said)
  assert.deepEqual(listed('2027-01-05T00:00:00Z', page([], { loading: true })), ['Replace certificate · 2027-01-05'])
  // It was replaced after the site was read.
  assert.deepEqual(listed('2028-01-05T00:00:00Z', { ...page(names), listedAt: 3 }), [])
  assert.deepEqual(listed(undefined, { ...page(names), listedAt: 3 }), [])
  assert.deepEqual(listed('2027-01-07T00:00:00Z', page([row('a.test', { status: 'issued', expiresAt: '2028-01-05' })])), [])
  assert.deepEqual(certificateIssues({}, now), [])
})
test('needs attention takes the fresher answer about failing jobs', () => {
  const cron = (more) => ({ loading: false, locked: '', readAt: 2, rows: [{ name: 'Page', failing: true, runs: [] }], ...more })
  assert.deepEqual(failingJobs({ cronFailing: ['List'], listedAt: 1, ops: { cron: cron() } }), ['Page'])
  assert.deepEqual(failingJobs({ cronFailing: ['List'], listedAt: 3, ops: { cron: cron() } }), ['List'])
  for (const more of [{ loading: true }, { locked: 'x' }]) assert.deepEqual(failingJobs({ cronFailing: ['List'], listedAt: 1, ops: { cron: cron(more) } }), ['List'])
  assert.deepEqual(failingJobs({ cronFailing: ['List'], listedAt: 1 }), ['List'])
  // The design preview has only the page.
  assert.deepEqual(failingJobs({ ops: { cron: cron() } }), ['Page'])
  assert.deepEqual(failingJobs({}), [])
})
test('the update names the database only when the commands get it', () => {
  assert.equal(finishedNote('php a', { choose: true }), 'Already finished for this version: php a. It runs again with this deployment. Leave it out if it must not run twice.')
  assert.equal(finishedNote('php a', { promotion: true }), 'Already finished for this version: php a. Promoting again runs it again.')
  assert.match(databaseNote(true), /does not use its Keelstead database now.*If it uses its own.*no backup/)
  assert.match(databaseNote(false), /no database for this site.*If it uses its own.*no backup/)
})

test('commands that are saved while someone types never replace the typing', () => {
  const saved = (set, ...texts) => ({ set, migration: null, commands: texts.map((t) => line(t)) })
  const texts = (form) => form.draft.commands.map((c) => c.text)
  const type = (form, ...now) => ({ ...form, draft: { ...form.draft, commands: now.map((t) => line(t)) } })
  const send = (form) => ({ ...form, sent: [...form.sent, form.draft] })
  const look = (form) => [form.draft.set, texts(form), form.newer]
  const first = commandForm(saved(3, 'php a'))
  assert.deepEqual(look(first), [3, ['php a'], false])
  // Nothing was typed, so the form shows what is saved.
  assert.deepEqual(look(commandForm(saved(4, 'php x'), first)), [4, ['php x'], false])
  // This page saved b, and c was typed while that waited.
  const waiting = send(type(first, 'php b'))
  assert.deepEqual(look(commandForm(saved(4, 'php b'), waiting)), [4, ['php b'], false])
  const typed = commandForm(saved(4, 'php  b'), type(waiting, 'php c'))
  assert.deepEqual(look(typed), [4, ['php c'], false])
  // Going back to the commands of before is typing too.
  assert.deepEqual(look(commandForm(saved(4, 'php b'), type(waiting, 'php a'))), [4, ['php a'], false])
  // Two of its own changes end one after the other.
  const twice = commandForm(saved(4, 'php b'), type(send(type(waiting, 'php c')), 'php d'))
  assert.deepEqual(look(twice), [4, ['php d'], false])
  assert.deepEqual(look(commandForm(saved(5, 'php c'), twice)), [5, ['php d'], false])
  // Somebody else saved other commands. The page says so, and keeps the number
  // that the server refuses, until the person loads them.
  const other = commandForm(saved(6, 'php other'), typed)
  assert.deepEqual(look(other), [4, ['php c'], true])
  assert.deepEqual(look(commandForm(saved(6, 'php other'))), [6, ['php other'], false])
  // A line that is not finished yet is typing as well.
  assert.deepEqual(look(commandForm(saved(4, 'php b'), type(waiting, 'php "c'))), [4, ['php "c'], false])
  // The migration and the limits count too.
  const limit = type(waiting, 'php b')
  limit.draft.commands[0].limit = 9
  assert.equal(commandForm(saved(4, 'php b'), limit).draft.commands[0].limit, 9)
})
// The same lists as in internal/site/schedule_test.go.
test('a cron step larger than its range is refused, as on the server', () => {
  for (const [line, field] of [['*/61 * * * *', 0], ['0-59/90 * * * *', 0], ['10-20/12 * * * *', 0], ['* */25 * * *', 1], ['* * */32 * *', 2],
    ['* * * */13 *', 3], ['* * * * */8', 4], ['* * * * 0-7/8', 4], ['* * * * mon-fri/6', 4]]) assert.equal(nextRuns(line).field, field, line)
  for (const line of ['*/60 * * * *', '10-20/11 * * * *', '0 */24 * * *', '0 0 */31 * *', '0 0 1 */12 *', '0 0 * * */7', '0 0 * * mon-fri/5'])
    assert.equal(nextRuns(line).error, undefined, line)
})
