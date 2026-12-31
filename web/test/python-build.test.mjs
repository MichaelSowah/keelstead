import { test } from 'node:test'
import assert from 'node:assert/strict'
import { versions } from '../dashboard/data.js'
import { programFor } from '../dashboard/programs.js'
import { siteDraft, selectType, validateDraft, setupRequest, suppliedNames } from '../dashboard/siteDraft.js'
import { fileIdentity, fileRefusal } from '../dashboard/project.js'
import { siteTabs } from '../dashboard/sitePages.js'
import { pythonBuild } from '../review/builds.js'

test('Python accepts direct programs and checks the module in the selected project', () => {
  const {validate}=programFor(6)
  const {result}=pythonBuild({file:'fastapi.zip'})
  assert.equal(validate('uvicorn main:app',result),'')
  assert.equal(validate('gunicorn main:app --workers 2',result),'')
  assert.match(validate('uvicorn missing:app',result),/module that is not/)
  for(const command of ['sh -c test','uv run api','poetry run script','pip install app','python -m pip install app','app && stop'])
    assert.equal(validate(command),'Write the program itself, for example uvicorn main:app.')
})
test('Python checks list failures, alternatives, warnings and detected versions', () => {
  for(const [file,message] of [['compile',/no finished/],['outside-pypi',/PyPI/],['missing-start',/module/],['missing-list',/requirements.txt/]])
    assert.match(fileRefusal(pythonBuild({file}).error),message)
  for(const file of ['poetry','pipenv']) assert.match(pythonBuild({file}).error.command,/requirements.txt/)
  assert.equal(pythonBuild({file:'debug-sqlite-unpinned.zip'}).result.notices.unpinned,true)
  assert.equal(pythonBuild({file:'flask313.zip'}).result.version,'3.13')
  assert.match(fileRefusal(pythonBuild({file:'api315.zip',customVersion:true,version:'3.14'}).error),/3.15/)
})
test('Python file settings, defaults, reserved names and database fields do not apply to images',()=>{
  const f=siteDraft('')
  selectType(f,'Python')
  assert.deepEqual(versions.Python,['3.15','3.14','3.13'])
  assert.deepEqual([f.version,f.memory,f.source],['3.14',512,'git'])
  assert.deepEqual(siteTabs({type:6,container:true}),siteTabs({type:5,container:true}))
  Object.assign(f,{private:true,repository:'team/shop',database:true,databaseName:'shop',databaseEngine:'mysql',startCommand:'uvicorn main:app'})
  const before=fileIdentity(f)
  f.packageGroups='database, auth'
  assert.notEqual(fileIdentity(f),before)
  const req=setupRequest(f,'check')
  assert.deepEqual(req.packageGroups,['database','auth'])
  assert.equal(req.databaseName,'shop')
  assert.equal(req.databaseEngine,'mysql')
  assert.equal(req.type,'python')
  assert.equal(req.preset,undefined)
  for(const name of ['HOST','PORT','UVICORN_PORT','UVICORN_HOST']){
    assert(suppliedNames({...f,vars:[]}).includes(name))
    f.vars=[{name,value:'mine'}]
    assert.match(validateDraft(f),/Container port in Advanced settings/)
  }
  for(const name of ['PYTHONUNBUFFERED','PYTHONDONTWRITEBYTECODE']){
    f.vars=[{name,value:'0'}]
    assert.equal(validateDraft(f),'')
    assert(!suppliedNames(f).includes(name))
  }
  Object.assign(f,{source:'image',image:'team/shop:1',vars:[{name:'PORT',value:'9000'}]})
  assert.equal(validateDraft(f),'')
  assert.equal(setupRequest(f,'image').startCommand,undefined)
  assert.equal(setupRequest(f,'image').packageGroups,undefined)
})
