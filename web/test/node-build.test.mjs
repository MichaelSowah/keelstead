import { test } from 'node:test'
import assert from 'node:assert/strict'
import { nodeCommandError, directProgram, newNodeHint, startFile } from '../dashboard/nodeBuild.js'
import { siteDraft, selectType, validateDraft, setupRequest, suppliedNames, harmless, fillAgain } from '../dashboard/siteDraft.js'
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
  assert.ok(!('preset' in req) && !('version' in req))
  for(const name of ['PORT','HOST','HOSTNAME']){
    f.vars=[{name,value:'mine'}]
    assert.equal(validateDraft(f),newNodeHint)
    assert.match(newNodeHint, /Container port in Advanced settings/)
  }
  Object.assign(f,{source:'image',image:'example/app:latest'})
  assert.equal(validateDraft(f),'')
  assert.ok(!('startCommand' in setupRequest(f,'digest')))
})
test('a Node form that was left comes back with its command, but without values',()=>{
  const f=siteDraft('')
  selectType(f,'Node.js')
  Object.assign(f,{file:'site.zip',startCommand:'node server.js',customStart:true,version:'24',customVersion:true,folders:[],vars:[{name:'API_KEY',value:'typed'}]})
  const saved=harmless(f), again=siteDraft('')
  assert.ok(!JSON.stringify(saved).includes('typed'))
  fillAgain(again,saved)
  assert.deepEqual([again.type,again.source,again.startCommand,again.customStart,again.version,again.port],[5,'files','node server.js',true,'24',3000])
  assert.deepEqual(again.vars,[{name:'API_KEY',value:''}])
})
test('another type of site takes nothing with it from the one before',()=>{
  const line=(text)=>({text,limit:5})
  const f=siteDraft('')
  selectType(f,'PHP')
  Object.assign(f,{customPreset:true,customRoot:true,customHealth:true,customCommands:true,preset:'Laravel',health:'/up',
    commandSet:{fileCommands:[line('php artisan package:discover')],migration:line('php artisan migrate --force'),commands:[]},savedFileCommands:[line('php a')]})
  selectType(f,'Node.js')
  Object.assign(f,{file:'api.zip',folders:[],startCommand:'node server.js'})
  assert.deepEqual([f.customPreset,f.customRoot,f.customHealth,f.customCommands,f.health,f.savedFileCommands],[false,false,false,false,'/health',undefined])
  assert.equal(setupRequest(f,'check').commandSet,undefined)
  Object.assign(f,{customFolders:true,customVersion:true})
  selectType(f,'PHP')
  assert.deepEqual([f.customFolders,f.customVersion],[false,false])
})
test('a start command that the server saves is no mistake on the page',()=>{
  for(const text of ["node server.js --origin='https://a.test/?x=1&y=2'",'node server.js "a;b"','node server.js a\\&b'])
    assert.equal(nodeCommandError(text),'',text)
  for(const text of ['node a.js; node b.js','node a.js > log','node a.js $PORT',"node 'a.js' && node b.js"])
    assert.equal(nodeCommandError(text),directProgram,text)
})
