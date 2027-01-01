// SPDX-License-Identifier: AGPL-3.0-only
// Databases, their users and a site's variables. The API, review, password
// check and queue are real. Only the executor is simulated.
const assert = require('node:assert/strict')
const { unlinkSync, writeFileSync } = require('node:fs')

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

  // Opened from Sites, whose list knows only a summary. Until the details are
  // read, nothing may look empty: "No databases yet" would be untrue.
  const lost = (r) => r.fulfill({ status: 503, json: { code: 'unavailable' } })
  const reads = '**/api/v1' + site + '/databases'
  await p.goto(base + '/environments')
  await p.route(reads, lost)
  await p.locator('.siteItem').filter({ hasText: 'northline.app' }).first().locator('.siteEntry').click()
  await p.waitForURL('**' + site)
  const failed = p.getByRole('heading', { name: 'Could not load this site', exact: true })
  await failed.waitFor({ timeout: 10000 })
  await p.getByRole('tab', { name: 'Database', exact: true }).click()
  await failed.waitFor()
  assert.equal(await p.locator('#databases').count(), 0)
  assert.equal(await p.getByRole('button', { name: /^(Deploy|Back up|Roll back)$/ }).count(), 0)
  await sizes('site-not-loaded', async () => {})
  await p.unroute(reads, lost)
  await p.getByRole('button', { name: 'Try again', exact: true }).click()
  await p.locator('#databases tbody tr').first().waitFor()
  await p.getByRole('button', { name: 'New database', exact: true }).waitFor()

  // The databases of a site. Files go in and out with the developer's own tool.
  await p.goto(base + site + '#database')
  const databases = p.locator('#databases')
  const users = p.locator('#database-users')
  await databases.locator('tbody tr').first().waitFor()
  assert.match((await rows(databases))[0], /^app Main · PostgreSQL 16 app_owner 342 MiB Ready\b/)
  for (const name of ['Import', 'Export']) {
    assert.equal(await databases.getByRole('button', { name, exact: true }).count(), 0, name)
  }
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
  await p.goto(base + site + '#environment')
  const env = p.locator('#variables')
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
  // A restart for another setting says that it applies the variable as well.
  const runtime = p.locator('.runtimeForm')
  await p.getByRole('tab', { name: 'Settings', exact: true }).click()
  await runtime.getByRole('button', { name: 'Edit', exact: true }).click()
  await runtime.getByLabel('Grace period', { exact: true }).fill('25')
  await runtime.getByText('A restart also applies your saved variables.').waitFor()
  await check('runtime-saved-variables')
  await runtime.getByRole('button', { name: 'Cancel', exact: true }).click()
  await p.getByRole('tab', { name: 'Environment', exact: true }).click()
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
  await require('./session.cjs').rest()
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

  // A .env file of 140 variables: checked in the page, then saved in one request.
  const filler = Array.from({ length: 130 }, (_, i) => 'FEATURE_' + String(i).padStart(3, '0') + '=' + marker + i)
  const file = ['APP_NAME="Sample shop"', 'APP_ENV=local', 'API_URL=http://localhost:8000', 'DB_PGSQL_HOST=127.0.0.1', 'DB_PGSQL_PASSWORD="' + marker + '"',
    'DB_HOST=127.0.0.1', 'PRIVATE_KEY="one', 'two"', 'GREETING="Hello ${APP_NAME}"  # for the home page', 'EMPTY=', ...filler].join('\n')
  const picker = env.locator('.envImport')
  const listed = picker.getByRole('table', { name: 'Variables to import' })
  const load = async (text) => {
    await env.getByRole('button', { name: 'Import .env', exact: true }).click()
    await picker.getByLabel('Choose a .env file').setInputFiles({ name: '.env', mimeType: 'text/plain', buffer: Buffer.from(text) })
    await listed.waitFor()
  }
  const line = (name) => listed.locator('tbody tr').filter({ hasText: name })
  let writes = sent('env-set'), reviews = sent('env-set/preview')
  await env.getByRole('button', { name: 'Import .env', exact: true }).click()
  await sizes('import-start', async () => {})
  await picker.locator('textarea').fill('not a variable')
  await picker.getByRole('button', { name: 'Continue', exact: true }).click()
  await picker.getByRole('alert').waitFor()
  await picker.getByRole('button', { name: 'Close import', exact: true }).click()
  await p.waitForFunction(() => document.activeElement?.textContent.trim() === 'Import .env')
  await load(file)
  await picker.getByText('Line 7: PRIVATE_KEY has more than one line, which a variable cannot hold.').waitFor()
  // The names of the site's own database keep the values Keelstead gives them.
  assert.equal(await line(/^\s*DB_HOST/).getByRole('checkbox').isChecked(), false)
  await line('APP_ENV').getByText('Replaces the saved value.').waitFor()
  await line('API_URL').getByText('Points to your own computer.').waitFor()
  await line('DB_PGSQL_HOST').getByText('From the database', { exact: true }).waitFor()
  assert(!(await picker.innerText()).includes(marker))
  assert(!(await p.content()).includes(marker), 'a value of the file is in the page')
  await sizes('import-list', async () => {})
  await picker.getByRole('checkbox', { name: /^Show only the/ }).click()
  await line('GREETING').waitFor({ state: 'detached' })
  await check('import-to-check')
  await picker.getByRole('checkbox', { name: /^Show only the/ }).click()
  await line('GREETING').getByRole('combobox').click()
  await p.getByRole('option', { name: 'Setting', exact: true }).click()
  const count = Number((await picker.getByText(/variables chosen/).innerText()).split(' ')[0])
  assert.equal(count, 137)
  await asks('', true, env)
  const reviewed = p.waitForRequest((r) => r.url().endsWith('/env-set/preview'))
  const saved = p.waitForRequest((r) => r.url().endsWith('/env-set'))
  await picker.getByRole('button', { name: 'Save for later', exact: true }).click()
  const list = (await reviewed).postDataJSON().variables
  assert.equal(list.length, count)
  assert.deepEqual(list.find((v) => v.name === 'DB_PGSQL_PASSWORD'), { name: 'DB_PGSQL_PASSWORD', kind: 'secret', mode: 'add', link: 'DB_PASSWORD' })
  assert.equal(list.find((v) => v.name === 'APP_ENV').mode, 'replace')
  assert.equal((await saved).postDataJSON().count, count)
  assert(!(await saved).postData().includes(marker), 'the second request repeats a value')
  await picker.waitFor({ state: 'detached' })
  await state.filter({ hasText: 'Saved 137 variables.' }).waitFor({ timeout: 12000 })
  const above = async (a, b) => (await a.boundingBox()).y < (await b.boundingBox()).y
  assert(await above(state.filter({ hasText: 'Saved 137 variables.' }), env.locator('tbody')), 'the message is under the list')
  assert.deepEqual([sent('env-set') - writes, sent('env-set/preview') - reviews], [1, 1])
  assert.equal(await kept(marker), false)
  // A long list comes in pages and can be searched.
  assert.equal((await rows(env)).length, 25)
  await sizes('variables-many', async () => {})
  await env.getByLabel('Search variables').fill('greet')
  assert.match((await rows(env)).join(), /^GREETING Hello Sample shop Setting Pending/)
  await env.getByLabel('Search variables').fill('pgsql')
  assert.equal((await rows(env)).filter((r) => /From the site’s database/.test(r)).length, 2)
  await row(env, 'DB_PGSQL_HOST').getByRole('button', { name: 'Edit', exact: true }).click()
  await dialog().getByText('Filled from DB_HOST of the site’s database. A value you enter here replaces that.').waitFor()
  await dialog().getByRole('button', { name: 'Close', exact: true }).click()
  await closed()
  await env.getByLabel('Search variables').fill('')
  // A lost answer: the same button repeats the same request.
  writes = sent('env-set/preview')
  await lose(true)
  await load('LOST_ONE=1\nLOST_TWO=2')
  await asks('', true, env)
  await picker.getByRole('button', { name: 'Save for later', exact: true }).click()
  await picker.getByRole('alert').waitFor()
  assert.equal(await picker.getByLabel('Operator password').count(), 0)
  await check('import-lost')
  await picker.getByRole('button', { name: 'Retry same request', exact: true }).click()
  await picker.waitFor({ state: 'detached' })
  await state.filter({ hasText: 'Saved 2 variables.' }).waitFor({ timeout: 12000 })
  assert.equal(sent('env-set/preview') - writes, 1)
  assert.equal(await p.evaluate(() => sessionStorage.getItem('keelstead.setting-request')), null)

  // Another page while the import is being saved: it goes on.
  await p.route('**/env-set/preview', async (route) => { await new Promise((done) => setTimeout(done, 1500)); await route.continue() }, { times: 1 })
  await load('LEFT_ONE=1\nLEFT_TWO=2')
  await asks('', true, env)
  await picker.getByRole('button', { name: 'Save for later', exact: true }).click()
  await p.getByRole('tab', { name: 'Domains', exact: true }).click()
  await picker.waitFor({ state: 'detached' })
  await p.getByRole('tab', { name: 'Environment', exact: true }).click()
  await env.getByLabel('Search variables').fill('LEFT_')
  await row(env, 'LEFT_TWO').waitFor({ timeout: 12000 })
  assert.equal((await rows(env)).length, 2)
  await env.getByLabel('Search variables').fill('')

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
    await env.getByLabel('Search variables').fill(name)
    if (accepted) await row(env, name).waitFor({ timeout: 12000 })
    else assert.equal(await row(env, name).count(), 0)
  }

  // A waiting change shows its progress here, and a reload finds it again.
  await p.goto(base + other + '#environment')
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
