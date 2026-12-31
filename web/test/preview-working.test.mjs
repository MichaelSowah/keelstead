import test from 'node:test'
import assert from 'node:assert/strict'
import { beginWorking, changedWorking, followWorking, publishWorking, workingRoot } from '../review/workingCopy.js'

const file = (id, parent, name, body = '', kind = 'text') => ({ id, parent, name, body, kind })
const site = () => ({ disk: [file(1, 0, 'Uploads', '', 'folder'), file(2, 0, 'Release', '', 'folder'), file(3, 2, 'css', '', 'folder'), file(4, 3, 'a.css', 'old'), file(5, 2, 'index.html', 'home')] })
const named = (a, name, root) => a.disk.find((x) => x.name === name && (root ? x.id >= workingRoot : x.id < workingRoot))

test('the preview edits a copy, and publishing brings it online', () => {
  const a = site()
  beginWorking(a)
  assert.equal(changedWorking(a), false)
  named(a, 'a.css', true).body = 'new'
  assert.equal(changedWorking(a), true)
  assert.equal(named(a, 'a.css').body, 'old')
  // A newer version leaves unpublished changes alone.
  followWorking(a, () => { named(a, 'index.html').body = 'newer' })
  assert.equal(named(a, 'index.html', true).body, 'home')
  publishWorking(a)
  assert.equal(changedWorking(a), false)
  const online = a.disk.filter((x) => { let r = x; while (r.parent) r = a.disk.find((y) => y.id === r.parent); return r.id === 2 })
  assert.deepEqual(online.map((x) => x.name + x.body).sort(), ['Release', 'a.cssnew', 'css', 'index.htmlhome'])
  assert.equal(new Set(a.disk.map((x) => x.id)).size, a.disk.length)
})

test('a copy without changes follows a newer version', () => {
  const a = site()
  beginWorking(a)
  followWorking(a, () => { named(a, 'index.html').body = 'newer' })
  assert.equal(named(a, 'index.html', true).body, 'newer')
  const untouched = site()
  followWorking(untouched, () => {})
  assert.equal(untouched.disk.length, 5)
})
