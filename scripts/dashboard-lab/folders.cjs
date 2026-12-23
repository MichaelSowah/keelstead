// SPDX-License-Identifier: AGPL-3.0-only
// Root folders: Domain settings, reviews and their warnings.
const assert = require('node:assert/strict')

module.exports = async function folders({p,base,report,check,sizes,confirmation,dialog,signIn}) {
  const page = i => '/environments/11111111-1111-4111-8111-' + String(i).padStart(12,'0')
  const card = p.locator('.domainSettings')
  const root = p.locator('#siteRoot')
  const button = name => dialog().getByRole('button',{name,exact:true})
  const save = card.getByRole('button',{name:'Save changes',exact:true})
  const squash = s => s.replace(/\s+/g,' ').trim()
  const open = async i => {
    await p.goto('about:blank')
    await p.goto(base+page(i)+'#settings')
    await card.waitFor()
    // Settings arrive after the page itself.
    await p.waitForTimeout(250)
  }
  const text = async () => squash(await card.innerText())
  const facts = async () => squash(await dialog().locator('dl').first().innerText())
  const closed = () => dialog().waitFor({state:'detached'})
  const finish = async (name,domain) => {
    await dialog().getByLabel('Type '+domain+' to confirm').fill(domain)
    await button(name).click()
    await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
  }

  // Every locked state explains itself and offers the next step.
  await open(3)
  assert.match(await text(),/Application directory.*Upgrade the saved data on the server to choose a folder\. keelstead inventory upgrade --to=28/)
  assert.equal(await root.getAttribute('readonly'),'')
  assert(await save.isDisabled())
  await check('folder-schema-27')
  await open(1)
  assert.match(await text(),/Starts in \/app .*Folders are changed on a staging copy, then promoted/)
  assert.equal(await root.getAttribute('placeholder'),'Set by the image')
  // The folder icon sits above the input, not behind it.
  assert(await card.locator('.releaseField svg').evaluate(el=>getComputedStyle(el).zIndex==='1'))
  assert.equal(await p.locator('#sitePort').getAttribute('readonly'),'')
  await card.getByRole('button',{name:'Create a staging copy',exact:true}).click()
  assert.match(p.url(),/#staging$/)
  await open(2)
  assert.match(await text(),/Public directory/)
  assert.equal(await root.getAttribute('placeholder'),'Whole bundle')
  await open(10)
  assert.match(await text(),/Show live destination.*Files directory.*Every request goes to the application.*Upload files on the server first.*keelstead site deploy site-10\.example\.test --upstream=URL --files=DIR --private --expected-revision=26/)
  await sizes('folder-proxy-no-files',async()=>{})
  await open(26)
  assert.match(await text(),/Choose the folder with the first deployment/)
  await open(0)
  await card.getByRole('button',{name:'Change on staging',exact:true}).click()
  await p.waitForURL('**'+page(6)+'#settings')
  await p.getByText('Test the private candidate, or discard it in Deployments, before choosing another folder.').waitFor()
  await check('folder-candidate-waiting')

  // Typing: explained errors, Escape, Cancel and no request before Save.
  await open(13)
  const before = report.writes.length
  assert.equal(await root.getAttribute('readonly'),null)
  for (const [value,message] of [['/web','Leave out the leading slash.'],['web app','Remove the spaces.'],['web/','Leave out the slash at the end.'],
    ['../web','Choose a folder inside the release.'],['.git','Use a folder inside the release, such as public or dist/en.']]) {
    await root.fill(value)
    await card.getByText(message).waitFor()
    assert.equal(await root.getAttribute('aria-invalid'),'true')
    assert(await save.isDisabled(),value)
    await root.press('Enter')
  }
  await sizes('folder-invalid',async()=>{})
  await root.press('Escape')
  assert.equal(await root.inputValue(),'')
  await root.fill('web')
  assert.match(await text(),/Starts in \/app\/web/)
  // The overview keeps showing the live release until the change is active.
  await p.getByRole('tab',{name:'Overview'}).or(p.getByRole('link',{name:'Overview',exact:true})).first().click()
  await p.locator('.overview').waitFor()
  await p.locator('.overview .siteDestination').first().waitFor()
  assert.deepEqual((await p.locator('.overview .siteDestination').allInnerTexts()).map(squash),['Starts in /app'])
  await p.goBack()
  await card.waitFor()
  assert.equal(await root.inputValue(),'web')
  await card.getByRole('button',{name:'Cancel',exact:true}).click()
  assert.equal(await root.inputValue(),'')
  assert.equal(report.writes.length,before)
  assert.equal(await dialog().count(),0)

  // A refusal keeps the page and the typed folder.
  for (const [value,message] of [['missing','This release has no folder with that name.'],['private','The application cannot open that folder.']]) {
    await root.fill(value)
    await root.press('Enter')
    await dialog().getByText(message).waitFor()
    await check('folder-refused-'+value)
    await p.keyboard.press('Escape')
    await closed()
    assert.equal(await root.inputValue(),value)
  }
  for (const [code,message] of [['folder_upgrade',/inventory upgrade --to=28/],['folder_same',/already uses this folder/],['folder_setting',/Remove SERVER_ROOT/],
    ['folder_unsupported',/does not support choosing a folder/],['folder_link',/is a link/],['folder_health',/health path/],['folder_index',/index\.html/],
    ['site_stopped',/Start it before continuing/],['stage_candidate_pending',/private candidate/],['dispatch_paused',/paused/]]) {
    await p.route('**/stage-root/preview',r=>r.fulfill({status:409,json:{code}}),{times:1})
    await save.click()
    await dialog().getByText(message).waitFor()
    await button('Cancel').click()
    await closed()
  }
  await root.fill('web')
  await save.click()
  await dialog().getByText('Prepare the active staged release again with another folder.').waitFor()
  assert.match(await facts(),/Environment Staging · r23 .*Folder Set by the image → web/)
  assert.equal(await dialog().getByLabel('Operator password').count(),0)
  assert.equal(await dialog().locator('.folderNote').count(),0)
  assert(await button('Staging · Change folder').isDisabled())
  await confirmation('folder-review','Staging · Change folder',false)
  // The plan changed in between.
  await p.route('**/stage-root',r=>r.fulfill({status:409,json:{code:'stale_plan'}}),{times:1})
  await dialog().getByLabel('Type site-13.example.test to confirm').fill('site-13.example.test')
  await button('Staging · Change folder').click()
  await dialog().getByText(/changed\. Close this window and review it again/).waitFor()
  await button('Cancel').click()
  await closed()
  // The reply is lost after acceptance. The retry repeats the same request.
  const sent = []
  const record = r => { if (r.method()==='POST' && r.url().endsWith('/stage-root')) sent.push([r.headers()['idempotency-key'],r.postData()]) }
  p.on('request',record)
  await save.click()
  await dialog().getByLabel('Type site-13.example.test to confirm').fill('site-13.example.test')
  await p.evaluate(()=>{
    const send = window.fetch
    window.fetch = async (...args) => {
      const response = await send(...args)
      if (!String(args[0]).endsWith('/stage-root')) return response
      window.fetch = send
      throw new TypeError('Simulated disconnect after acceptance')
    }
  })
  await button('Staging · Change folder').click()
  await dialog().getByText(/may have been accepted/).waitFor()
  await button('Retry same request').click()
  await dialog().getByText(/Succeeded/).first().waitFor({timeout:12000})
  await dialog().getByText(/The private candidate is ready/).waitFor()
  p.off('request',record)
  assert.equal(sent.length,2)
  assert.deepEqual(sent[0],sent[1])
  assert.equal(JSON.parse(sent[0][1]).folder,'web')
  assert.equal(new URL(p.url()).pathname,page(13))
  await check('folder-result')
  await button('Done').click()
  await closed()
  // Same page: the active folder, the candidate and its test.
  assert.equal(await root.inputValue(),'')
  assert.equal(await root.getAttribute('readonly'),'')
  await p.getByText('Candidate saved',{exact:true}).waitFor()
  await p.getByText(/22222222-2222-4222-8222-000000000014 · settings r3 · 256 MiB · web/).waitFor()
  await sizes('folder-candidate',async()=>{})
  await p.getByRole('button',{name:'Test in staging',exact:true}).click()
  await button('Review').click()
  await dialog().getByText('Set by the image → web').waitFor()
  await button('Cancel').click()
  await closed()

  // Clearing the field asks for the default, and says so.
  await open(14)
  assert.match(await text(),/Serves files from dist, inside the uploaded bundle/)
  await root.fill('')
  assert.match(await text(),/Serves files from the whole bundle/)
  let body
  p.once('request',r=>{ body=r.postData() })
  await save.click()
  await dialog().getByText('dist → Whole bundle').waitFor()
  assert.deepEqual(JSON.parse(body),{folder:null})
  await button('Cancel').click()
  await closed()

  // Proxy files skip the application's sign-in. Dark theme and phone too.
  await open(16)
  assert.match(await text(),/Serves files from assets, inside the uploaded bundle first · 12 files · 47\.1 KiB/)
  await root.fill('downloads')
  await save.click()
  const note = dialog().locator('.folderNote')
  await note.getByText('12 files · 47.1 KiB skip the application’s sign-in',{exact:true}).waitFor()
  await note.getByText(/download them without signing in/).waitFor()
  assert.match(await facts(),/Folder assets → downloads Files served first 12 files · 47\.1 KiB/)
  await p.evaluate(()=>document.documentElement.classList.add('night'))
  await sizes('folder-files-dark',async()=>{})
  await p.evaluate(()=>document.documentElement.classList.remove('night'))
  // The warning comes before the confirmation field.
  assert(await dialog().evaluate(el=>!!(el.querySelector('.folderNote').compareDocumentPosition(el.querySelector('input')) & Node.DOCUMENT_POSITION_FOLLOWING)))
  await confirmation('folder-files-review','Staging · Change folder',false)
  await button('Cancel').click()
  await closed()

  // Promotion names the files that production stops serving.
  await p.goto(base+page(22)+'#staging')
  const stage = p.locator('.stack .card').first()
  await stage.getByText('Files directory after promotion').waitFor()
  await stage.getByText('Whole bundle · No files',{exact:true}).waitFor()
  await stage.getByRole('button',{name:'Run checks'}).click()
  await dialog().getByRole('combobox',{name:'Approved origin'}).click()
  await p.getByRole('option').first().click()
  await button('Run checks').click()
  const removed = 'This removes 12 files · 47.1 KiB from production'
  await dialog().getByText(removed,{exact:true}).waitFor()
  await button('Review promotion').click()
  await dialog().getByLabel('Type site-22.example.test to confirm').waitFor()
  await dialog().getByText(removed,{exact:true}).waitFor()
  await dialog().getByText(/The application answers those addresses instead/).waitFor()
  assert.match(await facts(),/Folder assets → Whole bundle Files served first 12 files · 47\.1 KiB → None/)
  await sizes('folder-files-removed',async()=>{})
  await button('Cancel').click()
  await closed()

  // Rollback says the same.
  await p.goto(base+page(22))
  await p.getByRole('button',{name:'Roll back',exact:true}).first().click()
  await dialog().getByText(removed,{exact:true}).waitFor()
  assert.match(await facts(),/Folder assets → Whole bundle/)
  await check('folder-rollback')
  await button('Cancel').click()
  await closed()

  // Launch: the folder starts from the active one and is sent only when changed.
  const launch = async (i,label) => {
    await p.goto(base+page(i)+'#deployments')
    await p.getByRole('button',{name:label,exact:true}).first().click()
    await dialog().getByLabel('Image digest').fill('sha256:'+'a'.repeat(64))
    return dialog().getByLabel('Folder',{exact:true})
  }
  const posted = async () => {
    const seen = p.waitForRequest(r=>r.method()==='POST' && r.url().endsWith('/preview'))
    await button('Review').click()
    return JSON.parse((await seen).postData())
  }
  let field = await launch(26,'Deploy privately')
  assert.equal(await field.getAttribute('placeholder'),'Set by the image')
  await field.fill('/web')
  await dialog().getByText('Leave out the leading slash.').waitFor()
  assert(await button('Review').isDisabled())
  await field.fill('web')
  await check('folder-first-launch')
  assert.deepEqual(await posted(),{digest:'sha256:'+'a'.repeat(64),folder:'web'})
  await dialog().getByText('Set by the image → web').waitFor()
  await button('Cancel').click()
  await closed()
  field = await launch(1,'Deploy privately')
  await dialog().getByText('Production keeps this folder. Change it on staging, then promote it.').waitFor()
  assert.equal(await field.getAttribute('readonly'),'')
  assert.deepEqual(await posted(),{digest:'sha256:'+'a'.repeat(64)})
  await button('Cancel').click()
  await closed()

  // Runtime points here instead of offering a second control.
  await open(0)
  assert.match(squash(await p.locator('#runtime dl').first().innerText()),/Document root public · Change it in Domain settings/)
  await p.goto(base+page(2))
  await p.getByText('Serves files from the whole bundle').waitFor()

  // A session that ends during the review signs out without a write.
  await open(16)
  await root.fill('downloads')
  await p.route('**/stage-root/preview',r=>r.fulfill({status:401,json:{code:'session'}}),{times:1})
  await save.click()
  await p.locator('.sessionGate button,#auth-password').first().waitFor()
  assert.equal(await card.count(),0)
  await signIn()
  await p.goto(base+page(0))
  await p.locator('.overview').waitFor()
}
