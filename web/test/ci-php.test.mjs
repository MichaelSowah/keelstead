import test from 'node:test'
import assert from 'node:assert/strict'
import { addressErrors, ciReasons, ciState, ciLabel } from '../dashboard/ci.js'
import { setupPhp, phpFacts, applyPhp } from '../review/php.js'
import { directiveProblem, phpProblem, memoryLine, phpValues } from '../dashboard/php.js'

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
  assert.match(phpFacts(a, v).at(-1)[1], /220 of 512/)
  applyPhp(a, v)
  assert.equal(phpFacts(a, v).length, 1)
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
