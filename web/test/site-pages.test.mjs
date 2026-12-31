// Which pages a site has, how the tab row shows them, and where old links go.
import test from 'node:test'
import assert from 'node:assert/strict'
import { addressOf, backupsNeedAttention, iconTabs, pageOf, siteSwitch, siteTabs, tabTarget } from '../dashboard/sitePages.js'

const php = { id: 'a', type: 0, container: true }
const fixed = { id: 'b', type: 2, container: false }
const proxy = { id: 'c', type: 4, container: false }

test('the tab row has names first and three icons at its end', () => {
  assert.deepEqual(siteTabs(php), ['Overview', 'Deployments', 'Domains', 'Database', 'Environment', 'Workers & Cron', 'Files & SSH', 'Logs', 'Backups', 'Settings'])
  assert.deepEqual(siteTabs(fixed), ['Overview', 'Deployments', 'Domains', 'Files & SSH', 'Logs', 'Backups', 'Settings'])
  assert.deepEqual(siteTabs({type:5,container:true}), siteTabs(php))
  assert.deepEqual(pageOf('files-ssh', fixed), { page: 'Files & SSH', part: '' })
  assert.deepEqual(siteTabs(proxy), ['Overview', 'Deployments', 'Domains', 'Logs', 'Backups', 'Settings'])
  assert.deepEqual(Object.keys(iconTabs), siteTabs(php).slice(-3))
})

test('every address opens its page, the old ones too', () => {
  for (const page of siteTabs(php)) assert.deepEqual(pageOf(addressOf(page), php), { page, part: '' })
  assert.deepEqual(pageOf('', php), { page: 'Overview', part: '' })
  assert.deepEqual(pageOf('staging', php), { page: 'Staging', part: '' })
  assert.deepEqual(pageOf('domains-ssl', php), { page: 'Domains', part: '' })
  assert.deepEqual(pageOf('routing', php), { page: 'Domains', part: 'Routing' })
  assert.deepEqual(pageOf('files-ssh', php), { page: 'Files & SSH', part: '' })
  // Before the site is read, and for a site without variables.
  assert.deepEqual(pageOf('environment', undefined), { page: 'Overview', part: '' })
  assert.deepEqual(pageOf('environment', fixed), { page: 'Overview', part: '' })
  assert.deepEqual(pageOf('constructor', php), { page: 'Overview', part: '' })
  assert.equal(addressOf('Domains & SSL'), 'domains')
  assert.equal(addressOf('Routing'), 'routing')
})

test('the switch leads from production to its copy and back', () => {
  const copy = { id: 's', container: true, staging: true, stagingOf: php }
  assert.deepEqual(siteSwitch(php, 'Logs'), { staging: false, production: ['Logs', php], copy: ['Staging', php] })
  assert.deepEqual(siteSwitch(php, 'Staging'), { staging: true, production: ['Overview', php], copy: ['Staging', php] })
  assert.deepEqual(siteSwitch(copy, 'Logs'), { staging: true, production: ['Logs', php], copy: ['Staging', php] })
  assert.deepEqual(siteSwitch(copy, 'Staging'), { staging: true, production: ['Overview', php], copy: ['Staging', php] })
  // Its production site is gone.
  const alone = { ...copy, stagingOf: undefined }
  assert.deepEqual(siteSwitch(alone, 'Logs'), { staging: true, production: null, copy: ['Staging', alone] })
})

test('with Staging selected, the tabs open the pages of the copy', () => {
  const site = { ...php, stage: { id: 's' } }
  assert.equal(tabTarget(site, 'Staging').id, 's')
  assert.equal(tabTarget(site, 'Logs'), site)
  assert.equal(tabTarget(php, 'Staging'), php)
  // The sample has copies that are no sites of their own.
  const sample = { ...php, stage: {} }
  assert.equal(tabTarget(sample, 'Staging'), sample)
})

test('the backup icon has a dot when nothing protects the site', () => {
  assert.equal(backupsNeedAttention({ age: null }), true)
  assert.equal(backupsNeedAttention({ age: 5 }), false)
  assert.equal(backupsNeedAttention({ age: 5, backupFailed: true }), true)
  assert.equal(backupsNeedAttention({ age: undefined }), false)
})
