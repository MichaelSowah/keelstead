const { chromium, firefox } = require('./package')
const assert = require('node:assert/strict')
const { readFileSync, unlinkSync, writeFileSync } = require('node:fs')
const base = 'https://ks-388c207f-cc9b-4f8b-8ed4-b724185e6612.localhost:9443'
const job = '/jobs/' + readFileSync('/tmp/job', 'utf8')
const session = require('./session.cjs')
const version = readFileSync('/lab/version', 'utf8').trim()
const site = '/environments/11111111-1111-4111-8111-000000000000'
async function run(engine) {
  const name = engine.name()
  const launch = profile => engine.launchPersistentContext('/tmp/' + profile, {viewport:{width:1366,height:886}})
  const ctx = await launch(name)
  const report = { browser:name, version:ctx.browser().version(), errors:[], violations:[], external:[], writes:[], icons:[], routes:[] }
  await ctx.exposeFunction('recordViolation', v => { report.violations.push(v) })
  await ctx.addInitScript(() => document.addEventListener('securitypolicyviolation', e => window.recordViolation([e.effectiveDirective,e.blockedURI])))
  const sourceReads = []
  ctx.on('request', r => {
    const url = new URL(r.url())
    if(url.pathname.endsWith('/sources')) sourceReads.push(url.pathname)
    if(url.origin !== base) report.external.push(url.origin)
    if(r.method() !== 'GET') report.writes.push(url.pathname)
  })
  // The last refused answers say why a page stayed empty.
  const refused = []
  ctx.on('response', async r => {
    if (r.status()<400) return
    refused.push(r.status()+' '+new URL(r.url()).pathname)
    session.wait(await r.json().catch(() => ({})))
  })
  ctx.on('weberror', issue => report.errors.push(issue.error().message))
  const p = ctx.pages()[0]
  p.setDefaultTimeout(4000)
  p.on('console', m => { if (m.type()==='warning') console.log(m.text().slice(0,120)) })
  const click = (name,role='button') => p.getByRole(role,{name,exact:true}).click()
  const wait = s => p.locator(s).first().waitFor()
  const password = () => p.getByLabel('Password',{exact:true})
  const menuitem = name => p.getByRole('menuitem',{name,exact:true})
  const dialog = () => p.locator('.dialog')
  const notice = () => p.locator('#notice')
  // Nuxt UI selects: open the trigger, then choose an option from the menu.
  const pick = async (label, option) => {
    await p.getByRole('combobox',{name:label,exact:true}).click()
    await p.getByRole('option',{name:option,exact:true}).click()
    await p.getByRole('listbox').waitFor({state:'detached'})
  }
  const check = async (screen, capture = true) => {
    await p.waitForTimeout(200)
    for (const box of await p.locator('.ksModal').all()) assert.equal(await box.getAttribute('aria-modal'),'true',screen)
    // The preview's sample fields never belong here.
    assert.equal(await p.getByText('Design review only').count()+await p.getByPlaceholder('Use a test password').count(),0,screen)
    // Inventory every unavailable button on each loaded screen. Synthetic
    // dispatch also exercises the guard when native disabled is bypassed.
    const writes = report.writes.length
    const disabled = await p.evaluate(async () => {
      const snapshot = () => [location.href, ...[...document.querySelectorAll('.dialog,.editArea,#notice,input,form')]
        .map(e => [e.outerHTML, e.value])]
      const before = snapshot()
      const controls = [...document.querySelectorAll('button[aria-disabled=true][title="Not connected yet"]')]
      for (const button of controls) {
        if (!button.disabled) throw Error('unguarded: ' + button.outerHTML)
        button.click()
        for (const key of ['Enter',' ']) button.dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true}))
        button.dispatchEvent(new MouseEvent('click',{bubbles:true,cancelable:true}))
      }
      await Promise.resolve()
      if (JSON.stringify(before)!==JSON.stringify(snapshot())) throw Error('unavailable control changed the view')
      return controls.map(b => b.innerText || b.title)
    })
    // A page may ask just now which programs its image has. It waits longer
    // for that than the network is quiet, and no button does it.
    assert.deepEqual(report.writes.slice(writes).filter(path=>!path.endsWith('/commands-save/preview')),[],screen)
    ;(report.disabled ||= {})[screen] = disabled
    const data = await p.evaluate(() => ({
      names: Array.from(document.querySelectorAll('svg.iconify'), e=>e.outerHTML.match(/data-icon="([^"]+)/)?.[1] || e.getAttribute('class')),
      empty: document.querySelectorAll('span.iconify,svg.iconify:empty').length,
      wide:document.documentElement.scrollWidth > innerWidth
    }))
    if (capture) await p.screenshot({path:'/results/'+name+'-'+screen+'.png'})
    assert(!data.wide,screen+' overflow')
    assert(!data.empty,screen+' missing icons')
    // The step for the panel domain is a form without any.
    assert(data.names.length > 0 || screen.startsWith('panel-step'),screen+' no icons')
    // Connect asks for the operator's own SSH login in place of its example.
    const login = await p.getByText('Replace the sample SSH login with yours.').count()
    assert.equal(await p.getByText(/sample|Design review|Preview only/i).count(),login,screen+' sample content')
    report.routes.push(screen)
    report.icons.push(...data.names)
  }
  // Measure before any click can scroll an off-screen confirmation into view.
  const sizes = async (screen, inspect) => {
    const previous = p.viewportSize()
    for (const width of [1366,390]) {
      await p.setViewportSize({width,height:width===390 ? 844 : 886})
      await inspect(width)
      await check(screen+'-'+width)
    }
    await p.setViewportSize(previous)
  }
  const selectGap = async label => {
    const gap = await p.getByRole('combobox',{name:label,exact:true}).evaluate(el=>{
      const value=el.querySelector('[data-slot=value], [data-slot=placeholder]')
      const arrow=el.querySelector('[data-slot=trailing] svg')
      return arrow.getBoundingClientRect().left-value.getBoundingClientRect().right
    })
    assert(gap>=8,label+' gap: '+gap)
  }
  const choiceGaps = async screen => {
    const gaps = await dialog().evaluate(el=>[...el.querySelectorAll('[role=checkbox]')].map(c=>{
      const box=c.closest('.choice')
      if (!box) return null
      const at=box.getBoundingClientRect(), before=box.previousElementSibling, after=box.nextElementSibling
      return [before ? at.top-before.getBoundingClientRect().bottom : 99, after ? after.getBoundingClientRect().top-at.bottom : 99]
    }))
    assert(gaps.length>0 && gaps.every(g=>g && g[0]>=12 && g[1]>=10),screen+' checkbox spacing '+JSON.stringify(gaps))
  }
  const confirmation = async (screen, button, checkbox=true) => {
    await dialog().getByRole('button',{name:button,exact:true}).waitFor()
    await sizes(screen, async width => {
      const measured = await dialog().evaluate(el=>{
        const panel=el.closest('.ksModal')
        const box=panel.getBoundingClientRect()
        const buttons=[...el.querySelectorAll('.end button')]
        const visible=buttons.length>0 && buttons.every(b=>{
          const r=b.getBoundingClientRect()
          return r.width>0 && r.height>0 && r.top>=Math.max(0,box.top) && r.left>=Math.max(0,box.left)
            && r.right<=Math.min(innerWidth,box.right) && r.bottom<=Math.min(innerHeight,box.bottom)
        })
        const aligned=[...el.querySelectorAll('[role=checkbox]')].map(c=>{
          const tick=c.getBoundingClientRect()
          const range=document.createRange()
          range.selectNodeContents(el.querySelector('label[for="'+c.id+'"]'))
          // Firefox includes zero-area rectangles for Vue fragment boundaries.
          const line=[...range.getClientRects()].find(r=>r.width && r.height)
          return !!line && line.left>tick.right && Math.abs((tick.top+tick.bottom-line.top-line.bottom)/2)<=4
        })
        return {visible,aligned,scroll:panel.scrollTop,side:panel.classList.contains('reviewSide'),
          width:box.width, right:box.right}
      })
      if (screen==='promotion-schema') {
        assert(measured.side && measured.width>=Math.min(width,680), 'promotion slideover width')
        assert(Math.abs(measured.right-width)<=1, 'anchored right')
      }
      assert.equal(measured.scroll,0,screen+' already scrolled '+width)
      assert(measured.visible,screen+' footer '+width)
      assert.deepEqual(measured.aligned,checkbox ? [true] : [],screen+' checkbox '+width)
      if (checkbox) await choiceGaps(screen+' '+width)
    })
  }
  p.on('response', async response => {
    const req = response.request()
    if (req.method() !== 'POST') return
    const origin = await req.headerValue('origin')
    const ref = await req.headerValue('referer')
    if (origin !== base || (ref && ref !== base+'/')) report.errors.push('Unexpected POST origin or referring path')
  })
  const signIn = async () => {
    // A protected request may have failed while the browser still has
    // a valid session. Retry must check it before collecting a password.
    const retry = p.locator('.sessionGate button')
    if (await retry.count()) {
      await retry.click()
      await wait('.workSpace,#auth-password')
      if (await p.locator('.workSpace').count()) return
    }
    await session.email(p)
    await password().fill('fixture long password')
    await click('Sign in')
    await session.complete(p,check)
    await wait('.workSpace')
  }
  const signedOut = async text => {
    if (text) await p.locator('.authError').filter({hasText:text}).waitFor()
    await wait('.sessionGate button')
    assert.equal(await password().count(),0)
    assert.equal(await p.locator('.workSpace').count(),0)
    if (text) assert.match(await p.locator('.authError').innerText(),text)
  }
  const current = () => p.locator('.main-nav [aria-current=page]').innerText()
  // Job details are a dialog over the jobs list.
  const squash = x => x.replace(/\s+/g,' ').trim()
  const details = async () => {
    await dialog().waitFor()
    return dialog().innerText()
  }
  // The approved table: exactly these fields, never one more.
  const asks = async (domain, secret, form = dialog()) => {
    await dialog().getByRole('button',{name:'Checking…',exact:true}).waitFor({state:'detached'})
    const name = form.getByLabel(/Type .* to confirm/)
    const pass = form.getByLabel('Your password')
    assert.deepEqual([await name.count(),await pass.count()],[domain ? 1 : 0,secret ? 1 : 0])
    if (domain) await name.fill(domain)
    if (secret) await pass.fill('fixture long password')
  }
  try {
    const response = await p.goto(base+site)
    assert.match(response.headers()['content-security-policy'], /script-src 'self'/)
    await password().waitFor()
    assert.equal(await password().inputValue(),'')
    assert.equal(await password().getAttribute('autocomplete'),'current-password')
    await require('./session.cjs').centered(p)
    await check('login')
    await click('Show password')
    assert.equal(await password().getAttribute('type'),'text')
    await click('Hide password')
    await password().fill('not the fixture')
    await click('Sign in')
    await wait('[role=alert]')
    assert.equal(await password().inputValue(),'')
    assert.match(await p.locator('[role=alert]').innerText(), /Sign-in failed/)
    await signIn()
    await wait('.overview')
    // Shorter local loop while working on one screen.
    if (process.env.KS_ONLY === 'updates') {
      await require('./updates.cjs')({p,base,site,report,check,sizes,dialog,asks})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'updates passed')
    }
    if (process.env.KS_ONLY === 'data') {
      await require('./data.cjs')({p,base,site,report,check,sizes,dialog,asks})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'data passed')
    }
    if (process.env.KS_ONLY === 'access') {
      await require('./access.cjs')({p,base,site,report,check,sizes,dialog})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'access passed')
    }
    if (process.env.KS_ONLY === 'runtime') {
      await require('./runtime.cjs')({p,base,site,report,check,sizes,dialog,asks})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'runtime passed')
    }
    if (process.env.KS_ONLY === 'ops') {
      await require('./ops.cjs')({p,base,site,report,check,sizes,dialog,signIn})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'ops passed')
    }
    if (process.env.KS_ONLY === 'session') {
      await require('./session.cjs')({ctx,base,site,report})
      return console.log(name,'session passed')
    }
    const transferReviews = async (catalogue,scope) => {
      await catalogue.locator('summary').first().click()
      for(const [button,verb] of [['Send off-site','push'],['Back up and send off-site','capture']]){
        await catalogue.getByRole('button',{name:button,exact:true}).click()
        await dialog().getByText(/unencrypted metadata receipt/).waitFor()
        await asks('',false)
        if(verb==='push') await dialog().getByText('8c4b1d2e-3f5a-4b6c-8d7e-000000000000',{exact:true}).waitFor()
        await check(scope+'-offsite-'+verb)
        await click('Cancel')
        await dialog().waitFor({state:'detached'})
      }
    }
    if (process.env.KS_ONLY === 'server') {
      await require('./server-pages.cjs')({p,base,check,asks,click,wait,details,dialog,squash,transferReviews})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'server passed')
    }
    if (process.env.KS_ONLY === 'admin') {
      await require('./admin.cjs')({p,base,site,report,sizes,launch})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'admin passed')
    }
    if (process.env.KS_ONLY === 'states') {
      await require('./states.cjs')({p,base,site,report,check,dialog,signIn})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'states passed')
    }
    if (process.env.KS_ONLY === 'private') {
      await require('./create-site.cjs').privateSite({p,ctx,base,report,sizes,signIn})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'private passed')
    }
    if (process.env.KS_ONLY === 'draft') {
      await p.goto(base+'/environments')
      await wait('.siteItem')
      await require('./add-site.cjs')(p, check)
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'draft passed')
    }
    if (process.env.KS_ONLY === 'create') {
      await require('./create-site.cjs').databaseSite({p,base,report,check,sizes})
      await require('./create-site.cjs').createSite({p,base,report,check,sizes,signIn,launch})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'create passed')
    }
    if (process.env.KS_ONLY === 'files') {
      await require('./files.cjs')({p,base,site,report,check,sizes,dialog})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'files passed')
    }
    if (process.env.KS_ONLY === 'node') {
      await require('./node.cjs')({p,base,report,check,sizes})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'node passed')
    }
    if (process.env.KS_ONLY === 'programs') {
      await require('./programs.cjs')({p,base,report,check,sizes})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'programs passed')
    }
    if (process.env.KS_ONLY === 'static') {
      await require('./static.cjs')({p,base,report,check,sizes})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'static passed')
    }
    if (process.env.KS_ONLY === 'schedules') {
      await require('./schedules.cjs')({p,base,site,report,check,sizes,dialog})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'schedules passed')
    }
    if (process.env.KS_ONLY === 'disk') {
      await require('./disk.cjs')({p,base,site,report,check,sizes,dialog,signIn})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'disk passed')
    }
    if (process.env.KS_ONLY === 'protection') {
      await require('./protection.cjs')({p,base,site,report,check,sizes,dialog})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'protection passed')
    }
    if (process.env.KS_ONLY === 'ci') {
      await require('./ci.cjs')({p,base,site,report,check,sizes})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'ci passed')
    }
    if (process.env.KS_ONLY === 'mysql') {
      await require('./create-site.cjs').databaseSite({p,base,report,check,sizes})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'mysql passed')
    }
    if (process.env.KS_ONLY === 'scheduler') {
      await require('./scheduler.cjs')({p,base,report,check})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'scheduler passed')
    }
    if (process.env.KS_ONLY === 'tabs') {
      await require('./tabs.cjs')({p,base,site,check})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'tabs passed')
    }
    if (process.env.KS_ONLY === 'folders') {
      await require('./folders.cjs')({p,base,click,report,check,sizes,confirmation,dialog,signIn})
      assert.deepEqual([report.errors,report.external,report.violations],[[],[],[]])
      return console.log(name,'folders passed')
    }
    assert.equal(new URL(p.url()).pathname,site)
    assert.equal(await current(),'Sites')
    assert.match(squash(await p.locator('.overview').innerText()), /Configured memory 512 MiB · Pending Live limit 256 MiB/)
    await check('overview')
    await require('./session.cjs')({ctx,base,site,report})
    // The broadcast locked every tab. Recheck the still-valid lab session.
    await p.reload()
    await wait('.overview')
    // Routing shows the server's own settings. See ops.cjs for the rest.
    await require('./tabs.cjs')({p,base,site,check})
    await click('Domains','tab')
    await p.locator('.routing').getByText('Saved · draft #1').waitFor()
    assert.match(p.url(),/#domains$/)
    await check('routing')
    await click('Overview','tab')
    assert(await p.getByRole('button',{name:'Deploy',exact:true}).isEnabled())
    await click('Account')
    await wait('.userMenu')
    await check('account')
    await click('Dark mode')
    await wait('html.night')
    assert.equal(await p.evaluate(()=>getComputedStyle(document.documentElement).colorScheme),'dark')
    await check('dark')
    await click('Light mode')
    await p.keyboard.press('Escape')
    await click('Backups','tab')
    await wait('text=Last backup')
    assert.match(p.url(),/#backups$/)
    // Recovery points with the operator's last check; no checksum leaves the server.
    const points = p.locator('#recovery-points')
    await points.locator('.panel-toggle').click()
    await points.locator('tbody tr').first().waitFor()
    const pointRows = (await points.locator('tbody tr').allInnerTexts()).map(squash)
    assert.equal(pointRows.length,3)
    assert.match(pointRows[0],/^northline\.app Off-site · #3f2a9c1e .*342 MB Verified Details Verify$/)
    assert.match(pointRows[1],/^northline\.app Local · #8c1d2e3f .*340 MB Not checked Details Verify$/)
    assert.match(pointRows[2],/Check failed/)
    await points.getByRole('button',{name:'Verify'}).first().click()
    await dialog().getByText('3f2a9c1e-4b7d-4c2a-9e1f-0a6b5c4d3e21',{exact:true}).waitFor()
    assert.equal(await dialog().locator('input[type=password]').count(),0)
    await check('verify-site-review')
    await click('Cancel')
    await points.getByRole('button',{name:'Details'}).first().click()
    const point = await details()
    for (const fact of [/Backup #3f2a9c1e/,/Backup ID\s+3f2a9c1e-4b7d-4c2a-9e1f-0a6b5c4d3e21/,/Location\s+Local \+ off-site/,/Status\s+Verified/,/keelstead backup verify 3f2a9c1e/])
      assert.match(point,fact)
    assert.doesNotMatch(point,/sha256|Revision/i)
    await check('backup-details')
    await click('Done')
    await dialog().waitFor({state:'detached'})
    const attemptsPanel = points.locator('.catalogue')
    await attemptsPanel.getByText('Page 1 · 26 records').waitFor()
    await attemptsPanel.getByRole('button',{name:'Next'}).click()
    await attemptsPanel.getByText('Page 2 · 26 records').waitFor()
    assert.equal(await attemptsPanel.locator('summary').count(),1)
    await attemptsPanel.locator('summary').click()
    await attemptsPanel.getByText(/8c4b1d2e-3f5a-4b6c-8d7e-000000000025/).waitFor()
    await attemptsPanel.getByRole('button',{name:'Previous'}).click()
    await attemptsPanel.getByText('Page 1 · 26 records').waitFor()
    assert.equal(await attemptsPanel.getByText('Preview retention').count(),0)
    await check('catalogue-attempts')
    await transferReviews(attemptsPanel,'site')
    // The clean-up preview covers the whole server. A site page links to it.
    await attemptsPanel.getByRole('button',{name:'Server recovery points',exact:true}).click()
    await p.getByRole('heading',{name:'Local backup clean-up'}).waitFor()
    await p.getByRole('button',{name:'Preview retention',exact:true}).waitFor()
    await p.goBack()
    const schedules = p.locator('#schedules')
    await schedules.locator('.panel-toggle').click()
    // One form without a dialog. See schedules.cjs for the rest.
    await schedules.getByText('Daily · 03:30 UTC · 03:30 your time · Off-site · Manual · Enabled').waitFor()
    await schedules.getByRole('button',{name:'Edit',exact:true}).click()
    await schedules.locator('form').getByText(/^Next run \d{4}-\d\d-\d\d 03:30 UTC · 03:30 your time · in \d/).waitFor()
    await check('schedule-edit')
    await schedules.getByRole('button',{name:'Cancel',exact:true}).click()
    const restore = p.locator('#restore')
    await restore.locator('.panel-toggle').click()
    await restore.locator('tbody tr').first().waitFor()
    assert.equal(await restore.locator('tbody tr').count(),3)
    await restore.getByRole('button',{name:'Review restore'}).first().click()
    assert.match(await details(),/Recovery point #3f2a9c1e-4b7d-4c2a-9e1f-0a6b5c4d3e21[\s\S]*keelstead backup restore --help/)
    await check('backup-restore')
    await dialog().getByRole('button',{name:'Close',exact:true}).last().click()
    await dialog().waitFor({state:'detached'})
    await check('backups')
    // Settings: read-only Domain settings, stored runtime settings and names only.
    await click('Settings','tab')
    assert.match(p.url(),/#settings$/)
    await wait('.domainSettings')
    assert.equal(await p.locator('#siteDomain').inputValue(),'northline.app')
    assert.equal(await p.locator('#siteRoot').inputValue(),'public')
    assert.equal(await p.locator('#siteRoot').getAttribute('readonly'),'')
    assert.equal(await p.locator('#sitePort').inputValue(),'8080')
    assert.equal(await p.locator('#sitePort').getAttribute('readonly'),'')
    assert.match(await p.locator('.domainSettings').innerText(),/Root directory[\s\S]*Serves files from \/app\/public[\s\S]*Production changes when you promote a tested release[\s\S]*Change on staging/)
    assert.equal(await p.locator('.domainSettings').getByRole('button',{name:'Browse directory'}).isDisabled(),true)
    assert(await p.locator('.domainSettings').getByRole('button',{name:'Save changes'}).isDisabled())
    const runtime = p.locator('#runtime')
    await runtime.locator('dl').first().waitFor()
    assert.match(squash(await runtime.locator('dl').first().innerText()),/HTTP port .*8080 Health path .*\/health Memory limit .*256 MiB 512 MiB · Saved · applies at the next restart Grace period .*10 s .*Document root public · Change it in Domain settings Uploads Enabled/)
    const editMemory = runtime.getByRole('button',{name:'Edit',exact:true})
    await editMemory.click()
    const limit = runtime.getByLabel('Memory limit',{exact:true})
    assert.equal(await limit.inputValue(),'512')
    // What the image sets is shown and has no field.
    for(const label of ['Engine','PHP version','Build preset','Source']) {
      assert.equal(await runtime.locator('dt').filter({hasText:label}).count(),1,label)
      assert.equal(await runtime.getByLabel(label,{exact:true}).count(),0,label)
    }
    assert(await runtime.getByLabel('HTTP port',{exact:true}).isEnabled())
    await limit.fill('255')
    await runtime.getByRole('alert').filter({hasText:'Enter a whole number from 256 to 65536.'}).waitFor()
    assert(await runtime.getByRole('button',{name:'Save and restart'}).isDisabled())
    await limit.fill('640')
    await runtime.getByRole('button',{name:'Cancel',exact:true}).click()
    assert.equal(await limit.count(),0)
    assert.equal(await dialog().count(),0)
    assert(!report.writes.some(path=>/\/(memory|runtime)(\/preview)?$/.test(path)))
    assert.doesNotMatch(await p.locator('body').innerText(),/Candidate saved/)
    assert(await p.getByRole('button',{name:'Save candidate'}).isEnabled())
    assert(await p.getByRole('button',{name:'Test in staging'}).isDisabled())
    assert(await runtime.getByRole('button',{name:'Stop site'}).isEnabled())
    assert(await runtime.getByRole('button',{name:'Retire site'}).isEnabled())
    await click('Environment','tab')
    assert.match(p.url(),/#environment$/)
    const env = p.locator('#variables')
    await env.locator('tbody tr').first().waitFor()
    assert.deepEqual((await env.locator('tbody tr').allInnerTexts()).map(squash),['APP_ENV production Setting In use Edit Remove','APP_KEY •••••••• Secret In use Edit Remove'])
    for (const name of ['Edit','Remove','Add variable'])
      assert(await env.getByRole('button',{name}).first().isEnabled())
    await check('environment')
    await click('Settings','tab')
    // See protection.cjs for the rest of these.
    for (const [panel,text] of [['#cache','Lifetime'],['#security','Visitors need a name and a password before they see this site.'],['#ip-and-bot-rules','No rules yet.']]) {
      await p.locator(panel+' .panel-toggle').click()
      await p.locator(panel).getByText(text,{exact:true}).waitFor()
    }
    await check('settings')
    // Logs: the application's redacted output, paged back through yesterday.
    await click('Logs','tab')
    assert.match(p.url(),/#logs$/)
    const logRows = p.locator('.logs > div')
    const checkLogArrows = async () => {
      const gaps = await p.locator('main [role=combobox]').evaluateAll(selects => selects.map(select => {
        const label = select.querySelector('[data-slot=value]').getBoundingClientRect()
        const arrow = select.querySelector('[data-slot=trailing] svg').getBoundingClientRect()
        return [Math.round(arrow.left - label.right), Math.round(select.getBoundingClientRect().right - arrow.right)]
      }))
      assert.equal(gaps.length,3)
      assert(gaps.every(([gap,inset]) => gap >= 8 && gap === gaps[0][0] && inset >= 8 && inset === gaps[0][1]),
        'Log select gaps and insets: '+JSON.stringify(gaps))
    }
    const choose = async (n, option) => {
      await p.locator('main [role=combobox]').nth(n).click()
      await p.getByRole('option',{name:option,exact:true}).click()
    }
    await checkLogArrows()
    await p.locator('main [role=combobox]').first().click()
    assert.deepEqual(await p.getByRole('option').allInnerTexts(),['All','Application','Access','Caddy','Worker','Cron jobs','Error logs'])
    await p.keyboard.press('Escape')
    await choose(1,'Yesterday')
    // The server answers in parts, and the page goes on until it has enough.
    await p.waitForFunction(()=>document.querySelectorAll('.logs > div').length===120)
    const firstPage = (await logRows.allInnerTexts()).map(squash)
    // Six lines of the application come in an hour.
    assert.match(firstPage[0],/^\d{4}-\d\d-\d\d 04:00:00 UTC Application out \S/)
    assert.match(firstPage.at(-1),/ 23:55:00 UTC Application out \[redacted\]$/)
    assert.ok(firstPage.some(r=>/ \[redacted\]$/.test(r)))
    assert.equal(await p.getByRole('button',{name:'Export logs'}).isEnabled(),true)
    await check('logs')
    const logSearch = p.getByRole('searchbox',{name:'Search logs'})
    await logSearch.focus()
    assert.deepEqual(await logSearch.evaluate(input => {
      const label = input.closest('label')
      const field = getComputedStyle(label)
      const inner = getComputedStyle(input)
      const search = label.getBoundingClientRect()
      const stream = label.parentElement.querySelector('[role=combobox]').getBoundingClientRect()
      return [field.outlineStyle, inner.outlineStyle, inner.boxShadow, search.y === stream.y && search.height === stream.height]
    }), ['solid','none','none',true])
    await check('logs-focus')
    await click('Show older lines')
    await p.waitForFunction(()=>document.querySelectorAll('.logs > div').length===144)
    assert.match(squash(await logRows.first().innerText()),/ 00:00:00 UTC /)
    assert.equal(await p.getByRole('button',{name:'Show older lines'}).count(),0)
    // The server searches the whole day.
    await p.getByPlaceholder('Search logs').fill('slow query')
    await p.waitForFunction(()=>document.querySelectorAll('.logs > div').length===48)
    await p.getByPlaceholder('Search logs').fill('no-such-line')
    await wait('text=No matching logs.')
    await p.getByPlaceholder('Search logs').fill('')
    await choose(2,'10 lines')
    await p.waitForFunction(()=>document.querySelectorAll('.logs > div').length===10)
    await checkLogArrows()
    await choose(1,'Today')
    await choose(2,'100 lines')
    // A static site has no container output.
    await p.goto(base+'/environments/11111111-1111-4111-8111-000000000002#logs')
    await p.locator('main [role=combobox]').first().click()
    await p.getByRole('option',{name:'Access',exact:true}).waitFor()
    assert.deepEqual((await p.getByRole('option').allInnerTexts()).filter(n=>['All','Application','Worker','Cron jobs'].includes(n)),[])
    await p.keyboard.press('Escape')
    await check('logs-static')
    // Restore blockers: a private recovery copy, then a cut-over site with a group still off.
    const recovered = '/environments/11111111-1111-4111-8111-000000000009'
    await p.goto(base+recovered+'#workers-cron')
    const keptGroups = p.locator('#worker-groups')
    await keptGroups.locator('tbody tr').first().waitFor()
    assert.deepEqual((await keptGroups.locator('tbody tr').allInnerTexts()).map(squash),['mail 0 / 2 60 s Suspended Edit Scale Disable Force'])
    assert.equal(await p.getByText('A worker is missing.').count(),0)
    const keptScheduler = p.locator('#scheduler')
    await keptScheduler.locator('.panel-toggle').click()
    await keptScheduler.locator('tbody tr').first().waitFor()
    assert.deepEqual((await keptScheduler.locator('tbody tr').allInnerTexts()).map(squash),['Scheduler Single instance Suspended Enable'])
    await check('restore-workers')
    const restoreNote = async (path) => {
      await p.goto(base+path+'#backups')
      const panel = p.locator('#restore')
      await panel.locator('.panel-toggle').click()
      await panel.locator('.banner').waitFor()
      return squash(await panel.locator('.banner').innerText())
    }
    assert.equal(await restoreNote(recovered),'Private recovery copy of orders.example.test. Public traffic is unchanged until cutover. Stop the private web container before cutover. Kept off after the restore: mail (2 workers), scheduler. Resume them after cutover. Review steps')
    await p.locator('#restore').getByRole('button',{name:'Review steps'}).click()
    assert.match(await details(),/keelstead site stop site-9\.example\.test\s+keelstead backup cutover site-9\.example\.test --check\s+# After cutover:\s+keelstead site worker orders\.example\.test --suspended\s+keelstead site worker orders\.example\.test --group=mail --resume\s+keelstead site scheduler orders\.example\.test --status/)
    await check('restore-private')
    await dialog().getByRole('button',{name:'Close',exact:true}).last().click()
    await dialog().waitFor({state:'detached'})
    const resumed = '/environments/11111111-1111-4111-8111-000000000012'
    assert.equal(await restoreNote(resumed),'Kept off after the restore: mail (3 workers). Review and resume them on the server. Review steps')
    await p.locator('#restore').getByRole('button',{name:'Review steps'}).click()
    assert.match(await details(),/keelstead site worker site-12\.example\.test --suspended\s+keelstead site worker site-12\.example\.test --group=mail --resume/)
    assert.doesNotMatch(await details(),/cutover|scheduler/)
    await dialog().getByRole('button',{name:'Close',exact:true}).last().click()
    await dialog().waitFor({state:'detached'})
    await p.goto(base+resumed+'#workers-cron')
    await keptGroups.locator('tbody tr').nth(2).waitFor()
    assert.deepEqual((await keptGroups.locator('tbody tr').allInnerTexts()).map(squash).slice(2),['mail Custom command 3 saved 60 s Suspended Slots Edit Scale Disable Force'])
    // An ordinary site keeps the approved note.
    assert.equal(await restoreNote(site),'Restores require the local CLI. Review a recovery point for next steps.')
    await p.goto(base+site+'#settings')
    await wait('.domainSettings')
    // Bound staging review, no submission on cancel.
    await click('Staging')
    assert.match(p.url(),/#staging$/)
    await wait('.compare')
    const stage = p.locator('.card',{has:p.locator('.compare')})
    const stageText = squash(await stage.innerText())
    for (const fact of ['Checks required','Production · r36','Private staging · s2','stage.northline.test','Cloned from r36','Database Separate','Uploads Separate directory','Outbound traffic Blocked','Expiry Manual','Schema No pending migrations'])
      assert(stageText.includes(fact), fact+' in '+stageText)
    for (const button of ['Edit release','Remove staging']) assert(await stage.getByRole('button',{name:button}).isEnabled())
    assert(await stage.getByRole('button',{name:'Review promotion'}).isDisabled())
    // The copy opens through the real proxy, entry page, approval and check.
    const copy = 'https://copy-11111111-1111-4111-8111-000000000006.localhost:9443/'
    const copyOpens = async (button) => {
      const opened = ctx.waitForEvent('page')
      await button.click()
      const tab = await opened
      await tab.getByText('Private application').waitFor()
      assert.equal(tab.url(),copy)
      await tab.close()
      // The entry page has no icon.
      report.violations = report.violations.filter(([,from]) => from !== copy+'favicon.ico')
      assert(report.external.every(origin => origin+'/' === copy),report.external.join())
      report.external.length = 0
    }
    await copyOpens(stage.getByRole('button',{name:'Open preview',exact:true}))
    await stage.getByRole('button',{name:'Run checks'}).click()
    await dialog().getByText('Ready to promote').waitFor()
    await check('staging-checks')
    await dialog().getByRole('button',{name:'Review promotion'}).click()
    await dialog().getByText(/schema is unchanged/).waitFor()
    assert(await dialog().getByRole('button',{name:'Promote release',exact:true}).isDisabled())
    await click('Cancel')
    await dialog().waitFor({state:'detached'})
    for(const button of ['Refresh copy','Remove staging']){
      await stage.getByRole('button',{name:button}).click()
      await dialog().getByText('stage.northline.test',{exact:true}).first().waitFor()
      await asks('',false)
      if(button==='Refresh copy') await confirmation('replace-copy','Replace private copy')
      await check('review-'+button.split(' ')[0].toLowerCase())
      await click('Cancel')
      await dialog().waitFor({state:'detached'})
    }
    await check('staging')
    // The copy's own Staging tab points back to production.
    await p.goto(base+'/environments/11111111-1111-4111-8111-000000000006#staging')
    await p.getByText('This is the private staging copy of northline.app.').waitFor()
    await copyOpens(p.getByRole('button',{name:'Open preview',exact:true}))
    await check('staging-copy')
    await click('Overview','tab')
    await copyOpens(p.getByRole('button',{name:'Open preview',exact:true}))
    await p.goto(base+'/environments/11111111-1111-4111-8111-000000000006#staging')
    const stageRetire=base+'/api/v1'+site.slice(0,-1)+'6/stage-retire'
    const ownPreview=p.waitForResponse(stageRetire+'/preview')
    await click('Remove staging')
    assert.equal((await ownPreview).status(),200)
    await dialog().getByRole('heading',{name:'Remove private copy'}).waitFor()
    await dialog().getByText('11111111-1111-4111-8111-000000000006',{exact:true}).waitFor()
    assert.deepEqual(await dialog().locator('dt').allTextContents(),
      ['Environment ID','Traffic','Revision','Dependencies','Site backup timer'])
    await confirmation('remove-on-copy','Remove private copy')
    await click('Cancel')
    await dialog().waitFor({state:'detached'})
    assert.equal(report.writes.filter(path=>path.endsWith('/stage-retire')).length,0)
    await click('Set expiry')
    await dialog().getByText(/Turning the dashboard off/).waitFor()
    await asks('',false)
    assert.match(await dialog().innerText(), /If accepted now[\s\S]* UTC/i)
    await confirmation('stage-lifetime','Retire after 14 days',false)
    await click('Cancel')
    await dialog().waitFor({state:'detached'})
    await click('Overview','tab')
    const panel = p.locator('.deploymentRead')
    await panel.getByText('PHP 8.5.3').waitFor()
    await click('View deployments')
    await panel.getByText('Ready',{exact:true}).waitFor()
    await p.reload()
    await click('Candidate details')
    await panel.getByText('sha256:'+'b'.repeat(64)).waitFor()
    assert.match(await panel.innerText(),/22222222-2222-4222-8222-222222222222/)
    await panel.getByText('Staging',{exact:true}).waitFor()
    assert.match(await p.locator('#release-history tbody tr').first().innerText(),/r2\b[\s\S]*Live/)
    await check('private-candidate')
    await p.route('**/api/v1/environments/*/candidate', r=>r.fulfill({status:503,json:{code:'unavailable'}}),{times:1})
    await p.reload()
    await panel.getByText(/Could not check/).waitFor()
    assert.equal(await panel.getByRole('button',{name:'Candidate details'}).count(),0)
    assert(await p.locator('#release-history').getByRole('button',{name:'Deploy release'}).isEnabled())
    await check('candidate-unavailable',false)
    await click('Staging')
    await wait('.compare')
    assert.equal(new URL(p.url()).pathname,site)
    await click('Production')
    await wait('.overview')
    // Release history reads published revisions; image and actor stay on the server.
    await click('Deployments','tab')
    assert.match(p.url(),/#deployments$/)
    const history = p.locator('#release-history')
    await history.locator('tbody tr').first().waitFor()
    assert.equal(await history.locator('tbody tr').count(),3)
    const releases = await history.locator('tbody tr').allInnerTexts()
    assert.match(releases[0],/Deploy[\s\S]*r36[\s\S]*northline\.app[\s\S]*Live/)
    assert.match(releases[1],/Rollback[\s\S]*r35[\s\S]*Previous/)
    assert.match(releases[2],/Deploy \(CI\)[\s\S]*r34/)
    // Site context is always explicit. No source reads on load, even with a candidate.
    assert.deepEqual(sourceReads,[])
    const repo = 'registry.example.com/team/app'
    await click('Approved sources')
    await panel.getByText(repo).waitFor()
    assert.deepEqual(sourceReads,['/api/v1'+site+'/sources'])
    assert.equal(await panel.locator('a').count(),0)
    assert.equal(await p.evaluate(value => JSON.stringify([localStorage,sessionStorage]).includes(value),repo),false)
    await check('approved-repository')
    await click('CI history')
    await panel.getByText('Published r4').waitFor()
    assert.equal(await p.getByText(repo).count(),0)
    assert.match(await panel.innerText(),/Traffic · Draining[\s\S]*No published revision[\s\S]*Candidate · Failed/)
    await p.setViewportSize({width:390,height:844})
    await check('ci-attempts-phone')
    await p.setViewportSize({width:1366,height:886})
    await click('CI history')
    await p.route('**/api/v1'+site+'/sources', r => r.fulfill({status:503,json:{code:'unavailable'}}),{times:1})
    await click('Approved sources')
    await panel.getByRole('alert').waitFor()
    assert.equal(await p.getByText(repo).count(),0)
    await click('Approved sources')
    await check('source-read-failure-cleared',false)
    const rollback = history.getByRole('button',{name:'Roll back'}).first()
    assert.equal(await rollback.getAttribute('aria-disabled'),null)
    await rollback.click()
    const typed = dialog().getByLabel('Type northline.app to confirm')
    const confirmBack = dialog().getByRole('button',{name:'Confirm rollback'})
    await confirmBack.waitFor()
    await dialog().getByText(/keeps the variables it is using now/).waitFor()
    await asks('',false)
    assert(await confirmBack.isEnabled())
    assert.match(await details(), /r36[\s\S]*r35[\s\S]*imports × 2/)
    await check('rollback-preview')
    await click('Cancel')
    assert(!report.writes.some(path=>path.endsWith('/rollback')))
    assert(await history.getByRole('button',{name:'Deploy release'}).isEnabled())
    await history.getByRole('button',{name:'Details'}).nth(1).click()
    await dialog().getByText('sha256:'+'a'.repeat(64)).waitFor()
    const facts = await details()
    for (const fact of [/Release r35/,/Published by\s+Rollback/,/Source\s+Operator/,/Visibility\s+Public/,/Live now\s+No/,/Verified runtime\s+PHP 8\.5\.2/])
      assert.match(facts,fact)
    assert.doesNotMatch(facts,/Actor|registry\.example|127\.0\.0\.1/)
    await check('release-details')
    await click('Done')
    await dialog().waitFor({state:'detached'})
    await p.locator('#build-settings .panel-toggle').click()
    await p.locator('#build-settings').getByText('Release source').waitFor()
    const migrations=p.locator('#migrations')
    await migrations.locator('.panel-toggle').click()
    await migrations.getByText('Page 1 of 2 · 27 migrations').waitFor()
    await migrations.getByRole('button',{name:/^(Page )?2$/i}).click()
    await migrations.getByText('Page 2 of 2 · 27 migrations').waitFor()
    await migrations.getByText('Inspect ledger').waitFor()
    await migrations.getByLabel('Migrations per page').click()
    await p.getByRole('option',{name:'50',exact:true}).click()
    await migrations.getByText('Page 1 of 1 · 27 migrations').waitFor()
    await check('migration-history')
    await check('deployments')
    const proxyID=site.slice(0,-1)+'4'
    await p.goto(base+proxyID+'#deployments')
    await click('Approved sources')
    await panel.getByText('http://127.0.0.1:12000',{exact:true}).waitFor()
    assert.equal(await panel.locator('a').count(),0)
    assert.equal(await panel.getByRole('button',{name:'CI history'}).count(),0)
    assert.doesNotMatch(await p.locator('.siteTitle').innerText(),/workers/i)
    await check('approved-origin')
    await click('Account')
    await click('Dark mode')
    await wait('html.night')
    await p.keyboard.press('Escape')
    await check('approved-origin-dark')
    await click('Account')
    await click('Light mode')
    await p.keyboard.press('Escape')
    await click('Overview','tab')
    await wait('.overview')
    // A proxy has no workers and no page for them.
    assert.equal(await p.locator('.overview').getByText(/^(Worker groups|Workers & Cron|Scheduler)$/).count(),0)
    assert.doesNotMatch(await p.locator('body').innerText(),/127\.0\.0\.1:12000|Live limit|Configured memory/)
    await click('Show live destination')
    await dialog().getByText('http://127.0.0.1:12000',{exact:true}).waitFor()
    await click('Done')
    await p.goto(base+site+'#deployments')
    await wait('#release-history')
    assert.equal(sourceReads.length,4)
    assert.doesNotMatch(await p.locator('body').innerText(),/registry\.example|127\.0\.0\.1:12000/)
    // One read-only Domains panel: the certificate local Caddy presents.
    await click('Domains','tab')
    assert.match(p.url(),/#domains$/)
    const domains = p.locator('#names-and-certificates')
    await domains.locator('tbody tr').first().waitFor()
    assert.deepEqual(await domains.locator('tbody tr').allInnerTexts().then(r=>r.map(x=>x.replace(/\s+/g,' ').trim())),["northline.app Main Let’s Encrypt Automatic 2027-11-11 Issued Make another domain the main one first.","www.northline.app Redirects to main Let’s Encrypt Automatic 2027-11-11 Issued Make main Edit Remove"])
    assert.equal(await domains.locator('thead').innerText().then(x=>x.replace(/\s+/g,' ').trim().toLowerCase()),'domain role certificate expires status actions')
    assert.equal(await p.locator('#certificates').count(),0)
    assert.equal(await domains.getByRole('button',{name:'Renew'}).count(),0)
    const addDomain = domains.getByRole('button',{name:'Add domains',exact:true})
    assert(await addDomain.isEnabled())
    await check('domains')
    // The managed database with its live size; roles carry no generated names.
    await click('Database','tab')
    assert.match(p.url(),/#database$/)
    const databases = p.locator('#databases')
    await databases.locator('tbody tr').first().waitFor()
    const flat = x => x.replace(/\s+/g,' ').trim()
    assert.match(flat(await databases.locator('tbody tr').first().innerText()),/^app Main · PostgreSQL 16 app_owner 342 MiB Ready\b/)
    const users = p.locator('#database-users')
    await users.locator('.panel-toggle').click()
    await users.locator('tbody tr').first().waitFor()
    assert.deepEqual((await users.locator('tbody tr').allInnerTexts()).map(flat),
      ['app_owner app Owner Inspect Change password','app_app app Application Inspect Change password'])
    await check('database')
    // Worker groups and the scheduler: counts and drain limits, no commands.
    await click('Workers & Cron','tab')
    assert.match(p.url(),/#workers-cron$/)
    const groups = p.locator('#worker-groups')
    await groups.locator('tbody tr').first().waitFor()
    assert.deepEqual((await groups.locator('tbody tr').allInnerTexts()).map(squash),
      ['default Hidden 1 / 1 30 s Running Slots Edit Scale Disable Force','imports Hidden 1 / 2 120 s Attention Slots Edit Scale Disable Force'])
    for (const name of ['Scale','Disable','New group','Slots'])
      assert(await groups.getByRole('button',{name}).first().isEnabled())
    await groups.getByRole('button',{name:'Slots'}).last().click()
    await groups.getByText('#2 · missing').waitFor()
    const scheduler = p.locator('#scheduler')
    await scheduler.locator('.panel-toggle').click()
    await scheduler.locator('tbody tr').first().waitFor()
    assert.deepEqual((await scheduler.locator('tbody tr').allInnerTexts()).map(flat),['Generic scheduler Active release 30 s Running Disable'])
    assert(await scheduler.getByRole('button',{name:'Disable'}).isEnabled())
    await groups.getByRole('button',{name:'Force'}).first().click()
    assert.match(await details(),/keelstead site worker --help/)
    await check('workers-force')
    await dialog().getByRole('button',{name:'Close',exact:true}).last().click()
    await dialog().waitFor({state:'detached'})
    await check('workers')
    await click('Overview','tab')
    await click('Switch site')
    await wait('.dialog [role=option]')
    await click('Close')
    await p.locator('.backLink').click()
    await wait('.siteItem')
    assert.equal(new URL(p.url()).pathname,'/environments')
    await check('sites')
    await click('List view')
    await p.locator('header').getByRole('button',{name:'Quick guide'}).click()
    await dialog().waitFor()
    await click('Close')
    await p.keyboard.press('Control+k')
    await p.getByLabel('Search destinations').fill('northline.app')
    await p.getByRole('option',{name:/northline\.app/}).first().waitFor()
    await click('Close')
    const search = p.getByLabel('Search sites',{exact:true})
    const sitePager = p.locator('.sitePager')
    const sitePage = async (summary, rows) => {
      await sitePager.locator('.pageSummary',{hasText:summary}).waitFor()
      assert.equal(await p.locator('.siteItem').count(),rows)
    }
    await sitePage('Page 1 of 2 · 26 sites',25)
    await sitePager.getByRole('button',{name:'Next page'}).click()
    await sitePage('Page 2 of 2 · 26 sites',1)
    await check('sites-page-2')
    await click('Grid view')
    await sitePage('Page 2 of 2 · 26 sites',1)
    await check('grid-page-2')
    await pick('Sites per page','50')
    await sitePage('Page 1 of 1 · 26 sites',26)
    await pick('Sites per page','25')
    await click('List view')
    await sitePager.getByRole('button',{name:'Next page'}).click()
    await search.fill('northline.app')
    await sitePager.locator('[aria-current=page]',{hasText:'1'}).waitFor()
    await search.fill('no-match.invalid')
    assert.equal(await sitePager.count(),0)
    await wait('text=No matching sites')
    await p.getByRole('button',{name:'Clear filters'}).first().click()
    await pick('Site type','PHP')
    assert.equal(await p.locator('.siteItem').count(),await p.locator('.siteItem .sType',{hasText:/^\s*PHP/}).count())
    await p.getByRole('button',{name:'Clear filters'}).first().click()
    await pick('Sort sites','Domain')
    const names = await p.locator('.siteItem .sDomain').allTextContents()
    assert.deepEqual(names,[...names].sort((a,b)=>a.localeCompare(b)))
    await pick('Sort sites','Sort by')
    await click('Quick actions for northline.app')
    await p.getByRole('menu').waitFor()
    assert(await menuitem('Deploy').isEnabled())
    await menuitem('Create backup').click()
    await dialog().waitFor()
    assert.match(await dialog().innerText(),/northline.app/)
    await click('Cancel')
    await p.locator('.backLink').click()
    await click('Grid view')
    await p.reload()
    await wait('.siteGrid .siteItem')
    await check('grid')
    const stopped = p.locator('.siteItem',{has:p.locator('.stateLabel.off')}).first()
    const stoppedName = (await stopped.locator('.sDomain').innerText()).trim()
    await click('Quick actions for '+stoppedName)
    await p.getByRole('menu').waitFor()
    assert(await menuitem('Open site').isDisabled())
    await p.keyboard.press('Escape')
    await click('List view')
    const header = p.locator('header').first()
    const brand = header.getByRole('button', {name:'Keelstead home'})
    const account = header.getByRole('button', {name:'Account'})
    assert.equal(await account.innerText(), 'EO')
    for (const width of [1920,1024,768,390,360]) {
      await p.setViewportSize({width,height:844})
      const bar = await header.boundingBox()
      assert.equal((await brand.boundingBox()).x - bar.x, bar.x + bar.width - (await account.boundingBox()).x - (await account.boundingBox()).width)
      assert.equal(await p.evaluate(()=>document.documentElement.scrollWidth > innerWidth), false)
    }
    await p.evaluate(()=>window.scrollTo(0,500))
    assert.equal((await header.boundingBox()).y, 0)
    await account.click()
    await wait('.userMenu')
    await check('phone-account')
    await p.keyboard.press('Escape')
    await p.evaluate(()=>window.scrollTo(0,0))
    await check('phone-list')
    await p.setViewportSize({width:1366,height:886})
    for (const label of ['PHP', 'Go', 'Static', 'Docker', 'Reverse proxy', 'Node.js']) {
      const row = p.locator('.siteItem',{has:p.locator('.sType',{hasText:new RegExp('^\\s*'+label.replace('.','\\.')+'\\b')})}).first()
      assert(await row.locator('.sDomain svg.iconify > *').count() > 0,label)
      const stoppedRow = await row.locator('.stateLabel.off').count()
      await row.locator('.siteEntry').click()
      await wait('.overview')
      assert.match(await p.locator('.overview dl').innerText(),new RegExp('Application\\s+'+label.replace('.','\\.')))
      if (stoppedRow) assert.equal(await p.getByRole('button',{name:'Deploy'}).count(),1)
      await check('type-'+label.replace(/\W/g,'').toLowerCase(),label==='Node.js')
      await brand.click()
      await wait('.siteItem')
    }
    await p.setViewportSize({width:390,height:844})
    await click('Grid view')
    await check('phone')
    await p.locator('.siteEntry').nth(2).click()
    await wait('.overview')
    await check('phone-site')
    await brand.click()
    await wait('.siteItem')
    await click('List view')
    await p.setViewportSize({width:1366,height:886})

    // A batch is capped at 40 API reads. A partial list must be explicit
    // and sites beyond it remain reachable and searchable.
    // Detach the previous view before intercepting requests. Its in-flight
    // list reads must not count against the new document's 40-read cap.
    await p.goto('about:blank')
    const sitesURL = u => u.pathname === '/api/v1/environments'
    let batches = 0
    await p.route(sitesURL, r => {
      const start = Number(new URL(r.request().url()).searchParams.get('cursor'))
      batches++
      const items = Array.from({length:start===1000?1:25},(_,i)=>({
        id:'11111111-1111-4111-8111-'+String(start+i).padStart(12,'0'), domain:'batch-'+(start+i)+'.test',
        type:'go', revision:1, state:'public-active', environment:'production', lastBackupAt:null, workers:'none'
      }))
      return r.fulfill({json:{items,nextCursor:start===1000?'':String(start+25)}})
    })
    await p.goto(base+'/environments')
    await sitePage('Page 1 of 40 · 1000 loaded sites',25)
    assert.equal(batches,40)
    await click('Load more sites')
    await sitePage('Page 1 of 41 · 1001 sites',25)
    assert.equal(batches,41)
    await search.fill('batch-1000.test')
    await sitePage('Page 1 of 1 · 1 site',1)
    await search.fill('')
    await p.unroute(sitesURL)
    // Job history and details.
    await p.goto(base+job)
    assert.match(await details(),/Completed/)
    await check('job')
    await click('Done')
    await wait('.jobs')
    assert.equal(new URL(p.url()).pathname,'/server/activity')
    assert.equal(await current(),'Server')
    assert.equal(await p.locator('aside [aria-current=page]').innerText(),'Activity')
    await check('jobs')
    const rows = await p.locator('.jobs').innerText()
    for (const text of [/Terminal/, /Esi Owner/, /Full backup/, /Whole server/, /Retired or removed site/, /one\.test/, /Deploy release/, /Capture backup/]) assert.match(rows,text)
    assert.equal(await p.getByRole('button',{name:'Pause queue'}).getAttribute('aria-disabled'),'true')
    await p.getByRole('combobox',{name:'Filter jobs by status',exact:true}).click()
    await p.getByRole('listbox').waitFor()
    await check('jobs-filter')
    assert.equal(await p.getByRole('option').count(),4)
    await p.getByRole('option',{name:'Needs review',exact:true}).click()
    await wait('text=No jobs need review.')
    await pick('Filter jobs by status','Finished')
    await wait('.jobs')
    assert.match(await p.locator('.jobs').innerText(),/Whole server/)
    await p.getByLabel('Search jobs on this page').fill('deploy rel')
    assert.equal(await p.locator('.jobs tbody tr').count(),1)
    await p.getByLabel('Search jobs on this page').fill('no-such-job')
    await wait('text=No jobs on this page match your search.')
    await pick('Filter jobs by status','All jobs')
    await wait('.jobs')
    assert.equal(await p.getByLabel('Search jobs on this page').inputValue(),'')
    await p.evaluate(() => document.fonts.ready)
    assert(await p.evaluate(() => document.fonts.check('600 14px Inter')),'Inter not loaded')
    assert.match(await p.evaluate(() => getComputedStyle(document.querySelector('.jobs td strong')).fontFamily),/^Inter/)
    const moreURL = u => u.pathname === '/api/v1/jobs' && u.searchParams.has('cursor')
    const firstURL = u => u.pathname === '/api/v1/jobs' && !u.searchParams.has('cursor')
    const row = (n,extra={}) => ({id:'11111111-1111-4111-8111-2222222222'+n, operation:'migrate', scope:'site', environmentId:'', domain:'',
      siteActive:false, revision:4, source:'terminal', state:'succeeded', resultCode:'completed', acknowledged:false,
      submittedAt:'2026-12-18T10:00:00Z', startedAt:'', finishedAt:'', ...extra})
    const firstJobs = Array.from({length:25},(_,i)=>row(String(i+10)))
    await p.route(firstURL, r=>r.fulfill({json:{total:28,items:firstJobs,nextCursor:'11111111-1111-4111-8111-222222222201.'+'a'.repeat(43)}}),{times:1})
    await p.route(moreURL, r=>r.fulfill({json:{total:29,items:[row('02',{state:'review',resultCode:'review_required',acknowledged:true}),row('04',{state:'review',resultCode:'review_required'}),row('01')],nextCursor:''}}),{times:1})
    const checkJobPager = async number => {
      const pages = p.locator('.pages').filter({hasText:'Page '+number})
      await pages.scrollIntoViewIfNeeded()
      const nav = pages.getByRole('navigation',{name:'Job pages'})
      assert.equal(await nav.locator('[aria-current=page]').innerText(),String(number))
      assert.equal(await nav.evaluate(el=>getComputedStyle(el).borderBottomWidth),'0px')
      // Let the selection and hover colors settle after a page change.
      await nav.evaluate(el=>Promise.all(el.getAnimations({subtree:true}).map(a=>a.finished)))
      const summary = pages.locator('.pageSummary')
      assert.equal(await summary.innerText(),'Page '+number+' of 2 · 28 jobs')
      const label = await summary.boundingBox()
      const size = await pages.getByRole('combobox',{name:'Jobs per page'}).boundingBox()
      const footer = await pages.boundingBox()
      const controls = await nav.boundingBox()
      assert(Math.abs(label.x-footer.x) < 1 && Math.abs(controls.x+controls.width-footer.x-footer.width) < 1)
      assert(size.x+size.width < controls.x)
      const center = size.y+size.height/2
      if (p.viewportSize().width > 550) assert(Math.abs(center-label.y-label.height/2) < 1)
      const buttons = await nav.getByRole('button').evaluateAll(items=>items.map(item=>{
        const {width,height,y} = item.getBoundingClientRect()
        const style = getComputedStyle(item)
        return {width,height,center:y+height/2,background:style.backgroundColor,
          border:style.borderBottomWidth,current:item.matches('[aria-current=page]')}
      }))
      assert.equal(buttons.length,4)
      const active = buttons.find(b=>b.current)
      for (const b of buttons) {
        assert(Math.abs(b.center-center) < 1,'Page controls should align')
        assert(b.width === active.width && b.height === active.height && b.border === '0px')
        if (!b.current) assert.notEqual(b.background,active.background)
      }
    }
    await p.reload()
    await checkJobPager(1)
    await check('jobs-page-1')
    await p.locator('.pages').screenshot({path:'/results/'+name+'-jobs-footer.png'})
    await p.setViewportSize({width:390,height:844})
    await checkJobPager(1)
    await click('Next page')
    await wait('text=Acknowledged')
    await checkJobPager(2)
    await check('phone-jobs-page-2')
    await p.setViewportSize({width:1366,height:886})
    await checkJobPager(2)
    assert.equal(await p.locator('.jobs tbody tr').count(),3)
    assert.equal(await p.locator('.jobs .link',{hasText:'Review'}).count(),1)
    assert.equal(await p.locator('.jobs tr').filter({has:p.locator('.link',{hasText:'Review'})}).locator('.status').getAttribute('data-state'),'attention')
    assert(await p.getByRole('button',{name:'Next page'}).isDisabled())
    // Size changes restart at the first page, without an old cursor.
    for (const size of [50,100,25]) {
      const items = Array.from({length:size},(_,i)=>row(String(i).padStart(2,'0')))
      await p.route(firstURL, r=>r.fulfill({json:{total:size,items,nextCursor:''}}),{times:1})
      const pending = p.waitForRequest(u=>firstURL(new URL(u.url())) && new URL(u.url()).searchParams.get('size')===String(size))
      await pick('Jobs per page',String(size))
      await pending
      await p.locator('.pageSummary',{hasText:'Page 1 of 1 · '+size+' jobs'}).waitFor()
      assert.equal(await p.locator('.jobs tbody tr').count(),size)
      assert.equal(await p.getByRole('button',{name:'Next page'}).isDisabled(),true)
    }
    // A site job must name an active site. The page reads again for four seconds first.
    const wrong = r=>r.fulfill({json:{total:1,items:[row('03',{environmentId:'11111111-1111-4111-8111-000000000000'})],nextCursor:''}})
    await p.route(firstURL, wrong)
    await p.reload()
    await notice().waitFor({timeout:10000})
    assert.equal(await p.locator('.jobs').count(),0)
    await p.unroute(firstURL, wrong)
    await p.setViewportSize({width:390,height:844})
    await p.reload()
    await wait('.jobs')
    await check('phone-jobs')
    assert.equal(await p.locator('aside').isVisible(),false)
    await p.setViewportSize({width:1366,height:886})
    await p.locator('.jobs tr',{hasText:'Deploy release'}).getByRole('button').click()
    const deployed = await details()
    assert.match(deployed,/Retired or removed site[\s\S]*Terminal/)
    assert.doesNotMatch(deployed,/Requested revision/)
    assert.match(new URL(p.url()).pathname,/^\/jobs\//)
    assert.equal(await current(),'Server')
    await check('job-history')
    await click('Close')
    await wait('.jobs')
    assert.equal(new URL(p.url()).pathname,'/server/activity')
    await require('./server-pages.cjs')({p,base,check,asks,click,wait,details,dialog,squash,transferReviews})

    await p.goto(base+job)
    await details()
    await click('Done')
    const path = '**/api/v1'+job
    let attempts=0
    const simulate = async (url,status,body,headers={})=>{
      await p.route(url, r=>r.fulfill({status,json:body,headers}),{times:1})
    }
    await require('./folders.cjs')({p,base,click,report,check,sizes,confirmation,dialog,signIn})
    await require('./updates.cjs')({p,base,site,report,check,sizes,dialog,asks})
    await require('./access.cjs')({p,base,site,report,check,sizes,dialog})
    await require('./runtime.cjs')({p,base,site,report,check,sizes,dialog,asks})
    await require('./states.cjs')({p,base,site,report,check,dialog,signIn})
    await require('./backups.cjs')({p,name,base,site,click,wait,report,check,simulate,signIn,signedOut,dialog,notice})
    for (const state of ['stopped','registered','unknown']) {
      await simulate('**/api/v1'+site,200,{id:site.split('/').pop(),domain:'states.test',type:'go',state,revision:2,workers:[],lastBackupAt:null,schedulerState:'disabled'})
      await p.goto(base+site)
      await wait('.overview')
      await check('site-'+state,false)
    }
    for (const [status,code,text] of [[400,'invalid','Invalid request'], [403,'csrf','Request denied'], [404,'not_found','unavailable'], [409,'conflict','conflicts'], [421,'','Wrong management'], [429,'backup_limit','outstanding'], [502,'','unavailable'], [503,'','unavailable'], [507,'','Insufficient storage']]) {
      // The answer lasts: a single lost one is read again unseen.
      const refuse = r=>r.fulfill({status,json:{code}})
      await p.route(path,refuse)
      await p.goto(base+job)
      // A refused session signs the console out with the reason.
      const shown = status === 403 ? p.locator('.authError') : notice()
      await shown.waitFor({timeout:10000})
      await p.unroute(path,refuse)
      assert((await shown.innerText()).includes(text),String(status))
      assert.equal(await dialog().count(),0)
      await check('http-'+status,false)
      if (status === 403) await signIn()
    }
    const example={id:job.split('/').pop(),operation:'backup',scope:'site',environmentId:site.split('/').pop(),domain:'northline.app',siteActive:true,
      revision:3,source:'dashboard',acknowledged:false,submittedAt:'2026-12-18T10:00:00Z',startedAt:'',finishedAt:'',waitCode:'none',blocksLaterChanges:false}
    for(const state of ['failed','review','unknown','cancelled','running','waiting','queued']){
      await simulate(path,200,{...example,state,canCancel:state==='queued',resultCode:state==='failed'?'storage':'pending',waitCode:state==='review'?'review_hold':'none'})
      await p.goto(base+job)
      const text = await details()
      if(state==='failed') assert.match(text, /Storage failure after acceptance/)
      if(state==='review') assert.match(text, /Operator review required/)
      await check('job-'+state,false)
      if(state==='queued'){
        const before=report.writes.length
        await dialog().getByRole('button',{name:'Cancel job',exact:true}).click()
        await dialog().getByRole('button',{name:'Confirm cancellation',exact:true}).waitFor()
        assert.equal(report.writes.length,before)
        await check('job-cancel-confirm')
      }
    }
    await simulate(path,200,{...example,operation:'rollback',state:'switched',resultCode:'switched',
      committedRevision:4,pendingFollowUps:['workers','scheduler','cleanup']})
    await p.goto(base+job)
    const followUp=await details()
    assert.match(followUp,/Traffic has moved/)
    assert.match(followUp,/Committed revision\s+r4/)
    assert.match(followUp,/workers, scheduler, cleanup/)
    assert.match(followUp,/Rolling back again can restore the failing release/)
    await check('rollback-follow-up')
    // A running job refreshes while the operator is active, pauses when idle
    // or hidden, and the session locks once it expires.
    await p.clock.install()
    await p.route(path, async r=>{
      attempts++
      await r.fulfill({json:{...example,state:'waiting',waitCode:'site_reserved',resultCode:'pending',blocksLaterChanges:true}})
    })
    await p.goto(base+job)
    await details()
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
    await signedOut(/session expired/)
    report.routes.push('idle','expiry','hidden')
    await p.clock.setSystemTime(new Date())
    await signIn()
    await p.goto(base+job)
    await details()
    await simulate(path,401,{code:'session'})
    await p.reload()
    await signedOut(/session ended/)
    await signIn()
    // Signing in again reopens the same job.
    await details()
    await click('Done')
    const other=await ctx.newPage()
    other.setDefaultTimeout(4500)
    await other.goto(base+site)
    await other.locator('.overview').waitFor()
    await other.getByRole('tab',{name:'Deployments'}).click()
    await other.getByRole('button',{name:'Approved sources'}).click()
    await other.getByText(repo).waitFor()
    await click('Account')
    await click('Sign out')
    await password().waitFor()
    await other.getByText('Signed out in another tab.').waitFor()
    assert.equal(await other.locator('.workSpace').count(),0)
    assert.equal(await other.getByText(repo).count(),0)
    await other.close()
    await signIn()
    await p.goto(base+'/environments')
    await wait('.siteItem')
    assert.equal(await p.locator('.siteItem').filter({hasText:'Staging'}).count(),1)
    const copyRow = p.locator('.siteItem').filter({hasText:'Staging'})
    assert.equal(squash(await copyRow.locator('.sDomain').innerText()),'stage.northline.test')
    assert.match(squash(await copyRow.locator('.sType').innerText()),/PHP Staging$/)
    await require('./add-site.cjs')(p, check)
    await require('./create-site.cjs').databaseSite({p,base,report,check,sizes})
    await require('./create-site.cjs').createSite({p,base,report,check,sizes,signIn,launch})
    await require('./files.cjs')({p,base,site,report,check,sizes,dialog})
    await require('./schedules.cjs')({p,base,site,report,check,sizes,dialog})
    await require('./protection.cjs')({p,base,site,report,check,sizes,dialog})
    await require('./disk.cjs')({p,base,site,report,check,sizes,dialog,signIn})
    await require('./ci.cjs')({p,base,site,report,check,sizes})
    await require('./node.cjs')({p,base,report,check,sizes})
    await require('./programs.cjs')({p,base,report,check,sizes})
    await require('./static.cjs')({p,base,report,check,sizes})
    await require('./scheduler.cjs')({p,base,report,check})
    await require('./create-site.cjs').privateSite({p,ctx,base,report,sizes,signIn})
    // Real API admission and replay. Only execution uses the simulated host.
    // A site without a version is registered in the terminal, not here.
    await click('Add site')
    await wait('.flowPick')
    assert.equal(await p.getByRole('button',{name:'Register only'}).count(),0)
    await p.goto(base+site)
    const rollbackURL=base+'/api/v1'+site+'/rollback'
    await p.route(rollbackURL+'/preview',r=>r.fulfill({status:200,json:{
      domain:'northline.app',eligible:false,refusal:'no_previous',workers:[],requires:[]
    }}),{times:1})
    await click('Roll back')
    await dialog().getByText(/No earlier distinct release/).waitFor()
    assert.equal(await confirmBack.count(),0)
    await click('Cancel')
    await click('Roll back')
    await confirmBack.waitFor()
    await dialog().getByText(/keeps the variables it is using now/).waitFor()
    await asks('',false)
    await p.setViewportSize({width:390,height:844})
    await check('rollback-phone')
    await p.setViewportSize({width:1366,height:886})
    await confirmBack.click()
    await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
    assert.equal(report.writes.filter(path=>path==='/api/v1'+site+'/rollback').length,1)
    await check('rollback-job')
    // Exercise all action paths over the real HTTP, session, password and
    // admission code. Only host planning and executor effects are fixtures.
    const deployPage=async i=>{
      await p.goto(base+site.slice(0,-1)+i+'#deployments')
      await wait('.runActions')
    }
    const actionButton=name=>dialog().getByRole('button',{name,exact:true})
    const finishAction=async name=>{
      const origin=p.url()
      await actionButton(name).click()
      await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
      assert.equal(p.url(),origin)
      await actionButton('View job').waitFor()
    }
    await deployPage(0)
    await click('Approve repository')
    await dialog().getByLabel('Image repository').fill(repo+'-other')
    assert.equal(await dialog().getByText(/Changing the repository/).count(),0)
    await dialog().getByLabel('Image repository').blur()
    await dialog().getByText(/Changing the repository/).waitFor()
    assert(await actionButton('Review').isDisabled())
    await check('repository-locked')
    await dialog().getByLabel('Image repository').fill(repo)
    await actionButton('Review').click()
    const reenter=dialog().getByLabel('Your password')
    await actionButton('Approve repository').waitFor()
    await asks('',false)
    await p.setViewportSize({width:390,height:844})
    await check('repository-confirmation-phone')
    await p.setViewportSize({width:1366,height:886})
    await finishAction('Approve repository')
    await deployPage(1)
    await click('Deploy privately')
    await dialog().getByLabel('Image digest').fill('sha256:'+'a'.repeat(64))
    await actionButton('Review').click()
    await dialog().getByText('sha256:'+'a'.repeat(64)).waitFor()
    await check('launch-private')
    const launchURL=base+'/api/v1'+site.slice(0,-1)+'1/launch'
    await p.evaluate(url=>{
      const original=window.fetch
      window.fetch=async (...args)=>{
        const response=await original(...args)
        if(response.url===url && response.status===202){
          window.fetch=original
          window.labLaunchID=(await response.json()).jobId
          throw new TypeError('Simulated connection loss after commit')
        }
        return response
      }
    },launchURL)
    await actionButton('Deploy privately').click()
    await actionButton('Retry same request').click()
    await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
    await dialog().getByText(await p.evaluate(()=>window.labLaunchID)).waitFor()
    assert(p.url().endsWith('#deployments'))
    await check('launch-replay',false)
    const readyCandidate=async (i,kind)=>{
      const path=site.slice(0,-1)+i
      await p.route('**/api/v1'+path+'/candidate',r=>r.fulfill({json:{environmentId:path.split('/').pop(),candidate:{
        id:'22222222-2222-4222-8222-222222222222',step:'ready',digest:'sha256:'+'d'.repeat(64),kind,runtime:'',folder:'',files:null}}}),{times:1})
      await deployPage(i)
    }
    await readyCandidate(2,'static')
    await click('Discard candidate')
    await dialog().getByText('22222222-2222-4222-8222-222222222222').waitFor()
    await check('static-discard')
    await finishAction('Discard candidate')
    await deployPage(3)
    await click('Settings','tab')
    // Site 3 still has the older saved data: its limit changes on Deployments.
    // The second one is for the start command of a Docker site.
    for(const edit of await p.locator('#runtime').getByRole('button',{name:'Edit',exact:true}).all()) assert(await edit.isDisabled())
    assert.equal(await p.locator('#runtime').getByRole('button',{name:'Edit',exact:true}).count(),2)
    assert.match(squash(await p.locator('#runtime').innerText()),/Until then, use Change memory on Deployments\./)
    await click('Deployments','tab')
    await click('Change memory')
    await dialog().getByLabel('New limit in MiB').fill('512')
    await asks('',false)
    await check('change-memory')
    await finishAction('Change memory')
    await deployPage(4)
    const proxyPath=site.slice(0,-1)+'4'
    await p.route('**/api/v1'+proxyPath+'/sources',r=>r.fulfill({json:{
      environmentId:proxyPath.split('/').pop(),repository:'',truncated:true,
      origins:Array.from({length:25},(_,i)=>({url:'http://127.0.0.1:'+(12000+i),address:'127.0.0.1:'+(12000+i)}))
    }}),{times:1})
    await click('Deploy privately')
    await dialog().getByText(/Only the first 25 approved origins/).waitFor()
    await sizes('origin-menu',()=>selectGap('Approved origin'))
    await check('proxy-origins-truncated')
    await actionButton('Cancel').click()
    await click('Approve origin')
    await dialog().getByLabel('Origin URL').fill('http://127.0.0.1:12000')
    await actionButton('Review').click()
    await actionButton('Approve origin').waitFor()
    const proxyConfirm=dialog().getByLabel('Type proxy.foundry.studio to confirm')
    const originMismatch=dialog().getByText(/The domain does not match/)
    await proxyConfirm.fill('proxy.foundry')
    assert.equal(await originMismatch.count(),0)
    await proxyConfirm.blur()
    await originMismatch.waitFor()
    assert.equal(await proxyConfirm.getAttribute('aria-invalid'),'true')
    await reenter.fill('wrong')
    assert(await actionButton('Approve origin').isDisabled())
    await check('domain-mismatch')
    await proxyConfirm.fill('proxy.foundry.studio')
    await originMismatch.waitFor({state:'hidden'})
    await actionButton('Approve origin').click()
    await dialog().getByText(/Password incorrect/).waitFor()
    assert.equal(await reenter.inputValue(),'')
    await require('./session.cjs').rest()
    await asks('proxy.foundry.studio',true)
    await finishAction('Approve origin')
    await actionButton('Done').click()
    await p.goto('about:blank')
    await readyCandidate(4,'proxy')
    await click('Activate release')
    const visibility=dialog().getByRole('combobox',{name:'Visibility',exact:true})
    assert(await visibility.isDisabled())
    await sizes('visibility-menu',()=>selectGap('Visibility'))
    assert.match(await visibility.innerText(),/Public internet/)
    await actionButton('Review').click()
    await confirmation('publish-warning','Publish local service')
    await asks('proxy.foundry.studio',true)
    assert(await actionButton('Publish local service').isDisabled())
    await dialog().getByRole('checkbox').click()
    await check('publish-local')
    await finishAction('Publish local service')
    await deployPage(0)
    await click('Stop site')
    await actionButton('Stop site').waitFor()
    await asks('',false)
    await check('stop-confirmation')
    await finishAction('Stop site')
    await actionButton('Done').click()
    assert(!await p.evaluate(() => JSON.stringify([localStorage,sessionStorage]).includes('fixture long password')))
    await check('deployment-outcomes',false)
    const stagingPage = async i => p.goto(base+site.slice(0,-1)+i+'#staging')
    await stagingPage(0)
    await sizes('staging-evidence-spacing',async ()=>{
      await stage.getByRole('combobox',{name:'Migration evidence'}).getByText('No pending migrations').waitFor()
      await selectGap('Migration evidence')
      await selectGap('Outbound traffic')
    })
    for(const [code,message] of Object.entries({
      stage_candidate_pending:'Staging has a private candidate',
      production_candidate_pending:'Production has a private candidate',
      settings_pending:'Settings have not been applied',
      site_stopped:'A site is stopped',
      deployment_required:'An active release is required',
      production_changed:'Production changed since this copy was made',
      prepared_changed:'The files of the staging copy changed. Nothing was promoted.',
      removal_pending:'Docker has not yet removed a version that failed.'
    })){
      await p.route('**/api/v1/environments/*/stage-promote/preview',r=>r.fulfill({status:409,json:{code}}),{times:1})
      await stage.getByRole('button',{name:'Run checks'}).click()
      await dialog().getByRole('alert').filter({hasText:message}).waitFor()
      await click('Cancel')
      await dialog().waitFor({state:'detached'})
    }
    await check('staging-blockers',false)
    await stage.getByRole('button',{name:'Run checks'}).click()
    await actionButton('Review promotion').click()
    await confirmation('promotion-schema','Promote release')
    await dialog().getByRole('checkbox').click()
    assert(await actionButton('Promote release').isDisabled())
    await asks('northline.app',false)
    // Let the real submission finish, but hold its visible result as running
    // past a minute. No resubmission on visibility changes or a failed read.
    const jobPath='**/api/v1/jobs/*'
    let reads=0, state='running'
    const holdResult=r=>{
      reads++
      return r.fulfill({json:{
        id:r.request().url().split('/').pop(),operation:'stage-promote',scope:'site',source:'dashboard',
        environmentId:site.split('/').pop(),siteActive:true,domain:'northline.app',
        state,resultCode:'pending',waitCode:'none'
      }})
    }
    await p.route(jobPath,holdResult)
    const beforeSubmit=report.writes.length
    await actionButton('Promote release').click()
    const spinner=dialog().locator('h2 .spin')
    const running=dialog().locator('h2').filter({hasText:'Running'})
    await running.waitFor()
    await spinner.waitFor()
    await p.evaluate(()=>{Object.defineProperty(document,'hidden',{value:true,configurable:true});document.dispatchEvent(new Event('visibilitychange'))})
    await spinner.waitFor({state:'detached'})
    await dialog().getByText(/Updates paused/).waitFor()
    const pausedAt=reads
    await p.clock.fastForward(15000)
    assert.equal(reads,pausedAt)
    await p.evaluate(()=>{delete document.hidden;document.dispatchEvent(new Event('visibilitychange'))})
    await spinner.waitFor()
    await dialog().getByText(/Closing this dialog/).waitFor()
    assert.equal(reads,pausedAt+1)
    await check('promotion-visible-again',false)
    // Seven successive refreshes, each due within ten seconds.
    for (let i=0;i<7;i++) {
      state=i%2?'running':'waiting'
      await p.clock.fastForward(10000)
      await dialog().locator('h2').filter({hasText:i%2?'Running':'Waiting'}).waitFor()
    }
    await p.unroute(jobPath,holdResult)
    await spinner.waitFor()
    await check('promotion-over-one-minute',false)
    await p.route(jobPath,r=>r.fulfill({status:503,json:{code:'unavailable'}}),{times:1})
    await p.clock.fastForward(10000)
    await dialog().getByText(/Could not read its status/).waitFor()
    await spinner.waitFor({state:'detached'})
    await actionButton('Check again').click()
    await dialog().getByText(/Succeeded/).first().waitFor()
    await spinner.waitFor({state:'detached'})
    assert.equal(report.writes.slice(beforeSubmit).filter(path=>path.endsWith('/stage-promote')).length,1)
    assert(p.url().endsWith('#staging'))
    await p.clock.setSystemTime(new Date())
    await check('promotion-result',false)
    await p.goto(base+site.slice(0,-1)+'6#settings')
    await p.getByText('Candidate saved',{exact:true}).waitFor()
    await click('Test in staging')
    assert(await dialog().getByLabel('Visibility').isDisabled())
    await actionButton('Review').click()
    await actionButton('Staging · Activate locally').waitFor()
    await asks('',false)
    await finishAction('Staging · Activate locally')
    await check('test-saved-candidate',false)
    await stagingPage(1)
    await click('Clone to staging')
    await dialog().getByLabel('Staging domain').fill('try-api.test')
    assert.equal(await dialog().getByLabel('Expiry after creation').count(),0)
    await actionButton('Review').click()
    await confirmation('prepare-staging','Prepare staging',false)
    await asks('',false)
    await finishAction('Prepare staging')
    await check('staging-preparation',false)
    for (const masked of [false,true]) {
      await stagingPage(3)
      if(masked){
        await p.getByLabel('Staging database').click()
        await p.getByRole('option',{name:'Masked copy'}).click()
      }
      const label=masked?'Create masked copy':'Create private copy'
      await sizes(masked?'masked-menu':'empty-menu',async width=>{
        const menu=p.getByRole('combobox',{name:'Staging database'})
        const button=p.getByRole('button',{name:label,exact:true})
        await button.waitFor()
        await selectGap('Staging database')
        const [a,b]=await Promise.all([menu.boundingBox(),button.boundingBox()])
        assert(Math.abs(a.y+a.height/2-b.y-b.height/2)<=2,'database row '+width+' '+JSON.stringify([a,b]))
      })
      await click(label)
      await confirmation(masked?'masked-confirm':'empty-confirm',label,false)
      await asks('',masked)
      await finishAction(label)
      await check(masked?'masked-allocation':'empty-allocation',false)
      await actionButton('Done').click()
      await dialog().waitFor({state:'detached'})
    }

    // Processes, write-only settings and uploads share the deployment receipt.
    const runtimeCheck=async()=>{
      const button=name=>dialog().getByRole('button',{name,exact:true})
      const panel=name=>p.locator('#'+name)
      const close=async name=>{await button(name).click();await dialog().waitFor({state:'detached'})}
      const confirmRuntime=async name=>{
        await button(name).waitFor()
        await asks('',name.endsWith(' variable'))
        await button(name).click()
        await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
        await close('Done')
      }
      await p.goto(base+site+'#workers-cron')
      await click('New group')
      await dialog().getByLabel('Group',{exact:true}).fill('imports2')
      await dialog().locator('select').selectOption('laravel-queue-v1')
      const queues=dialog().getByLabel(/^Queues/)
      await queues.fill('a,b,c,d,e')
      assert(await button('Create group').isDisabled())
      await queues.fill('high,default')
      await sizes('new-group',async()=>{})
      await button('Create group').click()
      await dialog().getByText('Worker group saved.').waitFor({timeout:12000})
      await close('Done')
      const groups=panel('worker-groups')
      await groups.getByRole('button',{name:'Scale'}).first().click()
      await dialog().getByLabel('Replicas').fill('4')
      await confirmRuntime('Scale workers')
      // Keep the accepted job queued. Cancel it from the dialog that follows
      // the submission, without opening Activity or leaving the page.
      const scale=async()=>{
        await groups.getByRole('button',{name:'Scale'}).first().click()
        await dialog().getByLabel('Replicas').fill('4')
        await button('Scale workers').click()
        await button('Cancel job').click()
        await button('Confirm cancellation').waitFor()
      }
      const cancels=()=>report.writes.filter(path=>path.endsWith('/cancel') && path.includes('/jobs/')).length
      writeFileSync('/tmp/hold','')
      const here=p.url()
      await scale()
      assert.equal(cancels(),0)
      await check('waiting-job-cancel')
      // Another status read must not undo the first click.
      await p.waitForResponse(r=>/\/jobs\/[a-f0-9-]{36}$/.test(r.url()),{timeout:12000})
      await button('Confirm cancellation').click()
      await dialog().locator('h2').filter({hasText:'Cancelled'}).waitFor()
      await dialog().getByText('Job cancelled before execution.',{exact:true}).waitFor()
      assert.equal(await button('Cancel job').count()+await button('Confirm cancellation').count(),0)
      assert.equal(cancels(),1)
      assert.equal(p.url(),here)
      await check('waiting-job-cancelled')
      await close('Done')
      // The job can start between the two clicks. Say so, then follow it.
      await scale()
      await p.route('**/api/v1/jobs/*/cancel',r=>r.fulfill({status:409,json:{code:'conflict'}}),{times:1})
      await button('Confirm cancellation').click()
      await dialog().getByText(/can no longer be cancelled/).waitFor()
      unlinkSync('/tmp/hold')
      await dialog().locator('h2').filter({hasText:'Succeeded'}).waitFor({timeout:25000})
      assert.equal(await button('Cancel job').count()+await button('Confirm cancellation').count(),0)
      assert.equal(await dialog().getByText(/can no longer be cancelled/).count(),0)
      await close('Done')
      await groups.getByRole('button',{name:'Disable'}).first().click()
      await confirmRuntime('Disable worker group')
      const scheduler=panel('scheduler')
      await scheduler.locator('.panel-toggle').click()
      await scheduler.getByRole('button',{name:'Disable'}).click()
      await confirmRuntime('Disable scheduler')
      await p.goto(base+site.slice(0,-1)+'1#workers-cron')
      await scheduler.locator('.panel-toggle').click()
      await scheduler.getByRole('button',{name:'Enable'}).click()
      await pick('Command','Laravel scheduler')
      await dialog().getByText(/including background tasks/).waitFor()
      await pick('Command','Generic scheduler')
      await confirmRuntime('Enable scheduler')
      await require('./data.cjs')({p,base,site,report,check,sizes,dialog,asks})
      await require('./ops.cjs')({p,base,site,report,check,sizes,dialog,signIn})
      await p.goto(base+site.slice(0,-1)+'1#settings')
      await click('Enable persistent uploads')
      await confirmation('upload-review','Enable persistent uploads',false)
      await confirmRuntime('Enable persistent uploads')
      await check('process-settings-result')
    }
    await runtimeCheck()
    await require('./admin.cjs')({p,base,site,report,sizes,launch})

    await stagingPage(0)
    await stage.getByRole('button',{name:'Remove staging'}).click()
    await dialog().getByRole('checkbox').click()
    await asks('',false)
    await finishAction('Remove private copy')
    await check('remove-staging-result',false)
    await p.goto(base+site.slice(0,-1)+'1#settings')
    await click('Retire site')
    await confirmation('retire-confirm','Retire application')
    await dialog().getByRole('checkbox').click()
    await asks('api.northline.app',true)
    await finishAction('Retire application')
    await check('retired-application',false)
    await actionButton('Done').click()
    await wait('.siteItem')
    await p.route('**/api/v1/logout', r=>r.abort(),{times:1})
    await click('Account')
    await click('Sign out')
    await signedOut(/unconfirmed/)
    assert.equal(await p.locator('.siteItem').count(),0)
    report.routes.push('401','cross-tab','logout lost')
    assert.deepEqual(report.errors,[])
    assert.deepEqual(report.external,[])
    assert.deepEqual(report.violations,[])
    assert(report.writes.every(path=>/^\/api\/v1\/environments\/[a-f0-9-]{36}\/(files\/(check|commits)|source-save|folders-save|folder-delete|rollback|stage-(copy-uploads|expire-14|prepare|create|seed|launch|root|activate|discard|approve-origin|approve-repository|memory|runtime|promote|retire)|worker-(enable|save|scale|disable)|domain-(add|edit|remove|main)|certificate-(install|automatic)|routing\/draft|routing-apply|commands-save|cron-(save|remove|pause|resume)|cron\/(run|stop)|scheduler-(enable|disable)|site-(un)?schedule|site-verify|site-push|site-backup-offsite|database-(create|user-add|user-remove|user-password|app-password)|uploads-enable|env-set(\/cancel|\/lookup)?|env-unset|protection-save|cache-save|retire|launch|discard|activate|approve-origin|approve-repository|stop|start|restart|update|memory|runtime|open|publish|setup\/continue|sftp-(add|key|on)|ci-(allow|commands-on))(\/preview)?$/.test(path) || /^\/api\/v1\/environments\/[a-f0-9-]{36}\/(ci\/(add|discard|stop|address|commands-off)|cache\/purge|sftp\/(edit|off|remove)|disk\/([a-z-]+|pieces\/[a-f0-9-]{36}\/\d+)|logs\/(search|export(\/(page|stop))?))$/.test(path) || ['/upload','/api/v1/two-factor/enroll','/api/v1/two-factor/confirm','/api/v1/two-factor/off','/api/v1/images/lookup','/api/v1/environments/address','/api/v1/environments/setup','/api/v1/environments/setup/preview','/api/v1/audit/export','/api/v1/audit/export/preview','/api/v1/audit/export/page','/api/v1/server/host-schedule','/api/v1/server/host-schedule/preview','/api/v1/server/host-unschedule/preview','/api/v1/server/host-push/preview','/api/v1/server/host-backup/preview','/api/v1/reauth','/api/v1/setup','/api/v1/login','/api/v1/logout','/api/v1'+site+'/rollback'].includes(path) || /^\/api\/v1\/(account\/(complete|profile|sessions\/end-others)|team\/(add|disable|remove)|environments\/[a-f0-9-]{36}\/check|server\/(firewall(\/settle)?|services\/restart|messages\/(email\/(test|save)|slack\/connect)|alerts\/(save|remove|event)|destinations\/save|disk-limits|settings|panel\/(on|off|save))|server\/(credential|access)-(add|replace|remove)(\/preview)?|files\/(uploads|checks|php)|files\/uploads\/[a-f0-9-]{36}\/(finish|cancel|pieces\/\d+)|files\/checks\/[a-f0-9-]{36}\/stop|server\/cloudflare-accept(\/preview)?|environments\/[a-f0-9-]{36}\/backups|jobs\/[a-f0-9-]{36}\/cancel)$/.test(path)))
    console.log(name,report.routes.join(' '),'passed')
  } catch(e) {
    console.log((await p.locator('body').innerText()).slice(0,280), report.errors.slice(0,3), report.violations.slice(0,2), refused.slice(-4))
    await p.screenshot({path:'/results/'+name+'-failure.png'}).catch(()=>{})
    throw e
  } finally {
    report.icons = [...new Set(report.icons)]
    writeFileSync('/results/'+name+'.json',JSON.stringify(report,null,2)+'\n')
    await ctx.close()
  }
}
const engine = { chromium, firefox }[process.env.KS_BROWSER]
assert(engine, 'Select one browser per isolated queue')
run(engine).catch(e=>{console.log(e.stack.slice(0,720));process.exitCode=1})
