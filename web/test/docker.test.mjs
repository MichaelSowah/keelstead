import {test} from 'node:test'
import assert from 'node:assert/strict'
import {portNote,cleanPath,folderProblem,folderInvalid,missingFolders,imageSummary} from '../dashboard/docker.js'
import {describeImage,dockerSettings,setPaths} from '../review/docker.js'

test('Kept folders are absolute, disjoint and outside the system',()=>{
  for(const p of ['/', '/etc', '/run/db', '/var/run/mysql', '/var/lib', '/proc', '/data/..','relative','/etc/hosts','/sys/fs'])assert(folderInvalid(p,[p]),p)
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

test('An image with several ports, or none, asks for the one to use',()=>{
  assert.equal(portNote({ports:[2222,3000]}),'The image names the ports 2222, 3000. Enter the one for its web page.')
  assert.equal(portNote({}),'The image does not name a port. Enter the one it listens on.')
  assert.equal(imageSummary({platform:'',ports:[2222,3000],folders:['/data']}),'Keeps data in /data')
})

test('Docker kept paths follow the server boundaries',()=>{
  for(const p of ['/etc/gitea','/etc/gitea/','/Etc/ssl-data','/libexec','/var/lib/example/data','/gitea/v1.0_1','/'+ 'a'.repeat(199),'/a/b/c/d/e/f/g/h'])
    assert.equal(folderProblem(p,[p]),'',p)
  for(const p of ['/etc','/ETC/SSL/a','/etc/passwd','/etc/hostname','/etc/resolv.conf','/etc/group','/lib32','/libx32/lib','/keelstead','/var/lib','/var/lib/mysql/x','/var/lib/postgresql'])
    assert.match(folderProblem(p,[p]),/system/,p)
  for(const p of ['/a/b/c/d/e/f/g/h/i','/a//b','/a b','/a/./b','/a/../b','/é','/foo*','/'+ 'a'.repeat(200)])
    assert(folderInvalid(p,[p]),p)
  assert.equal(cleanPath('/etc/gitea/'),'/etc/gitea')
  assert.match(folderProblem('relative',[]),/full path/)
  assert.match(folderProblem('/DATA/',['/data','/DATA/']),/already listed/)
  assert.match(folderProblem('/data',['/data','/Data/child']),/inside/)
  const paths=Array.from({length:8},(_,i)=>'/data'+i)
  assert(!folderInvalid(paths[0],paths))
  assert.match(folderProblem('/more',[...paths,'/more']),/8 folders/)
  assert.deepEqual(missingFolders(['/DaTa/'],{folders:['/data']}),[])
})
