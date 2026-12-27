import test from 'node:test'
import assert from 'node:assert/strict'
import { quoted, words } from '../dashboard/commands.js'
test('words that were read become the same words again', () => {
  for (const list of [['php', 'artisan', '--x=1'], ['a b', "it's", '', '$x', '"q"', '\\', 'a\\nb'], ['php', '-r', 'echo 1;']])
    assert.deepEqual(words(quoted(list)), list)
  assert.equal(quoted(['php', 'artisan', '--queue=a,b']), 'php artisan --queue=a,b')
})
