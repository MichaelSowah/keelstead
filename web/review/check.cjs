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
      check.equal(await p.locator('.siteItem').count(), 1)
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
      await tap('Domains & SSL', 'tab')
      await tap('Add domain')
      await p.locator('[role=dialog]').waitFor()
      await p.keyboard.press('Escape')
      await tap('Workers & Cron', 'tab')
      await tap('Scale')
      await p.locator('.editArea input').first().waitFor()
      await tap('Cancel')
      await tap('Routing', 'tab')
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
      await tap('Sites')
      await tap('Add site')
      await p.locator('.types button').first().click()
      await p.locator('input[placeholder="shop.example.com"]').fill('sample.example.test')
      await tap('Create site')
      await assertText('sample.example.test')
      console.log('jobs, search, theme, creation')
      await p.setViewportSize({ width: 390, height: 810 })
      await checkHeader('Sites')
      await tap('All Site sections')
      await tap('Settings', 'menuitem')
      await p.locator('#siteRoot').waitFor()
      await tap('Server')
      await tap('Activity')
      await assertText('Jobs')
      console.log('phone')
      await nav('sign-in')
      await tap('Create account')
      for (let [selector, val] of Object.entries({
        '#setup-code': '123456',
        '#auth-name': 'Test Admin',
        '#auth-email': 'sample@example.test',
        '#auth-password': 'fake123456',
        '#auth-confirm': 'fake123456'
      }))
        await p.locator(selector).fill(val)
      await tap('Create account')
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
