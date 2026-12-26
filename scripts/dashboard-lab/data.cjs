// SPDX-License-Identifier: AGPL-3.0-only
// Databases, their users and a site's variables. The API, review, password
// check and queue are real. Only the executor is simulated.
const assert = require('node:assert/strict')
const { readdirSync, readFileSync, unlinkSync, writeFileSync } = require('node:fs')
const { gunzipSync } = require('node:zlib')

module.exports = async function data({ p, base, site, report, check, sizes, dialog, asks }) {
  const squash = (s) => s.replace(/\s+/g, ' ').trim()
  const other = site.slice(0, -1) + '1'
  const inside = (name) => dialog().getByRole('button', { name, exact: true })
  const field = (name) => dialog().getByLabel(name, { exact: true })
  const closed = () => dialog().waitFor({ state: 'detached' })
  const start = report.writes.length
  const sent = (action) => report.writes.slice(start).filter((path) => path.endsWith('/' + action)).length
  const rows = async (panel) => (await panel.locator('tbody tr').allInnerTexts()).map(squash)
  const row = (panel, name) => panel.locator('tbody tr').filter({ hasText: name })
  const opened = async (panel) => {
    const toggle = panel.locator('.panel-toggle')
    if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click()
    await panel.locator('tbody tr').first().waitFor()
  }
  const kept = (secret) => p.evaluate((x) => JSON.stringify([history.state, { ...localStorage }, { ...sessionStorage }]).includes(x), secret)
  const choose = async (name, option) => {
    await dialog().getByRole('combobox', { name, exact: true }).click()
    await p.getByRole('option', { name: option, exact: true }).click()
    await p.getByRole('listbox').waitFor({ state: 'detached' })
  }

  // The databases of a site. Import waits for its server part.
  await p.goto(base + site + '#database')
  const databases = p.locator('#databases')
  const users = p.locator('#database-users')
  await databases.locator('tbody tr').first().waitFor()
  assert.match((await rows(databases))[0], /^app Main · PostgreSQL 16 app_owner 342 MiB Ready\b/)
  const importing = databases.getByRole('button', { name: 'Import', exact: true })
  assert(await importing.isDisabled())
  assert.equal(await importing.getAttribute('title'), 'Not connected yet')

  // An export. Its second part is lost once and asked for again. The window is
  // closed meanwhile, so the page of the site shows the rest.
  const part = '**/api/v1/jobs/*/export/parts/1'
  let lost = 0
  let release
  const held = new Promise((done) => { release = done })
  await p.route(part, async (r) => {
    if (lost++) return r.fallback()
    await held
    return r.abort()
  })
  await databases.getByRole('button', { name: 'Export', exact: true }).click()
  await dialog().getByText(/The site stays online/).waitFor()
  await inside('Prepare export').click()
  assert.equal(sent('database-export/preview'), 0, 'the password is asked for first')
  await asks('', true)
  await sizes('database-export', async () => {})
  await inside('Prepare export').click()
  await dialog().getByText(/^Downloading 1 MiB of 2\.\d MiB…$/).waitFor({ timeout: 12000 })
  await check('database-exporting')
  assert.equal(readdirSync('/tmp/exports').length, 1)
  await dialog().getByRole('button', { name: 'Close', exact: true }).click()
  await closed()
  const transfer = p.locator('.transferStatus')
  await transfer.getByText(/^Downloading 1 MiB/).waitFor()
  await sizes('database-export-running', async () => {})
  const [download] = await Promise.all([p.waitForEvent('download'), release()])
  assert.match(download.suggestedFilename(), /^app-\d{4}-\d\d-\d\d\.sql\.gz$/)
  const text = gunzipSync(readFileSync(await download.path())).toString()
  assert.deepEqual([text.length, /^-- Example database\n-- [0-9a-f]+\n$/.test(text)], [24 + (5 << 20), true])
  await transfer.getByText('app · Download started', { exact: true }).waitFor()
  assert.equal(lost, 2)
  await p.unroute(part)
  for (let i = 0; readdirSync('/tmp/exports').length; i++) {
    assert(i < 50, 'the server kept its copy')
    await p.waitForTimeout(100)
  }
  await check('database-exported')
  await transfer.getByRole('button', { name: 'Dismiss result for app', exact: true }).click()
  await transfer.waitFor({ state: 'detached' })

  // One that would lose a protection names it, here and on the job's page.
  writeFileSync('/tmp/refuse', '')
  await databases.getByRole('button', { name: 'Export', exact: true }).click()
  await asks('', true)
  await inside('Prepare export').click()
  const refusal = /The policy members_only on public\.subscriptions \(app_app\) depends on the account in brackets\.[\s\S]*Nothing was copied\./
  await dialog().getByText(refusal).waitFor({ timeout: 12000 })
  await sizes('database-export-refused', async () => {})
  unlinkSync('/tmp/refuse')
  await dialog().getByRole('button', { name: 'Close', exact: true }).click()
  await closed()
  await p.goto(base + '/server/activity')
  await p.locator('.jobs').waitFor()
  await p.locator('.jobs').getByRole('button', { name: 'Details' }).first().click()
  await dialog().getByText(refusal).waitFor()
  await inside('Close').click()
  await closed()
  await p.getByRole('tab', { name: 'Audit trail', exact: true }).click()
  const trail = p.locator('.records tbody tr')
  await trail.filter({ hasText: 'Database download completed' }).waitFor()
  const downloads = (await rows(p.locator('.records'))).filter((r) => r.startsWith('Database download'))
  assert.deepEqual(downloads.map((r) => r.split(' ', 3).join(' ')), ['Database download completed', 'Database download started'])
  await trail.filter({ hasText: 'Database download started' }).getByRole('button', { name: 'Details' }).click()
  await dialog().getByText('Database download started', { exact: true }).waitFor()
  await check('database-download-audit')
  await inside('Done').click()
  await closed()
  await p.goto(base + site + '#database')
  await databases.locator('tbody tr').first().waitFor()

  await databases.getByRole('button', { name: 'Connect', exact: true }).click()
  await dialog().getByText('Connection variables', { exact: true }).waitFor()
  const connection = await dialog().innerText()
  assert.match(connection, /app · Main[\s\S]*PostgreSQL 16[\s\S]*app_owner[\s\S]*app_app[\s\S]*Private socket[\s\S]*DATABASE_URL/)
  await check('database-connect')
  await inside('Done').click()
  await closed()
  const fromComputer = async (name, port, socket, tls, screen) => {
    await row(databases, name + '_owner').getByRole('button', { name: 'Connect', exact: true }).click()
    await inside('Your computer').click()
    const text = squash(await dialog().innerText())
    assert(text.includes('ssh -N -L 127.0.0.1:' + port + ':/run/' + socket + ' operator@server.example'), text)
    assert(text.includes('Host 127.0.0.1 Port ' + port + ' Database ' + name + ' SSL / TLS ' + tls), text)
    await sizes(screen, async () => {})
    await inside('Done').click()
    await closed()
  }
  await fromComputer('app', 15432, 'postgresql/.s.PGSQL.5432', 'Off or prefer', 'connect-postgresql')

  // A new database on MySQL. A name that is in use is refused beside its field.
  await databases.getByRole('button', { name: 'New database', exact: true }).click()
  await field('Database name').fill('taken')
  await sizes('database-form', async () => {})
  await inside('Create database').click()
  await dialog().locator('#db-name-error').waitFor()
  assert.equal(sent('database-create'), 0)
  await field('Database name').fill('reports')
  assert.equal(await field('Owner').inputValue(), 'reports_owner')
  await choose('Engine', 'MySQL 8.0')
  await asks('', false)
  await inside('Create database').click()
  await dialog().getByRole('heading', { name: 'Database created' }).waitFor({ timeout: 12000 })
  assert.match(await dialog().innerText(), /MySQL 8\.0[\s\S]*REPORTS_DB_HOST/)
  assert.equal(sent('database-create'), 1)
  await check('database-created')
  await inside('Done').click()
  await closed()
  await row(databases, 'reports').filter({ hasText: 'Restart required' }).waitFor()
  assert.match((await rows(databases))[0], /^app Main/)
  await fromComputer('reports', 13306, 'mysqld/mysqld.sock', 'On', 'connect-mysql')

  // Users. A generated password is shown once and kept nowhere.
  await opened(users)
  const once = async (screen) => {
    const code = dialog().locator('.dbPassword code')
    await code.waitFor({ timeout: 12000 })
    const secret = await code.innerText()
    assert.match(secret, /^[A-Za-z0-9]{32}$/)
    await check(screen)
    assert.equal(await kept(secret), false)
    await inside('Done').click()
    await closed()
    assert(!(await p.content()).includes(secret))
    return secret
  }
  await users.getByRole('button', { name: 'Add user', exact: true }).click()
  await choose('Database', 'reports')
  await field('Username').fill('report_reader')
  await sizes('database-user-form', async () => {})
  await inside('Add user').click()
  assert.equal(sent('database-user-add/preview'), 0, 'the password is asked for first')
  await asks('', true)
  await inside('Add user').click()
  const first = await once('database-user-added')
  await row(users, 'report_reader').filter({ hasText: /reports[\s\S]*Read only/ }).waitFor()
  await row(users, 'report_reader').getByRole('button', { name: 'Change password', exact: true }).click()
  await asks('', true)
  await inside('Change password').click()
  assert.notEqual(await once('database-user-password'), first)
  await row(users, 'report_reader').getByRole('button', { name: 'Remove', exact: true }).click()
  await asks('', false)
  await inside('Remove user').click()
  await dialog().getByText(/connections for report_reader are closed/).waitFor({ timeout: 12000 })
  await inside('Done').click()
  await closed()
  await row(users, 'report_reader').waitFor({ state: 'detached' })
  // The site's own password is never shown.
  await row(users, 'app_app').getByRole('button', { name: 'Change password', exact: true }).click()
  await asks('', false)
  await inside('Change password').click()
  await dialog().getByText(/The site is using the new password/).waitFor({ timeout: 12000 })
  assert.equal(await dialog().locator('.dbPassword').count(), 0)
  await inside('Done').click()
  await closed()

  // MySQL that is not installed keeps its choice visible, with the command.
  const services = '**/api/v1/server/services'
  const answer = await p.evaluate(async () => (await fetch('/api/v1/server/services')).json())
  answer.services = answer.services.filter((v) => v.name !== 'mysql')
  answer.databaseEngines[1] = { name: 'mysql', engine: 'mysql-8.0', version: '', available: false, reason: 'not_installed', command: 'keelstead database install mysql' }
  const without = (r) => r.fulfill({ json: answer })
  await p.route(services, without)
  await databases.getByRole('button', { name: 'New database', exact: true }).click()
  await dialog().getByText('keelstead database install mysql').waitFor()
  await sizes('mysql-not-installed', async () => {})
  await inside('Cancel').click()
  await closed()
  await p.goto(base + '/server#settings')
  await p.getByRole('tab', { name: 'Database servers', exact: true }).click()
  await p.locator('.records tbody tr').filter({ hasText: /Local MySQL[\s\S]*Not installed/ }).waitFor()
  await check('server-mysql-missing')
  await p.unroute(services, without)

  // An unfinished setup says so on every page of its site.
  await p.goto(base + site.slice(0, -1) + '5')
  await p.locator('.databaseNotice').waitFor()
  await p.locator('.databaseNotice').getByRole('button', { name: 'Open Database', exact: true }).click()
  await p.locator('.databaseNotice').getByRole('button', { name: /^Continue setup/ }).waitFor()
  await check('database-unfinished')

  // Variables: a setting is readable, a secret never is.
  await p.goto(base + site + '#settings')
  const env = p.locator('#environment')
  const state = env.locator('.reviewEnvironment')
  await opened(env)
  assert.deepEqual(await rows(env), ['APP_ENV production Setting In use Edit Remove', 'APP_KEY •••••••• Secret In use Edit Remove'])
  const marker = 'protected-fixture-' + Date.now()
  const add = async (name, value, button, type) => {
    await env.getByRole('button', { name: 'Add variable', exact: true }).click()
    await field('Name').fill(name)
    if (type) await choose('Type', type)
    await field('Value').fill(value)
    await asks('', true)
    await inside(button).click()
  }
  await env.getByRole('button', { name: 'Add variable', exact: true }).click()
  await field('Name').fill('APP_ENV')
  await field('Value').fill('x')
  await asks('', true)
  await inside('Save for later').click()
  await dialog().getByRole('alert').filter({ hasText: 'already exists' }).waitFor()
  await sizes('variable-form', async () => {})
  assert.equal(sent('env-set/preview'), 0)
  await dialog().getByRole('button', { name: 'Close', exact: true }).click()
  await closed()

  // Saved for later: the running site keeps its settings until a restart.
  await add('APP_TOKEN', marker, 'Save for later')
  await closed()
  await state.filter({ hasText: /Restart required[\s\S]*Saved APP_TOKEN\.[\s\S]*still uses the previous settings/ }).waitFor({ timeout: 12000 })
  await row(env, 'APP_TOKEN').filter({ hasText: /••••[\s\S]*Secret[\s\S]*Pending/ }).waitFor()
  assert.equal(await kept(marker), false)
  assert(!(await p.content()).includes(marker))
  await sizes('variable-saved', async () => {})
  await state.getByRole('button', { name: 'Restart now', exact: true }).click()
  await state.waitFor({ state: 'detached', timeout: 12000 })
  await row(env, 'APP_TOKEN').filter({ hasText: 'In use' }).waitFor()
  assert.equal(sent('restart'), 1)

  // Saved with a restart, in one request.
  await add('APP_REGION', 'eu-west', 'Save and restart', 'Setting')
  await closed()
  await state.filter({ hasText: 'Restart complete. All saved variables are in use.' }).waitFor({ timeout: 12000 })
  await row(env, 'APP_REGION').filter({ hasText: /eu-west[\s\S]*Setting[\s\S]*In use/ }).waitFor()
  assert.equal(sent('restart'), 1)
  await check('variable-restarted')

  // A wrong password keeps the form and its value.
  await row(env, 'APP_REGION').getByRole('button', { name: 'Edit', exact: true }).click()
  assert.equal(await field('Value').inputValue(), 'eu-west')
  await field('Value').fill('eu-north')
  await field('Operator password').fill('not the password at all')
  await inside('Save for later').click()
  await dialog().getByRole('alert').filter({ hasText: /Password incorrect/ }).waitFor()
  assert.equal(await field('Value').inputValue(), 'eu-north')
  // The server asks for a short pause after a wrong password.
  await p.waitForTimeout(1500)
  await asks('', true)
  await inside('Save for later').click()
  await closed()
  await row(env, 'APP_REGION').filter({ hasText: /eu-north[\s\S]*Pending/ }).waitFor({ timeout: 12000 })
  await row(env, 'APP_REGION').getByRole('button', { name: 'Remove', exact: true }).click()
  await asks('', true)
  await inside('Remove without restarting').click()
  await closed()
  await row(env, 'APP_REGION').waitFor({ state: 'detached', timeout: 12000 })

  // The answer is lost after the server accepted. The same button repeats the
  // same request, without the password and without a second change.
  const url = base + '/api/v1' + site + '/env-set'
  const lose = (accepted) => p.evaluate(({ url, accepted }) => {
    const send = window.fetch
    window.fetch = async (...args) => {
      if (new URL(args[0], location.href).href !== url) return send(...args)
      window.fetch = send
      if (accepted) await send(...args)
      throw new TypeError('Simulated loss')
    }
  }, { url, accepted })
  await lose(true)
  await add('LOST_REPLY', marker, 'Save for later')
  await dialog().getByRole('alert').waitFor()
  assert.equal(await dialog().getByLabel('Operator password').count(), 0)
  await check('variable-lost')
  await inside('Save for later').click()
  await closed()
  await state.filter({ hasText: 'Saved LOST_REPLY.' }).waitFor({ timeout: 12000 })
  assert.equal((await rows(env)).filter((r) => r.startsWith('LOST_REPLY')).length, 1)
  assert.equal(await p.evaluate(() => sessionStorage.getItem('keelstead.setting-request')), null)

  // Leaving the form keeps a reminder that survives a reload.
  for (const accepted of [true, false]) {
    const name = accepted ? 'FOUND_LATER' : 'NEVER_SENT'
    await lose(accepted)
    await add(name, marker, 'Save for later')
    await dialog().getByRole('alert').waitFor()
    await dialog().getByRole('button', { name: 'Close', exact: true }).click()
    await closed()
    assert.equal(await kept(marker), false)
    await p.reload()
    await opened(env)
    await state.filter({ hasText: 'Unconfirmed variable change' }).getByRole('button', { name: 'Find original job', exact: true }).click()
    if (!accepted) {
      await state.filter({ hasText: 'No job found yet' }).waitFor()
      await check('variable-not-found')
      await state.getByRole('button', { name: 'Dismiss reminder', exact: true }).click()
    }
    await state.filter({ hasText: 'Unconfirmed variable change' }).waitFor({ state: 'detached' })
    if (accepted) await row(env, name).waitFor({ timeout: 12000 })
    else assert.equal(await row(env, name).count(), 0)
  }

  // A waiting change shows its progress here, and a reload finds it again.
  await p.goto(base + other + '#settings')
  await opened(env)
  writeFileSync('/tmp/hold', '')
  await add('HELD', marker, 'Save for later')
  await closed()
  await state.locator('.spin').waitFor()
  await p.reload()
  await opened(env)
  await state.locator('.spin').waitFor()
  await check('variable-waiting')
  unlinkSync('/tmp/hold')
  await row(env, 'HELD').waitFor({ timeout: 25000 })
  report.routes.push('data')
}
