// SPDX-License-Identifier: AGPL-3.0-only
// The v0.4.1 screens by keyboard alone, and every progress state they can
// show, in both themes and widths. Only the job answers are simulated.
const assert = require('node:assert/strict')

module.exports = async function states({p,base,site,report,check,dialog,signIn}) {
  const squash = s => s.replace(/\s+/g,' ').trim()
  const named = (role,name) => p.getByRole(role,{name,exact:true}).first()
  const id = site.split('/').pop()
  const digest = 'sha256:'+'a'.repeat(64)
  const fresh = async path => { await p.goto('about:blank'); await p.goto(base+path) }
  const theme = async dark => {
    await named('button','Account').click()
    const name = dark ? 'Dark mode' : 'Light mode'
    if (await named('button',name).count()) await named('button',name).click()
    await p.keyboard.press('Escape')
    assert.equal(await p.evaluate(() => document.documentElement.classList.contains('night')),dark)
  }
  // Both widths, in both themes.
  const looks = async screen => {
    const before = p.viewportSize()
    for (const dark of [true,false]) {
      await theme(dark)
      for (const width of [1366,390]) {
        await p.setViewportSize({width,height:width===390 ? 844 : 886})
        await check(screen+(dark ? '-dark-' : '-light-')+width)
      }
      await p.setViewportSize(before)
    }
  }

  // Tab to a control. What has the focus must be visible at every stop.
  const reach = async target => {
    await target.waitFor()
    for (let i=0;i<90;i++) {
      if (await target.evaluate(e => e===document.activeElement || e.contains(document.activeElement))) return
      await p.keyboard.press('Tab')
      const at = await p.evaluate(() => {
        const e = document.activeElement
        if (!e || e===document.body) return null
        const seen = [e,e.parentElement,e.parentElement?.parentElement].filter(Boolean).map(x => getComputedStyle(x))
        const box = e.getBoundingClientRect()
        return {
          name:(e.getAttribute('aria-label') || e.innerText || e.id || e.tagName).slice(0,60),
          marked:seen.some(s => s.outlineStyle!=='none' && parseFloat(s.outlineWidth)>0 || s.boxShadow!=='none'),
          shown:box.bottom>0 && box.top<innerHeight && box.width>0
        }
      })
      if (at) assert(at.marked && at.shown,'focus is not visible on '+JSON.stringify(at))
    }
    throw Error('the keyboard cannot reach '+target)
  }
  const press = async (target,key='Enter') => { await reach(target); await p.keyboard.press(key) }
  const enter = async (target,text) => { await reach(target); await p.keyboard.type(text) }

  // Add a site from its image without a mouse.
  await fresh('/environments')
  await p.locator('.siteItem').first().waitFor()
  await press(named('button','Add site'))
  const draft = p.locator('.addSiteDraft')
  await press(draft.getByRole('button',{name:/^PHP/}).first())
  await press(draft.getByRole('button',{name:'Docker image',exact:true}),' ')
  await enter(p.getByPlaceholder('ghcr.io/team/shop:1.0'),'registry.example.com/team/app:1.0')
  await enter(p.getByPlaceholder('shop.example.com'),'keys.example.test')
  await press(draft.getByRole('combobox',{name:'Build preset'}))
  // The list appears before the combobox has handed focus to the current option.
  const focused = p.locator('[role="option"]:focus')
  await focused.filter({hasText:'Generic PHP'}).waitFor()
  await p.keyboard.press('ArrowDown')
  await focused.filter({hasText:'Laravel'}).waitFor()
  await p.keyboard.press('Enter')
  await draft.getByRole('checkbox',{name:'Run database migrations'}).waitFor()
  await draft.getByText(/^linux\/amd64/).waitFor()
  await enter(draft.getByLabel('Operator password'),'fixture long password')
  await press(draft.getByRole('button',{name:'Create site and put it online',exact:true}))
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/,{timeout:12000})
  const result = p.locator('.reviewResult')
  await result.filter({hasText:'Your site is online.'}).waitFor()
  await press(result.getByRole('button',{name:'Dismiss result'}))
  // A dialog keeps the focus and gives it back.
  await fresh(site)
  await p.locator('.siteTitle').waitFor()
  const back = named('button','Roll back')
  await press(back)
  await dialog().getByRole('button',{name:'Confirm rollback'}).waitFor()
  for (let i=0;i<12;i++) {
    await p.keyboard.press('Tab')
    assert(await dialog().evaluate(e => e.contains(document.activeElement) || !!document.activeElement.closest('[role=dialog]')),'the focus left the dialog')
  }
  await p.keyboard.press('Escape')
  await dialog().waitFor({state:'detached'})
  await p.waitForTimeout(200)
  assert(await back.evaluate(e => e===document.activeElement),'the focus did not return')
  // Deploy an update without a mouse.
  await press(named('button','Deploy'))
  const image = p.getByLabel('Release image',{exact:true})
  await reach(image)
  await p.keyboard.press('ControlOrMeta+a')
  await p.keyboard.type('registry.example.com/team/app@'+digest)
  await press(named('button','Deploy update'))
  await p.waitForURL('**'+site,{timeout:12000})
  await result.filter({hasText:'is online.'}).waitFor()
  report.routes.push('keyboard')

  // Progress in every state. The lab's own executor never stays in one.
  const job = '44444444-4444-4444-8444-444444444444', safety = '55555555-5555-4555-8555-555555555555'
  let answer
  const jobs = '**/api/v1/jobs/'+job
  await p.route(jobs,r => answer ? r.fulfill({json:answer}) : r.fulfill({status:401,json:{code:'unauthenticated'}}))
  const all = {
    update:['backup','download','test','migrate','switch'],
    setup:['register','repository','database','variables','check','migrate','online']
  }
  const at = (operation,list,change) => ({
    id:job,operation,scope:'site',source:'dashboard',environmentId:id,siteActive:true,domain:'northline.app',submittedAt:new Date().toISOString(),
    startedAt:'',finishedAt:'',revision:36,resultCode:'pending',waitCode:'none',next:'',stages:all[operation].map((s,i) => ({id:s,state:list[i] || 'pending'})),...change
  })
  const page = {update:site+'#deploy-update/'+job,setup:'/environments#add-site/progress/'+job}
  const cases = [
    ['waiting',{state:'queued',waitCode:'another_site'},[],/Waiting for another site’s change to finish/],
    ['paused',{state:'queued',waitCode:'paused'},[],/queue is paused/],
    ['running',{state:'running'},['done','running'],/Working…/],
    ['health',{state:'failed',resultCode:'readiness_failed',next:'deploy'},['done','done','failed','skipped','skipped'],/health check/],
    ['files',{state:'failed',resultCode:'readiness_failed',next:'continue',filesFrom:'github'},[],/health check[\s\S]*Check the files[\s\S]*usually index\.php\.[\s\S]*retire this site and create it again\./],
    ['migration',{state:'failed',resultCode:'migration_failed',next:'deploy',safetyBackup:safety},['done','done','done','failed','skipped'],/some tables may have changed[\s\S]*55555555/],
    ['worker',{state:'failed',resultCode:'worker_drain_pending',next:'deploy'},['done','done','done','done','failed'],/worker/i],
    ['registry',{state:'failed',resultCode:'registry_unreachable',next:'deploy'},['done','failed','skipped','skipped','skipped'],/registry/i],
    ['stale',{state:'failed',resultCode:'stale_plan'},['done','done','done','skipped','failed'],/site changed/],
    ['review',{state:'review',resultCode:'unknown'},['done','done','done','unknown','unknown'],/could not confirm the result[\s\S]*Do not try again/]
  ]
  for (const operation of ['update','setup']) for (const [name,change,list,words] of cases) {
    if (operation==='setup' ? ['worker','registry'].includes(name) : name==='files') continue
    answer = at(operation,operation==='setup' && ['health','files','migration'].includes(name) ? ['done','done','done','done',...(name!=='migration' ? ['failed','skipped'] : ['done','failed'])] : list,
      operation==='setup' && change.next ? {...change,next:'continue'} : change)
    await fresh(page[operation])
    const root = p.locator('.guide,.addSiteDraft').first()
    await root.filter({hasText:words}).waitFor()
    assert.match(squash(await root.innerText()),words)
    if (operation==='setup' && ['health','files'].includes(name)) assert.equal(await root.locator('.setupHints').locator('..').getByRole('heading').innerText(),name==='files' ? 'Check the files' : 'Check the image')
    if (name==='review') assert.equal(await root.getByRole('button',{name:/Try again|Continue/}).count(),0)
    await looks(operation+'-'+name)
  }

  // Signed out while it runs: sign in and return to the same page.
  answer = at('update',['done','running'],{state:'running'})
  await fresh(page.update)
  await p.getByRole('heading',{name:'Updating northline.app'}).waitFor()
  answer = null
  await p.locator('.sessionGate button').waitFor({timeout:15000})
  answer = at('update',['done','running'],{state:'running'})
  await signIn()
  await p.getByRole('heading',{name:'Updating northline.app'}).waitFor()
  assert(p.url().endsWith(page.update),p.url())
  await p.unroute(jobs)

  // A form that is too big says which limit, and keeps what was entered.
  await fresh('/environments')
  await named('button','Add site').click()
  await draft.getByRole('button',{name:/^PHP/}).first().click()
  await draft.getByRole('combobox',{name:'Build preset'}).click()
  await named('option','Laravel').click()
  await draft.getByRole('button',{name:'Docker image',exact:true}).click()
  await p.getByPlaceholder('ghcr.io/team/shop:1.0').fill('registry.example.com/team/app:1.0')
  await p.getByPlaceholder('shop.example.com').fill('big.example.test')
  await draft.getByText(/^linux\/amd64/).waitFor()
  const create = draft.getByRole('button',{name:'Create site and put it online',exact:true})
  for (const [status,json,words] of [
    [413,{code:'setup_too_large'},/exceeds 64 KiB/],[400,{code:'too_many_variables'},/up to 100 variables/],
    [400,{code:'value_too_large',variable:'MAIL_TOKEN'},/MAIL_TOKEN exceeds 16 KiB/],[409,{code:'draft_expired'},/no longer valid/],
    [409,{code:'stale_plan'},/Nothing was created/],[503,{code:'registry_unreachable'},/registry did not answer/]
  ]) {
    await p.route('**/environments/setup/preview',r => r.fulfill({status,json}),{times:1})
    await draft.getByLabel('Operator password').fill('fixture long password')
    await create.click()
    await draft.getByRole('alert').filter({hasText:words}).waitFor()
    assert.equal(await p.getByPlaceholder('shop.example.com').inputValue(),'big.example.test')
    await looks('setup-refused-'+json.code)
  }
}
