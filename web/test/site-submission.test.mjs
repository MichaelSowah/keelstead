import test, {after} from 'node:test'
import assert from 'node:assert/strict'
import {createServer} from 'vite'
import vue from '@vitejs/plugin-vue'
import {reactive,nextTick} from 'vue'
import {mount} from './fixtures/mount.mjs'
import {siteDraft,selectType,submissionDraft} from '../dashboard/siteDraft.js'
import {blankSet,line} from '../dashboard/commands.js'

// Run the actual form handlers independently of the installed API and modal library.
const stubs={
  name:'dashboard-context', enforce:'pre',
  resolveId(id){
    if(id==='./context.js')return '\0context'
    if(id.startsWith('@nuxt/ui/'))return '\0modal'
  },
  load(id){
    if(id==='\0context')return 'export const useDashboard=()=>({s:{live:false}})'
    if(id==='\0modal')return 'export default {render:()=>null}'
  }
}
const vite=await createServer({configFile:false,logLevel:'error',appType:'custom',plugins:[vue(),stubs],
  server:{middlewareMode:true,ws:false,watch:null},optimizeDeps:{noDiscovery:true}})
after(()=>vite.close())
async function open(t,name,props){
  const {default:screen}=await vite.ssrLoadModule('/dashboard/'+name+'.vue')
  const x=mount(screen,props)
  t.after(x.close)
  return x.state
}
const event=()=>({currentTarget:{elements:{password:{value:'operator'}}}})
function createFlow(choice){
  const form=siteDraft()
  selectType(form,choice)
  return reactive({page:'configure',form,expanded:{}})
}

test('New WordPress sends its password outside the draft and clears only on acceptance',async t=>{
  const flow=createFlow('PHP')
  const screen=await open(t,'CreateSite',{flow})
  const admin=await open(t,'AdministratorPassword',{})
  screen.switchSource('wordpress')
  admin.field={value:'only-in-the-field'}
  screen.adminPassword=admin
  let accept=false, sends=0
  flow.submit=payload=>{
    assert(payload.adminPassword==='only-in-the-field')
    assert(!JSON.stringify(flow.form).includes(payload.adminPassword))
    sends++
    return accept
  }
  await screen.submit(event())
  assert.equal(admin.value(),'only-in-the-field')
  accept=true
  await screen.submit(event())
  assert.equal(admin.value(),'')
  assert.equal(sends,2)
})

test('A refused administrator reset retains the field for a retry',async t=>{
  const model=reactive({})
  let sent=0
  const panel=await open(t,'WordPressPanel',{model,info:{mode:'Standard'},onAction(action,payload){
    assert.equal(action,'password')
    assert.deepEqual(payload,{password:'operator',adminPassword:'only-in-the-field'})
    sent++
  }})
  const admin=await open(t,'AdministratorPassword',{})
  admin.field={value:'only-in-the-field'}
  panel.password=admin
  panel.ask('Set a new password')
  panel.save(event())
  model.error='Refused'
  await nextTick()
  assert.equal(admin.value(),'only-in-the-field')
  panel.save(event())
  model.done='Done'
  await nextTick()
  assert.equal(admin.value(),'')
  assert.equal(sent,2)
})

test('WordPress and WooCommerce projects keep uploads and respect manual health paths',async t=>{
  for(const source of ['git','files']){
    const flow=createFlow('PHP')
    flow.project={reset(){}}
    const f=flow.form
    Object.assign(f,{source,repository:'team/site',file:'site.zip',folders:[]})
    const screen=await open(t,'CreateSite',{flow})
    for(const preset of ['WordPress','WooCommerce']){
      screen.preset(preset)
      assert.equal(f.source,source)
      assert.equal(f.health,'/wp-login.php')
      assert.equal(f.folders[0].path,'wp-content/uploads')
      assert.equal(f.folders[0].kind,'kept')
    }
    f.health='/custom'
    f.customHealth=true
    f.multi=true
    screen.switchSource('wordpress')
    assert(!f.multi)
    assert.equal(f.health,'/custom')
    assert.equal(f.wpLanguage,'en_US')
  }
})

test('New WordPress excludes project commands and variables without deleting them',async t=>{
  const flow=createFlow('PHP')
  flow.project={reset(){}}
  flow.commands={}
  const f=flow.form
  f.vars=[{name:'SITE',value:'review'}]
  f.commandSet=blankSet()
  f.commandSet.fileCommands=[line('build')]
  f.commandSet.commands=[line('prepare')]
  f.customCommands=true
  const screen=await open(t,'CreateSite',{flow})
  screen.switchSource('wordpress')
  await nextTick()
  assert.equal(f.health,'/wp-login.php')
  assert.deepEqual(submissionDraft(f).vars,[])
  assert(!submissionDraft(f).commandSet)
  assert(!screen.savingCommands)
  screen.switchSource('git')
  await nextTick()
  assert.equal(f.vars[0].value,'review')
  assert.equal(f.commandSet.commands[0].text,'prepare')
  assert.equal(f.commandSet.fileCommands[0].text,'build')
})

test('Both proxy forms wait for a checked address and submit approval even without commands',async t=>{
  for(const name of ['CreateSite','DeployUpdate']){
    const flow=createFlow('Reverse proxy')
    const adding=name==='CreateSite'
    flow.form.upstream='https://origin.example'
    flow.plan={a:{type:4},kind:'proxy',source:flow.form.upstream}
    flow.checkUpstream=()=>flow.result
    let sent=0
    flow.submit=flow.deploy=payload=>{
      assert.deepEqual(payload,{password:'operator',approvedAddress:'192.0.2.17'})
      sent++
    }
    const screen=await open(t,name,{flow})
    const submit=adding?screen.submit:screen.deploy
    for(const result of [undefined,{checking:true},{checking:true,address:'192.0.2.16'},{code:'forbidden'}]){
      flow.result=result
      assert(screen.proxyBlocked)
      await submit(event())
      assert.equal(sent,0)
    }
    flow.result={address:'192.0.2.17'}
    assert(!screen.proxyBlocked)
    await submit(event())
    assert.equal(sent,1)
  }
})

test('Docker creation and deployment wait for image checks',async t=>{
  for(const name of ['CreateSite','DeployUpdate']){
    const flow=createFlow('Docker')
    flow.plan={a:{type:3},kind:'image',source:'example/app:1',kept:[]}
    flow.describeImage=()=>flow.result
    flow.result={checking:true}
    const screen=await open(t,name,{flow})
    const blocked=()=>name==='CreateSite'?screen.dockerInvalid:screen.missing
    assert(blocked())
    flow.result={port:8080,folders:[],platform:'linux/amd64'}
    await nextTick()
    assert(!blocked())
  }
})

function passwordEvent(t){
  const e=event()
  e.currentTarget.querySelectorAll=()=>[e.currentTarget.elements.password]
  t.mock.method(globalThis,'FormData',function(form){return [['password',form.elements.password.value]]})
  return e
}

test('Full copy uses the selected WordPress baseline and clears the operator password',async t=>{
  const {default:staging}=await vite.ssrLoadModule('/dashboard/SiteStaging.vue')
  let sent
  const wordpress={fullCopy:request=>{sent=request}}
  const curr={prepared:{domain:'stage.test',id:'first'},wp:{},ops:{wordpress}}
  const page={curr,selection:{id:'first',mode:'full'}}
  const mode=()=>staging.computed.copyMode.call(page)
  assert.equal(mode(),'full')
  const e=passwordEvent(t)
  staging.methods.createFullCopy.call({...page,copyMode:mode()},e)
  assert.deepEqual(sent,{stageDomain:'stage.test',baselineId:'first',password:'operator'})
  assert.equal(e.currentTarget.elements.password.value,'')
  sent=undefined
  const full={...page,copyMode:mode()}
  staging.methods.createFullCopy.call({...full,s:{rights:{manage:false}}},passwordEvent(t))
  assert.equal(sent,undefined)
  curr.diskUsed=curr.diskLimit=10
  staging.methods.createFullCopy.call(full,passwordEvent(t))
  assert.equal(sent,undefined)
  curr.prepared.id='second'
  assert.equal(mode(),'empty')
  curr.prepared.id='first'
  delete curr.wp
  assert.equal(mode(),'empty')
})

test('Runtime settings approves only the checked new proxy address',async t=>{
  const model=reactive({check:()=>model.answer})
  const info={next:'192.0.2.20'}
  const sent=[]
  const screen=await open(t,'ProxyRuntime',{info,model,onSave:payload=>sent.push(payload)})
  const e=passwordEvent(t)
  screen.open('use')
  for(const answer of [{checking:true},{address:'192.0.2.21'}]){
    model.answer=answer
    screen.save(e)
    assert.equal(sent.length,0)
  }
  model.answer={address:info.next}
  screen.save(e)
  assert.deepEqual(sent,[{password:'operator',address:info.next,approvedAddress:info.next}])
})
