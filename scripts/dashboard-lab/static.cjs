// SPDX-License-Identifier: AGPL-3.0-only
// Static sites from a finished build. Uploads, reviews and the queue are real.
// The check and the executor are simulated, see static.txt.
const assert = require('node:assert/strict')

const zip = (name) => ({ name, mimeType: 'application/zip', buffer: Buffer.alloc(150000, 'PK') })

module.exports = async function still(lab) {
  // Nothing runs for such a site, so nobody asks for its commands or folders.
  const reads = []
  lab.p.on('request', (r) => r.method() === 'GET' && /\/environments\/[^/]+\/(commands|folders|commits)$/.test(r.url()) && reads.push(r.url()))
  const site = await create(lab)
  await settings(lab, site)
  await update(lab, site)
  await rollback(lab, site)
  await power(lab, site)
  await staging(lab, site)
  await ci(lab, site)
  await pages(lab, site)
  await edit(lab, site)
  await again(lab)
  assert.deepEqual(reads, [])
}

const tools = ({ p, report }) => ({
  dialog: p.getByRole('dialog'),
  button: (name, at = p) => at.getByRole('button', { name, exact: true }),
  sent: () => report.writes.map((path) => path.replace(/[a-f0-9-]{36}/g, 'ID').slice(8)),
  request: (end) => p.waitForRequest((r) => r.url().endsWith(end) && r.method() === 'POST', { timeout: 20000 }).then((r) => r.postDataJSON()),
  row: (name) => p.locator('tr').filter({ hasText: name }).first()
})

async function create(lab) {
  const { p, base, sizes, check } = lab
  const { button, request } = tools(lab)
  const draft = p.locator('.addSiteDraft')
  const field = (name) => draft.getByLabel(name, { exact: true })
  const send = async (name) => {
    if (await button('Remove ZIP', draft).count()) await button('Remove ZIP', draft).click()
    await draft.getByLabel('Choose ZIP archive').setInputFiles(zip(name))
    await button('Remove ZIP', draft).waitFor()
    await button('Check files', draft).click()
  }
  await p.goto(base + '/environments')
  await button('Add site').first().click()
  await draft.locator('.types button').filter({ hasText: 'Static' }).click()
  await draft.getByRole('heading', { name: 'Add Static site' }).waitFor()
  assert.equal(await draft.getByText('Not connected yet').count(), 0)
  for (const name of ['Database', 'Environment variables', 'Container port', 'Health path']) assert.equal(await draft.getByText(name, { exact: true }).count(), 0, name)
  await button('Upload files', draft).click()

  await send('project.zip')
  await draft.getByRole('alert').filter({ hasText: 'not a finished build' }).waitFor()
  await sizes('static-refused', async () => {})
  await send('program.zip')
  await draft.getByRole('alert').filter({ hasText: '<b>old</b>/index.php' }).waitFor()
  let asked = request('/files/checks')
  await send('docs.zip')
  assert.deepEqual(Object.keys(await asked).sort(), ['source', 'type', 'uploadId'])
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await draft.getByText('These files may contain secrets: dist/<b>keys</b>.json').waitFor()

  // Two folders have a site, so somebody has to choose.
  const create = button('Create site and put it online', draft)
  await p.getByPlaceholder('shop.example.com').fill('docs.example.test')
  assert.equal(await field('Public folder').inputValue(), '')
  assert(await create.isDisabled())
  await field('Public folder').selectOption('dist')
  assert.equal(await draft.getByRole('checkbox', { name: 'Serve index.html for unknown paths' }).isChecked(), false)
  assert.equal(await field('Operator password').count(), 0)
  await sizes('static-ready', async () => {})
  asked = request('/environments/setup/preview')
  await create.click()
  const { preparedId, ...body } = await asked
  assert.match(preparedId, /^[a-f0-9-]{36}$/)
  assert.deepEqual(body, { type: 'static', access: 'public', domain: 'docs.example.test', folder: 'dist', spa: false, dailyBackup: '02:00' })
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  await check('static-online')
  return new URL(p.url()).pathname
}

// Another start page is a new version of the same files.
async function settings(lab, site) {
  const { p, base, sizes } = lab
  const { button, sent, request, row } = tools(lab)
  await p.goto(base + site + '#settings')
  await p.getByRole('heading', { name: 'Runtime settings' }).first().waitFor()
  const form = p.locator('.runtimeForm').first()
  await form.getByText('404.html').first().waitFor()
  await button('Edit', form).click()
  await form.getByLabel('Index file').selectOption('home.html')
  await form.getByLabel('SPA fallback').selectOption({ label: 'On' })
  assert(await form.getByLabel('Page for missing addresses').isDisabled())
  await sizes('static-settings', async () => {})
  const from = sent().length, asked = request('/runtime/preview')
  await button('Save changes', form).click()
  assert.deepEqual(await asked, { static: { indexFile: 'home.html', spa: true, notFound: '' } })
  await form.getByText('The new version is online.').waitFor({ timeout: 20000 })
  assert.deepEqual(sent().slice(from), ['environments/ID/runtime/preview', 'environments/ID/runtime'])
  await form.getByText('home.html').waitFor()
  await p.locator('.card').filter({ hasText: 'Domain settings' }).getByText('dist', { exact: true }).waitFor()
  await p.goto(base + site + '#deployments')
  await row('docs.zip').waitFor()
}

async function update(lab, site) {
  const { p, base, sizes } = lab
  const { button, request, row } = tools(lab)
  const form = p.locator('.flowNarrow')
  const send = async (name) => {
    await p.goto(base + site)
    await button('Deploy').first().click()
    if (await button('Remove ZIP', form).count()) await button('Remove ZIP', form).click()
    await form.getByLabel('Choose ZIP archive').setInputFiles(zip(name))
    await button('Remove ZIP', form).waitFor()
    await button('Check files', form).click()
    await form.getByText('Files checked', { exact: true }).waitFor()
  }
  const spa = form.getByRole('checkbox', { name: 'Serve index.html for unknown paths' })
  // The folder and the choice of the version online stay, also if these files
  // would suggest something else.
  await send('docs-2.zip')
  assert.equal(await form.getByLabel('Public folder').inputValue(), 'dist')
  assert.equal(await spa.isChecked(), true)
  assert.equal(await form.getByText('Files will be removed').count(), 0)
  await spa.click()
  let asked = request('/update/preview')
  await button('Deploy', form).click()
  const { preparedId, ...body } = await asked
  assert.deepEqual(body, { folder: 'dist', spa: false, label: 'docs-2.zip' })
  await p.locator('.reviewResult').filter({ hasText: 'Revision r3 is online.' }).waitFor({ timeout: 20000 })

  // The third set of files takes the first one away.
  await send('app.zip')
  await form.getByText('These files look like a single-page application.').waitFor()
  await form.getByText('Files will be removed').waitFor()
  assert.deepEqual(await form.locator('.banner li').allInnerTexts(), ['r2 · Runtime settings', 'r1 · Deploy'])
  await sizes('static-removes', async () => {})
  await spa.click()
  asked = request('/update/preview')
  await button('Deploy', form).click()
  assert.equal((await asked).spa, true)
  await p.locator('.reviewResult').filter({ hasText: 'Revision r4 is online.' }).waitFor({ timeout: 20000 })
  await p.goto(base + site + '#deployments')
  await row('app.zip').waitFor()
  assert.equal(await p.locator('tr').filter({ hasText: 'Files removed' }).count(), 2)
  await sizes('static-deployments', async () => {})
}

async function rollback(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, row } = tools(lab)
  await p.goto(base + site + '#deployments')
  await button('Roll back', row('app.zip')).click()
  await dialog.getByText('On → Off').waitFor()
  await dialog.getByText('None → 404.html').waitFor()
  await sizes('static-rollback', async () => {})
  await button('Confirm rollback', dialog).click()
  await dialog.getByText(/Succeeded/).first().waitFor({ timeout: 20000 })
  await p.keyboard.press('Escape')
}

async function power(lab, site) {
  const { p, base } = lab
  const { button, dialog } = tools(lab)
  await p.goto(base + site + '#settings')
  await button('Stop site').first().click()
  await dialog.getByText('Visitors will receive HTTP 503.', { exact: true }).waitFor()
  assert.equal(await dialog.getByText(/[Ww]orker|container/).count(), 0)
  await confirm(lab, 'Stop site')
  await p.goto(base + site + '#settings')
  await button('Start site').first().click()
  await button('Stop site').first().waitFor({ timeout: 20000 })
}

async function confirm(lab, name) {
  const { button, dialog } = tools(lab)
  await button(name, dialog).waitFor()
  if (await dialog.getByLabel('Operator password').count()) await dialog.getByLabel('Operator password').fill('fixture long password')
  await button(name, dialog).click()
  await dialog.getByText(/Succeeded/).first().waitFor({ timeout: 20000 })
  await button('Done', dialog).click()
  await dialog.waitFor({ state: 'detached' })
}

// Other files in a staging copy, and from there to production.
async function staging(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, request } = tools(lab)
  const form = p.locator('.flowNarrow')
  const tab = async () => {
    await p.goto(base + site + '#staging')
    await p.reload()
  }
  await p.goto(base + site)
  await button('Deploy').first().click()
  if (await button('Remove ZIP', form).count()) await button('Remove ZIP', form).click()
  await form.getByLabel('Choose ZIP archive').setInputFiles(zip('next.zip'))
  await button('Remove ZIP', form).waitFor()
  await button('Check files', form).click()
  await form.getByText('Files checked', { exact: true }).waitFor()
  await form.getByLabel('Public folder').selectOption('docs')
  await button('Try in staging', form).click()
  await dialog.getByLabel('Staging domain').fill('stage-docs.test')
  await button('Review', dialog).click()
  await confirm(lab, 'Prepare staging')
  await tab()
  await button('Create private copy').first().click()
  await confirm(lab, 'Create private copy')

  // The new copy waits with the files of production. These take their place.
  await tab()
  const copy = await p.evaluate(async (path) => (await (await fetch('/api/v1' + path + '/staging')).json()).copy.id, site)
  await p.goto(base + '/environments/' + copy + '#deployments')
  await button('Use the checked files').click()
  await dialog.getByText('next.zip').first().waitFor()
  assert.equal(await dialog.getByLabel('Approved origin').count(), 0)
  let asked = request('/stage-launch/preview')
  await button('Review', dialog).click()
  const { preparedId, ...body } = await asked
  assert.deepEqual(body, { folder: 'docs', spa: false })
  await dialog.getByText('docs', { exact: true }).first().waitFor()
  await sizes('static-staging', async () => {})
  await confirm(lab, 'Staging · Deploy privately')
  await p.goto(base + '/environments/' + copy + '#deployments')
  await button('Test in staging').first().click()
  await button('Review', dialog).click()
  await confirm(lab, 'Staging · Activate locally')

  await tab()
  await button('Run checks').first().click()
  await button('Review promotion', dialog).click()
  await dialog.getByText(/→ docs/).first().waitFor()
  await sizes('static-promotion', async () => {})
  // No database and no saved settings, so nothing about them.
  assert.equal(await dialog.getByRole('checkbox').count(), 0)
  for (const name of ['Schema', 'Production settings']) assert.equal(await dialog.getByText(name, { exact: true }).count(), 0, name)
  for (const [name, text] of [[/^Type .* to confirm/, 'docs.example.test'], ['Operator password', 'fixture long password']])
    if (await dialog.getByLabel(name).count()) await dialog.getByLabel(name).fill(text)
  await button('Promote release', dialog).click()
  await dialog.getByText(/Succeeded/).first().waitFor({ timeout: 20000 })
  await p.keyboard.press('Escape')
}

// The workflow follows the output folder. Nothing is sent.
async function ci(lab, site) {
  const { p, base, sizes } = lab
  const { sent } = tools(lab)
  await p.goto(base + site + '#deployments/ci')
  const folder = p.getByLabel('Output folder')
  await folder.waitFor()
  assert.equal(await folder.inputValue(), 'dist')
  await p.getByText('After a push, only the two newest versions keep their files.', { exact: false }).waitFor()
  const from = sent().length
  const shows = (text) => p.locator('pre, code').filter({ hasText: "OUTPUT_DIR: '" + text + "'" }).first().waitFor()
  await folder.fill('web/out')
  await shows('web/out')
  await folder.fill('.')
  await shows('.')
  await sizes('static-ci', async () => {})
  await folder.fill('../x')
  await p.getByRole('alert').filter({ hasText: 'Enter a folder inside the project' }).waitFor()
  assert.deepEqual(sent().slice(from), [])
}

// The tabs by click, as a person opens them.
async function pages(lab, site) {
  const { p, base, sizes } = lab
  await p.goto(base + site)
  await p.getByRole('tab', { name: 'Settings' }).waitFor()
  const names = await p.getByRole('tab').evaluateAll((all) => all.map((x) => x.ariaLabel || x.innerText.trim()))
  assert.deepEqual(names, ['Overview', 'Deployments', 'Domains', 'Files & SSH', 'Logs', 'Backups', 'Settings'])
  const read = p.waitForRequest((r) => r.url().endsWith('/logs/search'))
  await p.getByRole('tab', { name: 'Logs' }).click()
  assert.equal((await read).postDataJSON().source, 'access')
  await p.getByRole('tab', { name: 'Files & SSH' }).click()
  await p.getByText('Browse and edit the files of this site').waitFor()
  await sizes('static-files', async () => {})
}

// The files change in a copy, on the page or with SFTP, and go online as a new
// version.
async function edit(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, request, row } = tools(lab)
  const box = p.locator('.explorer').first(), bar = box.locator('.workingCopy'), form = p.locator('.flowNarrow')
  const file = (name) => box.locator('.fileRow.entry').filter({ has: p.getByRole('checkbox', { name: 'Select ' + name, exact: true }) })
  const write = async (text) => {
    await button('index.html', file('index.html')).click()
    const editor = box.getByLabel('File content')
    await editor.click()
    await p.keyboard.press('ControlOrMeta+a')
    await p.keyboard.insertText(text)
    await button('Save', box).click()
    await box.getByText('Saved', { exact: true }).waitFor()
    await button('Close', box).click()
    await editor.waitFor({ state: 'detached' })
  }
  await p.goto(base + site + '#files-ssh')
  await file('index.html').waitFor()
  assert.equal(await button('Upload', box).count(), 0)
  await button('Edit files', bar).click()
  await bar.getByText('The same files as r').waitFor()
  await sizes('static-copy', async () => {})
  assert.equal(await button('Publish changes', bar).count(), 0)
  await write('<h1>Edited here</h1>')
  await bar.getByText('Unpublished changes. Visitors still get r').waitFor()
  await sizes('static-changed', async () => {})

  // A program that cannot run here keeps the files back.
  await button('Upload', box).waitFor()
  await box.locator('input[type=file]').first().setInputFiles({ name: 'old.php', mimeType: 'text/plain', buffer: Buffer.from('<?php') })
  await bar.getByText('This cannot be published: old.php.').waitFor()
  assert(await button('Publish changes', bar).isDisabled())
  await button('Actions for old.php').click()
  await p.getByRole('menuitem', { name: 'Trash', exact: true }).click()
  await bar.getByText('This cannot be published').waitFor({ state: 'detached' })

  let asked = request('/files/check')
  await button('Publish changes', bar).click()
  assert.deepEqual(await asked, { source: 'working' })
  await form.getByText('Files checked', { exact: true }).waitFor()
  await form.getByText('Left out: .DS_Store').waitFor()
  assert.equal(await form.getByLabel('Choose ZIP archive').count(), 0)
  assert.equal(await form.getByLabel('Public folder').count(), 0)
  await sizes('static-publish', async () => {})
  // A reload finds the same check.
  await p.reload()
  await form.getByText('Your changes in the working copy').waitFor()
  await form.getByText('Files checked', { exact: true }).waitFor()
  asked = request('/update/preview')
  await button('Deploy', form).click()
  const { preparedId, ...body } = await asked
  assert.deepEqual(body, { folder: '.', spa: body.spa, label: 'Edited files' })
  await p.locator('.reviewResult').filter({ hasText: /Revision r\d+ is online\./ }).waitFor({ timeout: 20000 })
  await p.goto(base + site + '#deployments')
  await row('Edited files').waitFor()
  assert.equal(await button('Send this ZIP again', row('Edited files')).count(), 0)
  await p.goto(base + site + '#files-ssh')
  await bar.getByText('The same files as r').waitFor()

  // A ZIP takes the place of the version that newer edits began with.
  await write('<h1>Edited again</h1>')
  await bar.getByText('Unpublished changes. Visitors still get r').waitFor()
  await p.goto(base + site)
  await button('Deploy').first().click()
  await form.getByLabel('Choose ZIP archive').setInputFiles(zip('docs-3.zip'))
  await button('Remove ZIP', form).waitFor()
  await button('Check files', form).click()
  await form.getByText('Files checked', { exact: true }).waitFor()
  // The folder of the last version that was sent, before the edited one.
  assert.equal(await form.getByLabel('Public folder').inputValue(), 'docs')
  await button('Deploy', form).click()
  await p.locator('.reviewResult').filter({ hasText: /Revision r\d+ is online\./ }).waitFor({ timeout: 20000 })
  await p.goto(base + site + '#files-ssh')
  await bar.getByText(/Unpublished changes, begun with r\d+\. Since then r\d+ went online\./).waitFor()
  await button('Publish changes', bar).click()
  await form.getByText(/^r\d+ went online after these changes began\. This version replaces its files\.$/).waitFor()
  await sizes('static-newer', async () => {})
  await p.goto(base + site + '#files-ssh')
  await button('Discard changes', bar).click()
  await button('Discard changes', dialog).click()
  await bar.getByText('The same files as r').waitFor()

  // The same accounts as on the other types. They open the copy.
  const panel = p.locator('.site-panel').filter({ has: p.locator('.panel-toggle').filter({ hasText: 'SSH & SFTP' }) }).first()
  if (await panel.locator('.panel-toggle').getAttribute('aria-expanded') !== 'true') await panel.locator('.panel-toggle').click()
  await button('Add account', panel).click()
  assert.equal(await dialog.getByLabel('Home').inputValue(), '/site')
  await sizes('static-sftp', async () => {})
  await p.keyboard.press('Escape')
}

// A form that was left with checked files opens again as it was.
async function again(lab) {
  const { p, base } = lab
  const { button } = tools(lab)
  const draft = p.locator('.addSiteDraft')
  await p.goto(base + '/environments')
  await button('Add site').first().click()
  await draft.locator('.types button').filter({ hasText: 'Static' }).click()
  await button('Upload files', draft).click()
  if (await button('Remove ZIP', draft).count()) await button('Remove ZIP', draft).click()
  await draft.getByLabel('Choose ZIP archive').setInputFiles(zip('left.zip'))
  await button('Remove ZIP', draft).waitFor()
  await button('Check files', draft).click()
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await draft.getByLabel('Public folder').selectOption('docs')
  await draft.getByRole('checkbox', { name: 'Serve index.html for unknown paths' }).click()
  await p.goto(base + '/environments')
  await button('Add site').first().click()
  await draft.getByText('Files checked', { exact: true }).waitFor()
  assert.equal(await draft.getByLabel('Public folder').inputValue(), 'docs')
  assert(await draft.getByRole('checkbox', { name: 'Serve index.html for unknown paths' }).isChecked())
  // Only another type drops it.
  await button('Change type', draft).click()
  await draft.locator('.types button').filter({ hasText: 'PHP' }).first().click()
  await draft.getByRole('heading', { name: 'Add PHP site' }).waitFor()
  await p.goto(base + '/environments')
  await button('Add site').first().click()
  await draft.locator('.types').waitFor()
}
