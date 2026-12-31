import { test } from 'node:test'
import assert from 'node:assert/strict'
import { versions } from '../dashboard/data.js'
import { programFor, selectedProgram, goBuildCommand } from '../dashboard/programs.js'
import { siteDraft, selectType, typeIntroduction, unavailableNote, validateDraft, setupRequest, suppliedNames } from '../dashboard/siteDraft.js'
import { fileRefusal, folderProblem } from '../dashboard/project.js'
import { siteTabs } from '../dashboard/sitePages.js'
import { goBuild } from '../review/builds.js'

test('Go uses the server architecture and reads the version from the selected program',()=>{
  assert.equal(versions.Go,undefined)
  assert.equal(goBuildCommand(undefined),'')
  for (const arch of ['arm64','amd64']) {
    const {error}=goBuild('macos.zip',arch)
    assert.equal(error.command,'CGO_ENABLED=0 GOOS=linux GOARCH='+arch+' go build -trimpath -o api ./cmd/api')
    assert.equal(fileRefusal(error),'api was built for macOS. Build it for your server:')
    const {result}=goBuild('api.zip',arch)
    assert.equal(result.suggestions.startCommand,'./api')
    assert.equal(selectedProgram('./api serve',result).arch,arch)
    assert.equal(selectedProgram('./api serve',result).version,'1.27.5')
  }
  assert.match(fileRefusal(goBuild('empty.zip').error),/no program/)
  assert.match(fileRefusal(goBuild('libc.zip').error),/CGO_ENABLED=0/)
  assert.equal(goBuild('rust.zip').result.programs[0].version,'')
  assert.equal(goBuild('old.zip').result.programs[0].unsupported,'1.25')
})
test('a ZIP with two programs needs a choice and protects both programs',()=>{
  const {result}=goBuild('multi.zip','amd64')
  const {validate,entry}=programFor(1)
  assert.equal(result.suggestions.startCommand,'')
  assert.ok(validate('',result))
  assert.equal(validate('./api',result),'')
  assert.equal(validate('./bin/web serve',result),'')
  assert.equal(selectedProgram('./bin/web serve',result).mainPackage,'./cmd/web')
  for (const command of ['sh -c ./api','go run .','./missing','./api; stop']) assert.ok(validate(command,result))
  for (const path of ['api','bin','bin/web'])
    assert.equal(folderProblem({path},[],'.',null,entry('./api',result)),'program_protected')
  assert.equal(folderProblem({path:'templates'},[],'.',null,entry('./api',result)),'')
})
test('Go listener settings and database names apply to file builds only',()=>{
  const f=siteDraft('')
  selectType(f,'Go')
  assert.equal(f.source,'files')
  assert.equal(f.memory,256)
  assert.deepEqual(siteTabs({type:1,container:true}),siteTabs({type:5,container:true}))
  Object.assign(f,{private:true,file:'site.zip',startCommand:'./api',database:true,databaseName:'shop',databaseEngine:'mysql'})
  const req=setupRequest(f,'check')
  assert.equal(req.startCommand,'./api')
  assert.equal(req.databaseEngine,'mysql')
  assert.equal(req.databaseName,'shop')
  assert.equal(req.version,undefined)
  const names=suppliedNames(f)
  for(const key of ['PORT','HOST','DB_HOST','GOMEMLIMIT']) assert.ok(names.includes(key))
  assert(!names.includes('NODE_ENV'))
  f.vars=[{name:'GOMEMLIMIT',value:'100MiB'}]
  assert.equal(validateDraft(f),'')
  assert(!suppliedNames(f).includes('GOMEMLIMIT'))
  for(const name of ['HOST','PORT']){
    f.vars=[{name,value:'mine'}]
    assert.match(validateDraft(f),/Container port in Advanced settings/)
  }
  Object.assign(f,{source:'image',image:'example/api:latest'})
  assert.equal(validateDraft(f),'')
  assert.deepEqual(suppliedNames(f),['DATABASE_URL'])
  const image=setupRequest(f,'digest')
  for(const key of ['startCommand','databaseEngine','databaseName','version','preparedId']) assert(!(key in image))
})

test('selecting another type restores its default memory, reselecting preserves edits', () => {
  const form = siteDraft('')
  for (const type of ['PHP','Docker','Python','Node.js']) {
    selectType(form,'Go')
    assert.equal(form.memory,256)
    selectType(form,type)
    assert.equal(form.memory,512)
    form.memory=768
    selectType(form,type)
    assert.equal(form.memory,768)
  }
})

test('Add site names the ready types and gives individual reasons for the others', () => {
  const flow={nodeReady:true,staticReady:true,goNote:'Go upgrade',pythonNote:'Python upgrade'}
  assert.match(typeIntroduction(flow),/^Choose PHP, Node.js or Static\./)
  assert.equal(unavailableNote(flow,1),flow.goNote)
  assert.equal(unavailableNote(flow,6),flow.pythonNote)
  assert.equal(unavailableNote({},6),'Not connected yet')
  Object.assign(flow,{goReady:true,pythonReady:true})
  assert.match(typeIntroduction({...flow,pythonReady:false}),/^Choose PHP, Node.js, Go or Static\./)
  assert.equal(unavailableNote(flow,3),'Not connected yet')
  assert.equal(unavailableNote(flow,4),'Not connected yet')
  Object.assign(flow,{dockerReady:true,proxyReady:true})
  assert.equal(typeIntroduction(flow),'What would you like to host?')
  assert.equal(unavailableNote(flow,1),'')
  assert.equal(unavailableNote(flow,6),'')
})
