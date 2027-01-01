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
  writeFileSync(join(dir, 'signers'), 'ci ' + pair.publicKey + '\n')
  writeFileSync(join(dir, 'text'), 'a push')
  // Both files hold the public half, so only a signature shows that the private
  // half belongs to it. No agent and no file of this computer takes part. Signing
  // reads the file, and can end before it would take text from here.
  const run = (input, ...args) => execFileSync('ssh-keygen', args, { encoding: 'utf8', input, env: { PATH: process.env.PATH, HOME: dir }, stdio: ['pipe', 'pipe', 'pipe'] })
  try { run(undefined, '-Y', 'sign', '-f', join(dir, 'key'), '-n', 'ci', join(dir, 'text')) } catch (e) { if (e.code === 'ENOENT') return t.skip('needs ssh-keygen'); throw e }
  assert.match(run('a push', '-Y', 'verify', '-f', join(dir, 'signers'), '-I', 'ci', '-n', 'ci', '-s', join(dir, 'text.sig')), /Good "ci" signature/)
  assert.notEqual((await makeKey()).publicKey, pair.publicKey)
})
test('a browser without this kind of key says so', async () => {
  assert.equal(await makeKey({}), null)
  assert.equal(await makeKey({ subtle: { generateKey: async () => { throw new Error('not supported') } } }), null)
})
test('a private key in another form than the known one is not used', async () => {
  const real = globalThis.crypto
  const longer = { getRandomValues: (a) => real.getRandomValues(a), subtle: { generateKey: (...a) => real.subtle.generateKey(...a),
    exportKey: async (form, key) => { const v = await real.subtle.exportKey(form, key); return form === 'pkcs8' ? new Uint8Array([...new Uint8Array(v), ...new Uint8Array(35)]).buffer : v } } }
  assert.equal(await makeKey(longer), null)
})
