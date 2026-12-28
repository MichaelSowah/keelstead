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
    const done = async () => {
      await click('Check files')
      await see('Files checked')
      await narrow()
    }
    const advanced = () => p.getByText('Advanced settings', { exact: true }).first().click()
    await nav('sites')
    await click('Add site')
    await p.locator('.types button').first().press('Enter')
    await click('shop')
    await advanced()
    await p.getByLabel('Health path', { exact: true }).fill('/custom')
    await done()
    await see('Add Laravel site')
    assert.equal(await p.getByLabel('Health path', { exact: true }).inputValue(), '/custom')
    assert.equal(await p.getByLabel('Folder 1', { exact: true }).inputValue(), 'storage')
    await click('Add folder')
    await p.getByLabel('Folder 3', { exact: true }).fill('storage/items')
    await see(/cannot be inside/)
    await click('Remove folder 3')
    await click('Add variables')
    await p.locator('.flowVar input').first().waitFor()
    await click('Upload files')
    await p.getByText('File scenarios', { exact: true }).click()
    await p.getByLabel('Lose connection during upload').check()
    await p
      .locator('input[type=file]')
      .setInputFiles({
        name: 'project.zip',
        mimeType: 'application/zip',
        buffer: Buffer.from('test'.repeat(600))
      })
    await click('Continue')
    await done()
    await click('Repository')
    await p.getByLabel('Repository', { exact: true }).fill('private/repo')
    await click('Add GitHub token')
    await click('Turn on', dialog)
    await input('password', 'sample')
    await click('Continue', dialog)
    await input('code', '123456')
    await click('Turn on', dialog)
    await click('Done', dialog)
    await input('token', 'sample')
    await input('password', 'sample')
    await input('code', '123456')
    await click('Check and save', dialog)
    await click('Done', dialog)
    await done()
    await nav('site/101/settings')
    await click('Change PHP version')
    await dialog.locator('select').selectOption('8.6')
    await click('Check files', dialog)
    await see('Files checked')
    await click('Deploy', dialog)
    await see('PHP 8.6 is online.')
    await click('Done', dialog)
    await click('Delete data')
    await input('password', 'sample')
    await click('Delete data', dialog)
    await see('Folder data deleted.')
    await click('Done', dialog)
    await nav('site/101/deployments')
    await p.locator('#build-settings .panel-toggle').click()
    await click('Edit', p.locator('#build-settings'))
    await p.locator('#build-settings [name=password]').fill('sample')
    await click('Save source')
    await see(/Source saved/)
    await click('Deploy')
    await click('Check for changes')
    await see('Checked just now')
    await done()
    await click('Try in staging')
    await p.getByRole('dialog').waitFor()
    await p.keyboard.press('Escape')
    await nav('server/services/runtimes')
    await button('Install').last().waitFor()
    await p.getByRole('button', { name: 'Install', exact: true }).last().click()
    await click('Use version')
    await dialog.locator('select').selectOption({ index: 1 })
    await click('Open PHP version', dialog)
    await see('Check files')
    await narrow()
    assert.deepEqual(errors, [])
    console.log(engine, width, 'project screens passed')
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
