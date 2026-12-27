// SPDX-License-Identifier: AGPL-3.0-only
import test from 'node:test'
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { qrCells, qrPath } from '../src/qr.ts'

// These codes were made by Apple's CoreImage generator (level M) from the same
// text, and its reader read them back. Ours must be the same, cell by cell.
const known = `
111111101110101111111
100000100100101000001
101110100111101011101
101110101101101011101
101110101110101011101
100000101001001000001
111111101010101111111
000000001101100000000
100010111101011111001
010011010001111011110
111101110101010010010
101110001110010010011
101000100110110100010
000000001000101011111
111111101010100010010
100000100101100110010
101110101101011100010
101110100111100111011
101110100101001011000
100000100010011000000
111111101000111001001`.trim()
const text = (value) => qrCells(value).map(row => row.map(Number).join('')).join('\n')
const short = (value) => createHash('sha256').update(text(value)).digest('hex').slice(0, 16)

test('a short text gives the known code', () => assert.equal(text('Keelstead'), known))

test('every size of the table gives the known code', () => {
  for (const [length, hash] of [[14, 'ca4e5f8669011ed0'], [26, '6b3c728f6da5c737'], [62, '9040f52bb1e8a298'], [106, '536f804ac066bd50'],
    [152, '05776ce767bdb1a4'], [213, 'f8a692e420006d88'], [287, '8c89cf96ef607e58'], [412, '1545cdf36ca5be9f']])
    assert.equal(short('x'.repeat(length)), hash, String(length))
  assert.throws(() => qrCells('x'.repeat(413)), RangeError)
})

// Read back by the same reader, with every mask.
test('an authenticator address gives the code that was read back', () => {
  const address = 'otpauth://totp/Keelstead:vps.example.com-vps.?algorithm=SHA1&digits=6&issuer=Keelstead&period=30&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ'
  assert.equal(short(address), '125e1c766fd7b8df')
  const { size, path } = qrPath(address)
  assert.equal(size, qrCells(address).length + 8)
  assert.match(path, /^(M\d+ \d+h1v1h-1z)+$/)
})
