import test from 'node:test'
import assert from 'node:assert/strict'
import { validFolder, validServed, folderProblem, folderName, folderPath, folderPlace, folderControl, folderReview, folderRefusals, filesText } from '../src/folders.ts'
import { validSettings, validStaging, validRelease, deploymentActions } from '../src/api.ts'
import { validDetail, validCandidate } from '../src/deployments.ts'
import { jobName, jobResult } from '../src/presentation.ts'
import samples from './fixtures/deployment-reads.json' with { type: 'json' }

const files = { files: 12, bytes: 48210 }

test('folder names follow the server grammar and are never corrected', () => {
  for (const ok of ['', '.', 'public', 'dist/en-v1.2', 'a/b/c/d/e/f/g/h', '_site', 'x'.repeat(64)]) assert(validFolder(ok), ok)
  for (const bad of ['/public', 'public/', '..', 'a/../b', 'a//b', '.git', 'a b', 'a%2fb', 'a\\b', 'a\n', 'a/b/c/d/e/f/g/h/i',
    'x'.repeat(65), Array(4).fill('x'.repeat(50)).join('/'), null, 7, undefined]) {
    assert(!validFolder(bad), String(bad))
    if (typeof bad === 'string') assert.notEqual(folderProblem(bad), '', bad)
  }
  assert.equal(folderProblem('public'), '')
  assert.equal(folderProblem(''), '')
  assert.equal(folderProblem('/public'), 'Leave out the leading slash.')
  assert.equal(folderProblem(' public'), 'Remove the spaces.')
  assert.match(folderProblem('../public'), /inside the release/)
})

test('an unchosen folder is named, and paths join only for display', () => {
  assert.equal(folderName('', 'php'), 'Set by the image')
  assert.equal(folderName('', 'static'), 'Whole bundle')
  assert.equal(folderName('', 'proxy'), 'Whole bundle')
  assert.equal(folderName('.', 'php'), '. (release folder)')
  assert.equal(folderName('web', 'go'), 'web')
  assert.equal(folderPath('/app', 'web'), '/app/web')
  assert.equal(folderPath('/app', '.'), '/app')
  assert.equal(folderPath('/', 'web'), '/web')
  assert.equal(folderPath('', 'web'), 'web')
})

test('served files show a count and a size, or say that the list is unreadable', () => {
  assert.equal(filesText(files), '12 files · 47.1 KiB')
  assert.equal(filesText({ files: 1, bytes: 512 }), '1 file · 512 B')
  assert.equal(filesText({ files: 3, bytes: 5 * 1024 * 1024 }), '3 files · 5 MiB')
  assert.equal(filesText({ files: 0, bytes: 0 }), 'File list unavailable')
  assert(validServed(null) && validServed(files) && validServed({ files: 0, bytes: 0 }))
  for (const bad of [undefined, 3, [], { files: 1 }, { files: -1, bytes: 1 }, { files: 1.5, bytes: 1 }, { ...files, path: '/srv' }]) assert(!validServed(bad))
})

test('every read carries a folder in the fixed shape', () => {
  const { release, candidate, settings } = samples
  const id = release.environmentId
  const wrong = [{ folder: '/public' }, { folder: null }, { files: { files: 1 } }, { files: undefined }]
  for (const patch of wrong) {
    assert(!validDetail({ ...release, ...patch }, id, 3), JSON.stringify(patch))
    assert(!validCandidate({ ...candidate, candidate: { ...candidate.candidate, ...patch } }, id), JSON.stringify(patch))
  }
  assert(validSettings(settings))
  const folder = settings.folder
  for (const bad of [undefined, null, { ...folder, ready: 1 }, { ...folder, active: '../x' }, { ...folder, base: 'app' },
    { ...folder, base: '/a b' }, { ...folder, files: 2 }, { ...folder, host: '/srv' }]) assert(!validSettings({ ...settings, folder: bad }), JSON.stringify(bad))
  const r = { revision: 3, publishedAt: '2026-12-19T10:00:00Z', action: 'deploy', visibility: 'public', source: 'ci', live: true, folder: 'web', label: '' }
  assert(validRelease(r))
  assert(!validRelease({ ...r, folder: '/web' }))
  const artifact = { kind: 'static', runtime: '', digest: release.digest, folder: 'dist', files: null }
  const facts = { config: 1, revision: 2, egress: 'blocked', ledger: 'aligned', release: artifact, candidate: { ...artifact, folder: '', id, step: 'ready' } }
  const staging = { environment: 'staging', copy: null, production: null, facts }
  assert(validStaging(staging))
  assert(!validStaging({ ...staging, facts: { ...facts, release: { ...artifact, folder: undefined } } }))
  assert(!validStaging({ ...staging, facts: { ...facts, candidate: { ...facts.candidate, files: 'x' } } }))
})

test('the folder control says why it is locked and where to go next', () => {
  const site = (patch = {}, folder = {}) => ({ type: 'php', revision: 3, staging: true, private: false, stopped: false, copy: false, candidate: null,
    folder: { ready: true, active: 'public', base: '/app', files: null, ...folder }, ...patch })
  const open = folderControl(site())
  const reading = folderControl(site({ folder: null, loading: true }))
  assert.equal(reading.editable, false)
  assert.equal(reading.note, 'Reading the current folder…')
  assert.match(folderControl(site({ folder: null, loading: false })).note, /Could not read/)
  assert.deepEqual(folderControl(site({ loading: true })), open)
  assert.deepEqual([open.editable, open.value, open.next], [true, 'public', ''])
  // Production changes by promotion only.
  assert.deepEqual([folderControl(site({ staging: false, copy: true })).editable, folderControl(site({ staging: false, copy: true })).next], [false, 'staging'])
  assert.equal(folderControl(site({ staging: false })).next, 'copy')
  assert.equal(folderControl(site({ staging: false, revision: 0 })).next, '')
  assert.match(folderControl(site({ staging: false, revision: 0 })).note, /first deployment/)
  const old = folderControl(site({}, { ready: false }))
  assert.equal(old.editable, false)
  assert.equal(old.note, 'Upgrade the saved data on the server to choose a folder.')
  assert.equal(old.command, 'keelstead inventory upgrade --to=28')
  assert.equal(folderControl(site({ staging: false, copy: true }, { ready: false })).next, '')
  for (const locked of [{ stopped: true }, { private: true }, { candidate: { folder: 'web' } }, { folder: null }, { revision: 0 }]) {
    const c = folderControl(site(locked))
    assert.equal(c.editable, false, JSON.stringify(locked))
    assert.notEqual(c.note, '', JSON.stringify(locked))
  }
  const proxy = folderControl(site({ type: 'proxy' }, { active: '', base: '' }))
  assert.equal(proxy.editable, false)
  assert.match(proxy.note, /Upload files/)
  assert.match(proxy.command, /^keelstead site deploy DOMAIN --upstream=URL --files=DIR/)
  assert.equal(folderControl(site({ type: 'proxy' }, { active: '', base: '', files })).editable, true)
})

test('a review warns before files bypass the application sign-in', () => {
  const p = { currentFolder: '', folder: 'public', served: files }
  const r = folderReview(p, 'proxy', 'activate', false)
  assert.deepEqual(r.facts, [['Folder', 'No files → public'], ['Files served first', 'None → 12 files · 47.1 KiB']])
  const [w] = r.warnings
  assert.equal(w.title, '12 files · 47.1 KiB skip the application’s sign-in')
  assert.match(w.text, /Anyone .* download them without signing in/)
  // The unread count still warns.
  assert.match(folderReview({ ...p, served: { files: 0, bytes: 0 } }, 'proxy', 'activate', false).warnings[0].title, /skip the application’s sign-in/)
  // Discarding starts nothing.
  for (const verb of ['discard', 'stage-discard']) {
    assert.deepEqual(folderReview(p, 'proxy', verb, true).warnings, [])
    assert.deepEqual(folderReview({ currentFolder: 'public', folder: '', currentServed: files }, 'proxy', verb, true).warnings, [])
    assert.deepEqual(folderReview({ currentFolder: 'public', folder: '.' }, 'php', verb, true).warnings, [])
  }
})

test('a promotion says which files production stops serving', () => {
  const p = { currentFolder: 'public', folder: '', currentServed: files }
  const r = folderReview(p, 'proxy', 'stage-promote', false)
  assert.deepEqual(r.facts, [['Folder', 'public → No files'], ['Files served first', '12 files · 47.1 KiB → None']])
  assert.equal(r.warnings.length, 1)
  assert.equal(r.warnings[0].title, 'This removes 12 files · 47.1 KiB from production')
  assert.match(r.warnings[0].text, /The application answers those addresses/)
  assert.match(folderReview(p, 'proxy', 'activate', true).warnings[0].title, /from staging$/)
  const back = folderReview({ currentFolder: 'public', targetFolder: '', currentServed: files }, 'proxy', 'rollback', false)
  assert.deepEqual(back.facts, r.facts)
  assert.match(back.warnings[0].title, /^This removes 12 files/)
  // Files without a chosen folder are still the whole bundle.
  assert.deepEqual(folderReview({ ...p, served: files }, 'proxy', 'stage-promote', false).facts[0], ['Folder', 'public → Whole bundle'])
  assert.deepEqual(folderReview({ currentFolder: '', folder: '' }, 'proxy', 'activate', false).facts, [['Folder', 'No files']])
  assert.deepEqual(folderReview({ currentFolder: 'dist', folder: '' }, 'static', 'activate', false).facts, [['Folder', 'dist → Whole bundle']])
})

test('a review names an unchanged folder once and explains a first folder', () => {
  assert.deepEqual(folderReview({ currentFolder: 'web', folder: 'web' }, 'go', 'activate', false), { facts: [['Folder', 'web']], warnings: [] })
  assert.deepEqual(folderReview({}, 'php', 'memory', false), { facts: [], warnings: [] })
  assert.deepEqual(folderReview({ revision: 0, currentFolder: '', folder: 'public' }, 'php', 'stage-launch', true).facts, [['Folder', 'public']])
  const first = folderReview({ currentFolder: '', folder: 'dist', reload: true }, 'static', 'activate', true)
  assert.equal(first.warnings.length, 1)
  assert.match(first.warnings[0].text, /reloads Caddy once/)
  const php = folderReview({ currentFolder: 'public', folder: '.' }, 'php', 'stage-root', true)
  assert.match(php.warnings[0].text, /composer\.json/)
  assert.deepEqual(folderReview({ currentFolder: 'public', folder: '.' }, 'go', 'stage-root', true).warnings, [])
})

test('every folder refusal has words, in a dialog and as a job result', () => {
  const codes = ['folder_upgrade', 'folder_staging', 'folder_same', 'folder_files', 'folder_missing', 'folder_index', 'folder_health',
    'folder_link', 'folder_unreadable', 'folder_unsupported', 'folder_setting']
  assert.deepEqual(Object.keys(folderRefusals).sort(), codes.sort())
  for (const code of codes) assert.equal(jobResult('failed', code), folderRefusals[code])
  assert(deploymentActions.includes('stage-root'))
  assert.equal(jobName({ operation: 'stage-root', scope: 'site' }), 'Staging · Change folder')
})

test('the resolved folder reads as an image path, and never as a server path', () => {
  assert.equal(folderPlace('php', '/app', 'public'), 'Serves files from /app/public')
  // The base is not the document root, so an unchosen PHP folder has no path.
  assert.equal(folderPlace('php', '/app', ''), 'Serves files from the folder set by the image')
  assert.equal(folderPlace('go', '/app', ''), 'Starts in /app')
  assert.equal(folderPlace('go', '', ''), 'Starts in the folder set by the image')
  assert.equal(folderPlace('docker', '', 'web'), 'Starts in web, inside the image’s working directory')
  assert.equal(folderPlace('static', '', ''), 'Serves files from the whole bundle')
  assert.equal(folderPlace('static', '', '.'), 'Serves files from the whole bundle')
  assert.equal(folderPlace('proxy', '', 'assets'), 'Serves files from assets, inside the uploaded bundle')
})

test('a Node.js build starts in its project, not in a folder of the image', () => {
  const p = { revision: 1, currentFolder: '', folder: 'api' }
  assert.deepEqual(folderReview({ ...p, startChange: {} }, 'node', 'stage-root', true).facts, [['Folder', '. (release folder) → api']])
  assert.deepEqual(folderReview(p, 'node', 'stage-root', true).facts, [['Folder', 'Set by the image → api']])
})
