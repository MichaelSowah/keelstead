// SPDX-License-Identifier: AGPL-3.0-only
// Create a public Laravel site from its image. The API, review and queue are
// real. Only the registry and the executor are simulated.
const assert = require('node:assert/strict')
const { unlinkSync, writeFileSync } = require('node:fs')

module.exports = async function createSite({ p, base, report, check, sizes }) {
  const squash = (s) => s.replace(/\s+/g, ' ').trim()
  const draft = p.locator('.addSiteDraft')
  const click = (name) => draft.getByRole('button', { name, exact: true }).click()
  const field = (name) => draft.getByLabel(name, { exact: true })
  const sent = () => report.writes.filter((path) => /setup|images/.test(path)).map((path) => path.replace(/[a-f0-9-]{36}/, 'ID').slice(8))
  const create = draft.getByRole('button', { name: 'Create site and put it online', exact: true })
  const steps = async () => (await draft.locator('.flowSteps li').allInnerTexts()).map(squash)
  const form = async (domain, image) => {
    await p.goto(base + '/environments')
    await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
    await draft.getByText('Laravel', { exact: true }).click()
    await click('Docker image')
    await p.getByPlaceholder('ghcr.io/team/shop:1.0').fill(image)
    await p.getByPlaceholder('shop.example.com').fill(domain)
    await draft.getByText('Environment variables', { exact: true }).click()
    await click('Add variable')
    await field('Variable name').fill('MAIL_TOKEN')
    await field('Variable value').fill('only-for-test')
  }

  // The form shows what the tag means before anything is created.
  let from = sent().length
  await form('new.example.test', 'registry.example.com/team/app:1.0')
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  assert.equal(await draft.getByText(/Local draft|test values/i).count(), 0)
  for (const name of ['PHP version', 'Engine']) assert(await draft.getByRole('combobox', { name }).isDisabled(), name)
  await sizes('create-form', async () => {})
  assert.deepEqual(sent().slice(from), ['images/lookup'])

  // One press: a review and one submission. The page then follows the job.
  writeFileSync('/tmp/hold', '')
  await create.evaluate((b) => { b.click(); b.click() })
  await draft.getByRole('heading', { name: 'Creating new.example.test' }).waitFor()
  assert.match(p.url(), /#add-site\/progress\/[a-f0-9-]{36}$/)
  assert.deepEqual(sent().slice(from), ['images/lookup', 'environments/setup/preview', 'environments/setup'])
  assert.equal((await steps()).length, 7)
  assert(!(await p.evaluate(() => JSON.stringify([history.state, { ...localStorage }, { ...sessionStorage }]))).includes('only-for-test'))
  await sizes('create-running', async () => {})
  // Reloading finds the same job. Nothing is sent again.
  await p.reload()
  await draft.getByRole('heading', { name: /^Creating / }).waitFor()
  assert.equal(sent().length, from + 3)
  unlinkSync('/tmp/hold')
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 12000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  await check('create-done')

  // A private image stops at the form.
  from = sent().length
  await form('other.example.test', 'registry.example.com/team/app:private')
  await create.click()
  await draft.getByRole('alert').filter({ hasText: 'does not exist or is private' }).waitFor()
  assert(!sent().slice(from).some((path) => path.includes('setup')))
  assert.equal(await field('Variable value').inputValue(), 'only-for-test')
  await check('create-private-image')

  // A setup that stopped. Continue asks only for what was never saved.
  await form('stops.example.test', 'registry.example.com/team/app:1.0')
  await create.click()
  await draft.getByRole('heading', { name: 'The site didn’t go online' }).waitFor({ timeout: 12000 })
  await sizes('create-stopped', async () => {})
  const stopped = p.url()
  await click('Open site')
  await p.locator('.reviewResult').filter({ hasText: 'didn’t go online' }).waitFor()
  await check('create-stopped-site')
  await p.locator('.reviewResult').getByRole('button').first().click()
  await draft.getByRole('heading', { name: 'The site didn’t go online' }).waitFor()
  assert.equal(p.url(), stopped)
  await click('Continue')
  await field('MAIL_TOKEN').waitFor()
  assert.equal(await field('MAIL_TOKEN').getAttribute('type'), 'password')
  await sizes('create-continue', async () => {})
  await field('MAIL_TOKEN').fill('typed-again')
  await field('Operator password').fill('wrong password here')
  await click('Continue')
  const alert = draft.locator('form').getByRole('alert')
  await alert.filter({ hasText: /password/i }).waitFor()
  assert(await alert.evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight), 'the reason must be in view')
  assert.equal(await field('Operator password').inputValue(), '')
  assert.equal(await field('MAIL_TOKEN').inputValue(), 'typed-again')
  // The server asks for a short wait after a wrong password.
  const done = p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 40000 })
  for (let left = 3; left && new URL(p.url()).hash; left--) {
    await field('Operator password').fill('fixture long password')
    await click('Continue')
    const wait = await alert.filter({ hasText: /wait \d+ seconds/ }).innerText({ timeout: 2500 }).catch(() => '')
    if (!wait) break
    await p.waitForTimeout((+wait.match(/\d+/)[0] + 1) * 1000)
  }
  await done
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()

  // A server whose saved data was not upgraded shows the command instead.
  const settings = '**/api/v1/server/settings'
  await p.route(settings, (r) => r.fulfill({ json: { version: 'v0.4.1', recovery: 'confirmed', inventorySchema: 28, queueSchema: 6 } }))
  from = sent().length
  await form('new2.example.test', 'registry.example.com/team/app:1.0')
  await draft.getByText('keelstead inventory upgrade --to=29').waitFor()
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  assert(await create.isDisabled())
  await sizes('create-schema-28', async () => {})
  assert(!sent().slice(from).some((path) => path.includes('setup')))
  await p.unroute(settings)
  await p.goto(base + '/environments')
  await p.locator('.siteItem').first().waitFor()
}
