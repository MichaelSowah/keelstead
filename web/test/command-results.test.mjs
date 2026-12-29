import test from 'node:test'
import assert from 'node:assert/strict'
import { commandResult, runsCommands } from '../src/commandResults.ts'
import { updateView } from '../src/update.ts'
import { setupProblem, setupView } from '../src/setup.ts'
import { setupRequest, siteDraft } from '../dashboard/siteDraft.js'
import { line } from '../dashboard/commands.js'

const row = (more = {}) => ({ position: 1, migration: false, text: 'php sync', words: ['php', 'sync'], state: 'done', exitCode: 0, duration: 75, ...more })
const backup = '11111111-1111-4111-8111-111111111111'
test('the commands of a job show their time, exit code and output as text', () => {
  const r = commandResult({ operation: 'update', revision: 4, safetyBackup: backup, commands: [row({ position: 0, migration: true, output: '<b>x</b>', outputCut: true }), row({ state: 'running', exitCode: undefined, duration: undefined }), row({ duration: 0 })] })
  assert.deepEqual(r.commands.map((c) => c.duration), ['1 min 15 s', undefined, '0 s'])
  assert.deepEqual([r.creating, r.backupID, r.commands[0].output, r.commands[0].outputCut], [false, backup, '<b>x</b>', true])
  assert.equal(commandResult({ operation: 'setup', revision: 0, commands: [row()] }).creating, true)
  assert.equal(commandResult({ operation: 'activate', revision: 0, commands: [row()] }).creating, true)
})
test('commands that create files come first and have their own numbers', () => {
  const r = commandResult({ operation: 'rollback', revision: 4, commands: [row({ fileCommand: true }), row({ position: 0, migration: true }), row(), ...Array(18).fill(row())] })
  assert(runsCommands.includes('rollback'))
  assert.deepEqual(r.commands.slice(0, 3).map((c) => [!!c.fileCommand, c.position]), [[true, 1], [false, 0], [false, 1]])
})
test('a job without commands, or with something else, shows none', () => {
  for (const commands of [undefined, [], 'x', [{ ...row(), state: 'other' }], [{ ...row(), text: 1 }], [{ ...row(), output: {} }], Array(22).fill(row())])
    assert.equal(commandResult({ operation: 'update', revision: 1, commands }), null)
})
test('a failed command is no failed migration of the old kind', () => {
  const job = { state: 'failed', operation: 'update', resultCode: 'command_failed', next: 'deploy', stages: [] }
  assert.match(updateView(job, 'shop.test').text, /output says why/)
  assert.deepEqual(updateView(job, 'shop.test').actions, ['again', 'overview'])
  assert.match(setupView({ ...job, operation: 'setup', siteActive: true, next: 'continue' }, 'shop.test').text, /output says why/)
})
test('a new site sends its commands once, and then no migrate of its own', () => {
  const f = Object.assign(siteDraft(''), { type: 0, preset: 'Laravel', source: 'image', image: 'a/b:1', domain: 'a.test', database: true, migrate: true })
  assert.equal(setupRequest(f, 'x').migrate, true)
  assert.equal('commandSet' in setupRequest(f, 'x'), false)
  f.commandSet = { migration: line('php artisan migrate --force', 15), commands: [line('php sync', 2)] }
  assert.deepEqual([setupRequest(f, 'x').migrate, setupRequest(f, 'x').commandSet], [false, { migration: { text: 'php artisan migrate --force', limit: 15 }, commands: [{ text: 'php sync', limit: 2 }] }])
  f.commandSet = { migration: line('', 15), commands: [] }
  assert.deepEqual([setupRequest(f, 'x').migrate, 'commandSet' in setupRequest(f, 'x')], [false, false])
  assert.match(setupProblem({ code: 'invalid', field: 'commandSet' }), /command/)
  assert.match(setupProblem({ code: 'migration_target', field: 'commandSet' }), /database/)
})
