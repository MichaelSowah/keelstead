// The preview runs without a server. Intercept Copy so the real clipboard stays untouched.
const assert = require('node:assert/strict')
const engines = require(process.env.PLAYWRIGHT_CORE || 'playwright-core')

async function exercise(browser, width) {
  const p = await browser.newPage({ viewport: { width, height: width === 390 ? 844 : 810 } })
  p.setDefaultTimeout(5000)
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
  const renew = async (submit) => {
    await password.fill('test-only')
    await click(submit, dialog)
    const value = await dialog.locator('.dbPassword code').innerText()
    assert(value.startsWith('sample-'))
    await click('Copy', dialog)
    await button('Copied', dialog).waitFor()
    assert.equal(await p.evaluate(() => window.copied), value)
    await done()
    assert(
      await p.evaluate(
        (secret) =>
          !document.body.innerText.includes(secret) &&
          !JSON.stringify([localStorage, sessionStorage, history.state, location.href]).includes(secret),
        value
      )
    )
    return value
  }
  const blockedSite = async (id, db, reason, stagingButton) => {
    await open(id + '/database')
    await p.locator('.databaseNotice').filter({ hasText: reason }).waitFor()
    assert(await button('New database').isDisabled())
    assert(await button('Connect', row(db)).isEnabled())
    for (const b of await button('Back up').all()) assert(await b.isDisabled())
    await fit()
    await open(id + '/settings')
    await p.locator('#environment .panel-toggle').click()
    assert(await button('Add variable').isDisabled())
    assert(await button('Retire site').isDisabled())
    await open(id + '/staging')
    assert(await button(stagingButton).isDisabled())
    await open(id + '/overview')
    await click('Deploy')
    const submit = button('Deploy update')
    assert(await submit.isDisabled())
    // A migration always needs a backup, so its box is free only without one.
    const backup = p.getByRole('checkbox', { name: 'Back up first' })
    for (const m of await p.getByRole('checkbox', { name: /^Migration · / }).all()) if (await m.isChecked()) await m.click()
    assert(await submit.isDisabled())
    await backup.click()
    assert(await submit.isEnabled())
    await backup.click()
    assert(await submit.isDisabled())
    await click('Open Database')
    await p.locator('.databaseNotice').filter({ hasText: reason }).waitFor()
    await p.goto('http://localhost:9445/#/server/storage-backups/server-recovery-points')
    assert(await button('Back up server').isDisabled())
    await p.locator('.banner').filter({ hasText: reason }).first().waitFor()
    await open(id + '/database')
  }
  try {
    await open('101/database')
    if (width === 390) {
      await click('Account')
      await click('Dark mode')
      await p.keyboard.press('Escape')
    }
    await row('northline')
      .getByText(/Main · PostgreSQL/)
      .waitFor()
    await p.locator('.reviewScenarios summary').click()
    await p.getByLabel('MySQL not installed').check()
    await click('New database')
    await dialog.getByText('keelstead database install mysql').waitFor()
    await field('Engine').click()
    assert(await p.getByRole('option', { name: /MySQL/ }).isDisabled())
    await p.keyboard.press('Escape')
    await field('Database name').fill('pg_internal')
    await click('Create database', dialog)
    await dialog
      .locator('#db-name-error')
      .filter({ hasText: /reserved by the server/ })
      .waitFor()
    await field('Database name').fill('orders')
    await click('Create database', dialog)
    await dialog.getByText(/already used on this server/).waitFor()
    await field('Database name').fill('analytics')
    assert.equal(await field('Owner').inputValue(), 'analytics_owner')
    for (const [owner, problem] of [
      ['pg_admin', /reserved/],
      ['analytics_app', /different/],
      ['reports', /already used/]
    ]) {
      await field('Owner').fill(owner)
      await click('Create database', dialog)
      await dialog.locator('#db-owner-error').filter({ hasText: problem }).waitFor()
      assert.equal(await field('Owner').getAttribute('aria-invalid'), 'true')
      assert.equal(await dialog.locator('#db-name-error').count(), 0)
    }
    await field('Owner').fill('metrics_owner')
    await click('Create database', dialog)
    await dialog.getByText('ANALYTICS_DB_HOST', { exact: true }).waitFor()
    await done()
    await row('analytics').getByText('metrics_owner').waitFor()
    await row('analytics').getByText('Restart required').waitFor()
    await click('Add user', row('analytics'))
    await field('Username').fill('editor')
    await field('Permission').click()
    await p.getByRole('option', { name: 'Read and write' }).click()
    await click('Add user', dialog)
    assert(await password.isVisible())
    const first = await renew('Add user')
    await p.locator('#database-users .panel-toggle').click()
    await row('editor').getByText('Read and write').waitFor()
    await click('Change password', row('editor'))
    await dialog.getByText(/Open connections will close/).waitFor()
    assert.notEqual(await renew('Change password'), first)
    await click('Change password', row('metrics_owner'))
    await renew('Change password')
    assert.equal(await button('Remove', row('metrics_owner')).count(), 0)
    await click('Remove', row('editor'))
    assert.equal(await password.count(), 0)
    await click('Remove user', dialog)
    await done()
    assert.equal(await row('editor').count(), 0)
    for (const [id, name, submit] of [
      [101, 'northline_app', 'Change password'],
      [102, 'api_app', 'Continue']
    ]) {
      if (id !== 101) {
        await blockedSite(id, 'api', /Finish setting up events/, 'Clone to staging')
        await row('api').getByText('Application password unfinished').waitFor()
        assert.equal(await row('api').getByText('Ready').count(), 0)
        await click('Continue password change', row('api'))
      } else await click('Change password', row(name))
      await dialog.getByText(/restarts twice/).waitFor()
      assert.equal(await password.count(), 0)
      await click(submit, dialog)
      await dialog.getByText(/First restart/).waitFor()
      await dialog.getByText(/Second restart/).waitFor()
      await dialog.getByText(/Both restarts finished/).waitFor()
      assert.equal(await button('Copy', dialog).count(), 0)
      await done()
    }
    await row('api').getByText('Ready').waitFor()
    await row('api').getByText('ks_9c246e170f554732a9798c8db63ebbb1_ddl').waitFor()
    await fit()
    await click('Connect', row('api'))
    await dialog.getByText('ks_9c246e170f554732a9798c8db63ebbb1_app').waitFor()
    await click('Your computer', dialog)
    await dialog.getByText('ks_9c246e170f554732a9798c8db63ebbb1', { exact: true }).waitFor()
    await done()
    assert.equal(await button('Connect', row('events')).count(), 0)
    await click('Continue setup for events')
    await dialog.getByText('events_admin').waitFor()
    await click('Cancel', dialog)
    await click('Continue setup', row('events'))
    await dialog.getByText('events_admin').waitFor()
    await dialog.getByText('PostgreSQL 16').waitFor()
    assert.equal(await dialog.locator('input').count(), 0)
    await click('Continue setup', dialog)
    await dialog.getByText('Database created').waitFor()
    await done()
    await row('events').getByText('Restart required').waitFor()
    assert.equal(await p.locator('.databaseNotice').count(), 0)
    assert(await button('New database').isEnabled())
    assert(await button('Back up', row('api')).isEnabled())
    await open('102/staging')
    assert(await button('Clone to staging').isEnabled())
    await open('102/database')
    await row('events').getByText('Restart required').waitFor()
    assert.equal(await row('events').count(), 1)
    await p.locator('#database-users .panel-toggle').click()
    for (const [name, action] of [
      ['auditor', 'Continue adding'],
      ['former_writer', 'Finish removing'],
      ['analyst', 'Continue password change']
    ]) {
      assert.equal(await button('Change password', row(name)).count(), 0)
      await click(action, row(name))
      if (action === 'Finish removing') {
        assert.equal(await password.count(), 0)
        await click(action, dialog)
        await done()
        assert.equal(await row(name).count(), 0)
      } else {
        await renew(action === 'Continue adding' ? action : 'Continue')
        assert.equal(await row(name).count(), 1)
        await button('Change password', row(name)).waitFor()
      }
    }
    await blockedSite(104, 'dispatch', /Finish removing legacy/, 'Refresh copy')
    await row('legacy')
      .getByText(/Finish removal in the terminal/)
      .waitFor()
    assert.equal(await button('Add user', row('legacy')).count(), 0)
    await click('Connect', row('legacy'))
    await dialog.getByText(/retire this site or back up the site or server/).waitFor()
    const command = dialog.locator('.command code')
    assert(
      await command.evaluate(
        (el) =>
          getComputedStyle(el).color === getComputedStyle(el.closest('.dbDialog')).color &&
          getComputedStyle(el).backgroundColor === 'rgba(0, 0, 0, 0)'
      )
    )
    await click('Copy', dialog)
    await button('Copied', dialog).waitFor()
    assert.equal(await p.evaluate(() => window.copied), 'keelstead database remove dispatch.io legacy')
    await done()
    await open('104/settings')
    await p.locator('#environment .panel-toggle').click()
    assert(await button('Add variable').isDisabled())
    await open('101/settings')
    await p.locator('#environment .panel-toggle').click()
    await row('LOG_LEVEL')
      .getByText(/Hidden/)
      .waitFor()
    await click('Edit', row('APP_ENV'))
    assert.equal(await dialog.getByPlaceholder('Sample value only').inputValue(), 'production')
    await dialog.getByPlaceholder('Sample value only').fill('é'.repeat(8192) + 'x')
    await password.fill('test-only')
    await click('Save for later', dialog)
    await dialog.getByText(/exceeds 16 KiB/).waitFor()
    await dialog.getByPlaceholder('Sample value only').fill('é'.repeat(8192))
    await click('Save for later', dialog)
    await row('APP_ENV').getByText('Pending').waitFor()
    assert((await row('APP_ENV').boundingBox()).height < 400)
    await click('Edit', row('APP_ENV'))
    assert.equal((await dialog.getByPlaceholder('Sample value only').inputValue()).length, 8192)
    await click('Close', dialog)
    await fit()
    await click('Restart now')
    await row('APP_ENV').getByText('In use').waitFor()
    await fit()
    await p.locator('.reviewScenarios summary').click()
    await p.getByLabel('Fail the restart after saving').check()
    await click('Edit', row('LOG_LEVEL'))
    await dialog.getByPlaceholder('Sample value only').fill('info')
    await password.fill('test-only')
    await click('Save and restart', dialog)
    await p.getByText(/change was saved, but the restart failed/).waitFor()
    await row('LOG_LEVEL').getByText('Pending').waitFor()
    await open('101/overview')
    await click('Roll back')
    await dialog.getByText('APP_ENV', { exact: true }).waitFor()
    assert(!(await dialog.innerText()).includes('LOG_LEVEL'))
    assert(!(await dialog.innerText()).includes('é'.repeat(10)))
    await click('Roll back', dialog)
    await open('101/settings')
    await p.locator('#environment .panel-toggle').click()
    await row('LOG_LEVEL').getByText('Pending').waitFor()
    await click('Restart now')
    await row('LOG_LEVEL').getByText('In use').waitFor()
    assert.deepEqual(errors, [])
    console.log(width, 'database creation, users, passwords, recovery, variable limits and restart passed')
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
    for (const width of [1366, 390]) await exercise(browser, width)
  } finally {
    await browser.close()
  }
})()
