// SPDX-License-Identifier: AGPL-3.0-only
// Python projects and finished Go programs. Uploads, reviews, passwords and the
// queue are real. The check and the executor are simulated, see files.txt.
const assert = require('node:assert/strict')

const words = 'fixture long password'
const zip = (name) => ({ name, mimeType: 'application/zip', buffer: Buffer.alloc(150000, 'PK') })

module.exports = async function programs(lab) {
  const python = await createPython(lab)
  await startCommand(lab, python, 'gunicorn mysite.wsgi --workers 2', 'gunicorn mysite.wsgi --workers 4', 'gunicorn gone')
  await updatePython(lab, python)
  await version(lab, python)
  await ciPython(lab, python)
  const go = await createGo(lab)
  await startCommand(lab, go, './bin/web', './bin/web --port 1', './gone')
  await updateGo(lab, go)
  await ciGo(lab, go)
}

const tools = ({ p, report }) => ({
  dialog: p.getByRole('dialog'),
  button: (name, at = p) => at.getByRole('button', { name, exact: true }),
  sent: () => report.writes.map((path) => path.replace(/[a-f0-9-]{36}/g, 'ID').slice(8)),
  request: (end) => p.waitForRequest((r) => r.url().endsWith(end) && r.method() === 'POST', { timeout: 20000 }).then((r) => r.postDataJSON())
})
function form(lab, kind) {
  const { p } = lab, { button } = tools(lab)
  const draft = p.locator('.addSiteDraft')
  const press = (name) => button(name, draft).click()
  const field = (name) => draft.getByLabel(name, { exact: true })
  const send = async (name) => {
    if (await button('Remove ZIP', draft).count()) await press('Remove ZIP')
    await draft.getByLabel('Choose ZIP archive').setInputFiles(zip(name))
    await button('Remove ZIP', draft).waitFor()
    await press('Check files')
  }
  const open = async () => {
    await p.goto(lab.base + '/environments')
    await button('Add site').first().click()
    await draft.getByText('What would you like to host?').waitFor()
    await draft.locator('.types button').filter({ hasText: kind }).last().click()
    await draft.getByRole('heading', { name: 'Add ' + kind + ' site' }).waitFor()
    assert.equal(await draft.getByText('Not connected yet').count(), 0)
    assert.equal(await draft.getByText('Local draft').count(), 0)
    await press('Upload files')
  }
  const online = async () => {
    await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
    await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
    return new URL(p.url()).pathname
  }
  return { draft, press, field, send, open, online, checked: () => draft.getByText('Files checked', { exact: true }).waitFor() }
}

async function createPython(lab) {
  const { p, sizes, check } = lab
  const { button, request } = tools(lab)
  const { draft, press, field, send, open, online, checked } = form(lab, 'Python')
  await open()
  // Refusals name what to do. A command for the project is only shown.
  await send('compile.zip')
  await draft.getByText('psycopg2-binary').waitFor()
  await sizes('python-refused', async () => {})
  await send('poetry.zip')
  await draft.getByText('poetry export -f requirements.txt -o requirements.txt').first().waitFor()

  let asked = request('/files/checks')
  await send('shop.zip')
  assert.deepEqual(await asked.then(({ uploadId, ...rest }) => rest), { type: 'python', source: 'files', packageGroups: [] })
  await checked()
  await draft.getByText('Django · Python 3.14 · 48 packages from uv.lock').waitFor()
  await draft.getByText('Add your domain to ALLOWED_HOSTS', { exact: false }).waitFor()
  assert.equal(await field('Start command').inputValue(), 'gunicorn mysite.wsgi --workers 2')
  assert.equal(await draft.getByText(/PHP packages|index\.php|npm/).count(), 0)

  // Another version and other groups belong to a new check.
  await draft.getByRole('combobox', { name: 'Python version' }).click()
  await p.getByRole('option', { name: '3.13', exact: true }).click()
  await draft.locator('summary').filter({ hasText: 'Advanced settings' }).click()
  await draft.getByLabel(/^Package groups/).fill('web, postgres')
  assert.equal(await draft.getByText('Files checked', { exact: true }).count(), 0)
  asked = request('/files/checks')
  await press('Check files')
  assert.deepEqual(await asked.then(({ pythonVersion, packageGroups }) => [pythonVersion, packageGroups]), ['3.13', ['web', 'postgres']])
  await checked()
  await draft.getByText('Python 3.13 · 48 packages', { exact: false }).waitFor()

  await field('Start command').fill('uv run app')
  assert(await button('Create site and put it online', draft).isDisabled())
  await field('Start command').fill('gunicorn mysite.wsgi --workers 2')
  await p.getByPlaceholder('shop.example.com').fill('python.example.test')
  const words1 = draft.getByLabel('Operator password')
  if (await words1.count()) await words1.fill(words)
  await sizes('python-ready', async () => {})
  asked = request('/environments/setup/preview')
  await button('Create site and put it online', draft).click()
  const body = await asked
  assert.deepEqual([body.type, body.pythonVersion, body.packageGroups, body.memoryMiB, body.startCommand], ['python', '3.13', ['web', 'postgres'], 512, 'gunicorn mysite.wsgi --workers 2'])
  assert.deepEqual(body.commandSet.fileCommands, [{ text: 'python manage.py collectstatic --noinput', limit: 5 }])
  for (const name of ['version', 'preset', 'image', 'digest']) assert.equal(body[name], undefined, name)
  const at = await online()
  await check('python-online')
  await p.goto(lab.base + at + '#overview')
  await p.locator('.overview dl').filter({ hasText: /Application\s*Python/ }).first().waitFor()
  await check('python-overview')
  return at
}

// The start command in Settings. It is a new version of the same files.
async function startCommand(lab, site, now, next, gone) {
  const { p, base } = lab
  const { button, dialog, request } = tools(lab)
  await p.goto(base + site + '#settings')
  const change = p.getByRole('button', { name: 'Change Start command', exact: true })
  await change.waitFor()
  await p.waitForFunction(() => !document.querySelector('[aria-label="Change Start command"]').disabled)
  await change.click()
  const command = dialog.getByLabel('Start command', { exact: false }).first()
  assert.equal(await command.inputValue(), now)
  if (gone.startsWith('gunicorn')) {
    await command.fill(gone)
    await dialog.getByLabel('Operator password').fill(words)
    await button('Deploy', dialog).click()
    await dialog.getByRole('alert').filter({ hasText: 'names a module' }).waitFor()
  } else {
    // The page knows the programs of the site.
    await command.fill(gone)
    assert(await button('Deploy', dialog).isDisabled())
  }
  await command.fill(next)
  await dialog.getByLabel('Operator password').fill(words)
  const asked = request('/files/check')
  await button('Deploy', dialog).click()
  assert.deepEqual(await asked, { source: 'online', startCommand: next })
  await dialog.getByText('The new version is online.').waitFor({ timeout: 20000 })
  await button('Done', dialog).click()
  await p.getByText(next).first().waitFor()
}

async function deployed(lab, site, name, revision, language) {
  const { p, base } = lab
  await p.locator('.reviewResult').filter({ hasText: 'Revision ' + revision + ' is online.' }).waitFor({ timeout: 20000 })
  await p.goto(base + site + '#deployments')
  await p.locator('tr').filter({ hasText: name }).getByText(language, { exact: false }).first().waitFor()
}
async function openUpdate(lab, site, name) {
  const { p, base } = lab
  const { button, request } = tools(lab)
  const update = p.locator('.flowNarrow')
  await p.goto(base + site)
  await button('Deploy').first().click()
  await update.getByLabel('Choose ZIP archive').setInputFiles(zip(name))
  await button('Remove ZIP', update).waitFor()
  const asked = request('/files/check')
  await button('Check files', update).click()
  const { uploadId, ...body } = await asked
  await update.getByText('Files checked', { exact: true }).waitFor()
  return { update, body }
}
async function updatePython(lab, site) {
  const { sizes } = lab
  const { button } = tools(lab)
  const { update, body } = await openUpdate(lab, site, 'shop-2.zip')
  assert.deepEqual(body, { source: 'files', pythonVersion: '3.13' })
  await update.getByText('Packages changed · 3').waitFor()
  assert.equal(await update.getByLabel('Start command', { exact: false }).first().inputValue(), 'gunicorn mysite.wsgi --workers 4')
  await sizes('python-update', async () => {})
  await button('Deploy', update).click()
  await deployed(lab, site, 'shop-2.zip', 'r3', 'Python 3.13')
}

// The images of the server, and another version for the same files.
async function version(lab, site) {
  const { p, base, sizes } = lab
  const { button, dialog, request } = tools(lab)
  await p.goto(base + '/server#services/runtimes')
  const row = (version) => p.locator('tr').filter({ hasText: 'Python ' + version })
  await row('3.13').getByText('python.example.test').waitFor()
  const install = request('/files/php')
  await button('Install', row('3.14')).click()
  assert.deepEqual(await install, { pythonVersion: '3.14' })
  await row('3.14').getByText('Installed', { exact: true }).waitFor({ timeout: 15000 })
  await sizes('python-runtimes', async () => {})
  await button('Use version', row('3.14')).click()
  await dialog.getByLabel('Python site').selectOption({ label: 'python.example.test' })
  await button('Open Python version', dialog).click()
  await dialog.getByText('Keelstead installs the packages again for this version of Python.').waitFor()
  const asked = request('/files/check')
  await button('Check files', dialog).click()
  assert.deepEqual(await asked, { source: 'online', pythonVersion: '3.14' })
  await button('Deploy', dialog).click()
  await dialog.getByText('Python 3.14 is online.').waitFor({ timeout: 20000 })
  await p.keyboard.press('Escape')
}
async function ciPython(lab, site) {
  const { p, base, sizes } = lab
  await p.goto(base + site + '#deployments/ci')
  await p.getByText('The packages are installed at GitHub and sent with the files.').waitFor()
  await p.locator('pre, code').filter({ hasText: 'python_packages' }).first().waitFor()
  assert.equal(await p.getByLabel('Folders to pack').count(), 0)
  await sizes('python-ci', async () => {})
}

async function createGo(lab) {
  const { p, sizes, check } = lab
  const { button, request } = tools(lab)
  const { draft, press, field, send, open, online, checked } = form(lab, 'Go')
  await open()
  // A program for another system. Its name is only text.
  await send('platform.zip')
  await draft.getByText('<b>api</b> was built for macOS. Build it for your server:').waitFor()
  await draft.getByText('CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o api ./cmd/api').first().waitFor()
  await sizes('go-refused', async () => {})

  // With two programs somebody chooses, and the version is that of the choice.
  let asked = request('/files/checks')
  await send('two.zip')
  assert.deepEqual(await asked.then(({ uploadId, ...rest }) => rest), { type: 'go', source: 'files' })
  await checked()
  assert.equal(await field('Start command').inputValue(), '')
  const create = button('Create site and put it online', draft)
  assert(await create.isDisabled())
  await field('Program').selectOption('bin/web')
  assert.equal(await field('Start command').inputValue(), './bin/web')
  await draft.getByText('bin/web · Go 1.25.1 · Linux ARM64').waitFor()
  await draft.getByText('Go 1.25 gets no more security fixes.').waitFor()
  await p.getByPlaceholder('shop.example.com').fill('go.example.test')
  await sizes('go-ready', async () => {})
  assert.equal(await draft.getByLabel('Operator password').count(), 0)
  // The check knew no command, so the same files are checked with it.
  if (await create.isDisabled()) { await press('Check again'); await checked() }
  asked = request('/environments/setup/preview')
  await create.click()
  const body = await asked
  assert.deepEqual([body.type, body.startCommand, body.memoryMiB], ['go', './bin/web', 256])
  for (const name of ['version', 'image', 'digest', 'pythonVersion', 'packageGroups']) assert.equal(body[name], undefined, name)
  const at = await online()
  await check('go-online')
  return at
}
async function updateGo(lab, site) {
  const { p, sizes } = lab
  const { button, request } = tools(lab)
  const { update, body } = await openUpdate(lab, site, 'two-new.zip')
  assert.deepEqual(body, { source: 'files' })
  await update.getByLabel('Program', { exact: true }).selectOption('api')
  await update.getByText('Go 1.25.1 → 1.27.5').waitFor()
  await update.getByText('./bin/web --port 1 → ./api').waitFor()
  await sizes('go-update', async () => {})
  await update.getByLabel('Operator password').fill(words)
  const asked = request('/files/check')
  await button('Deploy', update).click()
  assert.equal((await asked).startCommand, './api')
  await deployed(lab, site, 'two-new.zip', 'r3', 'r3')
  await p.goto(lab.base + site + '#settings')
  await p.getByText('Set by your build.').waitFor()
  await p.getByText('1.27.5').first().waitFor()
}
// Both fields change only the workflow that is shown.
async function ciGo(lab, site) {
  const { p, base, sizes } = lab
  const { sent } = tools(lab)
  await p.goto(base + site + '#deployments/ci')
  const main = p.getByLabel('Main package'), list = p.getByLabel('Other files to send')
  await main.waitFor()
  assert.deepEqual([await main.inputValue(), await list.inputValue()], ['./cmd/api', ''])
  const from = sent().length
  await main.fill('./cmd/web')
  await list.fill('templates\npublic/[id]')
  await p.locator('pre, code').filter({ hasText: "MAIN_PACKAGE: './cmd/web'" }).filter({ hasText: 'PACK: |\n    templates\n    public/[id]\n' }).first().waitFor()
  await sizes('go-ci', async () => {})
  await main.fill('../x')
  await p.getByRole('alert').filter({ hasText: 'Enter a folder inside the project' }).waitFor()
  assert.deepEqual(sent().slice(from), [])
}
