const assert = require('node:assert/strict')

module.exports = async function backups({p,name,base,site,click,wait,report,check,simulate}) {
  const suffix = name === 'chromium' ? 0 : 1
  const target = site.slice(0,-1) + suffix
  const id = target.split('/').pop()
  const revision = 36 - suffix
  const url = base + '/api/v1' + target + '/backups'
  const record = () => p.evaluate(id => JSON.parse(sessionStorage.getItem('keelstead.backup.'+id)),id)
  const button = name => p.getByRole('button',{name,exact:true})
  const visit = async () => {
    await p.goto(base + target)
    await wait('.columns')
  }
  const start = async () => {
    await click('Back up')
    await click('Start backup')
  }
  const posts = []
  p.on('request', r => {
    if (r.url() === url && r.method() === 'POST') posts.push(r)
  })
  await visit()
  assert.match(await p.locator('.shortfall').innerText(),/1 below target/)
  assert.equal(await p.locator('.status').innerText(),'Live')
  assert.equal(await p.locator('.status').getAttribute('title'),'public-active')
  await click('Back up')
  const dialog = p.getByRole('dialog')
  await dialog.waitFor()
  const text = await dialog.innerText()
  assert(text.includes(id) && text.includes('r'+revision) && text.includes('This site only') && text.includes('delay'))
  await check('confirm')
  await p.keyboard.press('Escape')
  await dialog.waitFor({state:'hidden'})
  await p.waitForTimeout(100)
  assert(await button('Back up').evaluate(b => b === document.activeElement))
  assert.equal(posts.length,0)
  await p.setViewportSize({width:390,height:844})
  await click('Back up')
  await check('confirm-phone')
  await click('Cancel')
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
  await button('Start backup').evaluate(b=>{ b.click(); b.click() })
  await accepted
  await button('Retry same request').waitFor()
  const warning = async () => {
    const banner = p.locator('.backup-note').filter({hasText:'Unconfirmed backup'})
    const message = await banner.getByRole('alert').innerText()
    assert(message.includes('Unconfirmed backup · r'+revision))
    assert(message.includes('Retrying the same request won’t start a second backup.'))
    assert.equal(await banner.evaluate(el=>getComputedStyle(el).backgroundColor),'rgb(255, 246, 231)')
  }
  await warning()
  const original = await p.evaluate(()=>window.fixtureJob)
  assert.equal(posts.length,1)
  const key = await posts[0].headerValue('idempotency-key')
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
  const replay = p.waitForResponse(r=>r.url()===url && r.status()===200)
  await click('Retry request')
  assert.equal((await (await replay).json()).jobId,original)
  await wait('.job')
  assert.equal(new URL(p.url()).pathname, '/jobs/'+original)
  assert.equal(posts.length,2)
  assert.equal(await posts[1].headerValue('idempotency-key'),key)
  assert.deepEqual(posts[1].postDataJSON(),{revision})
  assert.deepEqual(await record(),{key,environmentId:id,revision,jobId:original})
  assert.match(await p.locator('.job').innerText(),/Not finished yet/)
  await p.reload()
  await wait('text=Archive verification is separate.')
  await wait('.job dd:has-text("UTC")')
  assert.equal(await record(),null)
  assert.equal(posts.length,2)
  await check('backup-completed')
  await visit()
  await start()
  await wait('[role=alert]')
  assert.match(await p.locator('[role=alert]').innerText(),/cooldown.*[0-9]+s/)
  assert.equal(await record(),null)
  assert.notEqual(await posts[2].headerValue('idempotency-key'),key)
  assert(await button('Back up').isDisabled())
  report.routes.push('cancel','duplicate-submit','202-lost','200-replay','reload','cooldown')
  await visit()
  const failure = async (status,code,match,headers={}) => {
    await simulate(url,status,{code},headers)
    await start()
    await p.locator('[role=alert]').filter({hasText:match}).first().waitFor()
  }
  await failure(507,'insufficient_storage',/No backup was accepted/)
  assert.equal(await record(),null)
  await failure(429,'backup_limit',/outstanding jobs/)
  await failure(429,'busy',/Try again in/,{'retry-after':'2'})
  assert(await button('Back up').isDisabled())
  await failure(409,'conflict',/conflicts/)
  assert.equal(await button('Back up').count(),0)
  await click('I checked history')
  await failure(409,'stale_revision',/Review the change/)
  assert.equal(await record(),null)
  await failure(403,'csrf',/Session checked/)
  assert(await record())
  await simulate(url,404,{code:'not_found'})
  await click('Retry same request')
  await click('Retry request')
  await wait('.alert')
  assert.equal(await button('Back up').count(),0)
  await visit()
  const count = posts.length
  await p.evaluate(id=>sessionStorage.setItem('keelstead.backup.'+id,'broken'),id)
  await p.reload()
  await wait('text=I checked history')
  assert.equal(await button('Retry same request').count(),0)
  assert.equal(await p.getByText(/Retrying the same request/).count(),0)
  assert.equal(await button('Back up').count(),0)
  await click('I checked history')
  await p.evaluate(()=>{Storage.prototype.setItem=()=>{ throw new Error('disabled') }})
  await start()
  await wait('[role=alert]')
  assert.match(await p.locator('[role=alert]').innerText(),/No request was sent/)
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
  const stale = p.waitForResponse(r=>r.url()===freshURL && r.status()===409)
  await start()
  assert.equal((await (await stale).json()).code,'stale_revision')
  await p.locator('[role=alert]').filter({hasText:'Current revision is r'+current}).waitFor()
  assert.equal(await p.evaluate(()=>sessionStorage.length),0)
  await p.evaluate(()=>{
    const original = Storage.prototype.setItem
    Storage.prototype.setItem = function(key, value) {
      if (key.startsWith('keelstead.backup.') && JSON.parse(value).jobId) throw new Error('quota')
      original.call(this,key,value)
    }
  })
  const created = p.waitForResponse(r=>r.url()===freshURL && r.status()===202)
  await start()
  const reply = await created
  assert.deepEqual(reply.request().postDataJSON(),{revision:current})
  await wait('.job')
  await p.locator('[role=alert]').filter({hasText:'Keep this job link'}).waitFor()
  await wait('text=Archive verification is separate.')
  assert.equal(await p.evaluate(()=>sessionStorage.length),0)
  report.routes.push('revision-zero','fresh-confirm','202','storage-after-acceptance','terminal-poll')

  // Interrupted service, a new UUID under the same domain, then sign-out.
  await visit()
  await failure(503,'unavailable',/unconfirmed/)
  const held = await record()
  assert(held.key)
  const replacement = '22222222-2222-4222-8222-222222222222'
  await simulate(base+'/api/v1/environments/'+replacement,200,{
    id:replacement,domain:suffix?'api.northline.app':'northline.app',revision,type:'php',
    state:'public-active',workers:[],schedulerState:'running',lastBackupAt:null
  })
  await p.goto(base+'/environments/'+replacement)
  await button('Back up').waitFor()
  assert.equal(await button('Retry same request').count(),0)
  assert.deepEqual(await record(),held)
  await visit()
  await button('Retry same request').waitFor()
  await simulate(url,401,{code:'session'})
  await click('Retry same request')
  await click('Retry request')
  await wait('text=Check session')
  assert.equal(await record(),null)
  await click('Check session')
  await wait('.columns')
  report.routes.push('503-recovery','recreated-site','account-loss')
}
