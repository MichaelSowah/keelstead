import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { validBackupList, validRecoveryPoint } = await vite.ssrLoadModule('/src/api.ts')
const { keptFolders, keptLines, retireText } = await vite.ssrLoadModule('/src/keptFiles.ts')

const point = { id: '11111111-1111-4111-8111-111111111111', completedAt: '2026-12-28T10:00:00Z', sizeBytes: 5, offsite: false, check: 'passed' }
const file = (path, saved = false) => ({ path, reason: saved ? 'changed' : 'link', text: saved ? 'saved while it changed' : 'not saved: a link', saved })
const folder = (more) => ({ site: 'shop.test', folder: 'storage', count: 0, notSaved: 0, changed: 0, files: [], ...more })

test('a backup names what it lacks and what changed, each with its own number', () => {
  const kept = [folder({ count: 5, notSaved: 3, changed: 2, files: [file('app/link'), file('a.log', true), file('b.log', true)] }), folder({ folder: 'media', notSaved: 1000, files: [file('<b>\u202egpj')] })]
  assert.deepEqual(keptLines({ ...point, kept, keptMore: 2 }), [
    { text: '1,003 files were not saved', files: [{ path: 'storage/app/link', text: 'not saved: a link' }, { path: 'media/<b>�gpj', text: 'not saved: a link' }], more: '1,001 files more · 2 more folders are not listed' },
    { text: '2 files changed while they were saved', files: [{ path: 'storage/a.log', text: 'saved while it changed' }, { path: 'storage/b.log', text: 'saved while it changed' }], more: '2 more folders are not listed' }
  ])
  // Only the list of the server has backups of several sites.
  assert.equal(keptLines({ kept }, true)[0].files[0].path, 'shop.test · storage/app/link')
  assert.deepEqual(keptLines({ kept: [folder({ notSaved: 1, changed: 1, files: [file('x')] })], keptMore: 1 }).map((l) => [l.text, l.more]),
    [['1 file was not saved', '1 more folder is not listed'], ['1 file changed while it was saved', '1 file more · 1 more folder is not listed']])
})
test('a backup without such files shows nothing', () => {
  assert.deepEqual([keptLines(point), keptLines({ kept: [] }), keptLines({ kept: [folder()] })], [[], [], []])
})
test('numbers and names of such files are checked like the rest of a backup', () => {
  const list = (kept, more = {}) => validBackupList({ schedule: null, scheduleStats: null, items: [{ ...point, kept, ...more }] })
  assert(validRecoveryPoint(point) && list([folder({ files: [file('x')] })], { keptMore: 3 }))
  for (const kept of [null, {}, [null], [folder({ notSaved: -1 })], [folder({ changed: '2' })], [folder({ files: null })], [folder({ files: [null] })],
    [folder({ files: [{ ...file('x'), saved: 'no' }] })], [folder({ files: [{ ...file('x'), path: 5 }] })], [folder({ folder: undefined })], [folder({ site: 1 })]]) assert(!list(kept))
  assert(!list([], { keptMore: -1 }))
})
test('the kept folders of a retired site are named as text, and never as uploads', () => {
  assert.equal(keptFolders({}), '')
  assert.equal(keptFolders({ kept: [] }), '')
  assert.equal(keptFolders({ kept: ['storage', 'app/\u202edata'] }), ' Kept folders with data: storage, app/\ufffddata.')
})
test('retiring a site from files does not promise what the clean-up removes', () => {
  const image = 'Traffic will stop for this domain. The name can be reused. Files, databases, history and backups remain. External services keep running.'
  const files = 'Traffic will stop for this domain. The name can be reused. The online version, kept folders, databases, history and backups remain. Earlier versions, and checked files that were never deployed, are removed later. External services keep running.'
  assert.equal(retireText(undefined), image)
  assert.equal(retireText({ project: undefined, loading: false, unread: false }), image)
  assert.equal(retireText({ project: { version: '8.5' }, loading: false }), files)
  // Before the answer is there, and without one, nothing more is promised.
  assert.equal(retireText({ project: undefined, loading: true }), files)
  assert.equal(retireText({ project: undefined, loading: false, unread: true }), files)
})
