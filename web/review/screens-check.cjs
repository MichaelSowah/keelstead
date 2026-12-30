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
    await nav('server/settings/integrations')
    await click('Add credential')
    await see(/download your private images/)
    assert.equal(await dialog.locator('[name=code]').count(),0)
    for (const [k,v] of Object.entries({registry:'registry.example.com',username:'reader',password:'test',token:'demo'})) await input(k,v)
    await click('Check and save',dialog)
    await see('Credential saved.')
    await click('Done',dialog)
    await nav('server/security/panel-access')
    await click('Turn on')
    await input('password', 'test')
    await click('Continue', dialog)
    await see('Authenticator QR code')
    await input('code', '123 456')
    await click('Turn on', dialog)
    await see(/Other sessions were signed out/)
    await click('Done', dialog)
    await nav('server/settings/integrations')
    await click('Add credential')
    for (const [k, v] of Object.entries({
      registry: 'ghcr.io',
      owner: 'acme',
      username: 'test',
      token: 'refused',
      password: 'test',
      code: '123456'
    }))
      await input(k, v)
    await click('Check and save', dialog)
    await see(/Nothing was saved/)
    assert.equal(await dialog.locator('[name=token]').inputValue(), '')
    for (const [k, v] of Object.entries({ token: 'test', password: 'test', code: '123456' }))
      await input(k, v)
    await click('Check and save', dialog)
    await see('Credential saved.')
    await click('Done', dialog)
    await see('0 sites')
    await narrow()
    await nav('sign-in')
    for (const code of ['654321', '123 456']) {
      await p.locator('#auth-email').fill('sample@example.test')
      await p.locator('[name=password]').fill('test-password')
      await click('Sign in')
      await click('Lost your phone?')
      await see(/Run it as root/)
      await p.keyboard.press('Escape')
      await p.getByRole('group', { name: 'Authentication code' }).locator('input').first().focus()
      await p.keyboard.type(code.replace(' ', ''))
      await see(code === '654321' ? 'The password or code is not correct.' : /Someone entered your password/)
    }
    await click('Dismiss warning')
    await nav('site/101/staging')
    await click('Edit release')
    await p.getByText('Advanced settings', { exact: true }).first().click()
    await p.locator('input[aria-label="HTTP port"]').fill('3001')
    await click('Update staging')
    await click('Run checks')
    await see('Ready to promote')
    await button('Review promotion').press('Enter')
    await see(/8080 → 3001/)
    await p.keyboard.press('Escape')
    await nav('site/101/settings')
    const form = p.locator('.runtimeForm')
    await click('Edit', form)
    const port = form.getByLabel('HTTP port', { exact: true })
    await port.fill('11000')
    await see(/are reserved/)
    await port.fill('9000')
    assert.ok(await button('Save for later', form).isDisabled())
    await click('Save and restart', form)
    await see('Runtime settings applied.')
    await nav('site/101/deployments')
    await click('Roll back')
    await see(/9000 → 8080/)
    await p.keyboard.press('Escape')
    await click('Deploy')
    await click('Check files')
    await see('Files checked')
    await p.getByText('Advanced settings', { exact: true }).first().click()
    await p.locator('input[aria-label="Health path"]').fill('/up')
    await see(/Port 9000 · Health path \/up/)
    await narrow()
    await nav('site/105/deployments')
    await click('Deploy')
    await p.locator('input').filter({ visible: true }).first().waitFor()
    await p.getByText('Release image', { exact: true }).locator('input').fill('ghcr.io/acme/app:latest')
    await see(/Private image · credential for ghcr.io\/acme/)
    await narrow()
    assert.deepEqual(errors, [])
    console.log(engine, width, 'access, registry, runtime, update and rollback passed')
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
