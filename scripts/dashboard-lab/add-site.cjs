// Walk the console's Add site draft with an authenticated browser.
// The caller begins and ends on Sites. Only the temporary address and what an
// image tag means come from the server. create-site.cjs and files.cjs cover the
// sites that the form creates itself. Other choices stay in the draft.
const assert = require('node:assert/strict')

module.exports = async function addSiteDraft(page, check) {
  const initial = page.viewportSize()
  const writes = []
  const record = (req) => {
    if (req.method() !== 'GET' && !/\/(environments\/address|images\/lookup)$/.test(req.url())) writes.push(req.url())
  }
  const button = (name, scope = page) => scope.getByRole('button', { name, exact: true })
  const click = (name, scope) => button(name, scope).click()
  const types = page.getByRole('group', { name: 'Application type' })
  const dialog = page.getByRole('dialog')
  const domain = page.getByPlaceholder('shop.example.com')
  const draft = page.locator('.addSiteDraft')
  const health = draft.getByLabel('Health path', { exact: true })
  const variables = draft.getByLabel('Variable value', { exact: true })
  async function preset(name, path) {
    await draft.getByRole('combobox', { name: 'Build preset' }).click()
    await page.getByRole('option', { name, exact: true }).click()
    assert.equal(await health.inputValue(), path)
  }
  page.on('request', record)
  try {
    for (const width of [1366, 390]) {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 886 })
      await click('Add site')
      await types.waitFor()
      assert.equal(await types.locator('button').count(), 7)
      for (const preset of ['WordPress', 'Laravel']) assert.equal(await types.getByText(preset, {exact:true}).count(), 0)
      await check('draft-types-' + width)
      for (const name of ['Node.js', 'Go', 'Static', 'Docker', 'Reverse proxy', 'Python', 'PHP']) {
        await types.getByText(name, { exact: true }).click()
        await draft.locator('.flowSummary').waitFor()
        // Files need their check first, and
        // Browse directory needs files. Nothing else may be off, also in a part
        // that is folded.
        // Without a database there is no migration command.
        const program = ['Check files', 'Migration command Limit (minutes)', '', '', 'Browse directory', 'Create site and put it online']
        assert.deepEqual((await draft.locator(':disabled').allTextContents()).map((x) => x.trim()), {
          PHP: ['Check files', 'Browse directory', 'Create site and put it online'],
          'Node.js': program,
          Go: program,
          Python: program,
          // The list of public folders is empty until the check.
          Static: ['Check files', 'Check files first', 'Check files first', 'Create site and put it online'],
          Docker: ['Migration command Limit (minutes)Use Laravel preset', '', '', 'Use Laravel preset', 'Create site and put it online'],
          // Following DNS needs an address that can be followed.
          'Reverse proxy': ['', 'Create site and put it online'],
        }[name], name)
        if (name !== 'PHP') await click('Change type')
      }
      assert.equal(await health.inputValue(), '/health')
      for (const choice of ['WordPress', 'WooCommerce']) {
        await preset(choice, '/wp-login.php')
        await draft.getByRole('heading', { name: 'Add ' + choice + ' site' }).waitFor()
        // WordPress always has a database of its own.
        assert(await draft.getByRole('checkbox', { name: 'Create a private MySQL database' }).isDisabled())
        assert.equal(await draft.getByText(/PostgreSQL/).count(), 0)
        for (const name of ['Site title', 'Administrator', 'Admin email', 'Administrator password'])
          await draft.getByLabel(name, { exact: true }).first().waitFor()
        await check(choice.toLowerCase() + '-preset-' + width)
      }
      await preset('Laravel', '/up')
      assert(await draft.getByRole('checkbox', { name: 'Create a private PostgreSQL database' }).isEnabled())
      await preset('Generic PHP', '/health')
      await preset('Laravel', '/up')
      // Files of the other presets wait for their milestone. The way back stays.
      await preset('Symfony', '/health')
      await draft.getByText('Symfony · Not connected yet. Choose another preset.').waitFor()
      assert(await draft.getByPlaceholder('owner/name').isDisabled())
      assert(await button('Create site and put it online', draft).isDisabled())
      await check('draft-symfony-files-' + width)
      await preset('Laravel', '/up')
      assert(await draft.getByPlaceholder('owner/name').isEnabled())
      await click('Docker image')
      await draft.getByPlaceholder('ghcr.io/team/shop:1.0').fill('registry.example.com/team/app:1.0')
      await draft.getByText('linux/amd64', { exact: false }).waitFor()
      await page.getByRole('button', { name: /^Only me for now/ }).click()
      assert.equal(await domain.count(), 0)
      await draft.locator('.previewAddress strong').getByText('.localhost:9443').waitFor()
      const temporary = await draft.locator('.previewAddress strong').innerText()
      assert.match(temporary, /^site-[a-f0-9]{8}\.localhost:9443$/)
      await check('draft-laravel-' + width)
      await page.getByText('Environment variables', { exact: true }).click()
      await click('Add variable')
      await page.getByLabel('Variable name', { exact: true }).fill('MAIL_TOKEN')
      await page.getByLabel('Variable value', { exact: true }).fill('only-for-test')
      await page.getByText('Advanced settings', { exact: true }).click()
      await page.getByLabel('Container port').fill('8081')
      const migrate = draft.getByRole('checkbox', { name: 'Run database migrations' })
      assert(await migrate.isChecked())
      await click('Use existing key')
      const key = draft.getByPlaceholder('base64:…')
      assert.equal(await key.getAttribute('type'), 'password')
      await key.fill('invalid-secret')
      await draft.getByLabel('Operator password').fill('never-sent')
      await click('Create private preview')
      assert.match(await draft.getByRole('alert').innerText(), /original Laravel key/)
      assert(!(await draft.innerText()).includes('invalid-secret'))
      await health.fill('/ready')
      await preset('Generic PHP', '/ready')
      assert.equal(await migrate.count(), 0)
      assert.equal(await key.count(), 0)
      await preset('Laravel', '/ready')
      await click('Use existing key')
      assert.equal(await key.inputValue(), '')
      const testKey = 'base64:' + Buffer.alloc(32, 7).toString('base64')
      await key.fill(testKey)
      await check('draft-key-' + width)
      await page.goBack()
      await types.waitFor()
      await page.goForward()
      await draft.locator('.previewAddress').waitFor()
      assert(await variables.isVisible(), 'Forward should reopen Environment variables')
      assert(await health.isVisible(), 'Forward should reopen Advanced settings')
      assert.equal(await health.inputValue(), '/ready')
      assert.equal(await draft.locator('.previewAddress strong').innerText(), temporary)
      assert.equal(await draft.getByLabel('Variable value').inputValue(), 'only-for-test')
      // Symfony from an image is a draft with a summary.
      await preset('Symfony', '/ready')
      await click('Create private preview')
      await button('Open preview').waitFor()
      assert.equal(new URL(page.url()).hash, '#add-site/summary')
      assert(!JSON.stringify(await page.evaluate(() => history.state)).includes('only-for-test'))
      await page.goBack()
      await button('Create private preview').waitFor()
      assert(await variables.isVisible(), 'Back should reopen Environment variables')
      assert(await health.isVisible(), 'Back should reopen Advanced settings')
      assert.equal(await page.getByLabel('Container port').inputValue(), '8081')
      await page.goForward()
      await button('Open preview').waitFor()
      const summary = await draft.innerText()
      assert(summary.includes('8081') && summary.includes('MAIL_TOKEN') && !summary.includes('only-for-test'))
      assert(!summary.includes(testKey))
      await check('draft-private-' + width)
      await click('Open preview')
      await draft.getByText(temporary, { exact: true }).waitFor()
      await page.goBack()
      await button('Open preview').waitFor()
      await page.goForward()
      await button('Site summary').waitFor()
      await click('Site summary')
      await click('Put online')
      await click('Cancel', dialog)
      await click('Put online')
      const publish = dialog.getByLabel('Domain', { exact: true })
      await publish.fill(temporary)
      await click('Review deployment', dialog)
      await dialog.getByRole('alert').waitFor()
      await publish.fill('online.example.test')
      await click('Review deployment', dialog)
      await draft.getByText('online.example.test', { exact: true }).waitFor()
      await check('draft-public-' + width)
      await click('Edit settings')
      assert.equal(await domain.inputValue(), 'online.example.test')
      assert(await variables.isVisible())
      assert(await health.isVisible())
      await draft.getByText('Advanced settings', { exact: true }).click()
      await page.goBack()
      await types.waitFor()
      await page.goForward()
      assert.equal(await domain.inputValue(), 'online.example.test')
      assert(await variables.isVisible())
      assert(!(await health.isVisible()), 'Keep deliberately collapsed sections closed')
      await click('Change type')
      await click('Sites', draft)
      await draft.waitFor({ state: 'detached' })
      await click('Add site')
      await types.getByText('PHP', { exact: true }).click()
      assert.equal(await domain.inputValue(), '')
      assert.equal(await draft.locator('details[open]').count(), 0)
      assert.equal(await draft.getByLabel('Variable value').count(), 0)
      await click('Change type')
      await click('Sites', draft)
      await draft.waitFor({ state: 'detached' })
    }
    assert.deepEqual(writes, [])
  } finally {
    page.off('request', record)
    await page.setViewportSize(initial)
  }
}
