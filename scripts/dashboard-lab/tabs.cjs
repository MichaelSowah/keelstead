// SPDX-License-Identifier: AGPL-3.0-only
// The tab row of a site, the switch to staging and links from before v0.4.8.
const assert = require('node:assert/strict')

module.exports = async function tabs({p,base,site,check}) {
  const tab = name => p.getByRole('tab',{name,exact:true})
  const button = name => p.getByRole('button',{name,exact:true})
  const at = i => base + site.slice(0,-1) + i
  const hash = () => new URL(p.url()).hash
  const pressed = name => button(name).getAttribute('aria-pressed')
  const names = () => p.getByRole('tab').evaluateAll(list => list.map(x => x.textContent.trim()))

  // Seven names, then three icons that a screen reader calls by their names.
  await p.goto(base+site)
  await tab('Settings').waitFor()
  assert.deepEqual(await names(),['Overview','Deployments','Domains','Database','Environment','Workers & Cron','Files & SSH','Logs','Backups','Settings'])
  for (const name of ['Logs','Backups','Settings']) {
    const box = await tab(name).locator('[data-slot=label]').boundingBox()
    assert(box.width <= 1,name+' shows its name')
    await tab(name).hover()
    await p.getByRole('tooltip').filter({hasText:name}).waitFor()
    await tab(name).click()
    await p.locator('.sectionLead h2',{hasText:name}).waitFor()
    assert.equal(hash(),'#'+name.toLowerCase())
  }
  // The icons end where the page ends.
  const right = async scope => { const box = await scope.boundingBox(); return box.x+box.width }
  assert(Math.abs(await right(tab('Settings')) - await right(p.locator('.tabStrip'))) < 2)
  // A backup starts on its own page only.
  assert.equal(await button('Back up').count(),0)
  await tab('Backups').click()
  await button('Back up').waitFor()

  // The switch: production, its staging page and the pages of the copy.
  await p.goto(base+site)
  await button('Staging').waitFor()
  assert.deepEqual([await pressed('Production'),await pressed('Staging')],['true','false'])
  await button('Staging').click()
  await p.locator('.compare').waitFor()
  assert.equal(hash(),'#staging')
  assert.deepEqual([await pressed('Production'),await pressed('Staging')],['false','true'])
  await check('tabs-staging')
  await tab('Logs').click()
  await p.waitForURL(at(6)+'#logs')
  await p.getByRole('heading',{level:1,name:'stage.northline.test'}).waitFor()
  assert.deepEqual([await pressed('Production'),await pressed('Staging')],['false','true'])
  await button('Production').click()
  await p.waitForURL(base+site+'#logs')
  await p.getByRole('heading',{level:1,name:'northline.app'}).waitFor()

  // Old links open the page that has it now, at the right place.
  await p.goto('about:blank')
  await p.goto(base+site+'#domains-ssl')
  await p.locator('#names-and-certificates tbody tr').first().waitFor()
  assert.equal(await tab('Domains').getAttribute('aria-selected'),'true')
  await p.goto('about:blank')
  await p.goto(base+site+'#routing')
  await p.locator('.routing').waitFor()
  await p.waitForFunction(() => { const y = document.querySelector('#routing').getBoundingClientRect().top; return y >= 0 && y < innerHeight/2 && scrollY > 0 })
  assert.equal(await tab('Domains').getAttribute('aria-selected'),'true')

  // On a phone the icons stay, and the arrow has every page by its name.
  await p.setViewportSize({width:390,height:844})
  await p.goto(base+site+'#files-ssh')
  await tab('Files & SSH').waitFor()
  const seen = async name => {
    const box = await tab(name).boundingBox()
    return p.evaluate(([x,y,name]) => document.elementFromPoint(x,y)?.closest('[role=tab]')?.textContent.trim() === name,[box.x+box.width/2,box.y+box.height/2,name])
  }
  for (const name of ['Files & SSH','Logs','Backups','Settings']) assert(await seen(name),name+' is covered')
  const every = await names()
  await button('All Site sections').click()
  await p.getByRole('menuitem').first().waitFor()
  assert.deepEqual(await p.getByRole('menuitem').evaluateAll(list => list.map(x => x.textContent.trim())),every)
  await p.getByRole('menuitem',{name:'Settings',exact:true}).click()
  await p.waitForURL(base+site+'#settings')
  await check('tabs-phone')
  await p.setViewportSize({width:1366,height:886})

  // A dot says that the last backup failed or that there is none.
  const detail = '**/api/v1'+site
  const now = await p.evaluate(path => fetch(path).then(r => r.json()),'/api/v1'+site)
  const note = async change => {
    const answer = r => r.fulfill({json:{...now,...change}})
    await p.route(detail,answer)
    await p.goto('about:blank')
    await p.goto(base+site)
    await tab('Backups').locator('.tabDot').waitFor()
    const text = await tab('Backups').getAttribute('aria-description')
    await p.unroute(detail,answer)
    return text
  }
  assert.equal(await note({lastBackupAt:null}),'No backup yet')
  assert.equal(await note({lastBackupAt:new Date().toISOString(),backupFailed:true}),'The last backup failed')
  await check('tabs-backup-failed')
  await p.goto('about:blank')
  await p.goto(base+site)
  await p.locator('.overview').waitFor()
}
