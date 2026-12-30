import test from 'node:test'
import assert from 'node:assert/strict'
import { pathProblem, ruleIssue, denyEveryone, protectionChanges, replacedNames } from '../dashboard/protection.js'

test('password exceptions require a specific literal path', () => {
  for (const path of ['/', '/*', '/a*b', '/{path}', '/a}', '/"quoted"', "/a'b", '/a/../b', '/%2F', '//', '/a\u200bb', '/a\u202eb', '/a\u0007']) {
    assert.equal(pathProblem(['/good', path]), path)
  }
  assert.equal(pathProblem(['/hooks/', '/webhooks/payment-1']), undefined)
})
test('equivalent IPv6 spellings match, and an exception affects only its own address family', () => {
  const ip = { id: 1, type: 'IP address', match: '2001:db8::1', action: 'Allow' }
  assert.match(ruleIssue({ ...ip, id: 2, match: '2001:0DB8:0:0:0:0:0:1' }, [ip]), /existing/)
  const v4 = { type: 'Network', match: '0.0.0.0/0', action: 'Deny' }
  const v6 = { ...v4, match: '::/0' }
  assert.match(denyEveryone([v4, ip]), /IPv4/)
  assert.match(denyEveryone([v6]), /IPv6/)
  assert.match(denyEveryone([v4, v6]), /Nobody/)
  assert.ok(!denyEveryone([v6, ip]))
})
test('one network written in two ways is one rule', () => {
  const rule = (match, id = 1) => ({ id, type: 'Network', match, action: 'Deny' })
  for (const [a, b] of [['192.0.2.5/24', '192.0.2.0/24'], ['2001:db8::1/32', '2001:DB8::/32'], ['10.1.2.3/0', '0.0.0.0/0'], ['::ffff:1.2.3.4/128', '::ffff:102:304/128']])
    assert.match(ruleIssue(rule(a, 2), [rule(b)]), /existing/, a)
  for (const [a, b] of [['192.0.2.0/24', '192.0.3.0/24'], ['192.0.2.0/24', '192.0.2.0/25'], ['0.0.0.0/0', '::/0'], ['2001:db8::/32', '2001:db9::/32']])
    assert.equal(ruleIssue(rule(a, 2), [rule(b)]), '', a)
})
test('a name that is removed and added again counts as a new password', () => {
  const before = { basic: true, cloudflare: false, filter: false, paths: [], exceptions: [], names: ['anna'] }
  const people = [{ name: 'anna', saved: false, replace: false }]
  const after = { ...before, cloudflare: true, replace: replacedNames(people, before.names) }
  assert.deepEqual(protectionChanges(before, after).looser, ['Replace password for anna'])
  assert.deepEqual(replacedNames([{ name: 'anna', saved: true, replace: false }], ['anna']), [])
})
