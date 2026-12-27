import test from 'node:test'
import assert from 'node:assert/strict'
import { domainNames, validName } from '../dashboard/domainReview.js'
import { nextRuns } from '../dashboard/cron.js'
import { line, lineError, words, tail } from '../dashboard/commands.js'
import { rowError, changes, problem } from '../dashboard/rules.js'
import { commandSteps, execution, runCommand } from '../review/commands.js'
import { initialise } from '../review/routes.js'

test('multiple domains, duplicates, www and invalid names', () => {
  assert.deepEqual(domainNames('shop.example, www.shop.example\nOTHER.EXAMPLE', true), [
    'shop.example',
    'www.shop.example',
    'other.example',
    'www.other.example'
  ])
  for (const bad of ['*.shop.example', 'shop.localhost', 'shop', 'a-.shop.com', 'http://shop.example'])
    assert.equal(validName(bad), false)
  assert.ok(validName('one.two.test'))
})
test('rules refuse overlap, loops, braces and health paths', () => {
  const c = initialise({ type: 0 }).draft
  const error = (path, dest) => rowError(c, 'rules', -1, { type: 'Rewrite', path, dest }, '/up')
  assert.match(error('/help', '/'), /overlap/)
  assert.match(error('/support', '/help'), /loop/)
  assert.match(error('/up', '/'), /health/)
  for (const path of ['/*', '/', '/a/../b', '/.well-known/*', '/x{y}']) assert.ok(error(path, '/'))
  assert.equal(error('/posts/*', '/news'), '')
  assert.ok(rowError(c, 'headers', -1, { type: 'Request', name: 'X-Test', value: '{host}' }))
  assert.equal(problem(c), '')
  c.limit = 0
  assert.match(problem(c), /request body/)
  assert.deepEqual(changes(['old', 'same'], ['new', 'same']), ['- old', '+ new'])
})
test('split quoted words, without expanding variables or executing commands', () => {
  assert.deepEqual(words("sh -c 'printf $HOME | sort'"), ['sh', '-c', 'printf $HOME | sort'])
  assert.deepEqual(words('php "one two" \'\''), ['php', 'one two', ''])
  assert.equal(words("php 'bad"), null)
  assert.ok(lineError(line('а'.repeat(2049)), 30))
  assert.ok(lineError(line('php', 31), 30))
  assert.ok(lineError(line('php\nphp'), 60))
  assert.equal(tail('a'.repeat(65536) + 'z').length, 65536)
})
test('failure leaves earlier outcomes intact and skips remaining commands', () => {
  const commands = execution({ migration: line('php migrate'), commands: [line('false'), line('php sync')] })
  commandSteps([], commands)
  const r = { commands, a: {}, step: 0 }
  runCommand(r)
  r.step = 1
  assert.equal(runCommand(r), 'commands')
  assert.deepEqual(
    commands.map((c) => c.state),
    ['done', 'command_failed', 'skipped']
  )
})
test('cron previews use UTC with named ranges, steps, lists and normal day matching', () => {
  const now = Date.parse('2026-12-28T07:00Z')
  assert.deepEqual(nextRuns('0,15 8-9 * DEC MON-FRI', now).times, [
    '2026-12-28 08:00',
    '2026-12-28 08:15',
    '2026-12-28 09:00'
  ])
  assert.equal(nextRuns('*/5 * * * *', now).times[0], '2026-12-28 07:05')
  assert.equal(nextRuns('0 0 1 * SUN', now).times[0], '2027-01-01 00:00')
  assert.equal(nextRuns('0 0 29 feb *', now).times[0], '2028-02-29 00:00')
  for (const expr of ['0 0 31 feb *', '@reboot', '0 24 * * *', '1 2 3 4 5 6', '*/0 * * * *'])
    assert.ok(nextRuns(expr, now).error)
})
