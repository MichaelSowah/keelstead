import { test } from 'node:test'
import assert from 'node:assert/strict'
import { staticBuild } from '../review/builds.js'
import { staticVersion, removingVersions, choosePublicFolder, spaHint } from '../dashboard/staticSite.js'
import { siteDraft, selectType, setupRequest, validateDraft } from '../dashboard/siteDraft.js'
import { fileRefusal } from '../dashboard/project.js'

test('static sites default to Everyone with a domain and omit all container settings', () => {
  const form = siteDraft('site-example.localhost:9443')
  selectType(form, 'PHP')
  form.private = true
  selectType(form, 'Static')
  assert.equal(form.private, false)
  assert.equal(
    validateDraft(form, () => 'Domain required'),
    'Domain required'
  )
  Object.assign(form, { repository: 'team/docs', branch: '', root: 'docs', domain: 'demo.test' })
  assert.equal(
    validateDraft(form, () => ''),
    ''
  )
  const expected = {
    type: 'static',
    access: 'public',
    preparedId: 'ready',
    folder: 'docs',
    spa: false,
    domain: 'demo.test',
    dailyBackup: '02:00'
  }
  assert.deepEqual(setupRequest(form, 'ready'), expected)
  form.private = true
  const request = setupRequest(form, 'ready')
  assert.equal(request.access, 'private')
  assert.equal(request.address, 'site-example.localhost')
  assert.ok(!('domain' in request))
})
test('only the selected static folder supplies the index, missing page and fallback', () => {
  const form = { file: 'multi.zip' }
  const { result } = staticBuild(form)
  assert.equal(staticVersion(form, result), null)
  choosePublicFolder(form, result.publicFolders[0])
  assert.equal(staticVersion(form, result).notFound, '404.html')
  choosePublicFolder(form, result.publicFolders[1])
  assert.equal(staticVersion(form, result).spa, true)
  assert.equal(staticVersion(form, result).notFound, '')
  assert.match(fileRefusal(staticBuild({ file: 'program.zip' }).error), /cannot run/)
  assert.match(fileRefusal(staticBuild({ file: 'unbuilt.zip' }).error), /finished build/)
})
test('removal counts distinct sets, retains protected files and skips earlier removals', () => {
  const releases = ['a', 'a', 'b', 'c', 'c', 'd'].map((digest, rev) => ({ rev, staticConfig: { digest } }))
  releases[3].pinned = true
  releases[5].kept = false
  assert.deepEqual(
    removingVersions(releases, 'e').map((r) => r.rev),
    [2]
  )
  assert.deepEqual(removingVersions(releases, 'a'), [])
})

test('the page says when the files look like the other kind of site', () => {
  const result = { publicFolders: [{ path: 'dist', spa: true }, { path: 'docs', spa: false }] }
  assert.match(spaHint({ root: 'dist', spa: false }, result), /look like a single-page application/)
  assert.match(spaHint({ root: 'docs', spa: true }, result), /do not look like/)
  for (const form of [{ root: 'dist', spa: true }, { root: 'docs', spa: false }, { root: '', spa: true }]) assert.equal(spaHint(form, result), '')
  assert.equal(spaHint({ root: 'dist', spa: false }, null), '')
})
