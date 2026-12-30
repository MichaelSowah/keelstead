import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  repositoryProblem,
  repositoryName,
  folderProblem,
  projectProblem,
  fileIdentity,
  fileRefusal
} from '../dashboard/project.js'
import { line, commandForm, list, setError } from '../dashboard/commands.js'
import { failures, preparation } from '../review/projects.js'
import { reactive } from 'vue'

test('A file review belongs to a particular project, commit and PHP image', () => {
  assert.equal(repositoryName('https://github.com/demo/test.git'), 'demo/test')
  assert.equal(repositoryProblem('demo/test'), '')
  assert.ok(repositoryProblem('https://example.com/origin/demo'))
  assert.ok(projectProblem('../site'))
  assert.equal(projectProblem('/api'), '')
  const form = {
    source: 'git',
    repository: 'me/api',
    branch: '',
    projectFolder: 'api',
    version: '8.5',
    commit: 'a'
  }
  for (const key of ['repository', 'branch', 'version', 'projectFolder', 'commit'])
    assert.notEqual(fileIdentity(form), fileIdentity({ ...form, [key]: 'other' }))
})
test('Writable paths cannot overlap or include the public root, project or vendor', () => {
  const rows = ['storage', 'bootstrap/cache'].map((path) => ({ path, kind: 'kept' }))
  for (const [path, error] of [
    ['storage/items', 'overlaps'],
    ['bootstrap', 'overlaps'],
    ['public', 'web_root'],
    ['vendor/lib', 'not_in_project'],
    ['../files', 'not_in_project'],
    ['public/uploads', '']
  ])
    assert.equal(folderProblem({ path }, rows, 'public'), error)
  // After the check the form knows the folders of the files.
  const known = { folders: ['data', 'a/b'], levels: 2 }
  for (const [path, error] of [['data', ''], ['Data', 'missing'], ['cache', 'missing'], ['a/b', ''], ['a/c', 'missing'], ['a/b/c', '']])
    assert.equal(folderProblem({ path }, [], 'public', known), error, path)
})
test('File commands keep their order before a migration, including after editing and refresh', () => {
  const saved = {
    set: 1,
    migration: line('php migrate'),
    commands: [line('php seed')],
    fileCommands: [line('php cache')]
  }
  const form = commandForm(saved)
  form.draft.fileCommands[0] = line('php compiled')
  assert.equal(commandForm({ ...saved, set: 2, fileCommands: [] }, form).newer, true)
  assert.deepEqual(
    list(form.draft).map((c) => c.text),
    ['php compiled', 'php migrate', 'php seed']
  )
  assert.ok(setError({ ...saved, fileCommands: [line('')] }))
})
test('All check refusals have a message and interrupted uploads resume from the same offset', (t) => {
  t.mock.timers.enable({ apis: ['setInterval'] })
  const s = { projects: { lose: true } },
    f = reactive({ source: 'files' }),
    m = preparation(s, f)
  m.send({ name: 'site.zip', size: 1400 })
  t.mock.timers.tick(800)
  const sent = m.upload.sent
  assert.equal(m.upload.state, 'lost')
  m.send()
  t.mock.timers.tick(110)
  assert.equal(m.upload.sent, sent + 100)
  t.mock.timers.tick(2000)
  assert.equal(m.upload.state, 'done')
  for (const code of failures) {
    s.projects.failure = code
    m.check()
    t.mock.timers.tick(1100)
    assert.equal(m.error.code, code)
    assert.ok(fileRefusal(m.error) && !fileRefusal(m.error).includes('undefined'))
  }
  m.check()
  m.stop()
  t.mock.timers.tick(2000)
  assert.equal(m.result, null)
  m.cancelUpload()
  assert.equal(f.file, '')
})

test('Unfamiliar or partial file refusals never leak missing values', () => {
  assert.equal(fileRefusal({ code: 'unexpected', message: 'Try later.' }), 'Try later.')
  assert.match(fileRefusal({ code: 'unexpected' }), /check failed/)
  for (const code of [...failures, 'toString']) assert.doesNotMatch(fileRefusal({ code }), /undefined|null/i)
  assert.match(fileRefusal({ code: 'disk_full', limit: 1048576, measured: 2097152 }), /1 MiB.*2 MiB/)
  assert.match(fileRefusal({ code: 'rate_limited', retryAt: '2026-12-28T10:20:30Z' }), /10:20 UTC/)
})
