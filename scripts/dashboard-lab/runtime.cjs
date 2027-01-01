// SPDX-License-Identifier: AGPL-3.0-only
// Runtime settings, the port and health path of a new version, and what a
// rollback or promotion says about them.
const assert = require('node:assert/strict')

module.exports = async function runtimeSettings({p,base,site,report,check,sizes,dialog,asks}) {
  const page = i => site.slice(0,-2)+String(i).padStart(2,'0')
  const button = (name,scope=p) => scope.getByRole('button',{name,exact:true})
  const squash = s => s.replace(/\s+/g,' ').trim()
  const sent = verb => report.writes.filter(path => path.endsWith('/'+verb)).length
  const panel = p.locator('.runtimeForm')
  const field = name => panel.getByLabel(name,{exact:true})
  // A Docker site has a second one, for its start command.
  const edit = button('Edit',panel.locator('.between').first())
  const open = async (i,hash='#settings') => {
    await p.goto('about:blank')
    await p.goto(base+page(i)+hash)
    if (hash === '#settings') await panel.locator('dl').first().waitFor()
  }
  const facts = async () => squash(await panel.locator('dl').first().innerText())
  const lose = path => p.evaluate(path => {
    const send = window.fetch
    window.fetch = async (...args) => {
      if (!String(args[0]).endsWith(path)) return send(...args)
      window.fetch = send
      await send(...args)
      throw new TypeError('Simulated loss')
    }
  },path)
  const alert = text => panel.getByRole('alert').filter({hasText:text}).waitFor({timeout:12000})

  await open(1)
  assert.match(await facts(),/HTTP port .*8080 Health path .*\/health Memory limit .*512 MiB Grace period .*10 s/)
  await edit.click()
  await sizes('runtime-form',async () => {})
  assert(await button('Save and restart',panel).isDisabled())
  await field('HTTP port').fill('10080')
  await alert('Ports 10000 to 19999 are reserved.')
  await field('HTTP port').fill('3000')
  // A new port cannot wait for a later restart.
  assert(await button('Save for later',panel).isDisabled())
  await panel.getByText('A new port or health path needs a restart.').waitFor()
  await field('Health path').fill('/a?b')
  await button('Save and restart',panel).click()
  await alert('Check the health path.')
  await field('Health path').fill('/missing')
  await button('Save and restart',panel).click()
  await alert('The application did not answer HTTP 200 on port 3000 at /missing. The site is unchanged.')
  await check('runtime-no-answer')
  await field('Health path').fill('/up')
  await field('Memory limit').fill('65536')
  await button('Save and restart',panel).click()
  await alert('65536 MiB more while both containers run. 900 MiB are free.')
  await check('runtime-capacity')
  // One click is one request, also when its answer is lost.
  await field('Memory limit').fill('640')
  const keys = []
  const watch = r => { if (r.method()==='POST' && r.url().endsWith('/runtime')) keys.push(r.headers()['idempotency-key']) }
  p.on('request',watch)
  await lose('/runtime')
  await button('Save and restart',panel).click({trial:true})
  await button('Save and restart',panel).evaluate(b => { b.click(); b.click() })
  await alert('may have accepted')
  assert.equal(keys.length,1)
  await sizes('runtime-review',async () => {})
  await button('Save and restart',panel).click()
  await panel.getByRole('status').filter({hasText:'Runtime settings applied.'}).waitFor({timeout:12000})
  p.off('request',watch)
  assert.equal(keys.length,2)
  assert.equal(keys[0],keys[1])
  assert.match(await facts(),/HTTP port .*3000 Health path .*\/up Memory limit .*640 MiB/)
  await check('runtime-done')
  // Saved for later, then taken back.
  await edit.click()
  await field('Grace period').fill('30')
  await button('Save for later',panel).click()
  await panel.getByRole('status').filter({hasText:'applies at the next restart'}).waitFor({timeout:12000})
  assert.match(await facts(),/Grace period .*10 s 30 s · Saved · applies at the next restart/)
  await edit.click()
  await field('Grace period').fill('10')
  await panel.getByText('The saved change to 30 s will be cancelled.').waitFor()
  await check('runtime-cancel-saved')
  await p.route('**/runtime/preview',r => r.fulfill({status:409,json:{code:'candidate_pending'}}),{times:1})
  await button('Save for later',panel).click()
  await alert('A private release is waiting.')

  // A stopped site can save limits, but not restart.
  await open(5)
  await edit.click()
  await field('Memory limit').fill('300')
  await button('Save and restart',panel).click()
  await alert(/stopped/i)
  // A proxy has its service. Static files have a start page instead.
  await p.goto('about:blank')
  await p.goto(base+page(4)+'#settings')
  const service = p.locator('.config').filter({has:p.getByRole('heading',{name:'Runtime settings',exact:true})})
  await service.getByRole('button',{name:'Use the new address',exact:true}).waitFor()
  assert.match(squash(await service.locator('dl').first().innerText()),/Upstream URL https:\/\/origin\.example\.com.*Pinned address 93\.184\.216\.34:443.*Health path \/health/)
  await check('runtime-proxy')
  await open(2)
  assert.equal(await facts(),'Index file index.html SPA fallback On Page for missing addresses None')
  assert(await edit.isEnabled())
  await check('runtime-static')
  await open(3)
  assert.match(await facts(),/keelstead inventory upgrade --to=31/)
  assert(await edit.isDisabled())
  await check('runtime-upgrade')

  // Deploy update: a new version may answer elsewhere.
  const image = p.getByLabel('Release image',{exact:true})
  const form = async i => {
    await open(i,'')
    await button('Deploy').first().click()
    await p.getByText('Approved repository registry.example.com/team/app').waitFor()
    await p.getByText('Advanced settings').click()
  }
  const bodies = []
  const body = r => { if (r.method()==='POST' && r.url().endsWith('/update/preview')) bodies.push(r.postDataJSON()) }
  p.on('request',body)
  await form(0)
  assert.equal(await p.getByLabel('HTTP port',{exact:true}).inputValue(),'8080')
  await image.fill('registry.example.com/team/app@sha256:'+'a'.repeat(64))
  await p.getByLabel('HTTP port',{exact:true}).fill('0')
  const updates = sent('update')
  await p.getByRole('alert').filter({hasText:'Enter a whole number'}).first().waitFor()
  assert(await button('Deploy update').isDisabled())
  assert.equal(sent('update'),updates)
  await p.getByLabel('HTTP port',{exact:true}).fill('3000')
  await p.getByLabel('Health path',{exact:true}).fill('/up')
  await p.getByText('Review · Port 3000 · Health path /up').waitFor()
  await sizes('update-serving',async () => {})
  await button('Deploy update').click()
  await p.locator('.reviewResult').filter({hasText:'is online'}).waitFor({timeout:12000})
  assert.deepEqual([bodies.at(-1).port,bodies.at(-1).healthPath],[3000,'/up'])
  await open(0)
  assert.match(await facts(),/HTTP port .*3000 Health path .*\/up/)
  // Back to the first values, for the other checks of this site.
  await form(0)
  await image.fill('registry.example.com/team/app@sha256:'+'a'.repeat(64))
  await p.getByLabel('HTTP port',{exact:true}).fill('8080')
  await p.getByLabel('Health path',{exact:true}).fill('/health')
  await button('Deploy update').click()
  await p.locator('.reviewResult').filter({hasText:'is online'}).waitFor({timeout:12000})
  p.off('request',body)

  // A staging copy has the same form and its own request.
  await open(6)
  await edit.click()
  await field('Memory limit').fill('320')
  await button('Save for later',panel).click()
  await panel.getByRole('status').filter({hasText:'applies at the next restart'}).waitFor({timeout:12000})
  assert.equal(sent('stage-runtime'),1)

  // A private start: the refused image opens its missing step, and the port
  // and health path are part of the review.
  await open(1,'#deployments')
  await button('Deploy privately').click()
  await dialog().getByLabel('Image digest').fill('sha256:'+'a'.repeat(64))
  await p.route('**/launch/preview',r => r.fulfill({status:409,json:{code:'image_private',registry:'registry.example.com'}}),{times:1})
  await button('Review',dialog()).click()
  await dialog().getByText('This image is private. Add a credential for registry.example.com.').waitFor()
  await check('launch-image-private')
  await dialog().getByText('Advanced settings').click()
  await dialog().getByLabel('HTTP port',{exact:true}).fill('4000')
  await dialog().getByText('Review · Port 4000 · Health path /up').waitFor()
  await button('Review',dialog()).click()
  await dialog().getByText('3000 → 4000').waitFor()
  assert.match(squash(await dialog().innerText()),/Health path \/up/)
  await sizes('launch-serving',async () => {})
  await button('Cancel',dialog()).click()
  await dialog().waitFor({state:'detached'})

  // Rollback: the port and health path come back with the version. Its limits
  // do not, and the review names both. Promotion takes them from staging.
  await open(0,'#deployments')
  await button('Roll back').first().click()
  await button('Confirm rollback',dialog()).waitFor()
  const facts7 = squash(await dialog().innerText())
  for (const fact of [/Port 8080 → 3000/,/Health path \/health → \/up/,/This version ran with 384 MiB\. It will start with 512 MiB\./,
    /This version ran with 15 s\. It will start with 10 s\./,/Saved memory limit 256 MiB → 512 MiB/]) assert.match(facts7,fact)
  await sizes('rollback-serving',async () => {})
  await button('Cancel',dialog()).click()
  await dialog().waitFor({state:'detached'})
  await button('Details').nth(1).click()
  await dialog().getByText('Ran with memory').waitFor()
  assert.match(squash(await dialog().innerText()),/HTTP port 3000 Health path \/up Ran with memory 384 MiB Ran with grace period 15 s/)
  await sizes('release-serving',async () => {})
  await button('Done',dialog()).click()
  await open(0,'#staging')
  await button('Run checks').click()
  await button('Review promotion',dialog()).click()
  await dialog().getByText('8080 → 3000').waitFor()
  await dialog().getByText('/health → /up').waitFor()
  await sizes('promotion-serving',async () => {})
  await button('Cancel',dialog()).click()
  await dialog().waitFor({state:'detached'})
}
