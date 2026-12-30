// SPDX-License-Identifier: AGPL-3.0-only
// Node.js sites from a finished build. Uploads, reviews, passwords and the queue
// are real. The check and the executor are simulated, see files.txt.
const assert = require('node:assert/strict')

const words = 'fixture long password'
const zip = (name) => ({ name, mimeType: 'application/zip', buffer: Buffer.alloc(150000, 'PK') })

module.exports = async function node(lab) {
  const site = await create(lab)
  await startCommand(lab, site)
  await update(lab, site)
  await version(lab, site)
  await ci(lab, site)
}

const tools = ({ p, report }) => ({
  dialog: p.getByRole('dialog'),
  button: (name, at = p) => at.getByRole('button', { name, exact: true }),
  sent: () => report.writes.map((path) => path.replace(/[a-f0-9-]{36}/g, 'ID').slice(8)),
  request: (end) => p.waitForRequest((r) => r.url().endsWith(end) && r.method() === 'POST', { timeout: 20000 }).then((r) => r.postDataJSON())
})

async function create(lab) {
  const { p, base, sizes, check } = lab
  const { button, request } = tools(lab)
  const draft = p.locator('.addSiteDraft')
  const press = (name) => button(name, draft).click()
  const field = (name) => draft.getByLabel(name, { exact: true })
  const send = async (name) => {
    await draft.getByLabel('Choose ZIP archive').setInputFiles(zip(name))
    await button('Remove ZIP', draft).waitFor()
    await press('Check files')
  }
  await p.goto(base + '/environments')
  await button('Add site').first().click()
  await check('node-types')
  // Somebody looks at PHP first. Nothing of it stays.
  await draft.locator('.types button').filter({ hasText: 'PHP' }).first().click()
  await press('Upload files')
  await draft.getByRole('combobox', { name: 'Build preset' }).click()
  await p.getByRole('option', { name: 'Laravel', exact: true }).click()
  await button('Change type', draft).click()
  await draft.locator('.types button').filter({ hasText: 'Node.js' }).click()
  await draft.getByRole('heading', { name: 'Add Node.js site' }).waitFor()
  assert.equal(await draft.getByText('Not connected yet').count(), 0)
  assert.equal(await draft.getByText('Local draft').count(), 0)
  await press('Upload files')
  assert.equal(await field('Start command').inputValue(), '')

  // Packages for another system are named, and their names are only text.
  await send('platform.zip')
  await draft.getByText('@next/<b>swc</b> · macOS').waitFor()
  await sizes('node-refused', async () => {})
  // The check fills the form with what it found.
  let asked = request('/files/checks')
  await send('api.zip')
  assert.deepEqual(Object.keys(await asked).sort(), ['source', 'type', 'uploadId'])
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await draft.getByText('3,021 files').first().waitFor()
  assert.equal(await field('Start command').inputValue(), 'node server.js')
  await draft.getByText('The site can change these files and run them: data/<b>seed</b>.js.', { exact: false }).waitFor()
  assert.equal(await draft.getByText(/PHP packages|index\.php/).count(), 0)

  // A shell never starts the program.
  const create = button('Create site and put it online', draft)
  await field('Start command').fill('npm start')
  await draft.getByText('Write the program itself, for example node dist/main.js.').waitFor()
  assert(await create.isDisabled())
  // Another command is checked with the same files.
  await field('Start command').fill('node gone.js')
  asked = request('/files/checks')
  await press('Check again')
  assert.equal((await asked).startCommand, 'node gone.js')
  await draft.getByRole('alert').filter({ hasText: 'gone.js' }).waitFor()
  await field('Start command').fill('node server.js')
  await press('Check again')
  await draft.getByText('Files checked', { exact: true }).waitFor()

  await p.getByPlaceholder('shop.example.com').fill('node.example.test')
  await draft.locator('summary').filter({ hasText: 'Environment variables' }).click()
  await press('Add variable')
  await field('Variable name').fill('PORT')
  await draft.getByText('Change the port with Container port in Advanced settings.', { exact: false }).first().waitFor()
  await field('Variable name').fill('API_KEY')
  await field('Variable value').fill('only-for-test')
  await sizes('node-ready', async () => {})
  // Without commands or a database nothing asks for the password.
  assert.equal(await field('Operator password').count(), 0)
  assert(await create.isEnabled())
  asked = request('/environments/setup/preview')
  await create.click()
  const body = await asked
  assert.deepEqual([body.type, body.memoryMiB, body.writableFolders.map((r) => r.path)], ['node', 512, ['data']])
  assert.deepEqual([body.commandSet, body.healthPath], [undefined, '/'])
  assert.match(body.preparedId, /^[a-f0-9-]{36}$/)
  for (const name of ['version', 'preset', 'image', 'digest']) assert.equal(body[name], undefined, name)
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  await check('node-online')
  return new URL(p.url()).pathname
}

// The start command in Settings. It is a new version of the same files.
async function startCommand(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, sent, request } = tools(lab)
  await p.goto(base + site + '#settings')
  const change = p.getByRole('button', { name: 'Change Start command', exact: true })
  await change.waitFor()
  await p.waitForFunction(() => !document.querySelector('[aria-label="Change Start command"]').disabled)
  await change.click()
  const command = dialog.getByLabel('Start command', { exact: false }).first()
  assert.equal(await command.inputValue(), 'node server.js')
  await command.fill('node gone.js')
  await dialog.getByLabel('Operator password').fill(words)
  await button('Deploy', dialog).click()
  await dialog.getByRole('alert').filter({ hasText: 'gone.js' }).waitFor()
  await command.fill('node worker.js')
  await sizes('node-start', async () => {})
  await dialog.getByLabel('Operator password').fill(words)
  const from = sent().length
  const [asked, review] = [request('/files/check'), request('/update/preview')]
  await button('Deploy', dialog).click()
  assert.deepEqual(await asked, { source: 'online', startCommand: 'node worker.js' })
  assert.equal((await review).label, 'Changed start command')
  await dialog.getByText('The new version is online.').waitFor({ timeout: 20000 })
  assert.deepEqual(sent().slice(from), ['environments/ID/files/check', 'environments/ID/update/preview', 'reauth', 'environments/ID/update'])
  await button('Done', dialog).click()
  await p.getByText('node worker.js').first().waitFor()
}

// A new build with another start command: one click checks it, then deploys.
async function update(lab, site) {
  const { p, base, sizes } = lab
  const { button, request } = tools(lab)
  const form = p.locator('.flowNarrow')
  await p.goto(base + site)
  await button('Deploy').first().click()
  await form.getByLabel('Choose ZIP archive').setInputFiles(zip('api-2.zip'))
  await button('Remove ZIP', form).waitFor()
  let asked = request('/files/check')
  await button('Check files', form).click()
  assert.deepEqual(Object.keys(await asked).sort(), ['nodeVersion', 'source', 'uploadId'])
  await form.getByText('Files checked', { exact: true }).waitFor()
  const command = form.getByLabel('Start command', { exact: false }).first()
  assert.equal(await command.inputValue(), 'node worker.js')
  assert.equal(await form.getByLabel('Operator password').count(), 0)
  assert.equal(await form.getByText(' → ').count(), 0)
  await command.fill('node server.js')
  await form.getByText('node worker.js → node server.js').waitFor()
  await sizes('node-update', async () => {})
  await form.getByLabel('Operator password').fill(words)
  asked = request('/files/check')
  await button('Deploy', form).click()
  assert.equal((await asked).startCommand, 'node server.js')
  await p.locator('.reviewResult').filter({ hasText: 'Revision r3 is online.' }).waitFor({ timeout: 20000 })
  await p.goto(base + site + '#deployments')
  await p.locator('tr').filter({ hasText: 'api-2.zip' }).getByText('Node.js 26', { exact: false }).first().waitFor()
}

// The images of the server, and another version for the same files.
async function version(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, sent, request } = tools(lab)
  await p.goto(base + '/server#services/runtimes')
  const row = (version) => p.locator('tr').filter({ hasText: 'Node.js ' + version })
  await row('26').getByText('node.example.test').waitFor()
  const from = sent().length
  await button('Install', row('24')).click()
  await row('24').getByText('Installed', { exact: true }).waitFor({ timeout: 15000 })
  assert.deepEqual(sent().slice(from), ['files/php'])
  await sizes('node-runtimes', async () => {})
  await button('Use version', row('24')).click()
  await dialog.getByLabel('Node.js site').selectOption({ label: 'node.example.test' })
  await button('Open Node.js version', dialog).click()
  await dialog.getByText('Prepare the same files with this Node.js image.').waitFor()
  assert.equal(new URL(p.url()).pathname, site)
  const asked = request('/files/check')
  await button('Check files', dialog).click()
  assert.deepEqual(await asked, { source: 'online', nodeVersion: '24' })
  const review = request('/update/preview')
  await button('Deploy', dialog).click()
  assert.equal((await review).label, 'Updated Node.js image')
  await dialog.getByText('Node.js 24 is online.').waitFor({ timeout: 20000 })
  await p.keyboard.press('Escape')
}

// The workflow follows the list of what the site gets. Nothing is sent.
async function ci(lab, site) {
  const { p, base, sizes } = lab
  const { sent } = tools(lab)
  await p.goto(base + site + '#deployments/ci')
  const list = p.getByLabel('Folders to pack')
  await list.waitFor()
  assert.equal(await list.inputValue(), 'node_modules\npackage.json\nserver.js')
  const from = sent().length
  await list.fill('.output/\npages/[id].js')
  const file = p.locator('pre, code').filter({ hasText: 'PACK: |\n    .output/\n    pages/[id].js\n' }).first()
  await file.waitFor()
  // The page reads itself again. What was typed stays.
  await p.waitForResponse((r) => r.url().endsWith('/ci/access'), { timeout: 40000 })
  await file.waitFor()
  assert.equal(await list.inputValue(), '.output/\npages/[id].js')
  await sizes('node-ci', async () => {})
  await list.fill('../x')
  await p.getByRole('alert').filter({ hasText: 'Enter a relative path' }).waitFor()
  assert.deepEqual(sent().slice(from), [])
}
