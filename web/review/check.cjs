const engines = require(process.env.PLAYWRIGHT_CORE || 'playwright-core')
const check = require('node:assert/strict')
;(async () => {
  const engine = process.argv[2] || 'chromium'
  check(['chromium', 'webkit', 'firefox'].includes(engine))
  const b = await engines[engine].launch(engine === 'chromium' ? { channel: 'chrome' } : { timeout: 15000 })
  try {
    const p = await b.newPage({ viewport: { width: 1370, height: 810 } })
    const errors = []
    p.on('pageerror', (e) => errors.push(e.stack.slice(0, 340)))
    p.on('console', (m) => {
      if (m.type() === 'error') errors.push(m.text().slice(0, 130))
    })
    p.on('request', (r) => {
      if (!/^(http:\/\/localhost:9445\/|data:|blob:)/.test(r.url()) || r.method() !== 'GET') errors.push(r.url())
    })
    p.setDefaultTimeout(5000)
    const nav = async (ref) => {
      await p.goto('http://localhost:9445/#/' + ref)
      await p.waitForTimeout(220)
    }
    const role = (name, r = 'button') => p.getByRole(r, { name, exact: true }).first()
    const tap = async (name, r) => {
      await role(name, r).click()
      await p.waitForTimeout(170)
    }
    const assertText = async (t) => {
      await p.getByText(t, { exact: true }).first().waitFor()
    }
    try {
      await nav('sites')
      async function checkHeader(section) {
        const result = await p.evaluate(() => {
          const header = document.querySelector('header')
          const active = header.querySelector('.nav[aria-current=page]')
          return {
            section: active.innerText.trim(),
            inset: header.getBoundingClientRect().bottom - active.getBoundingClientRect().bottom
          }
        })
        check.equal(result.section, section)
        check(Math.abs(result.inset) <= 1, 'Workspace underline must meet the header border')
      }
      await checkHeader('Sites')
      await tap('List view')
      await p.reload()
      await p.locator('.siteList').waitFor()
      await tap('Grid view')
      await tap('Site type', 'combobox')
      await tap('PHP', 'option')
      check.equal(await p.locator('.siteItem').count(), 2)
      await tap('Clear filters')
      await tap('Sort sites', 'combobox')
      await tap('Oldest backup', 'option')
      await tap('Quick actions for northline.app')
      await tap('View logs', 'menuitem')
      await assertText('Logs')
      console.log('toolbar and card menu')
      await tap('Settings', 'tab')
      await p.locator('#siteRoot').fill('.')
      await assertText('/app')
      await tap('Domains', 'tab')
      await tap('Add domains')
      await p.locator('[role=dialog]').waitFor()
      await p.keyboard.press('Escape')
      await tap('Workers & Cron', 'tab')
      await tap('Scale')
      await p.locator('.editArea input').first().waitFor()
      await tap('Cancel')
      await nav('site/101/routing')
      await tap('Caddyfile')
      console.log('site tabs and forms')
      await tap('Server')
      await checkHeader('Server')
      await tap('Collapse sidebar')
      await tap('Expand sidebar')
      for (const item of [
        'Overview',
        'Services',
        'Storage & backups',
        'Security',
        'Users',
        'Activity',
        'Settings'
      ]) {
        await p.locator('aside').getByRole('button', { name: item, exact: true }).click()
        await p.waitForTimeout(140)
        let tabs = await p.locator('.section-tabs [role=tab]').allTextContents()
        for (let tab of tabs) {
          if(tab.startsWith('Snapshots')){
            check.ok(await p.getByRole('tab',{name:/Snapshots/}).isDisabled())
            continue
          }
          await tap(tab, 'tab')
          check.equal(await p.locator('.section-tabs [data-state=active]').textContent(), tab)
          for (const t of await p.locator('main table:visible').all()) {
            const fit = await t.evaluate((e) => e.clientWidth - e.parentElement.clientWidth)
            if (Math.abs(fit) > 2) errors.push([item, tab, fit])
          }
        }
        console.log(item, tabs.length)
      }
      await nav('server/activity')
      await tap('Filter jobs by status', 'combobox')
      await tap('Needs review', 'option')
      await p.locator('.jobs button').first().click()
      await p.locator('[role=dialog]').waitFor()
      await p.keyboard.press('Escape')
      await p.keyboard.press('Control+k')
      await p.locator('.destinations input').fill('northline.app')
      await p.waitForTimeout(310)
      await p.keyboard.press('Enter')
      await p.locator('.siteTitle').waitFor()
      await tap('Account')
      await tap('Dark mode')
      await p.locator('.root.dark').waitFor()
      await p.keyboard.press('Escape')
      for (const width of [390, 1370]) {
        await p.setViewportSize({ width, height: 810 })
        for (const menu of ['switch', 'search']) {
          if (menu === 'switch') await tap('Switch site')
          else await p.keyboard.press('Control+k')
          const labels = p.locator('.destinations [data-slot="itemLabelBase"]')
          await labels.first().waitFor()
          check(await labels.evaluateAll(items => items.every(i =>
            getComputedStyle(i).color === getComputedStyle(i.closest('[role=option]')).color
          )), menu + ' labels must use the dashboard theme')
          await p.keyboard.press('Escape')
          await labels.first().waitFor({ state: 'hidden' })
        }
      }
      await tap('Sites')
      await tap('Add site')
      await p.locator('.types button').first().click()
      await p.locator('input[placeholder="shop.example.com"]').fill('sample.example.test')
      check(await role('Create site and put it online').isDisabled())
      await tap('shop')
      await tap('Check files')
      await assertText('Files checked')
      await p.locator('.flowSummary [name=password]').fill('sample')
      await p.getByRole('button', { name: /^Only me for now/ }).click()
      const temporary = await p.locator('.previewAddress strong').innerText()
      check.equal(await p.getByPlaceholder('shop.example.com').count(), 0)
      await p.getByRole('button', { name: /^Everyone/ }).click()
      check.equal(await p.getByPlaceholder('shop.example.com').inputValue(), 'sample.example.test')
      await p.getByRole('button', { name: /^Only me for now/ }).click()
      check.equal(await p.locator('.previewAddress strong').innerText(), temporary)
      await tap('Create private preview')
      await assertText('Creating ' + temporary)
      await p.locator('.guide .backLink').click()
      await tap('View progress')
      await p.locator('.siteTitle').waitFor({ timeout: 10000 })
      await assertText('Private preview')
      await tap('Open preview')
      await assertText('First version')
      await tap('Overview')
      await tap('Put online')
      await assertText('Put site online?')
      const domain = p.getByRole('dialog').getByLabel('Domain', { exact: true })
      check.equal(await domain.inputValue(), '')
      await domain.fill('sample.example.test')
      await p.locator('[role=dialog]').getByRole('button', { name: 'Put online', exact: true }).click()
      await role('Visit site').waitFor()
      await tap('Review update')
      await tap('Check files')
      await assertText('Files checked')
      await p.locator('.reviewScenarios:not(.fileScenarios) summary').click()
      await p.getByLabel('Missing STRIPE_KEY').check()
      await tap('Deploy')
      await assertText('The update didn’t go online')
      await p.getByPlaceholder('Sample value only').fill('sample-only')
      await tap('Save and try again')
      await p.locator('.siteTitle').waitFor({ timeout: 10000 })
      await assertText('r2')
      await role('Roll back').waitFor()
      console.log('jobs, search, theme, creation, publishing and update recovery')
      await p.setViewportSize({ width: 390, height: 810 })
      await checkHeader('Sites')
      await tap('All Site sections')
      await tap('Settings', 'menuitem')
      await p.locator('#siteRoot').waitFor()
      await tap('Server')
      await tap('Activity')
      await assertText('Jobs')
      console.log('phone')
      await nav('sites')
      await tap('Add site')
      const cards = p.locator('.flowPick .types button')
      check.equal(await cards.count(), 7)
      for (const name of ['PHP', 'Node.js', 'Go', 'Static', 'Docker', 'Reverse proxy', 'Python']) {
        await cards.getByText(name, { exact: true }).click()
        await p.getByText('Advanced settings', { exact: true }).click()
        check(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'Phone width, type ' + name)
        if (name === 'PHP') {
          await p.getByPlaceholder('shop.example.com').fill('phone.example.test')
          await p.getByLabel('Container port').fill('8081')
          await p.getByLabel('Health path').fill('/ping')
          for (const preset of ['WordPress', 'WooCommerce']) {
            await tap('Build preset', 'combobox')
            await tap(preset, 'option')
            await role('Add ' + preset + ' site', 'heading').waitFor()
            check(await role('Create a private MySQL database', 'checkbox').isDisabled())
            check(await role('Create a private MySQL database', 'checkbox').isChecked())
            check.equal(await p.getByRole('checkbox', { name: /PostgreSQL/ }).count(), 0)
            const multi = role('Enable multisite', 'checkbox')
            const wasChecked = await multi.isChecked()
            await multi.click()
            check.equal(await multi.isChecked(), !wasChecked)
          }
          await tap('Build preset', 'combobox')
          await tap('Laravel', 'option')
          check(await role('Create a private PostgreSQL database', 'checkbox').isEnabled())
          await role('Run database migrations', 'checkbox').waitFor()
          check.equal(await p.getByLabel('Health path').inputValue(), '/ping')
        }
        if (name === 'Go') {
          check.equal(await p.getByLabel('Container port').inputValue(), '8081')
          // A new type resets its health path. A preset change within PHP preserves it above.
          check.equal(await p.getByLabel('Health path').inputValue(), '/health')
        }
        if (name === 'Static') {
          await tap('Upload files')
          await p.locator('input[type=file]').setInputFiles({ name: 'sample.zip', mimeType: 'application/zip', buffer: Buffer.from('example') })
          await assertText('sample.zip')
        }
        await tap('Change type')
      }
      await cards.filter({hasText: 'Reverse proxy'}).click()
      check.equal(await p.getByPlaceholder('shop.example.com').inputValue(), 'phone.example.test')
      await p.getByPlaceholder('https://origin.example.com').fill('https://origin.example.com')
      await p.getByLabel('Your password',{exact:true}).fill('sample')
      await tap('Create site and put it online')
      await p.locator('.siteTitle').waitFor({ timeout: 10000 })
      await assertText('phone.example.test')
      await assertText('Recent activity')
      check(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'Phone overview width')
      console.log('all seven phone forms, upload selection, preserved fields and proxy launch')
      await nav('sign-in')
      await tap('Create account')
      for (let [selector, val] of Object.entries({
        '#setup-code': 'abcdefghjklm',
        '#auth-name': 'Test Admin',
        '#auth-email': 'sample@example.test',
        '#auth-password': 'fake12345678901',
        '#auth-confirm': 'fake12345678901'
      }))
        await p.locator(selector).fill(val)
      await tap('Create account')
      await assertText('Set a panel domain')
      await tap('Skip')
      await p.locator('header').waitFor()
      await tap('Account')
      await tap('Sign out')
      await assertText('Sign in')
      check.equal(await role('Create account').count(), 0)
      console.log('auth')
    } catch (e) {
      console.log('FAILED', e.message.slice(0, 370), p.url())
      process.exitCode = 1
    }
    console.log('errors', errors.slice(0, 8))
    if (errors.length) process.exitCode = 1
  } finally {
    await b.close()
  }
})()
