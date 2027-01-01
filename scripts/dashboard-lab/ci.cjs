// SPDX-License-Identifier: AGPL-3.0-only
// Set up CI and the settings of PHP. Sessions, reviews, passwords and the queue
// are real. Root's terminal and what a push did are simulated, see ci.txt.
const assert = require('node:assert/strict')
const { rmSync, writeFileSync } = require('node:fs')

const words = 'fixture long password'
const commit = 'a1b2c3d4e5f60718293a4b5c6d7e8f9012345678'

module.exports = async function ci(lab) {
  const path = await fileSite(lab)
  await keys(lab, path)
  await values(lab, path)
  await commands(lab, path)
  await stopped(lab, path)
  await pushes(lab, path)
  await everyKey(lab, path)
  await php(lab, path)
  await otherSites(lab)
}

function tools({ p, base, sizes }) {
  const dialog = p.locator('.dialog')
  const button = (name, within = p) => within.getByRole('button', { name, exact: true })
  const theme = async (dark) => {
    // The menu of the account is behind an open dialog.
    if (await dialog.count()) return p.evaluate((dark) => document.documentElement.classList.toggle('night', dark), dark)
    await button('Account').first().click()
    const item = button(dark ? 'Dark mode' : 'Light mode').first()
    if (await item.count()) await item.click()
    await p.keyboard.press('Escape')
    assert.equal(await p.evaluate(() => document.documentElement.classList.contains('night')), dark)
  }
  return {
    dialog, button, theme,
    // Both widths, in both themes.
    async everywhere(screen, at) {
      const look = async () => { await at?.evaluate((el) => el.scrollIntoView({ block: 'center' })) }
      await p.waitForLoadState('networkidle') // An open site asks which programs its image has.
      await sizes(screen, look)
      await theme(true)
      await sizes(screen + '-dark', look)
      await theme(false)
    },
    async open(path, hash = '') {
      await p.goto(base + path + hash)
      if (hash) await p.reload()
      await p.locator('.workSpace').waitFor()
    },
    async password(value = words) { await dialog.getByLabel('Operator password').fill(value) },
    async done(text) {
      await dialog.getByRole('status').filter({ hasText: text }).waitFor({ timeout: 15000 })
      await button('Done', dialog).click()
      await dialog.waitFor({ state: 'detached' })
    },
    // The server does the next request to this address, and its answer is lost.
    async lose(end) {
      await p.evaluate((end) => {
        const real = window.fetch
        window.fetch = async (url, ...rest) => {
          const answer = await real(url, ...rest)
          if (!String(url).endsWith(end)) return answer
          window.fetch = real
          throw new TypeError('lost')
        }
      }, end)
    },
    async inside(locator) { return locator.evaluate((el) => el.contains(document.activeElement)) }
  }
}

async function fileSite({ p, base }) {
  const draft = p.locator('.addSiteDraft')
  const button = (name) => draft.getByRole('button', { name, exact: true })
  await p.goto(base + '/environments')
  await p.getByRole('button', { name: 'Add site', exact: true }).first().click()
  await draft.getByText('PHP', { exact: true }).click()
  await button('Upload files').click()
  await draft.getByLabel('Choose ZIP archive').setInputFiles({ name: 'ci-shop.zip', mimeType: 'application/zip', buffer: Buffer.alloc(9000, 'PK') })
  await button('Remove ZIP').waitFor()
  await button('Check files').click()
  await draft.getByText('Files checked', { exact: true }).waitFor()
  await p.getByPlaceholder('shop.example.com').fill('push.example.test')
  await draft.getByLabel('Operator password', { exact: true }).fill(words)
  await button('Create site and put it online').click()
  await p.waitForURL(/\/environments\/[a-f0-9-]{36}$/, { timeout: 15000 })
  await p.locator('.reviewResult').filter({ hasText: 'Your site is online.' }).waitFor()
  return new URL(p.url()).pathname
}

async function keys(lab, path) {
  const { p, check, sizes } = lab
  const { button, open, everywhere, inside, lose } = tools(lab)
  await open(path, '#deployments')
  await p.getByText('Deploy on push', { exact: true }).waitFor()
  await button('Set up CI').click()
  await p.waitForURL(/#deployments\/ci$/)
  const heading = p.getByRole('heading', { name: 'Set up CI', exact: true })
  await heading.waitFor()
  assert(await inside(heading))
  await p.getByText('No keys yet.').waitFor()
  await everywhere('ci-empty')

  const name = p.getByLabel('Key name')
  await name.fill('Not Good')
  await p.getByText('Use lowercase letters, numbers and hyphens.').waitFor()
  assert(await button('Make key').isDisabled())
  await name.fill('a'.repeat(33))
  await p.getByText('Use at most 32 characters.').waitFor()
  assert(await button('Make key').isDisabled())

  // The first answer is lost after the server saved the key. The page sends the
  // same key again, and never its private half.
  const sent = [], everything = []
  const note = (r) => {
    if (r.method() !== 'GET') everything.push(r.postData() || '')
    if (r.url().endsWith('/ci/add')) sent.push(r.postDataJSON())
  }
  p.on('request', note)
  await lose('/ci/add')
  await name.fill('github-actions')
  await name.press('Enter')
  const block = p.locator('.taskReview').filter({ hasText: 'Private key · DEPLOY_KEY' })
  await block.waitFor({ timeout: 15000 })
  assert.equal(sent.length, 2)
  assert.deepEqual(sent[0], sent[1])
  assert.deepEqual(Object.keys(sent[0]).sort(), ['name', 'publicKey'])
  assert.match(sent[0].publicKey, /^ssh-ed25519 [A-Za-z0-9+/]{60,80}$/)
  const secret = (await block.locator('code,pre').first().textContent()).trim()
  assert.match(secret, /^-----BEGIN OPENSSH PRIVATE KEY-----/)
  const body = secret.split('\n')[1]
  assert(body.length > 30 && !everything.some((x) => x.includes(body) || x.includes('PRIVATE')))
  assert(!(await p.evaluate(() => JSON.stringify({ ...sessionStorage, ...localStorage }))).includes(body))
  await block.getByText("keelstead ci install push.example.test --key='" + sent[0].publicKey + "'").waitFor()

  // No picture of a private key, but the same checks at both widths.
  for (const width of [390, 1366]) {
    await p.setViewportSize({ width, height: 886 })
    await check('ci-private-key-' + width, false)
  }

  // Leaving asks first, also with the buttons of the browser.
  const asked = p.getByText('Copied it to GitHub? It cannot be shown again.')
  await button('Back to deployments').click()
  await asked.waitFor()
  await button('Keep showing').click()
  assert(await inside(block))
  await p.goBack()
  await asked.waitFor()
  await p.waitForURL(/#deployments\/ci$/)
  await button('Keep showing').click()
  await button('Hide permanently').click()
  await asked.waitFor()
  await button('Hide permanently').click()
  await p.getByText('Private key · DEPLOY_KEY').waitFor({ state: 'detached' })
  assert(!(await p.content()).includes(body))
  assert.notEqual(await p.evaluate(() => document.activeElement.tagName), 'BODY')
  await everywhere('ci-waiting')

  // Reads that go on failing are named, and the page stays.
  const old = p.getByRole('status').filter({ hasText: 'What you see can be old.' })
  writeFileSync('/tmp/ci-unread', 'yes')
  await old.waitFor({ timeout: 25000 })
  await button('Discard github-actions').waitFor()
  await sizes('ci-old-page', async () => {})
  rmSync('/tmp/ci-unread')
  await old.waitFor({ state: 'detached', timeout: 15000 })

  // Root runs the command. The page notices it by itself.
  writeFileSync('/tmp/ci-installed', 'yes')
  await p.getByText('Installed · github-actions').waitFor({ timeout: 15000 })
  p.off('request', note)
  await p.reload()
  await p.locator('article').filter({ hasText: 'github-actions' }).getByText('Installed', { exact: true }).waitFor()
  await everywhere('ci-active')

  // The server saves the next key and then fails, and so does every read. The
  // same key is sent until its private half can be shown.
  sent.length = 0
  p.on('request', note)
  writeFileSync('/tmp/ci-unread', 'yes')
  await name.fill('nightly')
  await name.press('Enter')
  await p.getByText('Could not confirm the new key.', { exact: false }).waitFor({ timeout: 15000 })
  assert.equal(sent.length, 3)
  assert(await name.evaluate((el) => el === document.activeElement && el.readOnly && el.value === 'nightly'))
  await sizes('ci-unconfirmed', async () => {})
  await button('Back to deployments').click()
  await p.getByText('If nightly waits in the list then, discard it', { exact: false }).waitFor()
  await sizes('ci-unconfirmed-leave', async () => {})
  await button('Stay here').click()
  rmSync('/tmp/ci-unread')
  await button('Make key').click()
  await block.waitFor({ timeout: 15000 })
  assert(sent.length >= 3 && sent.every((x) => JSON.stringify(x) === JSON.stringify(sent[0])))
  await block.getByText(sent[0].publicKey, { exact: false }).waitFor()
  assert(!everything.some((x) => x.includes('PRIVATE')))
  assert.equal(await p.getByText('Could not confirm the new key.', { exact: false }).count(), 0)
  p.off('request', note)
  await button('Hide permanently').click()
  await button('Hide permanently').click()
  await button('Discard nightly').click()
  await p.getByText('Waiting key discarded.').waitFor()
}

async function values(lab, path) {
  const { p } = lab
  const { open, everywhere } = tools(lab)
  await open(path, '#deployments/ci')
  const place = (name) => p.getByRole('radio', { name })
  await p.getByText('Where will you keep the key at GitHub?').waitFor()
  assert(await place(/GitHub environment \(recommended\)/).isChecked())
  await p.getByRole('cell', { name: /DEPLOY_HOST/ }).waitFor()
  await place(/Repository secrets/).check()
  await p.getByRole('cell', { name: /DEPLOY_HOST_PUSH_EXAMPLE_TEST/ }).waitFor()
  await everywhere('ci-values-repository', place(/Repository secrets/))
  await place(/GitHub environment/).check()
  await everywhere('ci-values-environment', p.getByText('Make the environment', { exact: false }))

  const host = p.getByLabel('Server address')
  await host.fill('https://bad address')
  await host.press('Tab')
  await p.locator('#ciHostError').waitFor()
  await host.fill('198.51.100.1')
  await host.press('Enter')
  await p.getByRole('alert').filter({ hasText: 'Check this field.' }).waitFor()
  assert.equal(await host.inputValue(), '198.51.100.1')
  await host.fill('192.0.2.77')
  await host.press('Enter')
  await p.getByRole('row').filter({ hasText: 'DEPLOY_HOST' }).getByText('192.0.2.77').waitFor()
  await p.reload()
  await p.getByRole('row').filter({ hasText: 'DEPLOY_HOST' }).getByText('192.0.2.77').waitFor()
}

async function commands(lab, path) {
  const { p, sizes, report } = lab
  const { dialog, button, open, password, done, inside, everywhere } = tools(lab)
  await open(path, '#deployments/ci/commands')
  const toggle = p.getByRole('switch', { name: 'Let CI run saved commands' })
  await toggle.waitFor()
  await p.waitForFunction(() => document.activeElement?.getAttribute('role') === 'switch')
  await p.getByText('A migration of a MySQL database cannot be undone.').waitFor()
  assert.equal(await toggle.getAttribute('aria-checked'), 'false')

  await toggle.press('Space')
  await dialog.getByText('Let CI run saved commands?').waitFor()
  assert(await inside(dialog.locator('xpath=ancestor-or-self::*[@role="dialog"]')))
  await everywhere('ci-commands')
  await p.keyboard.press('Escape')
  await dialog.waitFor({ state: 'detached' })
  assert.equal(await toggle.getAttribute('aria-checked'), 'false')

  await toggle.click()
  await password('not the password')
  await button('Turn on', dialog).click()
  await dialog.getByRole('alert').filter({ hasText: /password/i }).waitFor()
  await sizes('ci-commands-wrong-password', async () => {})
  await require('./session.cjs').rest() // The server limits how fast passwords can be tried.
  await password()
  await button('Turn on', dialog).click()
  await done('CI can run saved commands.')
  assert.equal(await toggle.getAttribute('aria-checked'), 'true')

  // Turning it off is one request, without a password.
  const from = report.writes.length
  await toggle.click()
  assert.equal(await dialog.getByLabel('Operator password').count(), 0)
  await button('Turn off', dialog).click()
  await done('CI will skip saved data commands.')
  assert.equal(await toggle.getAttribute('aria-checked'), 'false')
  assert.deepEqual(report.writes.slice(from).map((x) => x.split('/').pop()), ['commands-off'])
}

async function stopped(lab, path) {
  const { p } = lab
  const { dialog, button, open, password, done, lose } = tools(lab)
  await open(path, '#deployments/ci')
  await button('Stop github-actions').click()
  assert.equal(await dialog.getByLabel('Operator password').count(), 0)
  // The answer is lost once, and the key is stopped all the same.
  await lose('/ci/stop')
  await button('Stop key', dialog).click()
  await done('github-actions stopped.')
  await p.locator('article').getByText('Stopped').first().waitFor()

  await button('Allow again github-actions').click()
  writeFileSync('/tmp/refuse-ci-allow', 'key_missing')
  await password()
  await button('Allow key', dialog).click()
  await dialog.getByRole('alert').filter({ hasText: 'There is no such key any more.' }).waitFor()
  await password()
  await button('Allow key', dialog).click()
  await done('github-actions allowed again.')
  await button('Stop github-actions').waitFor()
}

async function pushes(lab, path) {
  const { p, base } = lab
  const { button, open, everywhere } = tools(lab)
  const environmentId = path.split('/').pop()
  const push = (more) => writeFileSync('/tmp/push', JSON.stringify({ environmentId, commit, ...more }))

  // Refused before there was a job.
  push({ state: 'failed', reason: 'archive_refused', message: 'Keelstead cannot use this archive. The page Deployments shows the reason if the archive arrived complete.' })
  await open(path, '#deployments/ci')
  await p.getByText('The deployment by CI stopped').waitFor()
  await p.getByText('github-actions, a1b2c3d, reported by CI').waitFor()
  await everywhere('ci-refused')
  await open(path, '#deployments')
  await p.getByText('The deployment by CI stopped').waitFor()
  await everywhere('ci-refused-deployments')
  await button('Set up CI').click()

  // A job that runs, and then goes online.
  push({ state: 'running', job: true })
  await p.getByText('CI deploys now').waitFor({ timeout: 25000 })
  push({ state: 'done' })
  await p.getByText('Deployed by CI').waitFor({ timeout: 15000 })
  await open(path, '#deployments')
  await p.getByText('github-actions, a1b2c3d, reported by CI').first().waitFor()
  await everywhere('ci-deployments')

  // Somebody has to look at the last migration first.
  push({ state: 'failed', job: true, reason: 'needs_operator', message: 'Somebody has to look at this site in Keelstead before CI can deploy again. Nothing was changed.', code: 'migration_doubt' })
  await open(path, '#deployments')
  await p.getByText('Somebody has to look at this site in Keelstead', { exact: false }).first().waitFor()
  await button('Review migration').waitFor()
  await everywhere('ci-needs-operator')

  // Its commands finished, but it did not go online. The version waits.
  const notOnline = 'Commands that can change data have finished, but the new version did not go online.'
  push({ state: 'failed', job: true, reason: 'not_switched', message: notOnline + ' The database may have changed already. The earlier version is still online. Look at the site in Keelstead before you run this again.', command: 'php artisan <b>migrate</b>' })
  await open(path, '#deployments')
  await p.getByText(notOnline, { exact: false }).first().waitFor()
  await p.getByText('php artisan <b>migrate</b>').first().waitFor()
  await everywhere('ci-not-switched')
  await p.goto(base + '/server/activity')
  const row = p.locator('.jobs tbody tr').first()
  await row.getByText(/· CI ·/).waitFor()
  await row.getByRole('button', { name: 'Details' }).click()
  await p.locator('.dialog').getByText('github-actions, a1b2c3d, reported by CI').first().waitFor()
  await p.locator('.dialog').getByText('Put it online or discard it on Deployments.', { exact: false }).waitFor()
  await everywhere('ci-job')
  await button('Done', p.locator('.dialog')).click()
}

async function everyKey(lab, path) {
  const { p, base } = lab
  const { button, dialog, done, everywhere } = tools(lab)
  await p.goto(base + '/server')
  await button('Settings', p.locator('aside')).click()
  await p.getByRole('tab', { name: 'Integrations', exact: true }).click()
  await button('Manage keys').click()
  await p.getByText('Deployment keys', { exact: true }).waitFor()
  await button('push.example.test').waitFor()
  await everywhere('ci-all-keys')
  await button('Stop github-actions').click()
  await button('Stop key', dialog).click()
  await done('github-actions stopped.')
  await button('Allow again github-actions').waitFor()
  await button('push.example.test').click()
  await p.waitForURL(new RegExp(path + '#deployments/ci$'))
  await p.getByRole('heading', { name: 'Set up CI', exact: true }).waitFor()
}

async function php(lab, path) {
  const { p, sizes } = lab
  const { button, dialog, open, inside, everywhere, lose } = tools(lab)
  await open(path, '#settings')
  const section = p.locator('.phpSettings')
  const field = (name) => section.getByLabel(name, { exact: true })
  const save = button('Save and restart', section)
  await button('Edit PHP settings', section).click()
  assert(await inside(field('PHP threads')))
  assert(await save.isDisabled())
  await field('POST limit').fill('2')
  await section.getByText('Must be at least 1 MiB more than the upload limit.').waitFor()
  assert(await save.isDisabled())
  await field('POST limit').fill('8')
  await field('PHP threads').fill('8')
  await section.getByText(/^About 720 of 512 MiB/).waitFor()
  await button('Add directive', section).click()
  await field('Directive 1').selectOption('precision')
  await field('precision').fill('10')
  await section.getByText('PHP threads · 2 → 8').waitFor()
  await everywhere('php-settings-review', save)

  // Refused, then a version that does not start, then a lost answer.
  writeFileSync('/tmp/refuse-runtime', 'insufficient_storage')
  await save.click()
  await section.getByRole('alert').filter({ hasText: 'does not have enough room' }).waitFor()
  writeFileSync('/tmp/fail-runtime', 'checks_failed')
  await save.click()
  await section.getByRole('alert').filter({ hasText: 'The site is unchanged.' }).waitFor({ timeout: 15000 })
  await sizes('php-settings-failed', async () => {})
  assert.equal(await field('PHP threads').inputValue(), '8')
  const sent = []
  const note = (r) => { if (/\/runtime$/.test(r.url())) sent.push([r.headers()['idempotency-key'], r.postDataJSON()]) }
  p.on('request', note)
  await lose('/runtime')
  await save.click()
  await section.getByRole('alert').filter({ hasText: /may have accepted/ }).waitFor()
  await save.click()
  await section.getByRole('status').filter({ hasText: /^PHP settings applied to r\d+\.$/ }).waitFor({ timeout: 15000 })
  p.off('request', note)
  assert.deepEqual(sent[0], sent[1])
  assert.equal(Object.keys(sent[0][1].php).length, 9)
  assert.deepEqual([sent[0][1].php.threads, sent[0][1].php.directives, sent[0][1].restart], [8, [{ name: 'precision', value: 10 }], true])
  await section.getByText('precision', { exact: true }).waitFor()
  await everywhere('php-settings-saved', section.getByRole('status'))

  // The version before has the older settings.
  await open(path, '#deployments')
  await button('Roll back').first().click()
  await dialog.getByText('8 → 2').waitFor()
  await dialog.getByText('10 → Default').waitFor()
  await everywhere('php-rollback', dialog.getByText('8 → 2'))
  await button('Cancel', dialog).click()
}

async function otherSites(lab) {
  const { p, site, sizes } = lab
  const { button, open } = tools(lab)
  const at = (n) => site.slice(0, -String(n).length) + n
  // A finished image sets PHP itself, and has its files for the build.
  await open(at(0), '#settings')
  await p.locator('.phpSettings').getByText('Set by the image').first().waitFor()
  assert(await button('Edit PHP settings').isDisabled())
  await open(at(0), '#deployments/ci')
  await p.getByText('Dockerfile', { exact: true }).waitFor()
  // Older data of the server: one command, and nothing that can be used.
  // One step at a time: from 33 the command goes to 34, not to the newest.
  const settings = '**/api/v1/server/settings'
  const older = (r) => r.fulfill({ json: { version: 'v0.4.7', recovery: 'confirmed', inventorySchema: 33, queueSchema: 7 } })
  await p.route(settings, older)
  await open(at(3), '#deployments/ci')
  await p.getByText('keelstead inventory upgrade --to=34').first().waitFor()
  await sizes('ci-upgrade', async () => {})
  await p.unroute(settings, older)
  // Static files take their build from CI. A proxy has nothing to deploy.
  await open(at(2), '#deployments')
  await button('Set up CI').and(p.locator(':enabled')).waitFor()
  await open(at(4), '#deployments')
  await p.getByText('CI deploys an image, and this site has none.').waitFor()
  assert(await button('Set up CI').isDisabled())
}
