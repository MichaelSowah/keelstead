// The key for CI is made in the browser. OpenSSH must read what comes out.
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { makeKey } from '../src/sshKey.ts'

test('OpenSSH reads a key that was made with the crypto of the browser', async (t) => {
  const pair = await makeKey()
  assert.match(pair.publicKey, /^ssh-ed25519 [A-Za-z0-9+/]{68}$/)
  assert.match(pair.privateKey, /^-----BEGIN OPENSSH PRIVATE KEY-----\n(?:[A-Za-z0-9+/=]{1,70}\n)+-----END OPENSSH PRIVATE KEY-----\n$/)
  const dir = mkdtempSync(join(tmpdir(), 'ks-key-'))
  t.after(() => rmSync(dir, { recursive: true }))
  writeFileSync(join(dir, 'key'), pair.privateKey, { mode: 0o600 })
  let read
  try { read = execFileSync('ssh-keygen', ['-y', '-P', '', '-f', join(dir, 'key')], { encoding: 'utf8' }) } catch (e) { if (e.code === 'ENOENT') return t.skip('needs ssh-keygen'); throw e }
  assert.equal(read.trim().split(' ').slice(0, 2).join(' '), pair.publicKey)
  assert.notEqual((await makeKey()).publicKey, pair.publicKey)
})
test('a browser without this kind of key says so', async () => {
  assert.equal(await makeKey({}), null)
  assert.equal(await makeKey({ subtle: { generateKey: async () => { throw new Error('not supported') } } }), null)
})
