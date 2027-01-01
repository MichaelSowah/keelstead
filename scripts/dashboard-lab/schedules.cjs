// SPDX-License-Identifier: AGPL-3.0-only
// Scheduled backups of a site and of the server: one form, a review by the
// server, the password where backups end or go sooner, and refusals.
const assert = require('node:assert/strict')
const fs = require('node:fs')

module.exports = async function schedules({p,base,site,report,check,sizes,dialog}) {
  const words = 'fixture long password'
  const squash = s => s.replace(/\s+/g,' ').trim()
  const panel = () => p.locator('#schedules')
  const form = () => panel().locator('form')
  const button = (name,scope=panel()) => scope.getByRole('button',{name,exact:true})
  const says = async (text,scope=panel()) => scope.getByText(text).first().waitFor({timeout:15000})
  const sent = verb => report.writes.filter(path => path.endsWith('/'+verb)).length
  const choose = async (label,name) => {
    await form().getByLabel(label,{exact:true}).click()
    await p.getByRole('option',{name,exact:true}).click()
  }
  const password = () => form().getByLabel('Operator password')
  const save = async () => { await button('Save changes').click(); await says('Schedule saved.') }
  const stats = async () => squash(await panel().innerText())

  await p.goto(base+site+'#backups')
  await panel().locator('.panel-toggle').waitFor()
  const openPanel = async () => { if (await panel().locator('.panel-toggle').getAttribute('aria-expanded') !== 'true') await panel().locator('.panel-toggle').click() }
  await openPanel()
  await says('Daily · 03:30 UTC · 03:30 your time · Off-site · Manual · Enabled')
  await says(/Next run .* Last run 2026-12-19 02:15 UTC/)
  await check('schedule-saved')

  // Every field starts with what is saved, and the next run is shown while typing.
  await button('Edit').click()
  assert.equal(await form().getByLabel('Time',{exact:true}).inputValue(),'03:30')
  await says(/^Next run \d{4}-\d\d-\d\d 03:30 UTC · 03:30 your time · in \d/)
  await says(/Last backup .*Free: /)
  await says('Copies there are not deleted. Set an expiry rule at your provider.')
  assert.equal(await password().count(),0)
  await sizes('schedule-form',async()=>{})

  // More often, with nothing deleted: no password.
  await form().getByLabel('Frequency').selectOption('Hourly')
  assert.equal(await form().getByLabel('Time',{exact:true}).count(),0)
  await form().getByLabel('Minute',{exact:true}).fill('75')
  await says('Enter a minute from 0 to 59.')
  assert(await button('Save changes').isDisabled())
  await form().getByLabel('Minute',{exact:true}).fill('5')
  assert.equal(await password().count(),0)
  await save()
  assert.equal(sent('site-schedule'),1)
  await says('Hourly · minute 5 · Off-site · Manual · Enabled')

  // Deleting backups and ending off-site copies need the password. A wrong one keeps the form.
  await button('Edit').click()
  await form().getByLabel('Frequency').selectOption('Weekly')
  assert(await form().getByLabel('Retention').locator('option',{hasText:/^7 days$/}).isDisabled())
  await form().getByLabel('Day').selectOption('Sunday')
  await form().getByLabel('Time',{exact:true}).fill('04:10')
  await form().getByLabel('Retention').selectOption('30')
  await choose('Destination','Only on this server')
  await password().fill('not the password')
  await button('Save changes').click()
  await form().getByRole('alert').filter({hasText:/password/i}).waitFor({timeout:12000})
  assert.equal(await form().getByLabel('Time',{exact:true}).inputValue(),'04:10')
  await check('schedule-wrong-password')
  await require('./session.cjs').rest() // A wrong password makes the next one wait.
  await password().fill(words)
  await save()
  await says('Weekly · Sunday 04:10 UTC · 04:10 your time · Only on this server · 30 days · Enabled')
  assert(!(await p.content()).includes(words))

  // The server checks the space again. Its refusal stays beside the form.
  await button('Edit').click()
  await form().getByLabel('Retention').selectOption('90')
  for (const [code,text] of [['backup_list_full',/Too many backups on the server for this schedule/],['insufficient_storage',/Too little space on the server/]]) {
    fs.writeFileSync('/tmp/refuse-site-schedule',code)
    await button('Save changes').click()
    await form().getByRole('alert').filter({hasText:text}).waitFor({timeout:12000})
  }
  await button('Cancel').click()

  // A schedule can be turned off and kept, then removed. Both need the password.
  await button('Edit').click()
  await choose('Status','Disabled')
  await password().fill(words)
  await save()
  assert.match(await stats(),/30 days · Disabled/)
  await button('Remove').click()
  await dialog().getByText(/Existing backups stay/).waitFor()
  await dialog().getByLabel('Operator password').fill(words)
  await check('schedule-remove')
  await button('Remove',dialog()).click()
  await dialog().getByText('Schedule removed.').waitFor({timeout:15000})
  await button('Done',dialog()).click()
  await says('No scheduled backups.')

  // A new one has no suggested time to accept by mistake.
  await button('New schedule').click()
  assert.equal(await form().getByLabel('Time',{exact:true}).inputValue(),'')
  const unsent = report.writes.length
  await button('Save changes').click()
  await p.waitForTimeout(200)
  assert.equal(report.writes.length,unsent)
  await check('schedule-new')
  await form().getByLabel('Time',{exact:true}).fill('03:30')
  await choose('Destination','Off-site')
  await save()
  await says('Daily · 03:30 UTC · 03:30 your time · Off-site · Manual · Enabled')

  // Without the free space nothing can be saved.
  fs.writeFileSync('/tmp/no-space-facts','')
  await p.reload()
  await openPanel()
  await says('Daily · 03:30 UTC')
  await button('Edit').click()
  await says('Could not read the free space. Refresh the page to try again.')
  assert(await button('Save changes').isDisabled())
  fs.unlinkSync('/tmp/no-space-facts')

  // The server has its own schedule, and its own password request.
  await p.goto(base+'/server')
  await p.locator('aside').getByRole('button',{name:'Storage & backups',exact:true}).click()
  await p.getByRole('tab',{name:'Schedules',exact:true}).click()
  const whole = p.locator('main')
  await says('Daily · 02:15 UTC · 02:15 your time · Off-site · Manual · Enabled',whole)
  await says('The last run ended with an error.',whole)
  await check('server-schedule')
  await button('Edit',whole).click()
  await whole.getByLabel('Retention').selectOption('14')
  await whole.getByLabel('Operator password').fill(words)
  await button('Save changes',whole).click()
  await says('Schedule saved.',whole)
  await says('Daily · 02:15 UTC · 02:15 your time · Off-site · 14 days · Enabled',whole)
  assert.equal(sent('host-schedule'),1)
  await button('Edit',whole).click()
  await whole.getByLabel('Retention').selectOption('0')
  assert.equal(await whole.getByLabel('Operator password').count(),0)
  await button('Save changes',whole).click()
  await says('Daily · 02:15 UTC · 02:15 your time · Off-site · Manual · Enabled',whole)
}
