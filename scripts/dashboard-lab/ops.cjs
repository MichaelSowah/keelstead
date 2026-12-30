// SPDX-License-Identifier: AGPL-3.0-only
// Domains, certificates, routing, commands, cron jobs and own workers.
const assert = require('node:assert/strict')

module.exports = async function siteOps({p,base,site,report,check,sizes,dialog,signIn}) {
  const page = i => site.slice(0,-2)+String(i).padStart(2,'0')
  const button = (name,scope=p) => scope.getByRole('button',{name,exact:true})
  const began = report.writes.length
  const sent = verb => report.writes.slice(began).filter(path => path.endsWith('/'+verb)).length
  const secret = 'fixture long password'
  const operator = scope => scope.getByLabel('Operator password').fill(secret)
  const open = async (i,hash) => {
    await p.goto('about:blank')
    await p.goto(base+page(i)+hash)
    await p.locator('.siteTitle').waitFor()
  }
  const card = async name => {
    const scope = p.locator('#'+name)
    await scope.waitFor()
    const toggle = scope.locator('.panel-toggle')
    if (await toggle.count() && await toggle.getAttribute('aria-expanded') === 'false') await toggle.click()
    return scope
  }
  const done = async text => {
    await dialog().getByRole('status').filter({hasText:text}).waitFor({timeout:15000})
    await button('Done',dialog()).click()
    await dialog().waitFor({state:'detached'})
  }
  // The server gets the request, and its answer never arrives.
  const lose = path => p.evaluate(path => {
    const send = window.fetch
    window.fetch = async (...args) => {
      if (!String(args[0]).endsWith(path)) return send(...args)
      window.fetch = send
      await send(...args)
      throw new TypeError('Simulated loss')
    }
  },path)
  // The keys of the submissions of one action.
  const keys = verb => {
    const list = []
    const note = r => { if (r.method()==='POST' && r.url().endsWith('/'+verb)) list.push(r.headers()['idempotency-key']) }
    p.on('request',note)
    return { list, stop: () => p.off('request',note) }
  }
  const kept = () => p.evaluate(() => JSON.stringify([{...localStorage},{...sessionStorage},location.href]))
  const row = (scope,name) => scope.locator('tbody tr').filter({hasText:name})

  // Domains: DNS is looked up while typing, and one click is one change.
  await open(0,'#domains-ssl')
  const domains = await card('names-and-certificates')
  await row(domains,'www.northline.app').waitFor()
  await sizes('ops-domains',async () => {})
  await button('Add domains',domains).click()
  const names = dialog().getByLabel('Domain names')
  await names.fill('missing.example.com')
  await dialog().getByText('missing.example.com · No DNS record').waitFor()
  assert(await dialog().locator('[type=submit]').isDisabled())
  await names.fill('taken.example.com')
  await dialog().getByRole('alert').first().waitFor()
  await names.fill('shop.example.com, proxy.example.com')
  await dialog().getByText('shop.example.com · Ready').waitFor()
  await dialog().getByText(/proxy.example.com · Points to another address/).waitFor()
  assert.equal(sent('domain-add'),0)
  await sizes('ops-domain-add',async () => {})
  let used = keys('domain-add')
  await lose('/domain-add')
  await dialog().locator('[type=submit]').dblclick()
  await dialog().getByText(/may have accepted/).waitFor()
  await dialog().locator('[type=submit]').click()
  await done('Domains added.')
  used.stop()
  assert.deepEqual([used.list.length,new Set(used.list).size],[2,1])
  await row(domains,'shop.example.com').getByText('Waiting').first().waitFor()
  assert(await button('Make main shop.example.com',domains).isDisabled())
  await button('Remove proxy.example.com',domains).click()
  await dialog().getByText(/stops working at once/).waitFor()
  await dialog().locator('[type=submit]').click()
  await done('Domain removed.')
  assert.equal(await row(domains,'proxy.example.com').count(),0)
  await button('Edit www.northline.app',domains).click()
  await dialog().getByLabel('Serve this site').check()
  await button('Save changes',dialog()).click()
  await done('Domain saved.')
  await row(domains,'www.northline.app').getByText('Serves the site').waitFor()
  assert.equal(sent('domain-edit'),1)
  await button('Make main www.northline.app',domains).click()
  await dialog().getByText('APP_URL changes to https://www.northline.app.').waitFor()
  await dialog().getByLabel('Operator password').waitFor()
  await dialog().getByText('CI deployment keys belong to the old name and need to be made again.').waitFor()
  await sizes('ops-domain-main',async () => {})
  await operator(dialog())
  await button('Make main',dialog()).dblclick()
  await done('The site restarted on its new main domain.')
  assert.equal(sent('domain-main'),1)
  assert(!(await kept()).includes(secret))
  const role = name => domains.locator('tbody tr').filter({has:p.getByText(name,{exact:true})}).locator('td').nth(1)
  await role('www.northline.app').filter({hasText:'Main'}).waitFor()
  assert.match(await role('northline.app').innerText(),/Redirects to main/)
  await button('Make main northline.app',domains).click()
  await operator(dialog())
  await button('Make main',dialog()).click()
  await done('The site restarted on its new main domain.')
  await role('northline.app').filter({hasText:'Main'}).waitFor()

  // The private key leaves the page with the check, and is not kept anywhere.
  await button('Install certificate',domains).click()
  const fill = async certificate => {
    await dialog().getByLabel('Private key',{exact:true}).fill('lab-private-key')
    await dialog().getByLabel('Certificate',{exact:true}).fill(certificate)
    await button('Check certificate',dialog()).click()
  }
  await fill('other-key')
  await dialog().getByText('This key does not belong to this certificate.').waitFor()
  assert.equal(await dialog().getByLabel('Private key',{exact:true}).inputValue(),'')
  await check('ops-certificate-wrong')
  await fill('lab certificate')
  await dialog().getByText('Lab CA').waitFor()
  assert(!(await p.content()).includes('lab-private-key'))
  assert(!(await kept()).includes('lab-private-key'))
  await sizes('ops-certificate-review',async () => {})
  await operator(dialog())
  await button('Install certificate',dialog()).click()
  await done('Certificate installed.')
  await row(domains,'www.northline.app').getByText(/Replace before/).waitFor()
  // Needs attention knows it before anyone opens the site, and then by name, once for
  // both names of the certificate.
  await p.goto('about:blank')
  await p.goto(base+'/server')
  const ending = p.locator('.attentionList button').filter({hasText:'Replace certificate'})
  await ending.waitFor()
  assert.match((await ending.innerText()).replace(/\s+/g,' '),/northline\.app Replace certificate · \d{4}-\d\d-\d\d Domains/)
  await sizes('ops-certificate-attention',async () => {})
  await ending.click()
  await row(domains,'www.northline.app').getByText(/Replace before/).waitFor()
  await p.goBack()
  await ending.filter({hasText:/· northline\.app ·/}).waitFor()
  assert.equal(await ending.count(),1)
  await p.goForward()
  // Its replacement goes the same way, with a new key.
  await button('Replace the certificate of www.northline.app',domains).click()
  await fill('lab certificate')
  await dialog().getByText('Lab CA').waitFor()
  assert(!(await p.content()).includes('lab-private-key'))
  await operator(dialog())
  await button('Install certificate',dialog()).click()
  await done('Certificate installed.')
  await row(domains,'www.northline.app').getByText('Issued').waitFor()
  assert.equal(sent('certificate-install'),2)
  await button('Return to automatic HTTPS for www.northline.app',domains).click()
  await dialog().getByText(/imported key is deleted/).waitFor()
  await dialog().locator('[type=submit]').click()
  await done('Automatic HTTPS is on.')

  // Two-factor login can end this session from another browser. What was typed
  // is gone with it, also after the next login.
  await button('Install certificate',domains).click()
  await dialog().getByLabel('Private key',{exact:true}).fill('lab-private-key')
  await dialog().getByLabel('Certificate',{exact:true}).fill('lab certificate')
  await p.context().clearCookies()
  await button('Check certificate',dialog()).click()
  await p.locator('.sessionGate').waitFor()
  const typed = () => p.evaluate(() => [document.documentElement.outerHTML,...[...document.querySelectorAll('input,textarea')].map(e => e.value)].join())
  assert(!(await typed()).includes('lab-private-key'))
  await signIn()
  await p.locator('.siteTitle, .siteItem').first().waitFor()
  assert(!(await typed()).includes('lab-private-key'))
  assert.equal(await dialog().count(),0)

  // Routing: the draft saves itself, a wrong row is named, and Apply confirms.
  await open(0,'#routing')
  const routing = p.locator('.routing')
  await routing.getByText('Saved · draft #1').waitFor()
  const rule = async (from,to,scope=routing) => {
    if (!await scope.getByRole('button',{name:/Add rule/}).count()) await scope.locator('.rTitle').nth(1).click()
    await scope.getByRole('button',{name:/Add rule/}).click()
    await scope.getByLabel('Source path').fill(from)
    await scope.getByLabel('Destination').fill(to)
    await button('Save',scope).click()
  }
  const focused = name => p.waitForFunction(name => (document.activeElement.ariaLabel || document.activeElement.textContent).trim() === name,name)
  await lose('/routing/draft')
  await rule('/old','/new')
  await routing.getByText('Saved · draft #2').waitFor({timeout:15000})
  await focused('Add rule')
  await sizes('ops-routing',async () => {})
  await rule('/health','/other')
  await routing.getByText(/covers the health path/).first().waitFor()
  assert(await button('Review changes',routing).isDisabled())
  // The form itself refuses it, so nothing was sent.
  await button('Cancel',routing).click()
  await focused('Add rule')
  await button('Edit /old',routing).click()
  await p.keyboard.press('Escape')
  await focused('Edit /old')
  await routing.getByText('Saved · draft #2').waitFor()
  await button('Review changes',routing).click()
  await sizes('ops-routing-review',async () => {})
  await button('Apply',dialog()).dblclick()
  await routing.getByText('Routing changes applied.').waitFor({timeout:15000})
  assert.equal(sent('routing-apply'),1)
  await button('Caddyfile',routing.locator('.rBar')).click()
  await button('History',routing).click()
  await routing.getByText(/#1 · First settings/).waitFor()
  await check('ops-routing-history')
  // An older version becomes the draft, and is not applied by itself.
  await button('Load as draft',routing.locator('.taskLine').filter({hasText:'#1 ·'})).click()
  await button('Discard draft',routing).waitFor({timeout:15000})
  await routing.getByText(/Saved · draft #\d/).waitFor({timeout:15000})
  assert.equal(sent('routing-apply'),1)
  await p.reload()
  await button('Discard draft',routing).waitFor()
  // Another tab saves first. This one says so and keeps what is on screen,
  // until the person asks for the newer draft.
  const second = await p.context().newPage()
  await second.goto(base+page(0)+'#routing')
  const theirs = second.locator('.routing')
  await button('Discard draft',theirs).waitFor()
  await rule('/theirs','/new',theirs)
  await theirs.getByText('/theirs').waitFor()
  await theirs.getByText('Saving…').waitFor({state:'detached'})
  await second.close()
  await rule('/mine','/new')
  await routing.getByText(/another window/).waitFor({timeout:15000})
  assert.equal(await routing.getByText('/mine',{exact:true}).count(),1)
  await sizes('ops-routing-two-tabs',async () => {})
  await button('Load the newer draft',routing).click()
  await routing.getByText('/theirs',{exact:true}).waitFor()
  assert.equal(await routing.getByText('/mine',{exact:true}).count(),0)
  await rule('/after','/new')
  await routing.getByText('Saving…').waitFor({state:'detached'})
  assert.equal(await routing.getByText(/another window/).count(),0)

  // Commands: saving asks for the password and runs nothing.
  await open(0,'#deployments')
  const commands = await card('commands')
  const text = (name,scope=commands) => scope.getByLabel(name,{exact:true})
  await text('Migration command').fill('php artisan migrate --force')
  await button('Add command',commands).click()
  await text('Command 1').fill('composer install')
  await commands.getByText(/composer is not in/).waitFor({timeout:8000})
  // The page asks about the program shortly after the last key. Wait, or that request falls into the next count.
  const checked = p.waitForResponse(r=>r.url().endsWith('/commands-save/preview') && r.request().postDataJSON().commandSet.commands[0].text === 'false')
  await text('Command 1').fill('false --now')
  await checked
  await commands.getByText(/composer is not in/).waitFor({state:'detached'})
  await sizes('ops-commands',async () => {})
  await operator(commands)
  used = keys('commands-save')
  await lose('/commands-save')
  await button('Save commands',commands).dblclick()
  await commands.getByText(/may have accepted/).waitFor()
  await operator(commands)
  await button('Save commands',commands).click()
  await commands.getByText('Commands saved. Nothing ran.').waitFor({timeout:15000})
  used.stop()
  assert.deepEqual([used.list.length,new Set(used.list).size],[2,1])
  assert(!(await kept()).includes(secret))
  // A save that waits behind another change frees the form. What is typed then
  // stays when the save ends, and can be saved itself.
  const save = async (value,scope=commands) => {
    await text('Command 1',scope).fill(value)
    await operator(scope)
    await button('Save commands',scope).click()
  }
  const saved = scope => scope.getByText('Commands saved. Nothing ran.').waitFor({timeout:20000})
  await p.evaluate(() => {
    const send = window.fetch
    window.held = true
    window.fetch = async (...args) => {
      const r = await send(...args)
      if (!window.held || !/\/jobs\/[0-9a-f-]{36}$/.test(String(args[0]))) return r
      return new Response(JSON.stringify({...await r.json(),state:'queued'}),{headers:{'Content-Type':'application/json'}})
    }
  })
  await save('php artisan app:one')
  await commands.getByText(/It starts after the current change/).waitFor({timeout:25000})
  await text('Command 1').fill('php artisan app:two')
  const read = p.waitForResponse(r => r.request().method()==='GET' && r.url().endsWith('/commands'),{timeout:20000})
  await p.evaluate(() => { window.held = false })
  assert.equal((await (await read).json()).commands[0].text,'php artisan app:one')
  await operator(commands)
  assert.equal(await text('Command 1').inputValue(),'php artisan app:two')
  assert.equal(await commands.getByText('Commands saved. Nothing ran.').count(),0)
  await button('Save commands',commands).click()
  await saved(commands)
  // Another tab saves first. This one keeps its typing and says so.
  await text('Command 1').fill('php artisan app:mine')
  const other = await p.context().newPage()
  await other.goto(base+page(0)+'#deployments')
  const theirCard = other.locator('#commands')
  await theirCard.waitFor()
  if (await theirCard.locator('.panel-toggle').getAttribute('aria-expanded') === 'false') await theirCard.locator('.panel-toggle').click()
  await save('php artisan app:theirs',theirCard)
  await saved(theirCard)
  await other.close()
  await operator(commands)
  await button('Save commands',commands).click()
  await commands.getByText('Someone saved other commands in the meantime.').waitFor()
  assert.equal(await text('Command 1').inputValue(),'php artisan app:mine')
  assert(await button('Save commands',commands).isDisabled())
  await sizes('ops-commands-two-tabs',async () => {})
  await button('Load the saved commands',commands).click()
  assert.equal(await text('Command 1').inputValue(),'php artisan app:theirs')
  await save('false --now')
  await saved(commands)
  // Deploy update lists them. A failed one says so, with its output as text.
  const repo = 'registry.example.com/team/app', digest = 'sha256:'+'b'.repeat(64)
  const form = async () => {
    await open(0,'')
    await button('Deploy').first().click()
    await p.getByRole('checkbox',{name:/^Migration · php artisan migrate/}).waitFor()
    await p.getByLabel('Release image',{exact:true}).fill(repo+'@'+digest)
  }
  // The server names no database when the commands do not get it.
  const own = '**/environments/*/commands'
  const {database,...json} = await p.evaluate(id => fetch('/api/v1/environments/'+id+'/commands').then(r => r.json()),page(0).split('/').at(-1))
  assert.equal(database,'app')
  await p.route(own,r => r.fulfill({json}))
  await form()
  await p.getByText('This site does not use its Keelstead database now.',{exact:false}).waitFor()
  assert.equal(await p.getByText('Database · app').count(),0)
  await sizes('ops-update-own-database',async () => {})
  await p.unroute(own)
  await form()
  await p.getByText('Database · app').waitFor()
  assert.equal(await p.getByLabel('Operator password').count(),0)
  assert(await p.getByRole('checkbox',{name:'Back up first'}).isDisabled())
  await sizes('ops-update',async () => {})
  await button('Deploy update').click()
  await p.getByText(/Command 1 failed with exit code 1/).waitFor({timeout:20000})
  await p.locator('.commandResults details summary').first().click()
  await p.getByText('<b>Finished</b> php artisan migrate --force').first().waitFor()
  assert.equal(await p.locator('.commandResults b').count(),0)
  await sizes('ops-command-failed',async () => {})
  await form()
  await p.getByRole('checkbox',{name:/^Command 1/}).click()
  let body
  const note = r => { if (r.method()==='POST' && r.url().endsWith('/update')) body = r.postDataJSON() }
  p.on('request',note)
  await button('Deploy update').click()
  await p.waitForURL(u => !u.hash.startsWith('#deploy-update'),{timeout:20000})
  p.off('request',note)
  assert.deepEqual([body.omit,body.backup,body.migrate],[[1],true,undefined])
  await p.locator('.commandResults').getByText(/Left out/).waitFor({timeout:15000})
  await check('ops-commands-result')

  // A promotion can stop after its migration. Its result and Activity say what
  // stays, why, and where the backup is.
  const answers = '**/api/v1/jobs/*', backup = '66666666-6666-4666-8666-666666666666'
  const answer = more => p.route(answers,r => r.request().method() !== 'GET' ? r.fallback() : r.fulfill({json:{id:r.request().url().split('/').pop(),scope:'site',source:'dashboard',
    siteActive:true,revision:36,state:'failed',waitCode:'none',submittedAt:new Date().toISOString(),startedAt:'',finishedAt:'',...more}}))
  // This lab's executor cannot end so. It never gets the submissions.
  const submitted = '**/environments/*/{stage-promote,activate}'
  await p.route(submitted,r => r.fulfill({status:202,json:{jobId:'44444444-4444-4444-8444-444444444444'}}))
  const ran = {text:'php artisan migrate --force',words:['php','artisan','migrate','--force'],position:0,migration:true,state:'done',exitCode:0,duration:2,output:'Migrated'}
  await answer({operation:'stage-promote',environmentId:page(0).split('/').at(-1),domain:'northline.app',resultCode:'migrated_not_switched',cause:'readiness_failed',safetyBackup:backup,
    commands:[ran,{text:'php artisan queue:restart',words:['php','artisan','queue:restart'],position:1,migration:false,state:'skipped',exitCode:null,duration:null}]})
  await open(0,'#staging')
  await button('Run checks').click()
  await button('Review promotion',dialog()).click()
  await dialog().getByRole('checkbox').last().click()
  await dialog().getByLabel(/Type .* to confirm/).fill('northline.app')
  await button('Promote release',dialog()).click()
  const stopped = async () => {
    for (const text of ['The saved migration already ran on the production database','The old version is still online. No other command of the new version will run.',
      'The new version did not pass its health check.','Find it under Backups.',backup]) await dialog().getByText(text,{exact:false}).first().waitFor()
  }
  await stopped()
  await sizes('ops-promotion-stopped',async () => {})
  await button('Open backup #'+backup,dialog()).click()
  await p.waitForURL(u => u.hash === '#backups')
  await p.goto('about:blank')
  await p.goto(base+'/jobs/44444444-4444-4444-8444-444444444444')
  await stopped()
  await check('ops-promotion-activity')
  await p.unroute(answers)

  // A private release that waited in vain for a cron job stays, and so does its button.
  const waiting = '**/api/v1/environments/*/candidate'
  await p.route(waiting,r => r.fulfill({json:{environmentId:page(1).split('/').at(-1),candidate:{id:'22222222-2222-4222-8222-222222222222',step:'ready',digest,kind:'image',runtime:'',folder:'',files:null}}}))
  await answer({operation:'activate',environmentId:page(1).split('/').at(-1),domain:'api.northline.app',resultCode:'job_running'})
  await open(1,'#deployments')
  await button('Activate release').click()
  await button('Review',dialog()).click()
  await button('Activate release',dialog()).click()
  await dialog().getByText('The private release was kept.',{exact:false}).waitFor()
  await sizes('ops-activate-waited',async () => {})
  await button('Done',dialog()).click()
  assert(await button('Activate release').isEnabled())
  await p.unroute(answers)
  await p.unroute(waiting)
  await p.unroute(submitted)

  // Cron jobs: run now once, follow it, stop it, and read the output as text.
  await open(0,'#workers-cron')
  const cron = await card('cron-jobs')
  await row(cron,'Report').getByText('Failed').waitFor()
  await sizes('ops-cron',async () => {})
  for (const name of ['Run now Restored','Turn on Restored']) assert(await button(name,cron).isDisabled())
  assert.match(await button('Turn on Restored',cron).getAttribute('title'),/Save it again with your password/)
  await button('Output Report',cron).click()
  await dialog().getByText('The server gave no known reason.',{exact:false}).waitFor({state:'attached'})
  await dialog().locator('summary').first().click()
  await dialog().getByText('<i>No recipients</i>').first().waitFor()
  assert.equal(await dialog().locator('details i').count(),0)
  await sizes('ops-cron-runs',async () => {})
  await button('Done',dialog()).click()
  used = keys('cron/run')
  await lose('/cron/run')
  await button('Run now Report',cron).click()
  await cron.getByRole('alert').filter({hasText:/may have accepted/}).waitFor()
  // The list is read again after every answer, so the run already shows.
  await button('Stop Report',cron).click({timeout:15000})
  await row(cron,'Report').getByText('Stopped').waitFor({timeout:15000})
  // This repeats the lost request, which finds its run and starts no other.
  await button('Run now Report',cron).click()
  await row(cron,'Report').getByText('Stopped').waitFor({timeout:15000})
  await button('Run now Report',cron).click()
  await button('Stop Report',cron).waitFor({timeout:15000})
  // Nobody follows the run in a hidden tab, or a minute after the last use.
  // Seeing the tab again and pressing a button both read at once.
  let reads = 0
  const isRead = r => r.method()==='GET' && r.url().endsWith('/cron')
  const counted = r => { if (isRead(r)) reads++ }
  const quiet = async () => {
    await p.waitForTimeout(500)
    reads = 0
    p.on('request',counted)
    await p.waitForTimeout(5000)
    p.off('request',counted)
    assert.equal(reads,0)
  }
  await p.evaluate(() => { Object.defineProperty(document,'hidden',{value:true,configurable:true}); document.dispatchEvent(new Event('visibilitychange')) })
  await quiet()
  let due = p.waitForRequest(isRead,{timeout:1000})
  await p.evaluate(() => {
    delete document.hidden
    document.dispatchEvent(new Event('visibilitychange'))
    const now = Date.now
    window.realNow = now
    Date.now = () => now()+61000
  })
  await due
  await quiet()
  due = p.waitForRequest(isRead,{timeout:1000})
  await button('Add cron job',cron).click()
  await due
  await button('Cancel',dialog()).click()
  await p.evaluate(() => { Date.now = window.realNow })
  await row(cron,'Report').getByText('OK · Exit 0').waitFor({timeout:20000})
  used.stop()
  assert.deepEqual([used.list.length,new Set(used.list).size],[3,2])
  // The open runs show one that is going. It is stopped in its row, and the
  // runs then say that a person did it.
  await button('Run now Report',cron).click()
  await button('Stop Report',cron).waitFor({timeout:15000})
  await button('Output Report',cron).click()
  await dialog().locator('summary').first().filter({hasText:'Running'}).waitFor()
  await button('Done',dialog()).click()
  await button('Stop Report',cron).click()
  await row(cron,'Report').getByText('Stopped').waitFor({timeout:15000})
  await button('Output Report',cron).click()
  await dialog().locator('summary').first().filter({hasText:'Stopped'}).click()
  await dialog().getByText('It was stopped by hand.').first().waitFor()
  await button('Done',dialog()).click()
  await button('Add cron job',cron).click()
  await dialog().getByLabel('Name',{exact:true}).fill('Report')
  await dialog().getByText('This name is already in use.').waitFor()
  await dialog().getByLabel('Name',{exact:true}).fill('Sync')
  await dialog().getByLabel('Schedule').selectOption('Custom')
  await dialog().getByLabel('Minute',{exact:true}).fill('5/15')
  await dialog().getByText('Check the minute field.').waitFor()
  await dialog().getByLabel('Minute',{exact:true}).fill('*/15')
  await dialog().getByLabel('Command',{exact:true}).fill('php artisan schedule:run')
  await dialog().getByText('Your scheduled tasks would run twice.').waitFor()
  await operator(dialog())
  await sizes('ops-cron-add',async () => {})
  await button('Add cron job',dialog()).dblclick()
  await done('Cron job saved.')
  assert.equal(sent('cron-save'),1)
  await button('Turn off Sync',cron).click()
  await button('Turn on Sync',cron).waitFor({timeout:15000})
  await button('Remove Sync',cron).click()
  await button('Remove',dialog()).click()
  await done('Cron job removed.')
  await open(0,'#logs')
  await p.locator('.logFilters').getByRole('combobox').first().click()
  await p.getByRole('option',{name:'Cron jobs',exact:true}).click()
  await p.locator('.logs').getByText('[Report] <i>No recipients</i>').first().waitFor()
  await check('ops-cron-logs')
  await open(1,'#workers-cron')
  await (await card('cron-jobs')).getByText('Jobs start again at 2026-12-28 14:05 UTC.',{exact:false}).waitFor()

  // Workers: a template needs no password, an own command does.
  await open(0,'#workers-cron')
  const workers = await card('worker-groups')
  await button('New group',workers).click()
  await dialog().getByLabel('Group',{exact:true}).fill('default')
  await button('Create group',dialog()).click()
  await dialog().getByText('This group name is already in use.').waitFor()
  assert.equal(sent('worker-save'),0)
  await dialog().getByLabel('Group',{exact:true}).fill('sync')
  await dialog().locator('select').selectOption('own')
  await dialog().getByRole('textbox',{name:'Own command'}).fill("php 'my work' --once")
  await operator(dialog())
  await sizes('ops-worker',async () => {})
  await button('Create group',dialog()).click()
  await done('Worker group saved.')
  await row(workers,"php 'my work' --once").waitFor()
  await button('Edit',row(workers,'sync')).click()
  assert.equal(await dialog().getByRole('textbox',{name:'Own command'}).inputValue(),"php 'my work' --once")
  await button('Cancel',dialog()).click()
  await button('Edit',row(workers,'default')).click()
  await dialog().getByText(/Saved in the terminal/).waitFor()
  await button('Cancel',dialog()).click()

  // An older inventory shows everything, closed, with the way to open it.
  const writes = report.writes.length
  const upgrade = /keelstead inventory upgrade --to=32/, settings = '**/api/v1/server/settings'
  const inventory = n => p.route(settings,r => r.fulfill({json:{version:'v0.4.4',recovery:'confirmed',inventorySchema:n,queueSchema:7}}))
  await inventory(31)
  await open(3,'#domains-ssl')
  const old = await card('names-and-certificates')
  await old.getByText(upgrade).waitFor()
  assert(await button('Add domains',old).isDisabled())
  await sizes('ops-older-domains',async () => {})
  await open(3,'#routing')
  await routing.getByText(upgrade).waitFor()
  assert.equal(await routing.getByText(/draft #/).count(),0)
  await check('ops-older-routing')
  await open(3,'#deployments')
  const closed = await card('commands')
  await closed.getByText(upgrade).waitFor()
  assert(await button('Save commands',closed).isDisabled())
  await check('ops-older-commands')
  await open(3,'#workers-cron')
  const jobs = await card('cron-jobs')
  await jobs.getByText(upgrade).waitFor()
  assert(await button('Add cron job',jobs).isDisabled())
  // Templates keep working there. Only an own command waits for the upgrade.
  await button('New group',await card('worker-groups')).click()
  await dialog().getByText(upgrade).waitFor()
  assert(await dialog().locator('option[value=own]').isDisabled())
  await sizes('ops-older-workers',async () => {})
  await button('Cancel',dialog()).click()
  // Two steps away, only the first command is named.
  await p.unroute(settings)
  await inventory(30)
  for (const [hash,name] of [['#domains','names-and-certificates'],['#deployments','commands'],['#workers-cron','cron-jobs']]) {
    await open(3,hash)
    const scope = await card(name)
    await scope.getByText(/upgrade --to=31 on the server first/).waitFor()
    assert.equal(await scope.getByText(upgrade).count(),0)
  }
  await button('New group',await card('worker-groups')).click()
  await dialog().getByText(/upgrade --to=31 on the server first/).waitFor()
  await sizes('ops-two-steps',async () => {})
  await button('Cancel',dialog()).click()
  await p.unroute(settings)
  assert.equal(report.writes.length,writes)
}
