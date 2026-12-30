import { test } from 'node:test'
import assert from 'node:assert/strict'
import { nodeCommandError, directProgram, nodeHint, startFile } from '../dashboard/nodeBuild.js'
import { siteDraft, selectType, validateDraft, setupRequest, suppliedNames } from '../dashboard/siteDraft.js'
import { fileRefusal, folderProblem } from '../dashboard/project.js'
import { nodeBuild } from '../review/builds.js'

test('Node builds keep the start file and packages read only and require a direct command',()=>{
  const result=nodeBuild('api.zip').result
  for(const text of ['npm start','npx foo','bash -c foo','/bin/sh -c test','node app.js && test'])
    assert.equal(nodeCommandError(text),directProgram)
  assert.match(nodeCommandError('node missing.js',result),/not in the build/)
  assert.equal(nodeCommandError('node dist/main.js',result),'')
  for(const path of ['dist','node_modules','node_modules/app'])
    assert.equal(folderProblem({path},[],'.',null,startFile('node dist/main.js')),'node_protected')
  assert.equal(folderProblem({path:'.next/cache'},[],'.',null,'server.js'),'')
  assert.match(fileRefusal(nodeBuild('missing-packages.zip').error),/node_modules/)
})
test('Node reserves listener variables only with files and supports managed database names',()=>{
  const f=siteDraft('')
  selectType(f,'Node.js')
  Object.assign(f,{private:true,file:'site.zip',database:true,databaseEngine:'mysql',databaseName:'orders',startCommand:'node server.js'})
  assert.equal(f.source,'files')
  assert.equal(f.version,'26')
  assert.ok(suppliedNames(f).includes('DB_HOST'))
  const req=setupRequest(f,'check')
  assert.equal(req.databaseName,'orders')
  assert.equal(req.startCommand,'node server.js')
  assert.ok(!('preset' in req))
  for(const name of ['PORT','HOST','HOSTNAME']){
    f.vars=[{name,value:'mine'}]
    assert.equal(validateDraft(f),nodeHint)
  }
  Object.assign(f,{source:'image',image:'example/app:latest'})
  assert.equal(validateDraft(f),'')
  assert.ok(!('startCommand' in setupRequest(f,'digest')))
})
