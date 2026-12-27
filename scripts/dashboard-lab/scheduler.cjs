// SPDX-License-Identifier: AGPL-3.0-only
// Turn the Laravel scheduler on in the form, or leave it off. The server must
// get that choice and the new site must show it.
const assert = require('node:assert/strict')
const { tools } = require('./create-site.cjs')

module.exports = async function scheduler({ p, base, report, check }) {
  const { draft, create, form, approve } = tools({ p, base, report })
  for (const on of [true, false]) {
    await form((on ? 'cron' : 'plain') + '.example.test', 'registry.example.com/team/app:1.0')
    await draft.getByText('linux/amd64', { exact: false }).waitFor()
    await draft.getByText('Advanced settings', { exact: true }).click()
    const box = draft.getByRole('checkbox', { name: 'Run the Laravel scheduler', exact: true })
    assert.equal(await box.getAttribute('aria-checked'), 'false', 'off until it is asked for')
    if (on) await box.click()
    assert.equal(await box.getAttribute('aria-checked'), String(on))
    if (on) await check('create-scheduler')

    // The review carries the form. The setup that follows names only that review.
    const sent = p.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/environments/setup/preview'))
    await approve()
    await create.click()
    assert.equal(/"scheduler":true/.test((await sent).postData()), on)
    await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 12000 })
    await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()

    await p.getByRole('tab', { name: 'Workers & Cron', exact: true }).click()
    const panel = p.locator('#scheduler')
    await panel.locator('.panel-toggle').click()
    if (on) await panel.locator('tbody tr').filter({ hasText: /Laravel scheduler[\s\S]*Running/ }).waitFor()
    else await panel.getByRole('button', { name: 'Enable', exact: true }).first().waitFor()
    assert.equal(await panel.getByText('Running', { exact: true }).count(), on ? 1 : 0)
    if (on) await check('create-scheduler-running')
  }
}
