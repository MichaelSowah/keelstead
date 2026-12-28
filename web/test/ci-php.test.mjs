import test from 'node:test'
import assert from 'node:assert/strict'
import { ciDialog, addressErrors, addedKey, ciClosed, ciWaits, githubPages, ciReasons, ciState, ciLabel } from '../dashboard/ci.js'
import { setupPhp, applyPhp } from '../review/php.js'
import {
  phpFacts,
  exceedsRoute,
  directiveProblem,
  phpProblem,
  memoryLine,
  phpValues
} from '../dashboard/php.js'

test('CI distinguishes old and stopped keys, reported commits and refusal codes', () => {
  assert.equal(ciState({ state: 'old' }), 'Installed by hand')
  assert.match(ciState({ state: 'stopped', reason: 'went_online' }), /every visitor/)
  assert.match(ciLabel({ keyName: 'ci', commit: 'a1b2c3d' }), /a1b2c3d, reported by CI/)
  for (const k of [
    'upgrade_needed',
    'static',
    'proxy',
    'site_stopped',
    'stopped_key',
    'wrong_kind',
    'old_revision',
    'busy',
    'too_large',
    'disk_full',
    'vendor_missing',
    'archive_refused',
    'check_failed',
    'needs_operator'
  ])
    assert.ok(ciReasons[k])
  assert.ok(addressErrors('https://example.com', 22).host)
  assert.ok(addressErrors('host.example', 65536).port)
  assert.deepEqual(addressErrors('host.example', 2222), { host: '', port: '' })
})
function sample() {
  const site = { project: {}, ops: {}, settings: { 'Memory limit': '256 MB' }, releases: [{}, {}] }
  setupPhp(site, () => {})
  return site
}
test('PHP memory accounts for OPcache settings and the current site limit', () => {
  const a = sample(),
    m = a.ops.php
  const v = phpValues(m.rows)
  assert.match(memoryLine(m, v).text, /348 of 256/)
  assert.equal(memoryLine(m, v).over, true)
  assert.equal(memoryLine(m, v, 512).over, false)
  v.directives.push({ name: 'opcache.memory_consumption', value: 64 })
  assert.match(memoryLine(m, v).text, /284 of 256/)
  v.opcache = false
  assert.match(memoryLine(m, v).text, /220 of 256/)
  a.settings['Memory limit'] = '512 MB'
  assert.match(phpFacts(a, v).memory.text, /220 of 512/)
  applyPhp(a, v)
  assert.equal(phpFacts(a, v).changes.length, 0)
  assert.deepEqual(a.releases[0].phpSettings.directives, [])
})
test('PHP limits, unsupported directives, duplicates and all four field kinds', () => {
  const { rows, allowed } = sample().ops.php
  assert.equal(allowed.length, 22)
  for (const row of Object.values(rows).filter((r) => r.kind === 'number')) {
    assert.ok(phpProblem(row, row.min - 1))
    assert.equal(phpProblem(row, row.active), '')
    if (row.max) assert.ok(phpProblem(row, row.max + 1))
  }
  for (const [name, value] of [
    ['extension', 'imap'],
    ['session.name', '123'],
    ['default_charset', 'UTF7'],
    ['max_file_uploads', 101],
    ['display_errors', 'on']
  ]) {
    const item = { name, value }
    assert.ok(directiveProblem(item, [item], allowed))
  }
  const item = { name: 'precision', value: -1 }
  assert.equal(directiveProblem(item, [item], allowed), '')
  assert.ok(directiveProblem(item, [item, item], allowed))
})

test('CI confirmations match the password table for stopping, allowing and changing commands', () => {
  for (const [action, password, submit] of [
    ['stop', false, 'Stop key'],
    ['allow', true, 'Allow key'],
    ['enable', true, 'Turn on'],
    ['disable', false, 'Turn off']
  ]) {
    const spec = ciDialog(action, { name: 'release', reason: 'went_online' })
    assert.equal(spec.password, password)
    assert.equal(spec.submit, submit)
    if (action === 'allow' || action === 'stop') assert.match(spec.title, /release/)
    if (action === 'allow') assert.match(spec.text, /every visitor/)
  }
})
test('CI refuses IPv6, which GitHub has not, and an address with a URL or a path', () => {
  for (const host of ['host.example', '192.0.2.1', 'server']) assert.equal(addressErrors(host, 22).host, '')
  for (const host of ['::1', '2001:db8::2', '::ffff:192.0.2.1']) assert.match(addressErrors(host, 22).host, /no IPv6/)
  for (const host of ['', undefined, '::1/app', 'https://[::1]', 'https://host.example', 'host.example/app', 'a b']) {
    assert.match(addressErrors(host, 22).host, /without a URL/)
  }
})
test('CI on a staging copy says that there is no backup, before the password', () => {
  const words = 'Keelstead makes no backup of a staging copy.'
  const copy = ciDialog('enable', undefined, words)
  assert.equal(copy.noBackup, words)
  assert.doesNotMatch(copy.text, /backup/)
  assert.match(ciDialog('enable').text, /backup/)
  assert.equal(ciDialog('disable', undefined, words).noBackup, '')
  // It stops what runs now, too.
  assert.match(ciDialog('disable').text, /runs now/)
})
test('CI keeps the private key until its row is there, and refuses only for a reason', () => {
  const row = { id: 'b', name: 'github' }
  const sent = { previous: 'a', name: 'github' }
  assert.equal(addedKey({ created: 'b', keys: [row] }, sent), row)
  // The answer came, and the list comes one update later.
  for (const page of [{ busy: true }, { loading: true, created: 'b', keys: [row] }, { created: 'a', keys: [] }, { created: 'b', keys: [] }, { created: 'b' }, { created: 'b', keys: [{ id: 'b', name: 'other' }] }])
    assert.equal(addedKey(page, sent), 'waits')
  for (const page of [{ error: 'x' }, { locked: 'x' }, { reason: 'upgrade_needed' }]) assert.equal(addedKey({ created: 'b', keys: [row], ...page }, sent), 'refused')
  // A stopped site has its page, and what came is there.
  assert.equal(addedKey({ created: 'b', keys: [row], reason: 'site_stopped' }, sent), row)
})
test('CI closes the page only without an inventory or a container', () => {
  for (const reason of ['upgrade_needed', 'static', 'proxy']) assert(ciClosed({ reason }))
  for (const reason of ['', undefined, 'not_online', 'site_stopped']) assert(!ciClosed({ reason }))
  assert.equal(ciWaits({ reason: 'site_stopped' }), 'Start the site first.')
  assert.match(ciWaits({ ssh: 'accept_env' }), /SSH service/)
  assert.equal(ciWaits({}), '')
  assert.equal(ciLabel({ commit: 'a1b2c3d' }), 'Deployed by CI · a1b2c3d, reported by CI')
  assert.deepEqual(githubPages('team/shop'), { environment: 'https://github.com/team/shop/settings/environments', repository: 'https://github.com/team/shop/settings/secrets/actions' })
  assert.deepEqual(githubPages('https://evil.example/x'), {})
})
test('PHP reviews compare the current site memory and routing bytes, including decimal MB', () => {
  const a = sample()
  assert.equal(phpFacts(a, a.releases[0].phpSettings).memory.over, true)
  assert.match(phpFacts(a, a.releases[1].phpSettings).memory.text, /1 thread ×/)
  assert.equal(exceedsRoute(8, 8000000), true)
  assert.equal(exceedsRoute(8, 8388608), false)
  assert.equal(exceedsRoute(9, null), false)
})
