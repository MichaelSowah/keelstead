const { chromium, firefox } = require('./package')
const assert = require('node:assert/strict')
const { readFileSync, writeFileSync } = require('node:fs')
const base = 'https://ks-388c207f-cc9b-4f8b-8ed4-b724185e6612.localhost:9443'
const job = '/jobs/' + readFileSync('/tmp/job', 'utf8')
const site = '/environments/11111111-1111-4111-8111-000000000000'
async function run(engine) {
  const name = engine.name()
  const ctx = await engine.launchPersistentContext('/tmp/' + name, {viewport:{width:1366,height:886}})
  const report = { browser:name, version:ctx.browser().version(), errors:[], violations:[], external:[], writes:[], icons:[], routes:[] }
  await ctx.exposeFunction('recordViolation', v => report.violations.push(v))
  await ctx.addInitScript(() => document.addEventListener('securitypolicyviolation', e => window.recordViolation([e.effectiveDirective,e.blockedURI])))
  ctx.on('request', r => {
    const url = new URL(r.url())
    if(url.origin !== base) report.external.push(url.origin)
    if(r.method() !== 'GET') report.writes.push(url.pathname)
  })
  ctx.on('weberror', issue => report.errors.push(issue.error().message))
  const p = ctx.pages()[0]
  p.setDefaultTimeout(4000)
  p.on('console', m => { if (m.type()==='warning') console.log(m.text().slice(0,120)) })
  const click = (name,role='button') => p.getByRole(role,{name,exact:true}).click()
  const wait = s => p.locator(s).first().waitFor()
  const check = async (screen, capture = true) => {
    await p.waitForTimeout(200)
    const data = await p.evaluate(() => ({
      names: Array.from(document.querySelectorAll('svg.iconify'), e=>e.outerHTML.match(/data-icon="([^"]+)/)?.[1] || e.getAttribute('class')),
      empty: document.querySelectorAll('span.iconify,svg.iconify:empty').length,
      wide:document.documentElement.scrollWidth > innerWidth
    }))
    if (capture) await p.screenshot({path:'/results/'+name+'-'+screen+'.png'})
    assert(!data.wide,screen+' overflow')
    assert(!data.empty,screen+' missing icons')
    assert(data.names.length > 0,screen+' no icons')
    if(screen.startsWith('job-') || screen==='job' || screen.startsWith('site-')) {
      assert.equal(await p.locator('.status svg.iconify > *').count() > 0,true,screen)
    }
    if (screen === 'login') assert.equal(data.names.length,2)
    if (screen === 'sites') assert.equal(data.names.length,3+25*3)
    if (screen === 'overview') assert.equal(data.names.length,7)
    if (screen === 'account') assert.equal(data.names.length,8)
    report.routes.push(screen)
    report.icons.push(...data.names)
  }
  p.on('response', async response => {
    const req = response.request()
    if (req.method() !== 'POST') return
    const origin = await req.headerValue('origin')
    const ref = await req.headerValue('referer')
    if (origin !== base || (ref && ref !== base+'/')) report.errors.push('Unexpected POST origin or referring path')
  })
  const signIn = async () => {
    await p.getByLabel('Password').fill('fixture long password')
    await click('Sign in')
    await wait('.account')
  }
  try {
    const response = await p.goto(base+site)
    assert.match(response.headers()['content-security-policy'], /script-src 'self'/)
    await wait('#password')
    await check('login')
    await p.getByLabel('Password').fill('not the fixture')
    await click('Sign in')
    await wait('#password')
    assert.equal(await p.locator('#password').inputValue(),'')
    await wait('[role=alert]')
    assert.match(await p.locator('[role=alert]').innerText(), /Sign-in failed/)
    await signIn()
    await wait('.columns')
    assert.equal(new URL(p.url()).pathname,site)
    await check('overview')
    await click('Account')
    await wait('.profile')
    await check('account')
    await p.keyboard.press('Escape')
    await p.locator('.back').click()
    await wait('.domain')
    await check('sites')
    for(const type of ['php','static','docker','go','proxy']) assert(await p.locator('[data-type='+type+'] svg.iconify').count() > 0,type)
    await click('Next')
    await p.locator('.pages').filter({hasText:'Page 2'}).waitFor()
    await click('Previous')
    await p.locator('.pages').filter({hasText:'Page 1'}).waitFor()
    await p.setViewportSize({width:390,height:844})
    await check('phone')
    await p.locator('.domain').nth(2).click()
    await wait('.columns')
    await check('static')
    await p.setViewportSize({width:1366,height:886})
    await p.goto(base+job)
    await wait('.job')
    await check('job')
    assert.match(await p.locator('main').innerText(), /Completed/)
    const path = '**/api/v1'+job
    let attempts=0
    const simulate = async (url,status,body,headers={})=>{
      await p.route(url, r=>r.fulfill({status,json:body,headers}),{times:1})
    }
    await require('./backups.cjs')({p,name,base,site,click,wait,report,check,simulate})
    for (const state of ['stopped','registered','unknown']) {
      await simulate('**/api/v1'+site,200,{id:site.split('/').pop(),domain:'sample.test',type:'go',state,revision:2,workers:[],lastBackupAt:null,schedulerState:'disabled'})
      await p.goto(base+site)
      await wait('.columns')
      await check('site-'+state,false)
    }
    for (const [status,code,text] of [[400,'invalid','Invalid request'], [403,'csrf','Request denied'], [404,'not_found','unavailable'], [409,'conflict','conflicts'], [421,'','Wrong management'], [429,'backup_limit','outstanding'], [502,'','unavailable'], [503,'','unavailable'], [507,'','Insufficient storage']]) {
      await simulate(path,status,{code})
      await p.goto(base+job)
      await wait('[role=alert]')
      assert((await p.locator('[role=alert]').innerText()).includes(text),String(status))
      await check('http-'+status,false)
    }
    await simulate(path,429,{code:'busy',retryAfterSeconds:1},{'retry-after':'2'})
    await p.goto(base+job)
    await wait('[role=alert]')
    assert(await p.getByText('Try again',{exact:true}).isDisabled())
    await click('Try again')
    await wait('.job')
    const example={id:job.split('/').pop(),environmentId:site.split('/').pop(),revision:3,waitCode:'none',blocksLaterChanges:false}
    for(const state of ['failed','review','unknown','cancelled','running','waiting','queued']){
      await simulate(path,200,{...example,state,resultCode:state==='failed'?'storage':'pending',waitCode:state==='review'?'review_hold':'none'})
      await p.goto(base+job)
      await wait('.status svg')
      if(state==='failed') assert.match(await p.locator('.job').innerText(), /Storage failure after acceptance/)
      await check('job-'+state,false)
    }
    await wait('span[data-state=active]')
    await p.clock.install()
    await p.route(path, async r=>{
      attempts++
      await r.fulfill({json:{...example,state:'waiting',waitCode:'site_reserved',resultCode:'pending',blocksLaterChanges:true}})
    })
    await p.goto(base+job)
    await wait('.job')
    await p.clock.fastForward(65000)
    await wait('text=Updates paused')
    const before=attempts
    await p.mouse.move(40,20)
    await p.clock.fastForward(30000)
    assert.equal(attempts,before)
    await p.keyboard.press('Tab')
    await wait('text=Updating automatically')
    await p.waitForTimeout(300)
    assert.equal(attempts,before+1)
    await p.evaluate(()=>{Object.defineProperty(document,'hidden',{value:true,configurable:true});document.dispatchEvent(new Event('visibilitychange'))})
    await p.clock.fastForward(18000)
    await p.evaluate(()=>{delete document.hidden;document.dispatchEvent(new Event('visibilitychange'))})
    await p.clock.fastForward(18000)
    assert.equal(attempts,before+1)
    await p.unroute(path)
    await p.clock.fastForward(1810000)
    await wait('[role=alert]')
    assert.equal(await p.locator('.job').count(),0)
    report.routes.push('idle','expiry','hidden')
    await p.clock.setSystemTime(new Date())
    await click('Check session')
    await wait('.job')
    await simulate(path,401,{code:'session'})
    await click('Check again')
    await wait('[role=alert]')
    assert.equal(await p.locator('.job').count(),0)
    await click('Check session')
    await wait('.job')
    const other=await ctx.newPage()
    other.setDefaultTimeout(4500)
    await other.goto(base+site)
    await other.locator('.columns').waitFor()
    await click('Account')
    await click('Sign out')
    await wait('#password')
    await other.getByText('Signed out in another tab.').waitFor()
    assert.equal(await other.locator('.columns').count(),0)
    await other.close()
    await signIn()
    await wait('.domain')
    await p.route('**/api/v1/logout', r=>r.abort(),{times:1})
    await click('Account')
    await click('Sign out')
    await wait('[role=alert]')
    assert.match(await p.locator('[role=alert]').innerText(),/unconfirmed/)
    assert.equal(await p.locator('.domain').count(),0)
    report.routes.push('401','cross-tab','logout lost')
    assert.deepEqual(report.errors,[])
    assert.deepEqual(report.external,[])
    assert.deepEqual(report.violations,[])
    assert(report.writes.every(path=>['/api/v1/login','/api/v1/logout'].includes(path) || /^\/api\/v1\/environments\/[a-f0-9-]{36}\/backups$/.test(path)))
    console.log(name,report.routes.join(' '),'passed')
  } catch(e) {
    console.log((await p.locator('body').innerText()).slice(0,280), report.errors.slice(0,3), report.violations.slice(0,2))
    throw e
  } finally {
    report.icons = [...new Set(report.icons)]
    writeFileSync('/results/'+name+'.json',JSON.stringify(report,null,2)+'\n')
    await ctx.close()
  }
}
;(async()=>{for(const engine of [chromium,firefox])await run(engine)})().catch(e=>{console.log(e.stack.slice(0,720));process.exitCode=1})
