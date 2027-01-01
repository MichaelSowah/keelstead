// SPDX-License-Identifier: AGPL-3.0-only
// Create a Laravel site from its image, for everyone or as a private preview. The API, review and queue are
// real. Only the registry and the executor are simulated.
const assert = require('node:assert/strict')
const http2 = require('node:http2')
const https = require('node:https')
const { existsSync, unlinkSync, writeFileSync } = require('node:fs')

function tools({ p, base, report }) {
  const squash = (s) => s.replace(/\s+/g, ' ').trim()
  const draft = p.locator('.addSiteDraft')
  const click = (name) => draft.getByRole('button', { name, exact: true }).click()
  const field = (name) => draft.getByLabel(name, { exact: true })
  const sent = () => report.writes.filter((path) => /setup|images/.test(path)).map((path) => path.replace(/[a-f0-9-]{36}/, 'ID').slice(8))
  const create = draft.getByRole('button', { name: 'Create site and put it online', exact: true })
  // Laravel's migration is a saved command, so the password approves it once.
  const approve = () => field('Your password').fill('fixture long password')
  const steps = async () => (await draft.locator('.flowSteps li').allInnerTexts()).map(squash)
  const form = async (domain, image) => {
    await p.goto(base + '/environments')
    await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
    await draft.getByText('PHP', { exact: true }).click()
    await draft.getByRole('combobox', { name: 'Build preset' }).click()
    await p.getByRole('option', { name: 'Laravel', exact: true }).click()
    await click('Docker image')
    await p.getByPlaceholder('ghcr.io/team/shop:1.0').fill(image)
    if (domain) await p.getByPlaceholder('shop.example.com').fill(domain)
    else await draft.getByRole('button', { name: /^Private for now/ }).click()
    await draft.getByText('Environment variables', { exact: true }).click()
    await click('Add variable')
    await field('Variable name').fill('MAIL_TOKEN')
    await field('Variable value').fill('only-for-test')
  }
  return { draft, click, field, sent, create, steps, form, approve }
}

async function createSite({ p, base, report, check, sizes, signIn, launch }) {
  const { draft, click, field, sent, create, steps, form, approve } = tools({ p, base, report })

  // The form shows what the tag means before anything is created.
  let from = sent().length
  await form('new.example.test', 'registry.example.com/team/app:1.0')
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  assert.equal(await draft.getByText(/Local draft|test values/i).count(), 0)
  assert(await draft.getByRole('combobox', { name: 'PHP version' }).isDisabled())
  await sizes('create-form', async () => {})
  assert.deepEqual(sent().slice(from), ['images/lookup'])

  // One press: a review and one submission. The page then follows the job.
  const saved = p.waitForRequest((r) => r.url().endsWith('/setup/preview'))
  writeFileSync('/tmp/hold', '')
  await approve()
  await create.click({ trial: true })
  await create.evaluate((b) => { b.click(); b.click() })
  await draft.getByRole('heading', { name: 'Creating new.example.test' }).waitFor()
  assert.match(p.url(), /#add-site\/progress\/[a-f0-9-]{36}$/)
  assert.deepEqual(sent().slice(from), ['images/lookup', 'environments/setup/preview', 'environments/setup'])
  assert.equal((await steps()).length, 7)
  const commandSet = (await saved).postDataJSON()
  assert.deepEqual([commandSet.commandSet, commandSet.migrate], [{ migration: { text: 'php artisan migrate --force', limit: 15 }, commands: [] }, false])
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
  await approve()
  await create.click()
  await draft.getByRole('alert').filter({ hasText: 'does not exist or is private' }).waitFor()
  assert(!sent().slice(from).some((path) => path.includes('setup')))
  assert.equal(await field('Variable value').inputValue(), 'only-for-test')
  await check('create-private-image')

  // A setup that stopped. Continue asks only for what was never saved.
  await form('stops.example.test', 'registry.example.com/team/app:1.0')
  await approve()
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
  assert.equal(await draft.getByText('MySQL', { exact: false }).count(), 0)
  await sizes('create-continue', async () => {})
  await field('MAIL_TOKEN').fill('typed-again')
  await field('Your password').fill('wrong password here')
  await click('Continue')
  const alert = draft.locator('form').getByRole('alert')
  await alert.filter({ hasText: /password/i }).waitFor()
  assert(await alert.evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight), 'the reason must be in view')
  assert.equal(await field('Your password').inputValue(), '')
  assert.equal(await field('MAIL_TOKEN').inputValue(), 'typed-again')
  // The server asks for a short wait after a wrong password.
  const done = p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 40000 })
  for (let left = 3; left && new URL(p.url()).hash; left--) {
    await field('Your password').fill('fixture long password')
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
  await draft.getByText('keelstead inventory upgrade --to=29', { exact: true }).waitFor()
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  assert(await create.isDisabled())
  await sizes('create-schema-28', async () => {})
  assert(!sent().slice(from).some((path) => path.includes('setup')))
  await p.unroute(settings)
  await p.goto('about:blank')
  await closedBrowser({ base, report, launch })
  await p.goto(base + '/environments')
  await p.locator('.siteItem, #auth-password').first().waitFor()
  if (await p.locator('#auth-password').count()) await signIn()
  await p.locator('.siteItem').first().waitFor()
}

// The engine and a name for the database are part of the one request.
async function databaseSite({ p, base, report, check, sizes }) {
  const { draft, field, sent, create, form, click, approve } = tools({ p, base, report })
  const previews = [], from = sent().length
  p.on('request', (r) => { if (r.method() === 'POST' && r.url().endsWith('/environments/setup/preview')) previews.push(r.postData()) })
  await form('mysql.example.test', 'registry.example.com/team/app:1.0')
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  const engine = async () => {
    await draft.getByRole('combobox', { name: 'Database engine', exact: true }).click()
    await p.getByRole('option', { name: 'MySQL 8.0', exact: true }).click()
    await p.getByRole('listbox').waitFor({ state: 'detached' })
  }
  await engine()
  // A .env file: its names go into the form, its connection follows the new database.
  await click('Import .env')
  const picker = draft.locator('.envImport'), marker = 'protected-fixture-import'
  await picker.getByLabel('Choose a .env file').setInputFiles({ name: '.env', mimeType: 'text/plain', buffer: Buffer.from(
    'APP_ENV=local\nAPP_KEY=base64:' + Buffer.alloc(32, 7).toString('base64') + '\nMAIL_TOKEN="' + marker + '"\nDB_MYSQL_HOST=127.0.0.1\nEMPTY=\nCOLOR=blue # as on the page\n') })
  const listed = picker.getByRole('table', { name: 'Variables to import' })
  await listed.waitFor()
  const line = (text) => listed.locator('tbody tr').filter({ hasText: text })
  // Keelstead sets APP_ENV for a Laravel site, and the key has its own field.
  assert.equal(await line('APP_ENV').getByRole('checkbox').isChecked(), false)
  await line('MAIL_TOKEN').getByText('Replaces the value in this form.').waitFor()
  await sizes('create-import', async () => {})
  await line('COLOR').getByRole('combobox').click()
  await p.getByRole('option', { name: 'Setting', exact: true }).click()
  await picker.getByRole('button', { name: 'Add 5 variables', exact: true }).click()
  await picker.waitFor({ state: 'detached' })
  assert.equal(await draft.locator('.flowVar').count(), 4)
  await draft.locator('.flowLinked').waitFor()
  // As with a typed value, only the hidden field has it.
  assert.equal(await field('Variable value').first().getAttribute('type'), 'password')
  assert.equal(await p.evaluate((x) => [...document.querySelectorAll('*')].filter((el) => el.type !== 'password' && [...el.attributes].some((a) => a.value.includes(x)) || !el.children.length && el.textContent.includes(x)).length, marker), 0)
  assert(!(await p.evaluate(() => JSON.stringify([history.state, { ...localStorage }, { ...sessionStorage }]))).includes(marker))
  await draft.getByText('Advanced settings', { exact: true }).click()
  const name = field('Database name')
  await name.fill('Shop-1')
  await approve()
  await create.click()
  await draft.getByRole('alert').filter({ hasText: 'Database name:' }).waitFor()
  assert.equal(previews.length, 0)
  // A name in use is refused by the server. The field opens to change it.
  await name.fill('taken')
  await draft.getByText('Advanced settings', { exact: true }).click()
  await name.waitFor({ state: 'hidden' })
  await approve()
  await create.click()
  await draft.getByRole('alert').filter({ hasText: 'already used' }).waitFor()
  await name.waitFor()
  await sizes('create-mysql', async () => {})
  await name.fill('shop')
  await approve()
  await create.click()
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 12000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  assert.match(previews.at(-1), /"databaseEngine":"mysql"/)
  const asked = JSON.parse(previews.at(-1))
  assert.deepEqual(asked.variables, [{ name: 'MAIL_TOKEN', value: marker, secret: true }, { name: 'DB_MYSQL_HOST', value: '', secret: true, link: 'DB_HOST' },
    { name: 'EMPTY', value: '', secret: true }, { name: 'COLOR', value: 'blue', secret: false }])
  assert.equal(asked.encryptionKey.mode, 'existing')
  assert.match(previews.at(-1), /"databaseName":"shop"/)
  assert.equal(sent().slice(from).filter((path) => path === 'environments/setup').length, 1)
  await p.getByRole('tab', { name: 'Database', exact: true }).click()
  await p.locator('#databases tbody tr').filter({ hasText: /shop[\s\S]*Main · MySQL 8\.0/ }).waitFor()
  await check('create-mysql-done')

  // Continuing says again what MySQL cannot undo, before the password.
  await form('stops.mysql.test', 'registry.example.com/team/app:1.0')
  await draft.getByText('linux/amd64', { exact: false }).waitFor()
  await engine()
  await approve()
  await create.click()
  await draft.getByRole('heading', { name: 'The site didn’t go online' }).waitFor({ timeout: 12000 })
  await click('Continue')
  await field('Your password').waitFor()
  await draft.getByText('MySQL may keep partial table changes if a migration fails. Use the verified backup to recover.', { exact: true }).waitFor()
  await sizes('create-mysql-continue', async () => {})
}

// The whole browser is closed while the server works, not only the page. A new
// one, with a new session, finds the finished site and its only job.
async function closedBrowser({ base, report, launch }) {
  let open
  try { await reopened({ base, report, launch: async (profile) => (open = await launch(profile)) }) } finally { await open?.close() }
}
async function reopened({ base, report, launch }) {
  const domain = 'alone.example.test'
  const start = async () => {
    const ctx = await launch(report.browser + '-closed')
    const p = ctx.pages()[0] || await ctx.newPage()
    p.setDefaultTimeout(8000)
    const seen = { browser: report.browser, writes: [] }
    ctx.on('request', (r) => { if (r.method() !== 'GET') seen.writes.push(new URL(r.url()).pathname) })
    ctx.on('weberror', (issue) => report.errors.push(issue.error().message))
    await p.goto(base + '/')
    await require('./session.cjs').email(p)
    await p.getByLabel('Password', { exact: true }).fill('fixture long password')
    await p.getByRole('button', { name: 'Sign in', exact: true }).click()
    await p.locator('.workSpace').waitFor()
    return { ctx, p, seen, ...tools({ p, base, report: seen }) }
  }
  const first = await start()
  await first.form(domain, 'registry.example.com/team/app:1.0')
  await first.draft.getByText('linux/amd64', { exact: false }).waitFor()
  writeFileSync('/tmp/hold', '')
  await first.approve()
  await first.create.click()
  await first.draft.getByRole('heading', { name: 'Creating ' + domain }).waitFor()
  const job = first.p.url().match(/#add-site\/progress\/([a-f0-9-]{36})$/)[1]
  assert.deepEqual(first.sent(), ['images/lookup', 'environments/setup/preview', 'environments/setup'])
  await first.ctx.close()
  assert(!existsSync('/tmp/finished-alone'), 'the setup must still be running')
  unlinkSync('/tmp/hold')
  for (const end = Date.now() + 8000; !existsSync('/tmp/finished-alone');) {
    assert(Date.now() < end, 'the server did not finish alone')
    await new Promise((resolve) => setTimeout(resolve, 50))
  }

  const { p, sent } = await start()
  const row = p.locator('.siteItem').filter({ hasText: domain })
  await row.waitFor()
  assert.equal(await row.count(), 1)
  await p.screenshot({ path: '/results/' + report.browser + '-reopened-sites.png' })
  await row.getByRole('button', { name: domain, exact: true }).click()
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/)
  const site = p.url().slice(-36)
  await p.screenshot({ path: '/results/' + report.browser + '-reopened-site.png' })
  const jobs = await p.evaluate(async () => (await (await fetch('/api/v1/jobs')).json()).items)
  assert.deepEqual(jobs.filter((j) => j.domain === domain).map((j) => [j.id, j.operation, j.state, j.environmentId]), [[job, 'setup', 'succeeded', site]])
  // The server's own list shows that job too.
  await p.goto(base + '/server/activity')
  await p.locator('.jobs tbody tr').filter({ hasText: domain }).getByRole('button').first().click()
  assert.match(await p.locator('.dialog').innerText(), new RegExp(job))
  await p.screenshot({ path: '/results/' + report.browser + '-reopened-job.png' })
  assert.deepEqual(sent(), [])
  report.routes.push('create-closed-browser')
}

// The application behind site 18 is a sample. The proxy, the check and the
// one-use address are real.
// What the application saw of the connections it keeps open.
const kept = async () => (await fetch('http://127.0.0.1:30012')).json()

// An upload, a download and a WebSocket under way: from the browser, and from
// plain HTTP/1.1 and HTTP/2 clients with the same access.
async function busyPreview(ctx, own) {
  const page = await ctx.newPage()
  await page.goto(own + '/')
  await page.evaluate(() => {
    window.answers = {}
    const note = (name) => (r) => (window.answers[name] ||= { at: Date.now(), said: String(r.status || r) })
    // The application reads this slowly, so it lasts until it is cut off.
    fetch('/upload?name=upload', { method: 'POST', body: new Blob([new Uint8Array(80e6)]) }).then(note('upload'), note('upload'))
    fetch('/download?name=download').then((r) => r.text()).then(note('download'), note('download'))
    window.socket = new WebSocket('wss://' + location.host + '/socket?name=socket')
    window.socket.onclose = note('socket')
  })
  const cookie = (await ctx.cookies(own)).map((c) => c.name + '=' + c.value).join('; ')
  const { host, hostname } = new URL(own)
  const answers = []
  const note = (path) => (x) => answers.push(path + ' ' + (x.statusCode || x[':status'] || x.message))
  // A failed test must still be able to end, so nothing here keeps it alive.
  const plain = (method, path) => {
    const q = https.request({ host: '127.0.0.1', port: 9443, servername: hostname, method, path, headers: { host, cookie }, agent: false, rejectUnauthorized: false })
    q.on('socket', (s) => s.unref()).on('response', (r) => r.resume().on('error', () => {})).on('response', note(path)).on('error', note(path))
    return q
  }
  const session = http2.connect('https://127.0.0.1:9443', { servername: hostname, rejectUnauthorized: false }).on('error', note('HTTP/2'))
  session.unref()
  const second = (method, path) => {
    const q = session.request({ ':method': method, ':path': path, ':authority': host, cookie }, { endStream: method === 'GET' })
    return q.on('response', note(path)).on('error', note(path)).resume()
  }
  plain('GET', '/download?name=download-1.1').end()
  second('GET', '/download?name=download-2')
  // A steady trickle, so nothing waits in a buffer on the way.
  const uploads = [plain('POST', '/upload?name=upload-1.1'), second('POST', '/upload?name=upload-2')]
  const more = setInterval(() => uploads.forEach((q) => q.destroyed || q.closed || q.write(Buffer.alloc(1000))), 200).unref()
  const names = ['upload', 'download', 'socket', 'upload-1.1', 'download-1.1', 'upload-2', 'download-2']
  // All of them move data now, and none has ended.
  const moving = async () => {
    const before = (await kept()).kept
    await new Promise((r) => setTimeout(r, 1500))
    const { kept: after } = await kept()
    for (const n of names) assert(after[n] && !after[n].ended && after[n].bytes > (before[n]?.bytes || 0), n + ' is not under way: ' + JSON.stringify([after, answers, await page.evaluate(() => window.answers)]))
  }
  return {
    moving,
    // Each one is cut off within the documented 60 seconds, without finishing.
    // The application may still read what arrived from the browser before.
    async ended(since) {
      let seen, browser
      const done = (n) => (n === 'upload' ? browser.upload?.at : seen.kept[n].ended)
      do {
        await new Promise((r) => setTimeout(r, 500))
        seen = await kept()
        browser = await page.evaluate(() => window.answers)
      } while (!names.every(done) && seen.now - since < 62000)
      clearInterval(more)
      uploads.forEach((q) => q.destroy())
      session.destroy()
      const after = Object.fromEntries(names.map((n) => [n, done(n) ? (done(n) - since) / 1000 : 'still open']))
      console.log('seconds after sign-out:', JSON.stringify(after), JSON.stringify(browser), answers.join(', '), 'read', seen.kept.upload.bytes)
      for (const n of names) assert(after[n] <= 60, n + ': ' + after[n])
      assert(seen.kept.upload.bytes < 80e6 && browser.upload.said !== '200', 'the upload finished')
      await page.close()
    }
  }
}

// Put online: one confirmation, on the page of the private site.
async function publish({ p, report, sizes, name }) {
  const button = (x) => p.getByRole('button', { name: x, exact: true })
  const dialog = p.locator('.dialog')
  const domain = dialog.getByLabel('Domain')
  const result = p.locator('.reviewResult')
  const sent = () => report.writes.filter((path) => path.endsWith('/publish')).length
  const enter = async (x) => { await domain.fill(x); await dialog.getByRole('button', { name: 'Put online', exact: true }).click() }
  await result.getByRole('button', { name: 'Dismiss result' }).click()
  await button('Put online').click()
  await dialog.getByRole('heading', { name: 'Put site online?' }).waitFor()
  await dialog.getByText('It will replace the temporary address and anyone can visit over HTTPS. A .test domain stays local to this server.', { exact: false }).waitFor()
  await dialog.getByText(name, { exact: true }).waitFor()
  await sizes('publish', async () => {})
  // A name that is no domain never reaches the server.
  const before = report.writes.length
  for (const wrong of ['shop', 'https://shop.example.org', name]) {
    await enter(wrong)
    await dialog.getByRole('alert').waitFor()
  }
  assert.equal(report.writes.length, before)
  // The server refuses these. The dialog returns with what was typed.
  for (const [x, words] of [['missing.example.org', 'does not point to a server yet'], ['taken.example.org', 'Another site on this server uses this domain']]) {
    await enter(x)
    await dialog.getByRole('alert').filter({ hasText: words }).waitFor()
    assert.equal(await domain.inputValue(), x)
  }
  await sizes('publish-refused', async () => {})
  // Elsewhere is only a warning. Another domain is checked again.
  await enter('away.example.org')
  await dialog.getByText('away.example.org points to another address.', { exact: false }).waitFor()
  await sizes('publish-elsewhere', async () => {})
  await enter('missing.example.org')
  await dialog.getByRole('alert').waitFor()
  assert.equal(sent(), 0)
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
  assert.equal(await result.count(), 0)
  // No certificate: the site stays private and says so.
  await button('Put online').click()
  assert.equal(await domain.inputValue(), '')
  await enter('failed.example.org')
  await result.filter({ hasText: 'The site is still private. HTTPS did not start for the domain' }).waitFor({ timeout: 12000 })
  await p.locator('.flowBanner').getByText('This site is private').waitFor()
  await sizes('publish-failed', async () => {})
  // A lost reply repeats the same request.
  const keys = []
  const note = (r) => /\/publish$/.test(r.url()) && keys.push(r.headers()['idempotency-key'])
  p.on('request', note)
  await p.route('**/publish', (r) => r.abort(), { times: 1 })
  await button('Put online').click()
  await enter('away.example.org')
  await dialog.getByText('points to another address', { exact: false }).waitFor()
  await dialog.getByRole('button', { name: 'Put online', exact: true }).click()
  await button('Retry same request').click()
  await result.filter({ hasText: 'away.example.org is online over HTTPS.' }).waitFor({ timeout: 12000 })
  p.off('request', note)
  assert(keys.length === 2 && keys[0] === keys[1], keys.join())
  await p.getByRole('heading', { name: 'away.example.org' }).first().waitFor()
  await button('Visit site').waitFor()
  assert.equal(await p.locator('.flowBanner').count(), 0)
  assert.equal(await button('Put online').count(), 0)
  await sizes('published', async () => {})
  // The same page, also after a reload. Its history knows both names.
  await p.reload()
  await p.getByRole('heading', { name: 'away.example.org' }).first().waitFor()
  await p.locator('.flowActivity').getByText('Put site online').first().waitFor()
}

async function privateSite({ p, ctx, base, report, sizes, signIn }) {
  const { draft, field, form, approve } = tools({ p, base, report })
  // The server chooses the address.
  await form('', 'registry.example.com/team/app:1.0')
  const address = draft.locator('.previewAddress strong')
  await address.filter({ hasText: /^site-[a-f0-9]{8}\.localhost:9443$/ }).waitFor()
  const first = await address.innerText()
  await draft.getByText('can still send mail and contact external services', { exact: false }).waitFor()
  assert.equal(await draft.getByText(/local data only/).count(), 0)
  // The image lookup is a request of its own. Let it finish first.
  await draft.getByText(/^linux\/amd64/).waitFor()
  await sizes('create-private-form', async () => {})
  // The address was kept too long. The form shows a new one and keeps the rest.
  await p.route('**/api/v1/environments/setup/preview', (r) => r.fulfill({ status: 409, json: { code: 'address_expired' } }), { times: 1 })
  const preview = draft.getByRole('button', { name: 'Create private preview', exact: true })
  await approve()
  await preview.click()
  const expired = draft.getByRole('alert').filter({ hasText: 'temporary address expired' })
  await expired.waitFor()
  await p.waitForTimeout(400)
  assert(await expired.isVisible())
  const second = await address.innerText()
  assert.match(second, /^site-[a-f0-9]{8}\.localhost:9443$/)
  assert.notEqual(second, first)
  assert.equal(await field('Variable value').inputValue(), 'only-for-test')
  await approve()
  await preview.click()
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 12000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your private preview is ready.' }).waitFor()
  await p.getByRole('heading', { name: second.split(':')[0] }).first().waitFor()
  const banner = p.locator('.flowBanner')
  await banner.getByText('This site is private').waitFor()
  assert.equal(await p.getByRole('button', { name: 'Visit site', exact: true }).count(), 0)
  await sizes('private-site', async () => {})
  await publish({ p, report, sizes, name: second.split(':')[0] })

  // Open preview, through the real proxy, entry page, approval and check.
  const own = 'https://site-3f9a1c20.localhost:9443'
  await p.goto(base + '/environments/11111111-1111-4111-8111-000000000018')
  const open = banner.getByRole('button', { name: 'Open preview', exact: true })
  const opened = ctx.waitForEvent('page')
  await open.click()
  const tab = await opened
  await tab.getByText('Private application').waitFor()
  assert.equal(tab.url(), own + '/')
  assert.equal(await tab.evaluate(() => window.opener), null)
  await tab.reload()
  assert.equal(await tab.locator('pre').innerText(), 'app=1')
  // The application can start no worker, which could answer the entry page.
  assert.match(await tab.evaluate(() => navigator.serviceWorker.register('/worker.js').then(() => 'registered', (e) => e.name)), /Error/)
  assert.equal(await tab.evaluate(async () => (await navigator.serviceWorker.getRegistrations()).length), 0)
  // Opening again, from a page the application controls, approves nothing.
  const other = await ctx.browser().newContext({ ignoreHTTPSErrors: true })
  const visitor = await other.newPage()
  assert.equal((await visitor.goto(own + '/')).status(), 401)
  await visitor.evaluate((to) => window.open(to), own + '/.well-known/keelstead-preview')
  await visitor.goto(own + '/.well-known/keelstead-preview')
  await visitor.getByText('This private preview is closed. Open it again from Keelstead.').waitFor()
  assert.equal((await visitor.goto(own + '/')).status(), 401)
  await other.close()
  // The entry page fails, and the application loads in that same tab. It has no
  // way to the dashboard, which would otherwise take a digest of its choosing.
  await ctx.route('**/.well-known/keelstead-preview', (r) => r.fulfill({ status: 503, contentType: 'text/html', body: '' }), { times: 1 })
  const approvals = () => report.writes.filter((path) => path.endsWith('/open')).length
  const before = approvals()
  const failed = ctx.waitForEvent('page')
  await open.click()
  const stuck = await failed
  await stuck.waitForLoadState()
  await stuck.goto(own + '/')
  await stuck.getByText('Private application').waitFor()
  assert.equal(await stuck.evaluate(() => {
    window.opener?.postMessage({ challenge: 'A'.repeat(43) }, '*')
    return window.opener
  }), null)
  await p.waitForTimeout(700)
  assert.equal(approvals(), before)
  await stuck.close()
  // Neither side can read the other's cookies.
  const cookies = await ctx.cookies()
  for (const [n, domain] of [['__Host-keelstead', new URL(base).hostname], ['__Host-keelstead-preview', new URL(own).hostname]]) {
    const found = cookies.filter((c) => c.name === n)
    assert(found.length === 1 && found[0].domain === domain && found[0].httpOnly && found[0].secure, n + ' ' + found.length)
  }
  // A refusal says why and leaves no empty tab.
  await p.route('**/open', (r) => r.fulfill({ status: 409, json: { code: 'site_stopped' } }), { times: 1 })
  await open.click()
  await p.locator('#notice').filter({ hasText: 'This site is stopped' }).waitFor()
  await p.waitForTimeout(200)
  assert.equal(ctx.pages().filter((x) => x !== p && x !== tab).length, 0)
  // This browser already has a new secret, so the open tab must be approved again.
  assert.equal((await tab.reload()).status(), 401)
  const again = ctx.waitForEvent('page')
  await open.click()
  await (await again).getByText('Private application').waitFor()
  await (await again).close()
  assert.equal((await tab.goto(own + '/?page=2')).status(), 200)
  // Signing out of the dashboard ends the preview with the next request, and
  // what is already under way within 60 seconds.
  const busy = await busyPreview(ctx, own)
  await busy.moving()
  await busy.moving()
  const signedOut = Date.now()
  await p.getByRole('button', { name: 'Account', exact: true }).click()
  await p.getByRole('button', { name: 'Sign out', exact: true }).click()
  await p.getByLabel('Password', { exact: true }).waitFor()
  assert.equal((await tab.reload()).status(), 401)
  await tab.getByText('This private preview is closed. Open it again from Keelstead.').waitFor()
  await tab.close()
  await busy.ended(signedOut)
  assert(report.external.length && report.external.every((origin) => origin === own), report.external.join())
  report.external.length = 0
  // Firefox asks the entry page for an icon. Its policy refuses.
  report.violations = report.violations.filter(([, from]) => from !== own + '/favicon.ico')
  await signIn()
  await p.locator('.workSpace').waitFor()
}

module.exports = { createSite, databaseSite, privateSite, tools }
