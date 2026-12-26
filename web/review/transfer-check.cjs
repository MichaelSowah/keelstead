// The preview runs without a server. Intercept Copy so the real clipboard stays untouched.
const assert = require('node:assert/strict')
const engines = require(process.env.PLAYWRIGHT_CORE || 'playwright-core')

async function exercise(browser, width) {
  const p = await browser.newPage({ viewport: { width, height: width === 390 ? 844 : 810 } })
  p.setDefaultTimeout(8500)
  const errors = []
  p.on('pageerror', (e) => errors.push(e.message))
  p.on('request', (r) => {
    if (r.method() !== 'GET' || !/^(http:\/\/localhost:9445\/|data:|blob:)/.test(r.url()))
      errors.push(r.url())
  })
  await p.addInitScript(() =>
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: async (text) => {
          window.copied = text
        }
      }
    })
  )
  const dialog = p.getByRole('dialog')
  const button = (name, root = p) => root.getByRole('button', { name, exact: true })
  const click = (name, root) => button(name, root).click()
  const open = (route) => p.goto('http://localhost:9445/#/site/' + route)
  const row = (name) =>
    p.locator('tr').filter({ has: p.locator('td:first-child').getByText(name, { exact: true }) })
  const field = (name) => dialog.getByLabel(name, { exact: true })
  const password = field('Operator password')
  const fit = async () =>
    assert(
      await p.evaluate(
        () =>
          document.documentElement.scrollWidth <= innerWidth &&
          [...document.querySelectorAll('[role=dialog], .records')].every(
            (el) => el.scrollWidth <= el.clientWidth + 1
          )
      )
    )
  const done = async () => {
    await fit()
    await click('Done', dialog)
    await dialog.waitFor({ state: 'hidden' })
  }
  try {
    await open('101/database')
    if (width === 390) {
      await click('Account')
      await click('Dark mode')
      await p.keyboard.press('Escape')
    }
    const go = (route) => p.goto('http://localhost:9445/#/' + route)
    const see = (text, root = p) =>
      root
        .getByText(text, { exact: typeof text === 'string' })
        .first()
        .waitFor()
    async function cardWidth(name) {
      const card = p.locator('.transferStatus').filter({ hasText: name + ' · ' })
      await card.waitFor()
      assert.equal(await card.count(), 1)
      const box = await card.boundingBox()
      const title = await p.locator('.siteTitle').boundingBox()
      const actions = await p.locator('.siteTitle .flowActions').boundingBox()
      assert(box.y >= actions.y + actions.height - 1, 'transfer belongs below the actions')
      assert(Math.abs(box.x - title.x) < 2 && Math.abs(box.width - title.width) < 2, 'full-width transfer')
      return box.width
    }
    async function choose(label, option) {
      await p.getByRole('combobox', { name: label, exact: true }).click()
      await p.getByRole('option', { name: option, exact: true }).click()
    }
    const review = async (label) => {
      const menu = p.locator('.reviewScenarios')
      if (!(await menu.evaluate((el) => el.open))) await menu.locator('summary').click()
      await menu.getByLabel(label).check()
      await menu.locator('summary').click()
    }
    async function connect(db, ssl, port) {
      await click('Connect', row(db))
      await click('Your computer', dialog)
      await see(ssl, dialog)
      await click('Copy', dialog)
      await see('Copied', dialog)
      assert((await p.evaluate(() => window.copied)).includes('127.0.0.1:' + port + ':/run/'))
      const code = dialog.locator('.command code')
      assert(
        await code.evaluate(
          (el) => getComputedStyle(el).color === getComputedStyle(el.closest('.dbDialog')).color
        )
      )
      await done()
    }
    if (process.env.CHECK_PART !== 'creation') {
      await connect('northline', 'Off or prefer', 15432)
      await click('New database')
      await field('Database name').fill('reporting')
      await choose('Engine', 'MySQL 8.0')
      assert.equal(await dialog.locator('input[type=file]').count(), 0)
      assert.equal(await password.count(), 0)
      await fit()
      await click('Create database', dialog)
      await see('REPORTING_DB_SOCKET')
      await done()
      await connect('reporting', 'On', 13306)
      await p.locator('#database-users .panel-toggle').click()
      await click('Inspect', row('reports'))
      await see('5 at a time')
      await done()
      await click('Export', row('orders'))
      await password.fill('test-only')
      const file = p.waitForEvent('download')
      await click('Prepare export', dialog)
      await click('Close', dialog)
      await see(/orders · Exporting/)
      const exportWidth = await cardWidth('orders')
      assert.equal((await file).suggestedFilename(), 'orders-sample.sql')
      await see(/orders · Download started/)
      assert.equal(await button('Download').count(), 0)
      assert.equal(await cardWidth('orders'), exportWidth)
      await click('Dismiss result for orders')
      console.log(width, 'both tunnels, inspect, new database, export download')
    }
    if (process.env.CHECK_PART !== 'transfers') {
      await open('101/staging')
      await p.locator('.copyDatabases summary').click()
      await see('sandbox')
      await click('Review promotion')
      await see(/Staging-only databases/, dialog)
      await fit()
      await p.keyboard.press('Escape')
      await open('101/backups')
      await p.locator('#restore .panel-toggle').click()
      await button('Review restore').last().click()
      await see(/reports \(Read only\)/, dialog)
      await fit()
      await button('Close', dialog).last().click()
      await go('server/overview')
      await see('Database health')
      await go('server/services')
      await see('MySQL')
      await go('server/storage-backups')
      await see('MySQL')
      await go('sites')
      await click('Add site')
      await p.locator('.types button').first().click()
      await click('shop')
      await p.getByRole('button', { name: /^Only me for now/ }).click()
      await choose('Build preset', 'Laravel')
      await choose('Database engine', 'MySQL 8.0')
      await see(/MySQL may keep table changes/)
      await p.getByText('Advanced settings', { exact: true }).click()
      await p.getByLabel('Database name', { exact: true }).fill('orders')
      await click('Create private preview')
      await see(/already used on this server/)
      await p.getByLabel('Database name', { exact: true }).fill('shipping')
      await review('PHP image missing pdo_mysql')
      await click('Create private preview')
      await see(/missing pdo_mysql/)
      await p.locator('.reviewScenarios summary').click()
      await p.getByLabel('PHP image missing pdo_mysql').uncheck()
      await fit()
      await click('Create private preview')
      await p.locator('.siteTitle').waitFor({ timeout: 15000 })
      await click('Deploy')
      await p.getByRole('checkbox', { name: 'Run database migrations' }).click()
      await review('Failed MySQL migration')
      await see(/MySQL may keep partial/)
      await p.getByLabel('Operator password', { exact: true }).fill('test-only')
      await click('Deploy update')
      await see(/MySQL migration stopped/)
      await see(/Verified backup/)
      await fit()
      console.log(width, 'promotion, restore, server views, MySQL creation, driver and failed migration')
    }
    assert.deepEqual(errors, [])
  } catch (e) {
    console.log((await p.locator('body').innerText()).slice(-740))
    throw e
  } finally {
    await p.close()
  }
}
;(async () => {
  const engine = process.argv[2] || 'chromium'
  const browser = await engines[engine].launch(
    engine === 'chromium' ? { channel: 'chrome' } : { timeout: 15000 }
  )
  try {
    for (const width of [1366, 1100, 390]) await exercise(browser, width)
  } finally {
    await browser.close()
  }
})()
