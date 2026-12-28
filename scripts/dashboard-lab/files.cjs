// SPDX-License-Identifier: AGPL-3.0-only
// PHP sites from files. Uploads, reviews and the queue are real. GitHub,
// Composer and the executor are simulated: the name of a ZIP or repository
// chooses what its check says.
const assert = require('node:assert/strict')
const { existsSync, unlinkSync, writeFileSync } = require('node:fs')

const zip = (name, size = 250000) => ({ name, mimeType: 'application/zip', buffer: Buffer.alloc(size, 'PK') })
const hold = '/tmp/hold-check'

module.exports = async function files(lab) {
  try {
    const zipped = await zipSite(lab)
    const git = await gitSite(lab)
    await updateGit(lab, git)
    await rollback(lab, git)
    await updateZip(lab, zipped)
    await sourceAndFolders(lab, zipped)
    await phpVersion(lab, zipped)
    await staging(lab, git)
    await keptWarnings(lab)
  } finally {
    if (existsSync(hold)) unlinkSync(hold)
  }
}

function addSite({ p, base, report }) {
  const draft = p.locator('.addSiteDraft')
  const button = (name) => draft.getByRole('button', { name, exact: true })
  const field = (name) => draft.getByLabel(name, { exact: true })
  const sent = () => report.writes.map((path) => path.replace(/[a-f0-9-]{36}/g, 'ID').slice(8)).filter((path) => /^files|setup/.test(path))
  const open = async (source) => {
    await p.goto(base + '/environments')
    await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
    await draft.getByText('PHP', { exact: true }).click()
    await button(source).click()
  }
  const alert = (text) => draft.getByRole('alert').filter({ hasText: text }).waitFor()
  return { draft, button, field, sent, open, alert, choose: (file) => draft.getByLabel('Choose ZIP archive').setInputFiles(file) }
}

async function zipSite({ p, base, report, check, sizes }) {
  const { draft, button, field, sent, open, alert, choose } = addSite({ p, base, report })
  const create = button('Create site and put it online')
  await open('Upload files')
  assert.equal(await draft.getByText('Not connected yet').count(), 0)
  assert.equal(await draft.getByText('Local draft').count(), 0)
  assert(await button('Check files').isDisabled())
  assert(await create.isDisabled())

  // A wrong file is named and never sent.
  let from = sent().length
  await choose(zip('notes.txt'))
  await alert('notes.txt')
  await choose(zip('nothing.zip', 0))
  await alert('nothing.zip')
  assert.deepEqual(sent().slice(from), [])

  // A lost connection keeps what has arrived. Continue sends the rest.
  const second = '**/api/v1/files/uploads/*/pieces/1'
  await p.route(second, (r) => r.abort())
  await choose(zip('harmful.zip'))
  await button('Continue').waitFor({ timeout: 30000 })
  await draft.getByText('96 KiB of 245 KiB').waitFor()
  assert(await button('Check files').isDisabled())
  await check('files-upload-lost')
  await p.unroute(second)
  from = sent().length
  await button('Continue').click()
  await button('Remove ZIP').waitFor()
  assert.deepEqual(sent().slice(from), ['files/uploads/ID/pieces/1', 'files/uploads/ID/pieces/2', 'files/uploads/ID/finish'])

  // A refusal names the package. What it says is only text.
  await button('Check files').click()
  await alert('acme/x')
  await alert('It sends <b>secrets</b> to a stranger.')
  await alert('Your site is unchanged.')
  assert(await create.isDisabled())
  await sizes('files-refused', async () => {})

  // An unsafe archive, and a code that this dashboard does not know.
  await choose(zip('broken.zip'))
  await button('Remove ZIP').waitFor()
  await button('Check files').click()
  await alert('../<img src=x>.php')
  await choose(zip('strange.zip'))
  await button('Remove ZIP').waitFor()
  await button('Check files').click()
  await alert('The file check failed. Try again.')
  assert.equal(await draft.getByText('some_new_code').count(), 0)
  await choose(zip('helper.zip'))
  await button('Remove ZIP').waitFor()
  await button('Check files').click()
  await draft.getByText('systemctl enable --now keelstead-archive.socket').waitFor()

  // The check shows its steps and can be stopped.
  await choose(zip('shop.zip'))
  await button('Remove ZIP').waitFor()
  writeFileSync(hold, '')
  await button('Check files').click()
  await draft.locator('.projectCheck .spin').waitFor()
  await sizes('files-checking', async () => {})
  // It goes on while nobody looks.
  from = sent().length
  await p.goto(base + '/environments')
  await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
  await draft.locator('.projectCheck .spin').waitFor()
  assert.deepEqual(sent().slice(from), [])
  await button('Stop').click()
  await draft.getByText('Check stopped. Your site is unchanged.').waitFor()
  unlinkSync(hold)

  // What the check found fills the form. A checked ZIP goes online.
  await button('Check files').click()
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await draft.getByText('14,812 files').first().waitFor()
  await draft.getByRole('heading', { name: 'Add Laravel site' }).waitFor()
  await draft.getByText('MAIL_HOST').first().waitFor()
  await p.getByPlaceholder('shop.example.com').fill('zip.example.test')
  await draft.getByText('Commands', { exact: true }).click()
  await draft.getByText('Advanced settings', { exact: true }).click()
  assert.equal(await field('Folder 1').inputValue(), 'storage')
  await button('Add variables').click()
  await field('Variable value').first().fill('only-for-test')
  await sizes('files-ready', async () => {})

  // Leaving is safe. Whoever comes back finds the check and the form, without
  // the values of variables. Nothing is sent or removed.
  from = sent().length
  const again = async () => {
    await draft.getByText('Files checked', { exact: true }).waitFor()
    assert.equal(new URL(p.url()).hash, '#add-site/configure')
    assert.equal(await p.getByPlaceholder('shop.example.com').inputValue(), 'zip.example.test')
    assert.equal(await field('Variable name').first().inputValue(), 'MAIL_HOST')
    assert.equal(await field('Variable value').first().inputValue(), '')
    await button('Remove ZIP').waitFor()
  }
  assert(!(await p.evaluate(() => JSON.stringify({ ...sessionStorage, ...localStorage }))).includes('only-for-test'))
  await p.locator('.main-nav').getByText('Server', { exact: true }).click()
  await draft.waitFor({ state: 'detached' })
  await p.goto(base + '/environments')
  await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
  await again()
  await p.reload()
  await again()
  assert.deepEqual(sent().slice(from), [])
  await draft.locator('summary').filter({ hasText: 'Environment variables' }).click()
  await field('Variable value').first().fill('only-for-test')
  for (const name of ['MAIL_HOST', 'APP_KEY']) assert.equal(await draft.getByText('not set for this site: ' + name).count(), 0)
  const review = p.waitForRequest((r) => r.url().endsWith('/environments/setup/preview'))
  from = sent().length
  await field('Operator password').fill('fixture long password')
  await create.click()
  const body = (await review).postDataJSON()
  assert.match(body.preparedId, /^[a-f0-9-]{36}$/)
  assert.deepEqual([body.image, body.digest], [undefined, undefined])
  assert.deepEqual(body.commandSet.fileCommands, [{ text: 'php artisan package:discover', limit: 5 }])
  assert.deepEqual(body.writableFolders.map((r) => r.path), ['storage', 'bootstrap/cache'])
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  // The site has its own copy of the files, so the ZIP goes away at once.
  assert.deepEqual(sent().slice(from), ['environments/setup/preview', 'environments/setup', 'files/uploads/ID/cancel'])
  await check('files-online')
  return new URL(p.url()).pathname
}

async function gitSite({ p, base, report, check, sizes }) {
  const { draft, button, field, sent, open } = addSite({ p, base, report })
  const repository = draft.getByPlaceholder('owner/name')
  await open('Repository')
  assert(await button('Check files').isDisabled())
  // GitHub does not say whether a repository is missing or private.
  await repository.fill('team/secret-shop')
  await button('Check files').click()
  await draft.getByText('GitHub does not show private repositories without a token.').waitFor()
  assert(await button('Check again').isEnabled())
  await sizes('files-private-repository', async () => {})

  // Another repository starts again. The address of its page works too.
  await repository.fill('https://github.com/team/shop')
  await draft.getByText('GitHub does not show private repositories without a token.').waitFor({ state: 'detached' })
  await draft.getByPlaceholder('Default branch').fill('main')
  const asked = p.waitForRequest((r) => r.url().endsWith('/files/checks') && r.method() === 'POST')
  await button('Check files').click()
  assert.deepEqual((await asked).postDataJSON(), { source: 'git', repository: 'team/shop', branch: 'main', phpVersion: '8.5' })
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await draft.getByText(/Add gift cards · Sam Lee/).waitFor()
  await p.getByPlaceholder('shop.example.com').fill('git.example.test')
  await field('Operator password').fill('fixture long password')
  const from = sent().length
  await button('Create site and put it online').click()
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  assert.deepEqual(sent().slice(from), ['environments/setup/preview', 'environments/setup'])
  return new URL(p.url()).pathname
}

// Deploy update of a site from files, from its Overview.
function updating({ p, base, report }, site) {
  const form = p.locator('.flowNarrow')
  const button = (name) => form.getByRole('button', { name, exact: true })
  const sent = () => report.writes.map((path) => path.replace(/[a-f0-9-]{36}/g, 'ID').slice(8))
  const open = async () => {
    await p.goto(base + site)
    await p.getByRole('button', { name: 'Deploy', exact: true }).first().click()
    await form.getByRole('heading', { name: 'Deploy update' }).waitFor()
  }
  const online = async (text) => {
    await p.locator('.reviewResult').filter({ hasText: text }).waitFor({ timeout: 20000 })
    assert.equal(new URL(p.url()).pathname, site)
  }
  return { form, button, sent, open, online }
}

async function updateGit(lab, site) {
  const { p, sizes } = lab
  const { form, button, sent, open, online } = updating(lab, site)
  await open()
  await form.getByRole('heading', { name: 'team/shop · main' }).waitFor()
  await form.getByText('No changes since the version that is online.').waitFor()
  assert(await button('Check files').isDisabled())
  assert.equal(await button('Deploy').count(), 0)
  await button('Check for changes').click()
  assert(await form.getByRole('radio', { name: /Add reviews/ }).isChecked())
  const asked = p.waitForRequest((r) => r.url().endsWith('/files/check'))
  await button('Check files').click()
  assert.deepEqual((await asked).postDataJSON(), { source: 'git', commit: '9'.repeat(40), phpVersion: '8.5' })
  await form.getByText('Files checked', { exact: true }).waitFor()
  await form.getByText('PHP 8.5 · public').waitFor()
  await form.getByText('storage · Kept').waitFor()
  await form.getByText('bootstrap/cache · New for each version').waitFor()
  assert(await form.getByLabel('File command 1 · php artisan package:discover').isDisabled())
  assert(await form.getByLabel('Back up first').isChecked())
  await sizes('files-update', async () => {})

  // Leaving is safe here too.
  let from = sent().length
  await p.locator('.backLink').click()
  await form.waitFor({ state: 'detached' })
  await open()
  await form.getByText('Files checked', { exact: true }).waitFor()
  assert(await form.getByRole('radio', { name: /Add reviews/ }).isChecked())
  assert.deepEqual(sent().slice(from).filter((path) => !path.endsWith('/files/commits')), [])

  // A data command that already finished with this version runs again only
  // after the form said so. Its text is the owner's and stays text.
  const file = { text: 'php artisan package:discover', limit: 5 }, data = { text: 'php artisan <b>sync</b>', limit: 5 }
  await p.route('**/environments/*/commands', (r) => r.fulfill({ json: { set: 9, approved: true, fileCommands: [file], commands: [data] } }), { times: 1 })
  await p.route('**/update/preview', (r) => r.fulfill({ json: { action: 'update', domain: 'git.example.test', revision: 1, requires: [], publish: false, planDigest: 'c'.repeat(64), set: 9,
    project: { id: r.request().postDataJSON().preparedId }, writableFolders: [{ path: 'storage', kind: 'kept' }, { path: 'bootstrap/cache', kind: 'version' }],
    commands: [{ ...file, position: 1, fileCommand: true, include: true }, { ...data, position: 1, include: true, finished: true }] } }), { times: 1 })
  await p.locator('.backLink').click()
  await open()
  await form.getByLabel('Command 1 · php artisan <b>sync</b>', { exact: true }).waitFor()
  from = sent().length
  await button('Deploy').click()
  await form.getByText('Already finished for this version: php artisan <b>sync</b>. It runs again with this deployment. Leave it out if it must not run twice.').waitFor()
  assert(sent().slice(from).every((path) => path.endsWith('/update/preview')))
  await sizes('files-update-finished', async () => {})
  await form.getByLabel('Command 1 · php artisan <b>sync</b>', { exact: true }).uncheck()
  assert.equal(await form.getByText('Already finished for this version').count(), 0)
  await p.locator('.backLink').click()
  await open()
  await form.getByText('Files checked', { exact: true }).waitFor()

  // The site changed after the check: only another check goes on.
  await p.route('**/update/preview', (r) => r.fulfill({ status: 409, json: { code: 'prepared_changed' } }), { times: 1 })
  await button('Deploy').click()
  await button('Check again').waitFor()
  await p.waitForFunction(() => document.activeElement?.textContent.trim() === 'Check again')
  await button('Check again').click()
  await form.getByText('Files checked', { exact: true }).waitFor()
  const review = p.waitForRequest((r) => r.url().endsWith('/update/preview'))
  await button('Deploy').click()
  const body = (await review).postDataJSON()
  assert.deepEqual([Object.keys(body).sort(), body.label], [['backup', 'label', 'preparedId'], 'Add reviews'])
  await online('Revision r2 is online.')
  await open()
  await form.getByText('No changes since the version that is online.').waitFor()
}

// The history, a rollback that cannot make its files, and an old version whose
// files are gone.
async function rollback(lab, site) {
  const { p, base, sizes, check } = lab
  const { form, button, sent } = updating(lab, site)
  const dialog = p.getByRole('dialog')
  const within = (name) => dialog.getByRole('button', { name, exact: true })
  const row = (text) => p.locator('tr').filter({ hasText: text })
  await p.goto(base + site + '#deployments')
  await row('Add reviews').getByText('r2 · PHP 8.5 · 9999999').waitFor()
  await row('Add reviews').getByRole('button', { name: 'Roll back', exact: true }).click()
  await dialog.getByText(/Rollback rebuilds missing folders with the old file commands. It runs no data commands./).waitFor()
  await dialog.getByText('team/shop · 9999999 · PHP 8.5').waitFor()
  await dialog.getByText('team/shop · aaaaaaa · PHP 8.5').waitFor()
  assert.equal(await dialog.getByLabel('Operator password').count(), 0)
  await sizes('files-rollback', async () => {})
  await within('Confirm rollback').click()
  await dialog.getByText('Your site is unchanged. The old version could not make its files again.').waitFor({ timeout: 15000 })
  await dialog.getByText('<b>Cannot</b> write cache.').waitFor()
  await sizes('files-rollback-stopped', async () => {})
  await p.keyboard.press('Escape')
  await dialog.waitFor({ state: 'detached' })
  // The list of activity opens it again.
  await p.goto(base + site)
  await p.locator('.flowActivity').getByRole('button').filter({ hasText: /roll.*back/i }).first().click()
  const from = sent().length
  const asked = p.waitForRequest((r) => r.url().endsWith('/rollback'))
  await within('Start with empty folders').click()
  const { planDigest, ...body } = (await asked).postDataJSON()
  assert.deepEqual([body, planDigest.length], [{ emptyFolders: true, expectedRevision: 2 }, 64])
  await dialog.getByText('Rollback complete. The version started without its cache.').waitFor({ timeout: 15000 })
  assert.deepEqual(sent().slice(from), ['environments/ID/rollback'])
  await check('files-rollback-empty')
  await p.keyboard.press('Escape')
  await p.goto(base + site + '#deployments')
  await row('r3 · PHP 8.5 · aaaaaaa').waitFor()
  const old = row('Files no longer kept.')
  assert(await old.getByRole('button', { name: 'Roll back', exact: true }).count() === 0 || await old.getByRole('button', { name: 'Roll back', exact: true }).getAttribute('aria-disabled') === 'true')
  await old.getByRole('button', { name: 'Deploy this commit again', exact: true }).click()
  await form.getByRole('heading', { name: 'Deploy update' }).waitFor()
  assert(await form.getByRole('radio', { name: / r1 / }).isChecked())
  const check1 = p.waitForRequest((r) => r.url().endsWith('/files/check'))
  await button('Check files').click()
  assert.equal((await check1).postDataJSON().commit, 'a'.repeat(40))
  await form.getByText('Files checked', { exact: true }).waitFor()
  await button('Remove ZIP').waitFor({ state: 'detached' })
}

async function updateZip(lab, site) {
  const { p } = lab
  const { form, button, sent, open, online } = updating(lab, site)
  await open()
  const from = sent().length
  await form.getByLabel('Choose ZIP archive').setInputFiles(zip('shop-2.zip'))
  await button('Remove ZIP').waitFor()
  await button('Check files').click()
  await form.getByText('Files checked', { exact: true }).waitFor()
  await p.reload()
  await form.getByText('Files checked', { exact: true }).waitFor()
  await button('Remove ZIP').waitFor()
  await button('Deploy').click()
  await online('Revision r2 is online.')
  assert.equal(sent().slice(from).at(-1), 'files/uploads/ID/cancel')
}

async function openCard(p, name) {
  const at = p.locator('#' + name)
  await at.waitFor()
  const toggle = at.locator('.panel-toggle')
  if (await toggle.count() && await toggle.getAttribute('aria-expanded') === 'false') await toggle.click()
  return at
}

// The source of a site and its writable folders.
async function sourceAndFolders(lab, site) {
  const { p, base, sizes, check } = lab
  const button = (name, at = p) => at.getByRole('button', { name, exact: true })
  const card = (name) => openCard(p, name)
  await p.goto(base + site + '#deployments')
  const source = await card('build-settings')
  await source.getByText('Upload files · ZIP').waitFor()
  await button('Edit', source).click()
  await source.getByLabel('Source').selectOption('git')
  await source.getByLabel(/^Repository/).fill('https://github.com/team/shop.git')
  await source.getByLabel(/^Branch/).fill('main')
  await source.getByLabel('Operator password').fill('fixture long password')
  await sizes('files-source', async () => {})
  const saved = p.waitForRequest((r) => r.url().endsWith('/source-save/preview'))
  await button('Save source', source).click()
  assert.deepEqual((await saved).postDataJSON(), { source: { repository: 'team/shop', branch: 'main', projectFolder: '' } })
  await source.getByText('Source saved. Your online version is unchanged.').waitFor()
  await source.getByText('team/shop · main').waitFor()

  const commands = await card('commands')
  await commands.getByLabel('File command 1', { exact: true }).fill('php artisan config:cache')
  await commands.getByLabel('Operator password').fill('fixture long password')
  const lines = p.waitForRequest((r) => r.url().endsWith('/commands-save/preview'))
  await button('Save commands', commands).click()
  assert.deepEqual((await lines).postDataJSON().commandSet.fileCommands, [{ text: 'php artisan config:cache', limit: 5 }])
  await commands.getByText('Commands saved. Nothing ran.').waitFor()

  const folders = p.locator('.folders')
  await p.goto(base + site + '#settings')
  await folders.getByText('178 MiB').waitFor()
  await folders.getByText('Visitors can see these files. PHP files in it never run.').first().waitFor()
  await button('Edit', folders).click()
  await button('Add folder', folders).click()
  await folders.getByLabel('Folder 3', { exact: true }).fill('index.php')
  await button('Confirm changes', folders).click()
  await folders.getByText('A writable folder is a file in the project. Choose a folder.').waitFor()
  await folders.getByLabel('Folder 3', { exact: true }).fill('media')
  await button('Remove folder 1', folders).click()
  await button('Confirm changes', folders).click()
  await folders.getByText('Saved. Used with the next deployment.').waitFor()
  await folders.getByText('No longer used · 178 MiB').waitFor()
  await folders.getByText('media', { exact: true }).waitFor()
  await sizes('files-folders', async () => {})
  await button('Delete data', folders).click()
  const dialog = p.getByRole('dialog')
  await dialog.getByLabel('Operator password').fill('fixture long password')
  await button('Delete data', dialog).click()
  await dialog.getByText('A version that can still start needs this folder.').waitFor()
  await check('files-folder-used')
  await dialog.getByLabel('Operator password').fill('fixture long password')
  await button('Delete data', dialog).click()
  await dialog.getByText('Folder data deleted.').waitFor()
  await p.keyboard.press('Escape')
  await folders.getByText('No longer used').waitFor({ state: 'detached' })
}

// Another PHP version of a site, and the PHP images of the server.
async function phpVersion(lab, site) {
  const { p, base, sizes, check } = lab
  const { sent } = updating(lab, site)
  const dialog = p.getByRole('dialog')
  const button = (name, at = dialog) => at.getByRole('button', { name, exact: true })
  await p.goto(base + '/server#services/runtimes')
  const row = (version) => p.locator('tr').filter({ hasText: 'PHP ' + version })
  await row('8.5').getByText('git.example.test, zip.example.test').waitFor()
  assert(await button('Install', row('8.5')).isDisabled())
  let from = sent().length
  await button('Install', row('8.6')).click()
  await row('8.6').getByText('Installing…').waitFor()
  await row('8.6').getByText('Installed', { exact: true }).waitFor({ timeout: 15000 })
  assert.deepEqual(sent().slice(from), ['files/php'])
  await sizes('files-runtimes', async () => {})
  await button('Use version', row('8.6')).click()
  await dialog.getByLabel('PHP site').selectOption({ label: 'zip.example.test' })
  await button('Open PHP version').click()
  await dialog.getByText('Prepare the same files with this PHP image.').waitFor()
  assert.equal(new URL(p.url()).pathname, site)
  assert.equal(await dialog.getByLabel('PHP version').inputValue(), '8.6')
  const asked = p.waitForRequest((r) => r.url().endsWith('/files/check'))
  await button('Check files').click()
  assert.deepEqual((await asked).postDataJSON(), { source: 'online', phpVersion: '8.6' })
  await button('Deploy').waitFor()
  await check('files-php-version')

  // The site changed after the check. The window stays, and so does the focus.
  await p.route('**/update/preview', (r) => r.fulfill({ status: 409, json: { code: 'prepared_changed' } }), { times: 1 })
  await button('Deploy').click()
  await dialog.getByText('The site or prepared files changed. Check the files again.').waitFor()
  await p.waitForFunction(() => document.activeElement?.textContent.trim() === 'Check files')
  await button('Check files').click()
  from = sent().length
  const review = p.waitForRequest((r) => r.url().endsWith('/update/preview'))
  await button('Deploy').click()
  const body = (await review).postDataJSON()
  assert.deepEqual([Object.keys(body).sort(), body.label, body.omit], [['label', 'omit', 'preparedId'], 'Updated PHP image', [0]])
  await dialog.getByText('PHP 8.6 is online.').waitFor({ timeout: 20000 })
  assert.deepEqual(sent().slice(from).filter((path) => !path.startsWith('files/')), ['environments/ID/update/preview', 'environments/ID/update'])
  await p.keyboard.press('Escape')
  await p.goto(base + site)
  await p.locator('.flowActivity').waitFor()
  assert.equal(await p.getByText('Newer PHP image available').count(), 0)
}

// Checked files in a staging copy, and a copy of a kept folder. The copy itself
// is simulated in the browser: the lab has none for a new site.
async function staging(lab, site) {
  const { p, sizes, base, check } = lab
  const { form, button } = updating(lab, site)
  const dialog = p.getByRole('dialog')
  const within = (name) => dialog.getByRole('button', { name, exact: true })
  const checked = async (check) => {
    await p.goto(base + site)
    await p.getByRole('button', { name: 'Deploy', exact: true }).first().click()
    await form.getByRole('radio', { name: /Add reviews/ }).check()
    if (check) await button('Check files').click()
    await form.getByText('Files checked', { exact: true }).waitFor()
  }
  // Without a copy the Staging tab opens with the review of a new one.
  await checked(true)
  await button('Try in staging').click()
  await dialog.getByLabel('Staging domain').waitFor()
  assert.equal(new URL(p.url()).hash, '#staging')
  await p.keyboard.press('Escape')

  const id = site.split('/').at(-1), copy = '77777777-7777-4777-8777-777777777777'
  const domain = 'stage.git.example.test', plan = { domain, revision: 2, requires: [], publish: false, planDigest: 'c'.repeat(64), config: 1, memoryMiB: 256, workers: 0, scheduler: false }
  let revision = 2
  const summary = () => ({ id: copy, domain, type: 'php', revision })
  await p.route('**/environments/' + id + '/staging*', (r) => r.fulfill({ json: { environment: 'production', production: null, facts: { revision, config: 1, ledger: 'aligned', egress: 'blocked' },
    copy: { ...summary(), clonedFrom: 3, productionChanged: false, database: 'separate', uploads: false } } }))
  await p.route('**/environments/' + copy + '/sources', (r) => r.fulfill({ json: { environmentId: copy, repository: 'docker.io/keelstead/php', origins: [], truncated: false } }))
  // The check is still there, so nobody checks again.
  await checked(false)
  await button('Try in staging').click()
  await dialog.getByText('9999999 · PHP 8.5').waitFor()
  assert.equal(await dialog.getByLabel('Image digest').count(), 0)
  assert.equal(await dialog.getByLabel('Folder', { exact: true }).count(), 0)
  await p.route('**/environments/' + copy + '/stage-launch/preview', (r) => r.fulfill({ json: { ...plan, action: 'stage-launch', targetCode: { files: '7'.repeat(64), origin: 'github', name: 'team/shop', revision: '9'.repeat(40), phpVersion: '8.5' } } }))
  const asked = p.waitForRequest((r) => r.url().endsWith('/stage-launch/preview'))
  await within('Review').click()
  assert.deepEqual(Object.keys((await asked).postDataJSON()), ['preparedId'])
  await dialog.getByText('team/shop · 9999999 · PHP 8.5').waitFor()
  await sizes('files-staging', async () => {})
  await p.keyboard.press('Escape')

  // An unused copy can get the data of a kept folder.
  revision = 0
  let found = { entries: 3, bytes: 4096, refusal: 'writable_link', path: 'app/<b>current</b>' }
  await p.route('**/environments/' + copy + '/stage-copy-uploads/preview', (r) => r.fulfill({ json: { ...plan, action: 'stage-copy-uploads', revision: 0, stageDomain: 'git.example.test', stageRevision: 3, copy: found } }))
  await p.goto(base + site + '#staging')
  await p.reload()
  const copies = p.waitForRequest((r) => r.url().endsWith('/stage-copy-uploads/preview'))
  await p.getByRole('button', { name: 'Copy private files of storage', exact: true }).click()
  assert.deepEqual((await copies).postDataJSON(), { path: 'storage' })
  await dialog.getByText('This folder has a link. A copy never follows or keeps one. Nothing was copied.').waitFor()
  await dialog.getByText('app/<b>current</b>').waitFor()
  await dialog.getByLabel(/I agree to copy/).check()
  assert(await dialog.locator('button[type=submit]').isDisabled())
  await check('files-staging-refused')
  await p.keyboard.press('Escape')
  found = { entries: 100000, bytes: 1 << 30, unfinished: true }
  await p.getByRole('button', { name: 'Copy private files of storage', exact: true }).click()
  await dialog.getByText(/This folder is large, so Keelstead has not looked at all of it yet/).waitFor()
  await dialog.getByLabel(/I agree to copy/).check()
  assert(await dialog.locator('button[type=submit]').isEnabled())
  await sizes('files-staging-copy', async () => {})
  await p.keyboard.press('Escape')
  await p.unrouteAll()
}

// Backups that lack files of kept folders. A site chooses their names.
async function keptWarnings({ p, base, site, sizes }) {
  const kept = [{ site: 'northline.app', folder: 'storage', count: 5, notSaved: 3, changed: 2, files: [
    { path: 'app/<img src=x>', reason: 'link', text: 'not saved: a link', saved: false }, { path: 'app.log', reason: 'changed', text: 'saved while it changed', saved: true }] }]
  const point = (n, more) => ({ id: String(n).repeat(8) + '-1111-4111-8111-' + String(n).repeat(12), completedAt: '2026-12-28T02:15:09Z', sizeBytes: 5 << 20, offsite: false, check: 'passed', ...more })
  const list = { items: [point(1, { kept }), point(2)], schedule: null }
  await p.route('**/api/v1/environments/*/backups', (r) => r.fulfill({ json: list }))
  const retired = [{ id: point(3).id, domain: 'old.example.test', type: 'php', environment: 'production', retiredAt: '2026-12-10T09:00:00Z', purgePending: false, kept: ['storage', 'app/<b>data</b>'] }]
  await p.route('**/api/v1/server/backups', (r) => r.fulfill({ json: { ...list, offsite: 'missing', retired } }))
  for (const [path, name] of [[site + '#backups', 'storage/app/<img src=x>'], ['/server#storage-backups/server-recovery-points', 'northline.app · storage/app/<img src=x>']]) {
    await p.goto(base + path)
    if (path.startsWith('/env')) await openCard(p, 'recovery-points')
    await p.getByText('3 files were not saved', { exact: true }).click()
    await p.getByText(name, { exact: true }).waitFor()
    await p.getByText('2 files more').waitFor()
    await p.getByText('2 files changed while they were saved', { exact: true }).waitFor()
    assert.equal(await p.locator('.keptFiles').count(), 2)
  }
  // One backup lacks files, the other shows nothing.
  await sizes('files-backup-warnings', async () => {})
  await p.goto(base + '/server#storage-backups/retired-sites')
  await p.getByRole('button', { name: 'Purge review', exact: true }).click()
  await p.getByRole('dialog').getByText(/Kept folders with data: storage, app\/<b>data<\/b>\./).waitFor()
  await p.keyboard.press('Escape')
  await p.unrouteAll()
}
