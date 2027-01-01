// Run after building the review. See offline.cjs for the build command.
const assert = require('node:assert/strict')
const engines = require('./offline.cjs')
const engine = process.argv[2] || 'chromium'
async function run(browser, width) {
  const p = await browser.newPage({
    viewport: { width, height: 820 },
    colorScheme: width === 390 ? 'dark' : 'light'
  })
  const errors = []
  p.setDefaultTimeout(3500)
  p.on('pageerror', (e) => {
    errors.push(e.stack)
    console.error(e.message)
  })
  p.on('requestfailed', (r) => errors.push(r.url()))
  const button = (name, root = p) => root.getByRole('button', { name, exact: true }).first()
  const click = (name, root) => button(name, root).click()
  const see = (t) =>
    p
      .getByText(t, { exact: typeof t === 'string' })
      .first()
      .waitFor()
  const dialog = p.locator('form.taskDialog')
  const input = (name, value) => dialog.locator('[name="' + name + '"]').fill(value)
  const narrow = async () =>
    assert.ok(
      await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1),
      'Page overflow ' + p.url()
    )
  const nav = async (path) => {
    await p.goto('http://localhost:9445/#/' + path)
    await p.waitForTimeout(180)
    await narrow()
  }
  try {
    await nav('sites')
    await click('Add site')
    await p.locator('.types button').filter({hasText:'Node.js'}).press('Enter')
    assert.equal(await button('Repository').count(),0)
    await click('Docker image')
    assert.ok(await p.getByPlaceholder('Set by the image').first().isDisabled())
    assert.equal(await button('Use Laravel preset').count(),0)
    const start = p.getByPlaceholder('node server.js')
    await p.getByText('Advanced settings',{exact:true}).click()
    assert.equal(await p.getByLabel(/Memory limit/).first().inputValue(),'256')
    await click('Upload files')
    assert.equal(await p.getByLabel(/Memory limit/).first().inputValue(),'512')
    const check = async name=>{
      await p.getByLabel('Choose ZIP archive').setInputFiles({name,mimeType:'application/zip',buffer:Buffer.from('sample')})
      await click('Check files')
    }
    await check('wrong-platform.zip')
    await see(/sharp · macOS/)
    await click('Remove ZIP')
    await check('unstyled.zip')
    await see('Files checked')
    await see(/Pages would have no styles/)
    assert.equal(await start.inputValue(),'node server.js')
    await start.fill('npm start')
    await see(/Write the program itself/)
    await click('Use this command')
    await narrow()
    await p.getByRole('button',{name:/Private for now/}).click()
    await click('Create private preview')
    await button('Open preview').waitFor({timeout:11000})
    const id = p.url().split('/site/')[1].split('/')[0]
    await nav('site/'+id+'/settings')
    await see(/Newer Node.js image available/)
    await click('Change Start command')
    await dialog.getByPlaceholder('node server.js').fill('')
    assert.equal(await dialog.getByText('Enter a start command.',{exact:true}).count(),0)
    assert.ok(await button('Deploy',dialog).isDisabled())
    await dialog.getByPlaceholder('node server.js').fill('node server.js --log')
    await input('password','example')
    await click('Deploy',dialog)
    await see('The new version is online.')
    await click('Done',dialog)
    await click('Change Node.js version')
    await dialog.locator('select').selectOption('24')
    await click('Check files',dialog)
    await see('Files checked')
    await click('Deploy',dialog)
    await see('Node.js 24 is online.')
    await click('Done',dialog)
    await nav('site/'+id+'/deployments/ci')
    await p.getByLabel('Folders to pack').fill('dist\nnode_modules')
    await see(/release.zip dist node_modules/)
    await narrow()
    await nav('site/'+id+'/deployments')
    await click('Deploy')
    await check('api.zip')
    await see('Files checked')
    await see(/start command names a file/)
    await click('Use this command')
    await see(/node server.js --log → node dist/)
    await narrow()
    await nav('server/services/runtimes')
    await see('Node.js 26')
    assert.deepEqual(errors, [])
    console.log(engine, width, 'Node.js screens passed')
  } catch (e) {
    console.log((await p.locator('body').innerText()).slice(-650))
    throw e
  } finally {
    await p.close()
  }
}
;(async () => {
  const b = await engines[engine].launch(engine === 'chromium' ? { channel: 'chrome' } : { timeout: 15000 })
  try {
    for (const w of [1366, 390]) await run(b, w)
  } finally {
    await b.close()
  }
})().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
