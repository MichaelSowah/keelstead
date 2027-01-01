// SPDX-License-Identifier: AGPL-3.0-only
// Deploy update, its progress page, and the one-click actions.
const assert = require('node:assert/strict')

module.exports = async function updates({p,base,site,report,check,sizes,dialog,asks}) {
  const page = i => site.slice(0,-1)+i
  const click = name => p.getByRole('button',{name,exact:true}).first().click()
  const squash = s => s.replace(/\s+/g,' ').trim()
  const sent = verb => report.writes.filter(path => path.endsWith('/'+verb)).length
  const result = p.locator('.reviewResult')
  const steps = async () => (await p.locator('.flowSteps li').allInnerTexts()).map(squash)
  const digest = 'sha256:'+'a'.repeat(64)
  const repo = 'registry.example.com/team/app'
  const image = p.getByLabel('Release image',{exact:true})
  const open = async (i,hash='') => {
    await p.goto('about:blank')
    await p.goto(base+page(i)+hash)
    await p.locator('.siteTitle,.guide').first().waitFor()
  }
  const form = async i => {
    await open(i)
    await click('Deploy')
    await p.getByText('Approved repository '+repo).waitFor()
  }
  // The accepted job, shown in a state that this lab's executor never leaves.
  const jobs = '**/api/v1/jobs/*'
  const hold = async change => {
    const handler = r => r.request().method() !== 'GET' ? r.fallback() : r.fulfill({json:{
      id:r.request().url().split('/').pop(),operation:'update',scope:'site',source:'dashboard',environmentId:site.split('/').pop(),siteActive:true,
      domain:'northline.app',submittedAt:new Date().toISOString(),startedAt:'',finishedAt:'',revision:36,resultCode:'pending',waitCode:'none',...change}})
    await p.route(jobs,handler)
    return () => p.unroute(jobs,handler)
  }
  const stages = (...states) => ['backup','download','test','switch'].map((id,i) => ({id,state:states[i]}))

  // The form: nothing is sent before the button, and every field is visible.
  await form(0)
  const before = report.writes.length
  assert.match(p.url(),/#deploy-update$/)
  assert.equal(await p.getByLabel(/^Release label/).inputValue(),'Release r37')
  assert(await p.getByRole('checkbox',{name:/Back up the site/}).isEnabled())
  await sizes('update-form',async()=>{})
  for (const [value,message] of [['',/image/i],[repo,/tag or digest/],['other.example.com/x@'+digest,/only runs images from/]]) {
    await image.fill(value)
    await click('Deploy update')
    await p.getByRole('alert').filter({hasText:message}).waitFor()
  }
  assert.equal(report.writes.length,before)
  await check('update-form-invalid')

  // A tag shows its digest. Migrations lock the backup and ask for the password.
  await image.fill(repo+':2.0')
  await p.getByText('linux/amd64',{exact:false}).waitFor()
  const migrate = p.getByRole('checkbox',{name:'Run Laravel database migrations'})
  await migrate.click()
  await p.getByText('Required for migrations').waitFor()
  assert.equal(await p.getByRole('checkbox',{name:/Back up the site/}).count(),0)
  await p.getByLabel('Your password').waitFor()
  await sizes('update-migrate',async()=>{})
  await click('Deploy update')
  assert(await p.getByLabel('Your password').evaluate(e => !e.checkValidity() && e === document.activeElement))
  assert.equal(sent('update'),0)
  await migrate.click()
  // Only a Laravel application gets the choice. One with its own database
  // settings sees why the choice is off.
  const databases = '**/api/v1/environments/*/databases'
  const own = await p.evaluate(async url => (await fetch(url)).json(),'/api/v1/environments/'+site.split('/').pop()+'/databases')
  assert(own.items.length > 0)
  for (const [migrations,shown] of [[undefined,0],['own_connection',1],['unverified',1]]) {
    const answer = r => r.fulfill({json:{items:own.items.map(({migrations:_,...d}) => ({...d,...(migrations&&{migrations})}))}})
    await p.route(databases,answer)
    await form(0)
    assert.equal(await migrate.count(),shown,String(migrations))
    assert(await p.getByRole('checkbox',{name:/Back up the site/}).isEnabled())
    if (shown) {
      assert(await migrate.isDisabled())
      await p.getByText(migrations==='unverified'?'could not check the active image':'uses its own database settings').waitFor()
      await check('update-migrate-'+migrations)
    }
    await p.unroute(databases,answer)
  }
  await form(0)
  // Try in staging opens the review of the copy with this image. A new release
  // is sent only from there.
  const deployed = report.writes.filter(path => !path.endsWith('/lookup')).length
  const tryIt = async () => {
    await image.fill(repo+':2.0')
    await click('Try in staging')
    await dialog().getByText('stage.northline.test').first().waitFor()
  }
  await tryIt()
  // A copy approves its own repository, once.
  await dialog().getByText('Approve a repository first.').waitFor()
  assert(await dialog().getByRole('button',{name:'Review',exact:true}).isDisabled())
  await dialog().getByRole('button',{name:'Cancel',exact:true}).click()
  const sources = '**/api/v1/environments/*/sources'
  const approved = r => r.fulfill({json:{environmentId:r.request().url().split('/').at(-2),repository:repo,origins:[],truncated:false}})
  await p.route(sources,approved)
  await tryIt()
  await p.waitForFunction(() => /^sha256:[a-f0-9]{64}$/.test(document.querySelector('.dialog input[placeholder^="sha256"]')?.value))
  await sizes('update-try-in-staging',async()=>{})
  assert.equal(report.writes.filter(path => !path.endsWith('/lookup')).length,deployed)
  await dialog().getByRole('button',{name:'Review',exact:true}).click()
  await dialog().getByText('Digest',{exact:true}).waitFor()
  await dialog().getByRole('button',{name:'Cancel',exact:true}).click()
  await p.unroute(sources,approved)
  await form(0)
  // One click: a review and one submission. Progress stays on this page.
  let release = await hold({state:'running',resultCode:'pending',stages:stages('done','running','pending','pending'),next:''})
  await image.fill(repo+'@'+digest)
  // The page reads the saved commands first.
  const deploy = p.getByRole('button',{name:'Deploy update',exact:true})
  await deploy.click({trial:true})
  await deploy.evaluate(b => { b.click(); b.click() })
  await p.getByRole('heading',{name:'Updating northline.app'}).waitFor()
  assert.match(p.url(),/#deploy-update\/[a-f0-9-]{36}$/)
  assert.equal(await dialog().count(),0)
  assert.equal(sent('update'),1)
  assert.equal((await steps()).length,4)
  assert.equal(await p.locator('.flowSteps li.complete').count(),1)
  assert.equal(await p.locator('.flowSteps li.current').innerText().then(squash),'Getting the new version Working…')
  await sizes('update-running',async()=>{})
  // Leaving and reloading finds the same job. Nothing is sent again.
  const progress = p.url()
  await p.reload()
  await p.getByRole('heading',{name:'Updating northline.app'}).waitFor()
  await open(0)
  await result.filter({hasText:'Getting the new version'}).waitFor()
  assert(await p.getByRole('button',{name:'Deploy',exact:true}).first().isDisabled())
  await check('update-overview')
  await click('View progress')
  assert.equal(p.url(),progress)
  await release()
  await p.waitForURL('**'+site)
  await result.filter({hasText:'Revision r37 is online.'}).waitFor({timeout:12000})
  assert.equal(sent('update'),1)
  await p.locator('.flowActivity').getByText('Deploy update').first().waitFor()
  await check('update-done')
  await click('Dismiss result')
  await result.waitFor({state:'detached'})

  // A failure from r36 can be reopened after r37 went online.
  for (const [resultCode, steps, reason] of [
    ['image_pull_failed',stages('skipped','failed','skipped','skipped'),/Could not pull or verify/],
    ['readiness_failed',stages('skipped','done','failed','skipped'),/No traffic was switched/]
  ]) {
    release = await hold({state:'failed',resultCode,stages:steps,next:'deploy'})
    await p.goto('about:blank')
    await p.goto(progress)
    await p.getByRole('button',{name:'Try again',exact:true}).waitFor()
    const message = squash(await p.locator('.guide').innerText())
    assert.match(message,reason)
    assert.doesNotMatch(message,/still on revision|r36 is online/i)
    if (resultCode === 'readiness_failed') await sizes('update-failed',async()=>{})
    await click('Try again')
    await image.waitFor()
    await release()
  }

  // The check passed but the switch did not: continue, or keep this version.
  const prepared = '22222222-2222-4222-8222-222222222222', named = []
  const note = r => { if (r.method()==='POST' && /\/(activate|discard)(\/preview)?$/.test(r.url())) named.push(r.postDataJSON().candidateId) }
  const ready = async () => {
    const undo = await hold({state:'failed',resultCode:'ready_to_continue',stages:stages('done','done','done','failed'),next:'continue',candidateId:prepared})
    await p.goto('about:blank')
    await p.goto(progress)
    await p.getByRole('button',{name:'Continue',exact:true}).waitFor()
    return undo
  }
  let undo = await ready()
  await sizes('update-ready',async()=>{})
  const activated = sent('activate'), discarded = sent('discard')
  await undo()
  p.on('request',note)
  await click('Continue')
  await result.filter({hasText:'Revision r37 is online.'}).waitFor({timeout:12000})
  assert.equal(sent('activate'),activated+1)
  undo = await ready()
  await undo()
  await click('Keep current version')
  await result.filter({hasText:'Update cancelled. Revision r36 is unchanged.'}).waitFor({timeout:12000})
  assert.equal(sent('discard'),discarded+1)
  p.off('request',note)
  assert.deepEqual([...new Set(named)],[prepared])
  // Another tab replaced the release. Neither button may touch the new one.
  for (const [name,verb] of [['Continue','activate'],['Keep current version','discard']]) {
    undo = await ready()
    await undo()
    undo = await hold({state:'failed',resultCode:'ready_to_continue',stages:stages('done','done','done','failed'),next:''})
    const count = sent(verb)
    await p.route('**/'+verb+'/preview',r=>r.fulfill({status:409,json:{code:'stale_plan'}}),{times:1})
    await click(name)
    await p.getByRole('alert').filter({hasText:'This site changed. Nothing was done.'}).waitFor()
    await p.getByRole('button',{name,exact:true}).waitFor({state:'detached'})
    assert.equal(sent(verb),count)
    if (verb === 'activate') await check('update-replaced')
    await undo()
  }

  // A cron job still ran when Continue was chosen. The release waits, so the
  // page keeps offering it, also after a reload.
  undo = await ready()
  await undo()
  const waited = r => {
    if (r.request().method() !== 'GET') return r.fallback()
    const id = r.request().url().split('/').pop(), first = progress.endsWith(id)
    return r.fulfill({json:{id,operation:first?'update':'activate',scope:'site',source:'dashboard',environmentId:site.split('/').pop(),siteActive:true,domain:'northline.app',
      submittedAt:new Date().toISOString(),startedAt:'',finishedAt:'',revision:36,waitCode:'none',state:'failed',resultCode:first?'ready_to_continue':'job_running',
      ...(first&&{stages:stages('done','done','done','failed'),next:'continue',candidateId:prepared})}})
  }
  await p.route(jobs,waited)
  await click('Continue')
  const kept = p.getByRole('status').filter({hasText:'The private release was kept.'})
  for (const again of [() => {},() => p.reload()]) {
    await again()
    await kept.waitFor()
    for (const name of ['Continue','Keep current version']) await p.getByRole('button',{name,exact:true}).waitFor()
  }
  await sizes('update-cron-waited',async()=>{})
  await p.unroute(jobs,waited)

  // Another site's job is never shown here.
  await p.goto('about:blank')
  await p.goto(base+page(1)+'#deploy-update/'+progress.split('/').pop())
  await p.getByRole('alert').filter({hasText:'does not belong to this site'}).waitFor()

  // The connection drops while the operator leaves. Another version is a new request.
  await form(1)
  const versions = []
  const other = 'sha256:'+'b'.repeat(64)
  const drop = r => {
    versions.push([r.request().headers()['idempotency-key'],r.request().postDataJSON().digest])
    return versions.length === 1 ? r.abort() : r.fulfill({status:409,json:{code:'change_pending'}})
  }
  await p.route('**/api/v1'+page(1)+'/update',drop)
  await image.fill(repo+'@'+digest)
  await click('Deploy update')
  await p.getByText(/may have accepted this request/).waitFor()
  await p.locator('.backLink').first().click()
  await image.waitFor({state:'detached'})
  await click('Deploy')
  await p.getByText('Approved repository '+repo).waitFor()
  assert(await image.isEditable())
  await image.fill(repo+'@'+other)
  await click('Deploy update')
  await p.getByRole('alert').filter({hasText:'Another change to this site is waiting or running.'}).waitFor()
  assert.deepEqual(versions.map(v=>v[1]),[digest,other])
  assert.notEqual(versions[0][0],versions[1][0])
  await p.unroute('**/api/v1'+page(1)+'/update',drop)

  // Status reads that keep failing never leave the site's buttons disabled.
  // One failure is only a blip.
  let reads = 0, down = false
  const running = {id:'33333333-3333-4333-8333-333333333333',operation:'update',scope:'site',source:'dashboard',environmentId:site.split('/').pop(),siteActive:true,
    domain:'northline.app',submittedAt:new Date().toISOString(),startedAt:'',finishedAt:'',revision:36,resultCode:'pending',waitCode:'none',
    state:'running',stages:stages('done','running','pending','pending'),next:''}
  const latest = r => r.fulfill({json:{items:[running]}})
  const flaky = r => (++reads === 2 || down) ? r.fulfill({status:500,json:{code:'unavailable'}}) : r.fulfill({json:running})
  await p.route('**/api/v1'+site+'/activity',latest)
  await p.route(jobs,flaky)
  await open(0)
  await result.filter({hasText:'Getting the new version'}).waitFor()
  while (reads < 3) await p.waitForTimeout(100)
  assert.match(await result.innerText(),/Getting the new version/)
  down = true
  await result.filter({hasText:'Could not read this change. It may still be running.'}).waitFor({timeout:20000})
  assert(await p.getByRole('button',{name:'Deploy',exact:true}).first().isEnabled())
  assert(await p.getByRole('button',{name:'Roll back',exact:true}).first().isEnabled())
  await check('update-unreadable')
  await p.unroute(jobs,flaky)
  await p.unroute('**/api/v1'+site+'/activity',latest)

  // The reply is lost after acceptance. The retry repeats the same request.
  await form(1)
  const seen = []
  const record = r => { if (r.method()==='POST' && r.url().endsWith('/update')) seen.push([r.headers()['idempotency-key'],r.postData()]) }
  p.on('request',record)
  await image.fill(repo+'@'+digest)
  await p.evaluate(() => {
    const send = window.fetch
    window.fetch = async (...args) => {
      const response = await send(...args)
      if (!String(args[0]).endsWith('/update')) return response
      window.fetch = send
      throw new TypeError('Simulated disconnect after acceptance')
    }
  })
  await click('Deploy update')
  await p.getByText(/may have accepted this request/).waitFor()
  assert(!(await image.isEditable()))
  await check('update-lost-reply')
  await click('Retry same request')
  await result.filter({hasText:'Revision r36 is online.'}).waitFor({timeout:12000})
  p.off('request',record)
  assert.equal(seen.length,2)
  assert.deepEqual(seen[0],seen[1])

  // A lost request with migrations asks for no password again, on any field.
  // An earlier update of this site can still run. Deploy waits for its end, so
  // a click at the moment when the page learns of it would do nothing.
  await open(0)
  while (await p.evaluate(async path => (await (await fetch(path)).json()).items.some(j => ['queued','waiting','running'].includes(j.state)),'/api/v1'+site+'/activity')) await p.waitForTimeout(100)
  await form(0)
  await image.fill(repo+'@'+digest)
  await migrate.click()
  await p.getByLabel('Your password').fill('fixture long password')
  await p.route('**/api/v1'+site+'/update',r=>r.abort(),{times:1})
  await click('Deploy update')
  await p.getByText(/may have accepted this request/).waitFor()
  assert.equal(await p.getByLabel('Your password').count(),0)
  await check('update-migrate-lost')

  // A second change to a busy site is refused with a reason.
  await form(1)
  await image.fill(repo+'@'+digest)
  await p.route('**/update/preview',r=>r.fulfill({status:409,json:{code:'change_pending'}}),{times:1})
  await click('Deploy update')
  await p.getByRole('alert').filter({hasText:'Another change to this site is waiting or running.'}).waitFor()

  // Restart: one click, no dialog, and the result where it was clicked.
  await open(0,'#deployments')
  await click('Restart site')
  await result.filter({hasText:/Restarting…|Restarted\./}).waitFor()
  assert.equal(await dialog().count(),0)
  await result.filter({hasText:'Restarted. Revision r37 is online.'}).waitFor({timeout:12000})
  assert.equal(sent('restart'),1)
  assert.match(p.url(),/#deployments$/)
  await sizes('restart-done',async()=>{})
  // Leave during a restart and come back after it ended. Its buttons work.
  await open(0,'#deployments')
  release = await hold({operation:'restart',state:'running'})
  await click('Restart site')
  await result.filter({hasText:'Restarting northline.app'}).waitFor()
  await p.getByRole('tab',{name:'Overview'}).or(p.getByRole('link',{name:'Overview',exact:true})).first().click()
  await p.locator('button:disabled',{hasText:'Roll back'}).waitFor()
  await click('Sites')
  await p.locator('.siteTitle').waitFor({state:'detached'})
  await release()
  await p.waitForTimeout(5000)
  await p.goBack()
  await result.filter({hasText:'Restarted. Revision r37 is online.'}).waitFor({timeout:12000})
  for (const name of ['Deploy','Roll back']) assert(await p.getByRole('button',{name,exact:true}).first().isEnabled(),name)
  await open(5,'#deployments')
  await click('Start site')
  await result.filter({hasText:'render.example.test is online again.'}).waitFor({timeout:12000})
  assert.equal(sent('start'),1)
  // If the server asks for more, the click opens the review instead.
  await open(0,'#deployments')
  await p.evaluate(() => {
    const send = window.fetch
    window.fetch = async (...args) => {
      const response = await send(...args)
      if (!String(args[0]).endsWith('/restart/preview')) return response
      return new Response(JSON.stringify({...await response.json(),requires:['password']}),{headers:{'Content-Type':'application/json'}})
    }
  })
  await click('Restart site')
  await dialog().waitFor()
  assert.equal(sent('restart'),2)
  await dialog().getByRole('button',{name:'Cancel',exact:true}).click()
  await p.goto('about:blank')
}
