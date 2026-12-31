import { test } from 'node:test'
import assert from 'node:assert/strict'
import { versions } from '../dashboard/data.js'
import { programFor } from '../dashboard/programs.js'
import { siteDraft, selectType, validateDraft, setupRequest, suppliedNames } from '../dashboard/siteDraft.js'
import { fileIdentity, fileRefusal, folderErrors, folderProblem, folderRefusal } from '../dashboard/project.js'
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
test('Python distinguishes bind addresses, application factories and scripts', () => {
  const {validate} = programFor(6)
  const project = {modules:['app','_site.asgi'], startFiles:['manage.py']}
  for (const command of [
    'gunicorn --bind 0.0.0.0:8000 app:app',
    'gunicorn "app:create_app()"',
    'python manage.py runserver 0.0.0.0:8000',
    'uvicorn _site.asgi:_app',
    'gunicorn _site.asgi'
  ]) assert.equal(validate(command, project), '', command)
  for (const command of ['gunicorn --bind 0.0.0.0:8000 missing:app', 'gunicorn "missing:create_app()"',
    'python absent.py runserver 0.0.0.0:8000', 'gunicorn missing.wsgi'])
    assert.match(validate(command, project), /module that is not/, command)
  assert.equal(validate('gunicorn app:app', {}), '')
})

test('Python can receive packages with the files and protects their folder', () => {
  const {result} = pythonBuild({file:'vendor.zip'})
  assert.equal(result.vendor,true)
  assert.ok(!('packageList' in result))
  const message = 'python_packages belongs to Keelstead and cannot be writable.'
  for (const path of ['python_packages','python_packages/lib']) {
    const code = folderProblem({path},[],'.',null,undefined,6)
    assert.equal(folderErrors[code],message)
    assert.equal(folderProblem({path},[],'.',null,'server.js'), '')
  }
  assert.equal(folderRefusal('writable_modules',6),message)
  assert.equal(fileRefusal({code:'writable_modules'},6),message)
  assert.match(fileRefusal({code:'writable_modules'},5),/node_modules/)
  assert.deepEqual(pythonBuild({file:'wrong-platform.zip'}).error.packages,[{name:'orjson',platform:'macOS'}])
})

test('start and upgrade messages identify the selected program', () => {
  assert.equal(fileRefusal({code:'start_package'},6),
    'This server has no pip, uv or poetry. Write the command behind it, for example uvicorn main:app.')
  for (const [type,name] of [[6,'Python'],[1,'Go']]) {
    const key=name.toLowerCase()
    for (const code of ['no_'+key+'_image',key+'_upgrade','program_setting'])
      assert.ok(fileRefusal({code},type).includes(name),code)
    for (const code of ['start_required','start_invalid','start_shell','start_package'])
      assert.doesNotMatch(fileRefusal({code},type),/node|npm/i)
  }
  assert.match(fileRefusal({code:'start_required'}),/node server.js/)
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
