// SPDX-License-Identifier: AGPL-3.0-only
// Who may open a site, Cloudflare's networks, the cache and the logs. Sessions,
// reviews, passwords and the queue are real. See protection.txt for the rest.
const assert = require('node:assert/strict')
const fs = require('node:fs')

module.exports = async function protection({p,base,site,report,check,sizes,dialog}) {
  const words = 'fixture long password'
  const squash = s => s.replace(/\s+/g,' ').trim()
  const button = (name,scope) => scope.getByRole('button',{name,exact:true})
  const says = async (text,scope) => scope.getByText(text).first().waitFor({timeout:15000})
  const sent = verb => report.writes.filter(path => path.endsWith('/'+verb)).length
  const operator = scope => scope.getByLabel('Operator password')
  const open = async (id) => {
    const panel = p.locator('#'+id)
    await panel.locator('.panel-toggle').waitFor()
    if (await panel.locator('.panel-toggle').getAttribute('aria-expanded') !== 'true') await panel.locator('.panel-toggle').click()
    return panel
  }
  await p.goto(base+site+'#settings')

  // A password for visitors. It leaves the page when it is saved.
  const traffic = await open('security')
  await button('Edit',traffic).click()
  await says('Could not look up this name. Refresh to try again.',traffic)
  await traffic.getByRole('checkbox',{name:'Basic authentication'}).click()
  await traffic.getByLabel('Name',{exact:true}).fill('editor')
  await traffic.getByLabel('Password',{exact:false}).first().fill('too short')
  await says('Use at least 12 characters.',traffic)
  assert(await button('Confirm changes',traffic).isDisabled())
  await button('Make one',traffic).click()
  const secret = await traffic.locator('input[type=password]').first().inputValue()
  assert.match(secret,/^[a-f0-9]{32}$/)
  await traffic.getByLabel('Paths without a password').fill('/webhooks/*')
  await says(/Enter a specific path such as/,traffic)
  await traffic.getByLabel('Paths without a password').fill('/webhooks/')
  await operator(traffic).fill(words) // Every new name needs it.
  await sizes('protection-form',async()=>{})
  await button('Confirm changes',traffic).click()
  await says('Traffic restrictions saved.',traffic)
  await says('Saved. It cannot be shown again.',traffic)
  assert.equal(sent('protection-save'),1)
  assert(!(await p.content()).includes(secret))
  await check('protection-saved')

  // An exception lets visitors in, so it needs the operator password.
  await button('Edit',traffic).click()
  await traffic.getByLabel('IP exceptions').fill('0.0.0.0/0')
  await says('This exception lets everyone in.',traffic)
  await traffic.getByLabel('IP exceptions').fill('203.0.113.8')
  await operator(traffic).fill('not the password')
  await button('Confirm changes',traffic).click()
  await traffic.getByRole('alert').filter({hasText:/password/i}).waitFor({timeout:12000})
  assert.equal(await traffic.getByLabel('IP exceptions').inputValue(),'203.0.113.8')
  await require('./session.cjs').rest() // A wrong password makes the next one wait.
  await operator(traffic).fill(words)
  await button('Confirm changes',traffic).click()
  await says('Traffic restrictions saved.',traffic)
  assert(!(await p.content()).includes(words))

  // Rules: a Deny is stricter, and removing it is not.
  const rules = await open('ip-and-bot-rules')
  await button('Add rule',rules).click()
  await rules.locator('#rule-match').fill('203.0.113')
  await says('Enter an IPv4 or IPv6 address.',rules).catch(async()=>assert(await button('Save rule',rules).isDisabled()))
  await rules.locator('#rule-match').fill('203.0.113.7')
  assert.equal(await operator(rules).count(),0)
  await button('Save rule',rules).click()
  await says('Rule saved.',rules)
  assert.match(squash(await rules.locator('tbody tr').innerText()),/^IP address 203\.0\.113\.7 Deny/)
  await check('protection-rules')
  await button('Remove 203.0.113.7',rules).click()
  await operator(rules).fill(words)
  await button('Remove rule',rules).click()
  await says('Rule removed.',rules)
  await says('No rules yet.',rules)
  // The other half of the same settings is still there.
  assert.equal(await traffic.getByLabel('IP exceptions').inputValue(),'203.0.113.8')

  // Cache: the command needs the password once, and runs only on a purge.
  const cache = await open('cache')
  await button('Purge cache',cache).click()
  await button('Add a clear command',dialog()).click()
  assert.equal(await dialog().getByLabel('Clear command',{exact:true}).inputValue(),'php artisan cache:clear')
  await dialog().getByLabel('Lifetime').selectOption('1 week')
  await dialog().getByLabel('Excluded paths').fill('/private')
  await operator(dialog()).fill(words)
  await sizes('cache-form',async()=>{})
  await button('Save changes',dialog()).click()
  await says('Cache policy saved.',dialog())
  await button('Done',dialog()).or(button('Close',dialog())).last().click()
  await dialog().waitFor({state:'detached'})
  assert.match(squash(await cache.locator('dl').innerText()),/Application Lifetime 1 week Excluded paths \/private Clear command php artisan cache:clear/)
  assert.equal(sent('purge'),0)
  await button('Purge cache',cache).click()
  await button('Purge cache',dialog()).last().click()
  await says('Cache purged.',dialog())
  await says('<b>Application cache cleared</b>',dialog())
  assert.equal(sent('purge'),1)
  await check('cache-purged')
  await button('Done',dialog()).or(button('Close',dialog())).last().click()
  await dialog().waitFor({state:'detached'})
  // Without a new command, a change of the lifetime needs no password.
  await button('Edit',cache).click()
  await dialog().getByLabel('Lifetime').selectOption('1 day')
  assert.equal(await operator(dialog()).count(),0)
  await button('Save changes',dialog()).click()
  await says('Cache policy saved.',dialog())

  // Logs: a source that is off, a search, and an export in pieces.
  await p.goto(base+site+'#logs')
  const pick = async (n,name) => {
    await p.locator('.logFilters').getByRole('combobox').nth(n).click()
    await p.getByRole('option',{name,exact:true}).click()
  }
  const lines = p.locator('.logs > div')
  await lines.first().waitFor()
  await pick(0,'Error logs')
  await p.getByText('Error logs are off.').waitFor()
  await check('logs-off')
  await pick(0,'Application')
  await pick(1,'Yesterday')
  await p.getByRole('searchbox',{name:'Search logs'}).fill('SLOW query')
  await p.waitForFunction(()=>document.querySelectorAll('.logs > div').length===48)
  assert(!p.url().includes('SLOW'))
  for (const format of ['Text','JSON']) {
    await button('Export logs',p).click()
    await dialog().getByLabel('Format').selectOption(format)
    const [file] = await Promise.all([p.waitForEvent('download'),button('Export',dialog()).click()])
    assert.match(file.suggestedFilename(),new RegExp('-application-\\d{4}-\\d\\d-\\d\\d\\.'+(format==='JSON'?'json':'log')+'$'))
    const text = fs.readFileSync(await file.path(),'utf8')
    assert.equal(text.split('\n').length,49)
    assert(text.length>3e6)
    await says('Logs exported.',dialog())
    await button('Done',dialog()).or(button('Close',dialog())).last().click()
    await dialog().waitFor({state:'detached'})
  }
  fs.writeFileSync('/tmp/refuse-logs-export','insufficient_storage')
  await button('Export logs',p).click()
  await button('Export',dialog()).click()
  await dialog().getByRole('alert').waitFor()
  await check('logs-export-refused')
  await button('Cancel',dialog()).or(button('Close',dialog())).last().click()
  await p.getByRole('searchbox',{name:'Search logs'}).fill('')

  // Cloudflare's new networks let more visitors in.
  await p.goto(base+'/server#security')
  const networks = p.locator('.card').filter({hasText:'Cloudflare changed its networks.'})
  await button('Review and use',networks).click()
  await says('Added · 198.51.100.0/24',networks)
  await operator(networks).fill(words)
  await check('cloudflare-networks')
  await button('Use these networks',networks).click()
  await p.getByText('Cloudflare networks updated.').waitFor({timeout:15000})
}
