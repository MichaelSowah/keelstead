import test,{after} from 'node:test'
import assert from 'node:assert/strict'
import {createServer} from 'vite'
import vue from '@vitejs/plugin-vue'
import {reactive,nextTick} from 'vue'
import {mount} from './fixtures/mount.mjs'

const vite=await createServer({configFile:false,logLevel:'error',appType:'custom',plugins:[vue()],
  server:{middlewareMode:true,ws:false,watch:null},optimizeDeps:{noDiscovery:true}})
after(()=>vite.close())
async function open(t,name,props){
  const {default:screen}=await vite.ssrLoadModule('/dashboard/'+name+'.vue')
  const form=mount(screen,props)
  t.after(form.close)
  return form.state
}

test('account and server forms accept late reads and preserve individual edits',async t=>{
  const model=reactive({loading:true})
  const settings=reactive({})
  const account=await open(t,'AccountSettings',{model})
  const server=await open(t,'ServerSettings',{model,settings})
  model.me={Name:'Ada',Email:'ada@example.test',Zone:'Europe/London'}
  Object.assign(settings,{'Display name':'London','Server region':'UK','Time zone':'Europe/London'})
  model.loading=false
  await nextTick()
  assert.deepEqual([account.name,account.email,account.timeZone],['Ada','ada@example.test','Europe/London'])
  assert.deepEqual([server.display,server.region,server.zone],['London','UK','Europe/London'])
  account.name='Ada M'
  server.display='Main'
  model.loading=true
  await nextTick()
  model.me={...model.me,Name:'Original',Email:'updated@example.test'}
  Object.assign(settings,{'Display name':'Original','Server region':'London'})
  model.loading=false
  await nextTick()
  assert.deepEqual([account.name,account.email],['Ada M','updated@example.test'])
  assert.deepEqual([server.display,server.region],['Main','London'])
})

test('a late panel read keeps protection on when only the timeout changes',async t=>{
  let sent
  const model=reactive({loading:true,save:(action,fields)=>{sent=fields}})
  const panel=await open(t,'PanelAccess',{model})
  Object.assign(model,{loading:false,domain:'panel.example.test',basic:true,user:'operator',networks:['192.0.2.1'],timeout:60})
  await nextTick()
  assert.deepEqual([panel.domain,panel.basic,panel.user,panel.restricted,panel.networks,panel.timeout],
    ['panel.example.test',true,'operator',true,'192.0.2.1',60])
  panel.timeout=15
  Object.assign(model,{timeout:30,user:'new name'})
  await nextTick()
  assert.equal(panel.user,'new name')
  const original=globalThis.FormData
  t.after(()=>{globalThis.FormData=original})
  globalThis.FormData=class extends Map{}
  const form=new Map([['user',panel.user]])
  form.querySelectorAll=()=>[]
  panel.send('Save',{currentTarget:form})
  assert.deepEqual(sent,{basic:true,user:'new name',networks:['192.0.2.1'],timeout:15})
})

test('SMTP settings arrive after mount, and another answer leaves edits alone',async t=>{
  const model=reactive({loading:true,reset(){}})
  const view=await open(t,'NotificationSettings',{model})
  model.email={service:'Other (SMTP)',server:'smtp.example.test',port:465,user:'app',from:'old@example.test'}
  model.loading=false
  await nextTick()
  view.open('Email','replace')
  assert.deepEqual([view.service,view.server,view.port,view.user,view.from],
    ['Other (SMTP)','smtp.example.test',465,'app','old@example.test'])
  view.from='new@example.test'
  model.email={...model.email,port:2525,from:'latest@example.test'}
  await nextTick()
  assert.equal(view.from,'new@example.test')
  assert.equal(view.port,2525)
  view.open('Email')
  assert.equal(view.from,'latest@example.test')
})

test('credentials follow the original destination, fingerprint follows the exact server and port',async t=>{
  const model=reactive({reset(){this.fingerprint=null}})
  const view=await open(t,'BackupDestinations',{model})
  for(const [row,changes] of [
    [{Type:'S3',endpoint:'s3.example.test',provider:'Amazon'},{endpoint:'other',provider:'Wasabi'}],
    [{Type:'SFTP',server:'sftp.example.test',port:22,user:'app',auth:'Password'},{server:'other',port:2222,user:'new',auth:'Public key'}],
    [{Type:'WebDAV',address:'https://a.example.test',user:'app'},{address:'https://b.example.test',user:'new'}]
  ]){
    view.open('Edit',{id:1,...row})
    view.d.folder='another'
    assert.equal(view.reuse,true)
    for(const [field,value] of Object.entries(changes)){
      view.d[field]=value
      assert.equal(view.reuse,false,field)
      view.d[field]=row[field]
    }
    view.change(row.Type==='S3'?'WebDAV':'S3')
    assert.equal(view.reuse,false)
  }
  view.open('Add destination')
  view.change('SFTP')
  view.d.server='sftp.example.test'
  assert.equal(view.lookup,true)
  model.fingerprint={server:'other',port:22,value:'a'}
  assert.equal(view.fingerprint,undefined)
  model.fingerprint={server:view.d.server,port:2222,value:'b'}
  assert.equal(view.fingerprint,undefined)
  model.fingerprint={server:view.d.server,port:22,value:'c'}
  assert.equal(view.fingerprint,'c')
  view.confirmed=true
  model.fingerprint.value='d'
  assert.equal(view.confirmed,false)
  view.confirmed=true
  view.d.server='other'
  assert.equal(view.confirmed,false)
  assert.equal(view.lookup,true)
})

test('firewall settlement blocks duplicate submits and reports a failed attempt',async t=>{
  let refuse,calls=0
  const model=reactive({pending:{},settle:()=>{calls++;return new Promise((_,reject)=>{refuse=reject})}})
  const bar=await open(t,'FirewallBar',{model})
  const first=bar.settle(true)
  assert.equal(bar.sending,true)
  await bar.settle(false)
  assert.equal(calls,1)
  refuse(new Error('Permission denied.'))
  await first
  assert.equal(bar.error,'Permission denied.')
  assert.equal(bar.sending,false)
  model.pending={}
  await nextTick()
  assert.equal(bar.error,'')
})
