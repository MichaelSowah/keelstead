import test from 'node:test'
import assert from 'node:assert/strict'
import { pathProblem, ruleIssue, denyEveryone } from '../dashboard/protection.js'

test('password exceptions require a specific literal path', () => {
  for (const path of ['/', '/*', '/a*b', '/{path}', '/a}', '/"quoted"', "/a'b", '/a/../b', '/%2F', '//']) {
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
