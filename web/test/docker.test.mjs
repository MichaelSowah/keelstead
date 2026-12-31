import {test} from 'node:test'
import assert from 'node:assert/strict'
import {folderInvalid,missingFolders,imageSummary} from '../dashboard/docker.js'
import {describeImage,dockerSettings,setPaths} from '../review/docker.js'

test('Kept folders are absolute, disjoint and outside the system',()=>{
  for(const p of ['/', '/etc', '/run/db', '/var/run/mysql', '/var/lib', '/proc', '/data/..','relative','/mysql.sock','/sys/fs'])assert(folderInvalid(p,[p]),p)
  for(const p of ['/data','/data/store'])assert(folderInvalid(p,['/data','/data/store']))
  assert(!folderInvalid('/data',['/data','/media']))
})
test('Review of image storage and the stop-first default',()=>{
  const m=dockerSettings({settings:{Source:'example/stateless:1'}})
  assert(!m.stopFirst)
  const image=describeImage('example/demo:1')
  assert.equal(imageSummary(image),'Linux AMD64 · port 3001 · keeps data in /data')
  assert.deepEqual(missingFolders(m.paths,image),['/data'])
  setPaths(m,image.folders)
  assert(m.stopFirst)
  m.stopFirst=false
  setPaths(m,['/data','/media'])
  assert(!m.stopFirst)
})
