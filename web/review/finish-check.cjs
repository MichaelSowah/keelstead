// Run after building the review. See offline.cjs for the build command.
const assert = require('node:assert/strict')
const engines = require('./offline.cjs')
const engine = process.argv[2] || 'chromium'
async function run(browser, width) {
  const p = await browser.newPage({
    viewport: { width, height: 820 },
    colorScheme: width === 390 ? 'dark' : 'light'
  })
  const errors = []
  p.setDefaultTimeout(3500)
  p.on('pageerror', (e) => {
    errors.push(e.stack)
    console.error(e.message)
  })
  p.on('requestfailed', (r) => errors.push(r.url()))
  const button = (name, root = p) => root.getByRole('button', { name, exact: true }).first()
  const click = (name, root) => button(name, root).click()
  const see = (t) =>
    p
      .getByText(t, { exact: typeof t === 'string' })
      .first()
      .waitFor()
  const dialog = p.locator('form.taskDialog')
  const input = (name, value) => dialog.locator('[name="' + name + '"]').fill(value)
  const narrow = async () =>
    assert.ok(
      await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1),
      'Page overflow ' + p.url()
    )
  const nav = async (path) => {
    await p.goto('http://localhost:9445/#/' + path)
    await p.waitForTimeout(180)
    await narrow()
  }
  try {
    await nav('site/101/settings')
    const panel = async (id) => {
      const root = p.locator('#' + id)
      await root.locator('.panel-toggle').press('Enter')
      return root
    }
    const traffic = await panel('security')
    await button('Edit', traffic).press('Enter')
    await traffic.getByRole('checkbox', { name: 'Basic authentication' }).press('Space')
    await traffic.getByLabel('Name', { exact: true }).fill('client')
    await click('Make one', traffic)
    await traffic.locator('[name=password]').fill('wrong')
    await click('Confirm changes', traffic)
    await see(/enter any new visitor passwords/)
    assert.equal(await traffic.locator('input[type=password]').first().inputValue(), '')
    await click('Make one', traffic)
    await traffic.locator('[name=password]').fill('demo')
    await click('Confirm changes', traffic)
    await see('Traffic restrictions saved.')
    await see('Saved. It cannot be shown again.')
    await narrow()
    await nav('server/security/firewall')
    await click('Review and use')
    await see(/Added · 192/)
    await narrow()
    await nav('site/101/settings')
    const rules = await panel('ip-and-bot-rules')
    await click('Add rule', rules)
    await rules.getByRole('combobox', { name: 'Type', exact: true }).selectOption('Network')
    await rules.getByLabel('Match', { exact: true }).fill('::/129')
    assert.ok(await button('Save rule', rules).isDisabled())
    await rules.getByLabel('Match', { exact: true }).fill('::/0')
    await see('Nobody could open the site.')
    await click('Save rule', rules)
    await see('Rule saved.')
    await click('Remove ::/0', rules)
    await rules.locator('[name=password]').fill('demo')
    await click('Remove rule', rules)
    await see('Rule removed.')
    await narrow()
    await nav('site/101/files-ssh')
    await click('reports')
    await click('Show more')
    await see('206 items')
    await click('Uploads')
    const upload = p.locator('.explorer input[type=file]')
    await upload.setInputFiles({
      name: 'inventory.csv',
      mimeType: 'text/csv',
      buffer: Buffer.from('replacement')
    })
    await click('Replace')
    await see(/inventory.csv · Done/)
    if (width === 390) await click('Folders')
    await click('Trash')
    await see(/Files stay here for 30 days/)
    await see(/Deletes [0-9-]+ UTC/)
    await narrow()
    const ssh = await panel('ssh-sftp')
    await click('Add account', ssh)
    await click('Make a key in this browser', dialog)
    await dialog.getByRole('checkbox').press('Space')
    await dialog.getByLabel('Public key label').fill('Mac')
    await input('password', 'sample')
    await click('Add account', dialog)
    await see(/files updated/)
    await click('Close', dialog)
    await see(/sftp -P 2222/)
    await narrow()
    await click('Turn off', ssh)
    await click('Turn off', dialog)
    await see(/files updated/)
    await click('Close', dialog)
    await button('Turn on', ssh).waitFor()
    await nav('site/101/logs')
    await see(/default · Job completed/)
    await click('Export logs')
    await dialog.locator('select').selectOption('JSON')
    await click('Export', dialog)
    await click('Cancel export')
    await see('Not complete. No file was saved.')
    const download = p.waitForEvent('download')
    await click('Export', dialog)
    assert.match((await download).suggestedFilename(), /\.json$/)
    await click('Close', dialog)
    await nav('site/102/logs')
    await p.getByLabel('Log source').first().press('Enter')
    await p.getByRole('option', { name: 'Error logs' }).click()
    await see(/Error logs are off/)
    await narrow()
    await nav('site/101/settings')
    const cache = await panel('cache')
    await click('Purge cache', cache)
    await click('Add a clear command', dialog)
    await dialog.locator('select').first().selectOption({ label: 'Application' })
    assert.equal(
      await dialog.getByLabel('Clear command', { exact: true }).inputValue(),
      'php artisan cache:clear'
    )
    await dialog.locator('textarea').fill('wrong')
    await see(/Start each path/)
    await dialog.locator('textarea').fill('/admin')
    await click('Save changes', dialog)
    await see('Cache policy saved.')
    await click('Done', dialog)
    await click('Purge cache', cache)
    await click('Purge cache', dialog)
    await see(/Application cache cleared successfully/)
    await click('Done', dialog)
    await narrow()
    await nav('site/101/backups')
    const schedule = await panel('schedules')
    await click('New schedule', schedule)
    const select = async (name, value) =>
      schedule.getByRole('combobox', { name, exact: true }).selectOption({ label: value })
    await select('Retention', '30 days')
    await see(/Last backup 1.2 GB. This keeps about 30 copies, 36 GB. Free: 80 GB./)
    await select('Frequency', 'Hourly')
    await schedule.getByLabel('Minute', { exact: true }).fill('59')
    await select('Retention', '90 days')
    await see(/Too little space/)
    assert(await button('Save changes', schedule).isDisabled())
    await select('Frequency', 'Weekly')
    await select('Retention', '14 days')
    await schedule.locator('[name=password]').fill('test')
    await click('Save changes', schedule)
    await see('Schedule saved.')
    await narrow()
    await nav('server/storage-backups/schedules')
    await click('Edit', p.locator('#schedules'))
    await see(/Manual keeps every backup/)
    await narrow()
    // next
    assert.deepEqual(errors, [])
    console.log(engine, width, 'v0.4.7 passed')
  } catch (e) {
    console.log((await p.locator('body').innerText()).slice(-650))
    throw e
  } finally {
    await p.close()
  }
}
;(async () => {
  const b = await engines[engine].launch(engine === 'chromium' ? { channel: 'chrome' } : { timeout: 15000 })
  try {
    for (const w of [1366, 390]) await run(b, w)
  } finally {
    await b.close()
  }
})().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
