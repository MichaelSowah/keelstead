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
    const create = async () => {
      await nav('sites')
      await click('Add site')
      await p.locator('.types button').filter({ hasText: 'Static' }).press('Enter')
      await see(/For finished files/)
      assert.equal(await p.getByRole('button', { name: /^Everyone/ }).getAttribute('aria-pressed'), 'true')
      assert.equal(await p.getByText('Environment variables', { exact: true }).count(), 0)
      assert.equal(await p.getByText('Commands', { exact: true }).count(), 0)
      assert.equal(await p.getByLabel(/Container port|Memory limit|Create a private/).count(), 0)
    }
    const check = async (name) => {
      if (name)
        await p
          .getByLabel('Choose ZIP archive')
          .setInputFiles({ name, mimeType: 'application/zip', buffer: Buffer.from('sample') })
      await click('Check files')
    }
    await create()
    await p.getByPlaceholder('shop.example.com').fill('static-demo.test')
    await p.getByPlaceholder('owner/name').fill('team/portfolio')
    await check()
    await see('Files checked')
    const folder = p.getByLabel('Public folder', { exact: true })
    assert.equal(await folder.inputValue(), 'docs')
    await click('Create site and put it online')
    await button('Visit site').waitFor({ timeout: 10000 })
    await see('static-demo.test')
    await narrow()
    await p.getByRole('tab', { name: 'Files', exact: true }).press('Enter')
    await see('Release')
    assert.equal(await p.getByText(/SFTP/).count(), 0)
    for (const name of ['Database', 'Environment', 'Workers & Cron', 'Files & SSH'])
      assert.equal(await p.getByRole('tab', { name, exact: true }).count(), 0)
    await create()
    await click('Upload files')
    await check('program.zip')
    await see(/Programs such as/)
    await click('Remove ZIP')
    await check('multi-maps.zip')
    await see(/Source maps are in the build/)
    assert.equal(await folder.inputValue(), '')
    await folder.selectOption('public')
    assert.ok(await p.getByRole('checkbox', { name: /Serve index/ }).isChecked())
    await p.getByRole('button', { name: /Only me for now/ }).click()
    assert.equal(await p.getByPlaceholder('shop.example.com').count(), 0)
    await click('Create private preview')
    await button('Open preview').waitFor({ timeout: 10000 })
    await narrow()
    await nav('site/103/settings')
    const runtime = p.locator('.runtimeForm')
    await click('Edit', runtime)
    await runtime.getByLabel('Index file').selectOption('gallery.html')
    await runtime.getByLabel('SPA fallback').selectOption({ label: 'On' })
    assert.ok(await runtime.getByLabel('Page for missing addresses').isDisabled())
    await click('Save changes', runtime)
    await see(/Runtime settings saved in r25/)
    await click('Stop site')
    await see(/Visitors see an error/)
    await click('Stop site', p.getByRole('dialog'))
    await click('Start site')
    await click('Start site', p.getByRole('dialog'))
    await narrow()
    await nav('site/103/logs')
    await p.getByLabel('Log source').click()
    assert.equal(await p.getByRole('option', { name: 'Application' }).count(), 0)
    await p.keyboard.press('Escape')
    await nav('site/103/deployments')
    await click('Set up CI')
    await see(/A static site has no variables/)
    assert.equal(await p.getByRole('switch', { name: /commands/ }).count(), 0)
    await p.getByLabel('Output folder').fill('out')
    await see(/cd out && zip/)
    await narrow()
    await nav('site/103/deployments')
    await click('Deploy')
    await check()
    await see('Files checked')
    await see('You can no longer roll back to these.')
    assert.equal(await p.getByText(/migration|Back up the site|Commands/).count(), 0)
    await narrow()
    await click('Deploy')
    await p
      .getByText(/Files removed/)
      .first()
      .waitFor({ timeout: 12000 })
    const removed = p.getByRole('row').filter({ hasText: 'Files removed' }).first()
    assert.ok(await button('Roll back', removed).isDisabled())
    assert.deepEqual(errors, [])
    console.log(engine, width, 'static screens passed')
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
