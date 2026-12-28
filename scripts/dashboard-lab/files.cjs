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
    await zipSite(lab)
    await gitSite(lab)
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
}
