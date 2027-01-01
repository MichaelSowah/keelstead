const assert = require('node:assert/strict')

module.exports = async function backups({p,name,base,site,click,wait,report,check,simulate,signIn,signedOut,dialog,notice}) {
  const suffix = name === 'chromium' ? 0 : 1
  const target = site.slice(0,-1) + suffix
  const id = target.split('/').pop()
  const revision = 36 - suffix
  const url = base + '/api/v1' + target + '/backups'
  const record = () => p.evaluate(id => JSON.parse(sessionStorage.getItem('keelstead.backup.'+id)),id)
  const button = name => p.getByRole('button',{name,exact:true})
  const card = () => p.locator('.issue[role=alert]')
  const visit = async () => {
    await p.goto(base + target)
    await wait('.overview')
    await click('Backups','tab')
  }
  const start = async (via = 'Back up') => {
    await click(via)
    await click('Start backup')
  }
  const posts = []
  p.on('request', r => {
    if (r.url() === url && r.method() === 'POST') posts.push(r)
  })
  await p.goto(base + target)
  assert.match(await p.locator('.overview dl').first().innerText(),new RegExp('Live revision\\s+r'+revision))
  await visit()
  await click('Back up')
  await dialog().waitFor()
  assert.match(p.url(),/#backups$/)
  const text = await dialog().innerText()
  assert(text.includes(id) && text.includes('r'+revision) && text.includes('This site only') && text.includes('delay'))
  await check('confirm')
  await p.keyboard.press('Escape')
  await dialog().waitFor({state:'detached'})
  assert.equal(posts.length,0)
  await p.setViewportSize({width:390,height:844})
  await click('Back up')
  await check('confirm-phone')
  await click('Cancel')
  await dialog().waitFor({state:'detached'})
  await p.setViewportSize({width:1366,height:886})

  // Drop only the response, after the agent has durably accepted the real POST.
  await p.evaluate(url=>{
    const original = window.fetch
    window.fetch = async (...args)=>{
      const result = await original(...args)
      if(result.url === url && result.status === 202){
        window.fetch = original
        window.fixtureJob = (await result.json()).jobId
        throw new TypeError('Simulated connection loss')
      }
      return result
    }
  }, url)
  const accepted = p.waitForResponse(r=>r.url()===url && r.status()===202)
  await click('Back up')
  await button('Start backup').click({trial:true})
  await button('Start backup').evaluate(b=>{ b.click(); b.click() })
  await accepted
  await button('Retry same request').waitFor()
  const key = await posts[0].headerValue('idempotency-key')
  const warning = async () => {
    const message = await card().innerText()
    assert(message.includes('Backup not confirmed'))
    assert(message.includes('Retrying the same request won’t start a second backup.'))
    assert(message.includes('Request '+key))
    assert(await button('Back up').isDisabled())
  }
  await warning()
  const original = await p.evaluate(()=>window.fixtureJob)
  assert.equal(posts.length,1)
  assert.match(key,/^[a-f0-9-]{36}$/)
  assert.deepEqual(posts[0].postDataJSON(),{revision})
  assert.deepEqual(await record(), {key,environmentId:id,revision})
  await p.reload()
  await button('Retry same request').waitFor()
  await warning()
  await check('recovery')
  await p.setViewportSize({width:390,height:844})
  await warning()
  await check('recovery-phone')
  await p.setViewportSize({width:1366,height:886})
  assert.equal(posts.length,1)
  await click('Retry same request')
  assert.match(await dialog().innerText(),new RegExp('Requested revision\\s+r'+revision))
  const replay = p.waitForResponse(r=>r.url()===url && r.status()===200)
  await click('Retry request')
  assert.equal((await (await replay).json()).jobId,original)
  assert.equal(posts.length,2)
  assert.equal(await posts[1].headerValue('idempotency-key'),key)
  assert.deepEqual(posts[1].postDataJSON(),{revision})
  // The replayed job runs to completion on the Backups tab.
  await p.getByText('Succeeded',{exact:true}).waitFor({timeout:30000})
  assert.equal(await record(),null)
  assert.equal(posts.length,2)
  await check('backup-completed')
  await visit()
  await start()
  await card().filter({hasText:'Backup cooldown'}).waitFor()
  assert.match(await card().innerText(),/Available in [0-9]+:[0-9]{2}/)
  assert.equal(await record(),null)
  assert.notEqual(await posts[2].headerValue('idempotency-key'),key)
  assert(await button('Back up').isDisabled())
  report.routes.push('cancel','duplicate-submit','202-lost','200-replay','reload','cooldown')
  await visit()
  const failure = async (status,code,match,headers={},via) => {
    await simulate(url,status,{code},headers)
    await start(via)
    await card().filter({hasText:match}).waitFor()
  }
  await failure(507,'insufficient_storage',/No backup was accepted/)
  assert.equal(await record(),null)
  await click('Dismiss')
  await failure(429,'backup_limit',/outstanding jobs/)
  await click('Dismiss')
  await failure(429,'busy',/Backup cooldown/,{'retry-after':'2'})
  assert(await button('Back up').isDisabled())
  // After the wait, the card keeps the server's reason until dismissed.
  await button('Dismiss').click({timeout:6000})
  await failure(409,'conflict',/conflicts/)
  assert.match(await card().innerText(),/Backup paused/)
  assert(await button('Back up').isDisabled())
  await click('I checked history')
  await failure(409,'stale_revision',/Review the change/)
  assert.equal(await record(),null)
  await failure(403,'csrf',/Backup not confirmed/,{},'Review new revision')
  assert(await record())
  await simulate(url,404,{code:'not_found'})
  await click('Retry same request')
  await click('Retry request')
  // The site is gone: its details are dropped and the console says why.
  await notice().filter({hasText:'unavailable'}).waitFor()
  assert.equal(await card().count(),0)
  await visit()
  const count = posts.length
  await p.evaluate(id=>sessionStorage.setItem('keelstead.backup.'+id,'broken'),id)
  await p.reload()
  await click('Backups','tab')
  await wait('text=I checked history')
  assert.equal(await button('Retry same request').count(),0)
  assert.equal(await p.getByText(/Retrying the same request/).count(),0)
  assert(await button('Back up').isDisabled())
  await click('I checked history')
  await p.evaluate(()=>{Storage.prototype.setItem=()=>{ throw new Error('disabled') }})
  await start()
  await card().filter({hasText:/No request was sent/}).waitFor()
  assert.equal(posts.length,count)
  report.routes.push('refused-storage','limit','busy','conflict','stale','csrf-refresh','retired','bad-record','storage-disabled')

  // Start with an old revision, let the agent reject it and then explicitly
  // confirm the new revision. Fail the storage update only after acceptance.
  const fresh = site.slice(0,-1) + (2 + suffix)
  const freshId = fresh.split('/').pop()
  const freshURL = base + '/api/v1' + fresh + '/backups'
  const current = revision - 2
  await simulate(base+'/api/v1'+fresh,200,{
    id:freshId,domain:suffix?'dispatch.io':'foundry.studio',revision:0,type:suffix?'docker':'static',
    state:'registered',workers:[],schedulerState:'disabled',lastBackupAt:null
  })
  await p.goto(base+fresh)
  await wait('.overview')
  await click('Backups','tab')
  const stale = p.waitForResponse(r=>r.url()===freshURL && r.status()===409)
  await start()
  assert.equal((await (await stale).json()).code,'stale_revision')
  await card().filter({hasText:'Current revision is r'+current}).waitFor()
  assert.equal(await p.evaluate(()=>sessionStorage.length),0)
  await p.evaluate(()=>{
    const original = Storage.prototype.setItem
    Storage.prototype.setItem = function(key, value) {
      if (key.startsWith('keelstead.backup.') && JSON.parse(value).jobId) throw new Error('quota')
      original.call(this,key,value)
    }
  })
  const created = p.waitForResponse(r=>r.url()===freshURL && r.status()===202)
  await start('Review new revision')
  const reply = await created
  assert.deepEqual(reply.request().postDataJSON(),{revision:current})
  await p.getByText(/Keep this job ID/).first().waitFor()
  await p.getByText('Succeeded',{exact:true}).waitFor({timeout:30000})
  assert.equal(await p.evaluate(()=>sessionStorage.length),0)
  report.routes.push('revision-zero','fresh-confirm','202','storage-after-acceptance','terminal-poll')

  // Interrupted service, a new UUID under the same domain, then sign-out.
  await visit()
  await failure(503,'unavailable',/Backup not confirmed/)
  const held = await record()
  assert(held.key)
  const replacement = '22222222-2222-4222-8222-222222222222'
  await simulate(base+'/api/v1/environments/'+replacement,200,{
    id:replacement,domain:suffix?'api.northline.app':'northline.app',revision,type:'php',
    state:'public-active',workers:[],schedulerState:'running',lastBackupAt:null
  })
  await simulate(base+'/api/v1/environments/'+replacement+'/releases',200,{items:[]})
  await simulate(base+'/api/v1/environments/'+replacement+'/databases',200,{items:[]})
  await simulate(base+'/api/v1/environments/'+replacement+'/backups',200,{items:[],schedule:null,scheduleStats:null})
  await simulate(base+'/api/v1/environments/'+replacement+'/settings?page=1&size=100',200,{port:0,healthPath:'',memoryMiB:0,liveMemoryMiB:null,uploads:false,spa:true,variables:[],total:0,savedConfig:0,pending:false,folder:{ready:false,active:'',base:'',files:null}})
  await simulate(base+'/api/v1/environments/'+replacement+'/staging',200,{environment:'production',copy:null,production:null})
  await simulate(base+'/api/v1/environments/'+replacement+'/domains',200,{items:[{domain:suffix?'api.northline.app':'northline.app',status:'none',issuer:'',expiresAt:null}]})
  await p.goto(base+'/environments/'+replacement+'#backups')
  await button('Back up').waitFor()
  assert.equal(await button('Retry same request').count(),0)
  assert.deepEqual(await record(),held)
  await p.goto(base+target+'#backups')
  await button('Retry same request').waitFor()
  await simulate(url,401,{code:'session'})
  await click('Retry same request')
  await click('Retry request')
  await signedOut(/session ended/)
  assert.equal(await record(),null)
  // Signing in again returns to the same page.
  await signIn()
  await wait('text=Last backup')
  assert.match(p.url(),/#backups$/)
  report.routes.push('503-recovery','recreated-site','account-loss')
}
