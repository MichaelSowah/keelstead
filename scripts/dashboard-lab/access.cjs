// SPDX-License-Identifier: AGPL-3.0-only
// Two-factor login, registry credentials and private images. The codes come
// from the key on the screen, as an authenticator would make them.
const assert = require('node:assert/strict')
const session = require('./session.cjs')
const { createHmac, randomBytes } = require('node:crypto')

module.exports = async function access({p,base,site,report,check,sizes,dialog}) {
  const words = 'fixture long password'
  const button = (name,scope=p) => scope.getByRole('button',{name,exact:true})
  const squash = s => s.replace(/\s+/g,' ').trim()
  const alert = text => dialog().getByRole('alert').filter({hasText:text}).waitFor({timeout:12000})
  const rows = async () => (await p.locator('.taskTable tbody tr').allInnerTexts()).map(squash)
  const sent = verb => report.writes.filter(path => path.endsWith('/'+verb)).length
  const secrets = [], urls = []
  const note = r => urls.push(r.url())
  p.on('request',note)
  // Nothing typed here may stay in the page, its fields, storage or a URL.
  const clean = async where => {
    const kept = await p.evaluate(() => [location.href,document.title,document.documentElement.outerHTML,JSON.stringify(history.state),
      JSON.stringify({...localStorage}),JSON.stringify({...sessionStorage}),...[...document.querySelectorAll('input,textarea')].map(e => e.value)].join('\n'))
    for (const [n,secret] of secrets.entries()) assert(!kept.includes(secret) && !urls.some(u => u.includes(secret)),where+' keeps secret '+n)
  }

  let key = '', last = 0
  const now = () => Math.floor(Date.now()/30000)
  const codeAt = step => {
    let bits = ''
    for (const c of key) bits += 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5,'0')
    const count = Buffer.alloc(8)
    count.writeBigUInt64BE(BigInt(step))
    const sum = createHmac('sha1',Buffer.from(bits.match(/.{8}/g).map(b => parseInt(b,2)))).update(count).digest()
    return String((sum.readUInt32BE(sum[19]&15)&0x7fffffff)%1e6).padStart(6,'0')
  }
  // Each code works once, and the server takes one step early or late.
  const code = async () => {
    while (now()+1 <= last) await p.waitForTimeout(500)
    last = Math.max(last+1,now())
    return codeAt(last)
  }
  const wrong = () => {
    const near = [-2,-1,0,1,2].map(n => codeAt(now()+n))
    return ['000000','111111','222222','333333','444444','555555'].find(x => !near.includes(x))
  }
  const fill = async values => { for (const [label,value] of Object.entries(values)) await dialog().getByLabel(label).fill(value) }
  const operator = async (value) => fill({'Operator password':words,'Authentication code':value ?? await code()})
  const token = () => { secrets.push('lab-'+randomBytes(12).toString('hex')); return secrets.at(-1) }
  const closed = () => dialog().waitFor({state:'detached'})
  const done = async text => {
    await dialog().getByRole('status').filter({hasText:text}).waitFor({timeout:15000})
    await clean(text)
    await button('Done',dialog()).click()
    await closed()
  }
  // The server takes the request, but its answer never arrives.
  const lose = path => p.evaluate(path => {
    const send = window.fetch
    window.fetch = async (...args) => {
      if (!String(args[0]).endsWith(path)) return send(...args)
      window.fetch = send
      await send(...args)
      throw new TypeError('Simulated loss')
    }
  },path)
  const refuse = (url,status,json) => p.route('**/api/v1/'+url,r => r.request().method()==='POST' ? r.fulfill({status,json}) : r.fallback(),{times:1})
  const settings = async () => {
    await p.goto(base+'/server')
    await p.locator('aside').getByRole('button',{name:'Settings',exact:true}).click()
    await p.getByRole('tab',{name:'Integrations',exact:true}).click()
    await p.getByRole('heading',{name:'Registry credentials'}).waitFor()
  }

  // Without two-factor login each form warns, and asks for the password alone.
  await settings()
  for (const name of ['Add GitHub token','Add secret','Add credential']) {
    await button(name).click()
    if (name !== 'Add credential') await dialog().getByText('Two-factor login is off.',{exact:false}).waitFor()
    else await sizes('token-warning',() => dialog().getByText('to download your private images.',{exact:false}).waitFor())
    await dialog().getByLabel('Operator password').waitFor()
    assert.equal(await dialog().getByLabel('Authentication code').count(),0)
    await dialog().getByRole('button',{name:'Close'}).click()
    await closed()
  }

  // Turning it on: the password first, then the key once.
  await button('Account').click()
  await button('Account settings').click()
  await button('Turn on').click()
  await dialog().getByText('Confirm your password, then connect an authenticator app.').waitFor()
  await fill({'Operator password':'not the fixture'})
  await button('Continue',dialog()).click()
  await alert('The password or code is not correct.')
  assert.equal(await dialog().getByLabel('Operator password').inputValue(),'')
  await sizes('two-factor-password',async () => {})
  // The server waits a second after a wrong password, and says so.
  await fill({'Operator password':words})
  await session.rest()
  await refuse('two-factor/enroll',409,{code:'upgrade_required',command:'keelstead inventory upgrade --to=31'})
  await fill({'Operator password':words})
  await button('Continue',dialog()).click()
  await dialog().getByText('keelstead inventory upgrade --to=31').waitFor()
  await dialog().getByRole('button',{name:'Close'}).click()
  await closed()
  const enroll = async () => {
    await button('Turn on').click()
    await fill({'Operator password':words})
    await button('Continue',dialog()).dblclick()
    await dialog().getByRole('heading',{name:'Connect your authenticator'}).waitFor()
    key = (await dialog().locator('.command code').innerText()).trim()
    assert.match(key,/^[A-Z2-7]{32}$/)
    secrets.push(key)
  }
  let asked = sent('enroll')
  await enroll()
  assert.equal(sent('enroll'),asked+1)
  assert.equal(await dialog().getByRole('img',{name:'Authenticator QR code'}).count(),1)
  await dialog().getByText(/^Server time: \d\d:\d\d:\d\d UTC\. If your phone shows another time/).waitFor()
  await sizes('two-factor-key',async () => {})
  // Closing the window forgets the key. The next one is another.
  await button('Cancel',dialog()).click()
  await closed()
  await clean('a closed key')
  const before = key
  await enroll()
  assert.notEqual(key,before)
  await fill({'Authentication code':'12 34'})
  await button('Turn on',dialog()).click()
  await alert('Enter the six digits from your authenticator.')
  await fill({'Authentication code':wrong()})
  await button('Turn on',dialog()).click()
  await alert('The code is not correct.')
  await check('two-factor-wrong',false)
  await refuse('two-factor/confirm',409,{code:'clock_wrong',serverTime:'2026-12-27T08:09:10Z'})
  await fill({'Authentication code':wrong()})
  await button('Turn on',dialog()).click()
  await alert(/Server time: 08:09:1\d UTC/)
  // The server turned it on, but its answer was lost. The page asks.
  await lose('/two-factor/confirm')
  await fill({'Authentication code':await code()})
  await button('Turn on',dialog()).click()
  await done('Two-factor login is on. Other sessions were signed out.')
  assert.match(squash(await p.locator('main').innerText()),/Two-factor login On Turn off/)
  await check('two-factor-on')

  // Signing in asks for the password, then for the code on its own screen.
  // A used code is not a wrong password.
  const digit = n => p.getByRole('group',{name:'Authentication code'}).locator('input').nth(n)
  const signOut = async () => {
    await button('Account').click()
    await button('Sign out').click()
    if (await p.locator('.sessionGate button').count()) await p.locator('.sessionGate button').click()
    await p.locator('#auth-password').waitFor()
  }
  const signIn = async (password,value) => {
    if (password) {
      await session.email(p)
      await session.rest()
      await p.locator('#auth-password').fill(password)
      await button('Sign in').click()
    }
    // The last digit signs in, as soon as the wait of the step before is over.
    await digit(0).waitFor()
    await session.rest()
    await digit(0).focus()
    await p.keyboard.type(value)
  }
  const gate = text => p.locator('.authError').filter({hasText:text}).waitFor()
  await signOut()
  assert.equal(await digit(0).count(),0)
  await session.email(p)
  await p.locator('#auth-password').fill(words)
  // A digit that comes in the same moment as the screen stays, and the next one follows it.
  await p.evaluate(() => new MutationObserver((_,seen) => {
    const first = document.querySelector('[role=group][aria-label="Authentication code"] input')
    if (!first) return
    seen.disconnect()
    first.focus()
    document.execCommand('insertText',false,'1')
  }).observe(document.body,{childList:true,subtree:true}))
  await button('Sign in').click()
  await digit(0).waitFor()
  await p.waitForTimeout(200)
  assert.equal(await p.locator('#auth-password').count(),0)
  await p.keyboard.type('2')
  assert.deepEqual([await digit(0).inputValue(),await digit(1).inputValue()],['1','2'])
  await p.keyboard.press('Backspace')
  await p.keyboard.press('Backspace')
  await digit(0).focus()
  await p.keyboard.press('Backspace')
  assert.equal(await digit(0).inputValue()+await digit(1).inputValue(),'')
  await sizes('login-code',async () => {})
  await session.rest()
  await button('Sign in').click()
  await gate('Enter six digits.')
  await button('Lost your phone?').click()
  await p.getByText('keelstead operator two-factor --remove').waitFor()
  await check('login-lost-phone')
  // A page that is loaded again kept no password.
  await p.reload()
  await p.locator('#auth-password').waitFor()
  await signIn(words,codeAt(last))
  await gate('This code was already used. Wait for the next one:')
  await check('login-used-code')
  // Back asks for the password again and keeps nothing.
  await button('Back').click()
  assert.equal(await p.locator('#auth-password').inputValue(),'')
  assert.equal(await p.locator('.authError').filter({hasText:'already used'}).count(),0)
  await signIn(words,wrong())
  await gate('The password or code is not correct. Enter a new code, or go back and check your password.')
  assert.equal(await digit(0).inputValue(),'')
  // The next code is complete before the wait ends. It is sent by itself.
  await digit(0).focus()
  last = Math.max(last+1,now())
  await p.keyboard.type(codeAt(last))
  assert.equal(await button('Sign in').isDisabled(),true)
  await p.locator('.workSpace').waitFor({timeout:40000})
  await clean('signing in')
  // Someone knew the password, and says so until it is dismissed.
  await p.getByText('Someone entered your password with a wrong code.').waitFor()
  await check('two-factor-warning')
  await button('Dismiss warning').click()
  await p.getByText('Someone entered your password with a wrong code.').waitFor({state:'detached'})

  // A credential. What the server refuses in review costs no code.
  await settings()
  await p.getByText('No credentials. Public images need none.').waitFor()
  const add = async values => {
    await button('Add credential').click()
    await fill({'Registry':'registry.example.com','Owner or path (optional)':'team','User name':'robot',...values})
  }
  await add({'Registry':'https://ghcr.io','Token':token()})
  await operator(wrong())
  await button('Check and save',dialog()).click()
  await alert('Enter the registry host without https:// or a path.')
  await sizes('credential-add',async () => {})
  const attempt = async (value,text) => {
    await fill({'Registry':'registry.example.com','Token':token()})
    await operator(value)
    await button('Check and save',dialog()).click()
    await alert(text)
    await clean(String(text))
  }
  await refuse('server/credential-add/preview',409,{code:'credential_exists'})
  await attempt(wrong(),/already/)
  await refuse('server/credential-add/preview',400,{code:'invalid',field:'token'})
  await attempt(wrong(),'Check the token.')
  await refuse('reauth',429,{code:'code_throttled',retryAfterSeconds:900})
  await attempt(wrong(),/15 minutes/)
  await attempt(codeAt(last),'This code was already used. Wait for the next one:')
  assert.equal(sent('credential-add'),0)
  await button('Cancel',dialog()).click()
  await closed()
  // The registry itself says no: nothing is saved.
  await add({'User name':'refused','Token':token()})
  await operator()
  await button('Check and save',dialog()).click()
  await alert('The registry did not accept this user name and token. Nothing was saved.')
  assert.deepEqual(await rows(),[])
  await check('credential-refused')
  // The answer is lost after the server took it. The same request is repeated.
  const keys = []
  const watch = r => { if (r.method()==='POST' && r.url().endsWith('/credential-add')) keys.push(r.headers()['idempotency-key']) }
  p.on('request',watch)
  await lose('/server/credential-add')
  await fill({'User name':'robot','Token':token()})
  await operator()
  await button('Check and save',dialog()).dblclick()
  await done('Credential saved.')
  p.off('request',watch)
  assert.equal(keys.length,2)
  assert.equal(keys[0],keys[1])
  await p.locator('.taskTable tbody tr').first().waitFor()
  const listed = await rows()
  assert.equal(listed.length,1)
  assert.match(listed[0],/^registry\.example\.com team robot \d{4}-\d\d-\d\d UTC Passed 1 site Replace Remove$/)
  await sizes('registry-credentials',async () => {})
  await button('1 site').click()
  await dialog().getByText('northline.app').waitFor()
  await button('Done',dialog()).click()
  await closed()

  // Turning it off says that saved tokens keep working.
  const turnOff = async () => {
    if (!await button('Turn off two-factor login').count()) await button('Account').click()
    await p.getByRole('button',{name:'Turn off two-factor login'}).click()
    await dialog().getByText('After this change, signing in will only require your password.').waitFor()
  }
  // The details of the site arrive while the menu is open. It stays open.
  let arrive
  const held = new Promise(done => { arrive = done })
  const detail = '**/api/v1'+site
  await p.route(detail,async r => { await held; await r.continue() })
  await p.goto(base+site)
  await button('Account').click()
  await button('Turn off two-factor login').waitFor()
  const came = p.waitForResponse(detail)
  arrive()
  await came
  await p.getByRole('tab',{name:'Files & SSH',exact:true}).waitFor()
  await p.waitForTimeout(300)
  assert.equal(await button('Turn off two-factor login').count(),1)
  await p.unroute(detail)
  await turnOff()
  await dialog().getByText('Your saved tokens keep working.').waitFor()
  await check('two-factor-credentials')
  await dialog().getByRole('button',{name:'Close'}).click()
  await closed()

  // A private image on Deploy update opens each missing step in place.
  const image = p.getByLabel('Release image',{exact:true})
  await p.goto(base+site)
  await button('Deploy').first().click()
  await p.getByText('Approved repository registry.example.com/team/app').waitFor()
  await image.fill('registry.example.com/team/app:private')
  await p.getByText('Private image · credential for registry.example.com/team').waitFor()
  await sizes('update-private',async () => {})
  await image.fill('registry.example.com/team/app:refused')
  await p.getByText('The saved credential for registry.example.com no longer works.').waitFor()
  await button('Replace credential').click()
  assert.equal(await dialog().getByLabel('Registry',{exact:true}).getAttribute('readonly'),'')
  assert.equal(await dialog().getByLabel('User name').inputValue(),'robot')
  await check('credential-replace')
  await fill({'User name':'robot-2','Token':token()})
  await operator()
  await button('Check and save',dialog()).click()
  await done('Credential replaced.')
  assert.equal(await image.inputValue(),'registry.example.com/team/app:refused')

  // Removing asks nothing more than a click, and the image is private again.
  await settings()
  await button('Remove').click()
  await dialog().getByText('These sites keep running.',{exact:false}).waitFor()
  await check('credential-remove')
  await button('Remove',dialog()).click()
  await done('Credential removed.')
  assert.deepEqual(await rows(),[])
  // Add site names the registry, and its button keeps what was typed.
  await p.goto(base+'/environments')
  await button('Add site').click()
  await p.getByRole('group',{name:'Application type'}).getByText('PHP',{exact:true}).click()
  await button('Docker image').click()
  const typed = p.getByPlaceholder('ghcr.io/team/shop:1.0')
  await typed.fill('registry.example.com/team/app:private')
  await p.getByText('This image is private. Add a credential for registry.example.com.').waitFor()
  await sizes('setup-private',async () => {})
  await button('Add credential').click()
  assert.equal(await dialog().getByLabel('Registry',{exact:true}).inputValue(),'registry.example.com')
  await button('Cancel',dialog()).click()
  await closed()
  assert.equal(await typed.inputValue(),'registry.example.com/team/app:private')

  // Access secrets for GitHub and for Composer packages, in the same way.
  const panel = name => p.locator('section.card').filter({has:p.getByRole('heading',{name,exact:true})})
  const listedIn = async name => (await panel(name).locator('tbody tr').allInnerTexts()).map(squash)
  const secret = async values => { await fill({'Token':token(),...values}); await operator(); await button('Check and save',dialog()).click() }
  await settings()
  await panel('GitHub').getByText('No access secrets saved.').waitFor()
  await button('Add GitHub token').click()
  await sizes('access-add',async () => {})
  await refuse('server/access-add/preview',400,{code:'invalid',field:'name'})
  await fill({'Owner':'team','Token':token()})
  await operator(wrong())
  await button('Check and save',dialog()).click()
  await alert('Check the owner.')
  // GitHub itself says no: nothing is saved.
  await secret({'Owner':'refused'})
  await alert('This token could not be verified.')
  await secret({'Owner':'pending'})
  await alert('The organization has not approved this token yet.')
  await lose('/server/access-add')
  await secret({'Owner':'team'})
  await done('Access saved.')
  await panel('GitHub').locator('tbody tr').waitFor()
  assert.match((await listedIn('GitHub'))[0],/^team \d{4}-\d\d-\d\d .*UTC northline\.app Replace Remove$/)
  await button('Add GitHub token').click()
  await secret({'Owner':'Team'})
  await alert('An entry already exists. Replace it instead.')
  await button('Cancel',dialog()).click()
  await closed()
  // A host without a token is only one to download from.
  await button('Add secret').click()
  await dialog().getByRole('textbox',{name:'Host'}).fill('cdn.example.com')
  await dialog().getByText('Only allow downloads from this host').click()
  assert(!await dialog().getByLabel('Token').isVisible())
  await operator()
  await button('Check and save',dialog()).click()
  await done('Access saved.')
  await panel('Composer packages').getByText('Downloads only').waitFor()
  await sizes('access-secrets',async () => {})
  await panel('Composer packages').getByRole('button',{name:'Remove'}).click()
  await dialog().getByText('Remove access to cdn.example.com?').waitFor()
  await operator()
  await button('Remove',dialog()).click()
  await done('Access removed.')
  await panel('Composer packages').getByText('No access secrets saved.').waitFor()

  // The check of a new site asks for what it needs, and the form stays.
  const draft = p.locator('.addSiteDraft')
  await p.goto(base+'/environments')
  await button('Add site').click()
  await p.getByRole('group',{name:'Application type'}).getByText('PHP',{exact:true}).click()
  await button('Repository').click()
  const repository = draft.getByPlaceholder('owner/name')
  await repository.fill('other/secret-shop')
  await button('Check files').click()
  await draft.getByText('GitHub does not show private repositories without a token.').waitFor()
  await button('Add GitHub token',draft).click()
  assert.equal(await dialog().getByLabel('Owner').inputValue(),'other')
  await secret({})
  await done('Access saved.')
  await draft.getByText('GitHub does not show private repositories without a token.').waitFor({state:'detached'})
  assert.equal(await repository.inputValue(),'other/secret-shop')
  await button('Check again',draft).click()
  await draft.getByText('Files checked',{exact:true}).waitFor()
  await repository.fill('team/composer-shop')
  await button('Check files').click()
  await button('Add secret',draft).click()
  assert.equal(await dialog().getByRole('textbox',{name:'Host'}).inputValue(),'repo.example.com')
  await button('Cancel',dialog()).click()
  await closed()

  // Off again, for the rest of this lab. A wrong password first.
  await p.goto(base+'/environments')
  await turnOff()
  await refuse('two-factor/off',403,{code:'reauth_denied'})
  await operator(wrong())
  await button('Turn off',dialog()).click()
  await alert('The password or code is not correct.')
  await sizes('two-factor-off',async () => {})
  await operator()
  await button('Turn off',dialog()).click()
  await done('Two-factor login is off.')
  // The saved secrets keep working, and the password alone changes them.
  await settings()
  for (const owner of ['other','team']) {
    const line = panel('GitHub').locator('tbody tr').filter({hasText:owner})
    if (owner === 'team') {
      await button('Replace',line).click()
      await dialog().getByText('Two-factor login is off.',{exact:false}).waitFor()
      assert.equal(await dialog().getByLabel('Authentication code').count(),0)
      await fill({'Token':token(),'Operator password':words})
      await button('Check and save',dialog()).click()
      await done('Access saved.')
    }
    await button('Remove',line).click()
    assert.equal(await dialog().getByLabel('Authentication code').count(),0)
    if (owner === 'other') await sizes('access-remove-password',async () => {})
    await fill({'Operator password':words})
    await button('Remove',dialog()).click()
    await done('Access removed.')
    await line.waitFor({state:'detached'})
  }
  assert(await button('Add GitHub token').isEnabled())
  p.off('request',note)
}
