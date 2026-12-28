import test from 'node:test'
import assert from 'node:assert/strict'
import { ciDialog, addressErrors, ciReasons, ciState, ciLabel } from '../dashboard/ci.js'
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
test('CI accepts IPv6 literals without accepting an address with a URL or a path', () => {
  for (const host of ['::1', '2001:db8::2', '::ffff:192.0.2.1'])
    assert.equal(addressErrors(host, 22).host, '')
  for (const host of ['::zzz', '::1/app', 'https://[::1]', 'abcd:::1'])
    assert.ok(addressErrors(host, 22).host)
})
test('PHP reviews compare the current site memory and routing bytes, including decimal MB', () => {
  const a = sample()
  assert.equal(phpFacts(a, a.releases[0].phpSettings).memory.over, true)
  assert.match(phpFacts(a, a.releases[1].phpSettings).memory.text, /1 thread ×/)
  assert.equal(exceedsRoute(8, 8000000), true)
  assert.equal(exceedsRoute(8, 8388608), false)
  assert.equal(exceedsRoute(9, null), false)
})
