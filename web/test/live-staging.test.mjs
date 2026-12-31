// What a live site tries in its staging copy: checked files, and copies of its
// kept folders.
import test, { after, beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const kept = new Map()
globalThis.sessionStorage = new Proxy({
  getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => void kept.set(k, v), removeItem: (k) => void kept.delete(k)
}, { ownKeys: () => [...kept.keys()], getOwnPropertyDescriptor: () => ({ enumerable: true, configurable: true }) })
beforeEach(() => kept.clear())
const { chosenFiles, chosenImage, forgetFiles, stagingFiles } = await vite.ssrLoadModule('/src/live/staging.js')
const { folderCopy } = await vite.ssrLoadModule('/src/live/folderCopy.js')
const { fileMessages } = await vite.ssrLoadModule('/src/fileMessages.ts')
const { forgetChecks } = await vite.ssrLoadModule('/src/live/leftChecks.ts')

const [shop, stage, check] = [1, 2, 3].map((n) => String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12))
const files = { prepared: check, commit: { shortId: 'abc1234' }, file: '', version: '8.5' }
function open() {
  const steps = [], s = { projects: {} }
  stagingFiles({ s, go: async (page, site) => { steps.push(['go', page, site.id]) }, deployment: (site, ...rest) => steps.push([site.id, site.rev, site.staging, ...rest]) })
  return { steps, tryIt: s.projects.tryInStaging }
}

test('checked files open the review of an existing staging copy', async () => {
  const { steps, tryIt } = open()
  await tryIt({ id: shop, name: 'shop.test', type: 0, container: true, stage: { id: stage, name: 'stage.shop.test', revision: 3 } }, files, { port: 9000 })
  assert.deepEqual(steps, [[stage, 3, true, 'launch', null, '', { port: 9000 }]])
  assert.deepEqual(chosenFiles(shop), { id: check, name: 'abc1234 · PHP 8.5' })
  assert.equal(chosenFiles(stage), null)
  forgetFiles(shop)
  assert.equal(chosenFiles(shop), null)
})
test('without a copy the Staging tab comes first, and the files wait for it', async () => {
  const { steps, tryIt } = open()
  await tryIt({ id: shop, name: 'shop.test' }, { ...files, commit: null, file: 'a\u202eb.zip' })
  assert.deepEqual(steps, [['go', 'Staging', shop], [shop, undefined, undefined, 'stage-prepare']])
  assert.deepEqual(chosenFiles(shop), { id: check, name: 'a�b.zip · PHP 8.5' })
  steps.length = 0
  // Its baseline is already there, so the tab itself asks for the copy.
  await tryIt({ id: shop, name: 'shop.test', prepared: { id: stage } }, files)
  assert.deepEqual(steps, [['go', 'Staging', shop]])
  forgetChecks()
  assert.equal(chosenFiles(shop), null)
})
test('a Node.js build is named by its own version', async () => {
  const { tryIt } = open()
  await tryIt({ id: shop, name: 'shop.test' }, { prepared: check, file: 'api.zip', version: '26', type: 5 })
  assert.equal(chosenFiles(shop).name, 'api.zip · Node.js 26')
})
test('an image waits for the staging copy too, until files take its place', async () => {
  const { steps, tryIt } = open(), image = 'sha256:' + 'e'.repeat(64)
  await tryIt({ id: shop, name: 'shop.test', type: 0, container: true, stage: { id: stage, name: 'stage.shop.test', revision: 3 } }, { image }, { port: 9000 })
  assert.deepEqual(steps, [[stage, 3, true, 'launch', null, '', { port: 9000 }]])
  assert.deepEqual([chosenImage(shop), chosenFiles(shop), chosenImage(stage)], [image, null, ''])
  steps.length = 0
  await tryIt({ id: shop, name: 'shop.test' }, { image })
  assert.deepEqual(steps, [['go', 'Staging', shop], [shop, undefined, undefined, 'stage-prepare']])
  await tryIt({ id: shop, name: 'shop.test', prepared: { id: stage } }, files)
  assert.deepEqual([chosenImage(shop), chosenFiles(shop).id], ['', check])
  await tryIt({ id: shop, name: 'shop.test', prepared: { id: stage } }, { image: 'ghcr.io/team/shop:1' })
  assert.deepEqual([chosenImage(shop), chosenFiles(shop)], ['', null])
  forgetFiles(shop)
})
test('the review of a kept folder names its size and what is in the way', () => {
  const text = (copy) => folderCopy(copy, 'storage')
  assert.deepEqual(text({ entries: 1200, bytes: 3 << 20 }), { facts: [['Folder', 'storage'], ['Files and folders', '1,200'], ['Size', '3 MiB'], ['Maximum', '20 GiB · 200,000 files and folders · 2 hours']], note: '', refusal: '', path: '' })
  const large = text({ entries: 100000, bytes: 1 << 20, unfinished: true })
  assert.deepEqual(large.facts.slice(1, 3), [['Files and folders', '100,000 so far'], ['Size', '1 MiB so far']])
  assert.equal(large.note, "This folder is large, so Keelstead has not looked at all of it yet. You can look again or go on. The copy checks everything once production is stopped. If it finds a problem, it copies nothing and names the file. Then start production again.")
  const link = text({ entries: 1, bytes: 1, refusal: 'writable_link', path: 'storage/<b>\u202egpj' })
  assert.deepEqual([link.refusal, link.path, link.note], [fileMessages.writable_link, 'storage/<b>�gpj', ''])
  assert.equal(text({ entries: 1, bytes: 1, refusal: 'writable_running', unfinished: true }).note, '')
  // Unknown reasons and sizes never show a raw value.
  const odd = text({ entries: null, bytes: null, refusal: 'some_new_code' })
  assert.deepEqual([odd.refusal, odd.facts[1][1], odd.facts[2][1]], ['This folder cannot be copied. Nothing was copied.', 'Unknown', 'Unknown'])
  assert.deepEqual(folderCopy(undefined, 'storage').facts, [['Folder', 'storage']])
})

test('the files of a static site keep their folder and choice', async () => {
  const { tryIt } = open()
  await tryIt({ id: shop, name: 'docs.test' }, { prepared: check, file: 'docs.zip', type: 2, folder: 'dist', spa: true })
  assert.deepEqual(chosenFiles(shop), { id: check, name: 'docs.zip', folder: 'dist', spa: true })
})
