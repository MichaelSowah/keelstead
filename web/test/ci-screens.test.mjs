// The screens of CI, as they are written on the page.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from '@vue/server-renderer'

const noModal = { name: 'no-modal', enforce: 'pre', resolveId: (id) => id.startsWith('@nuxt/ui/') ? '\0modal' : null, load: (id) => id === '\0modal' ? 'export default { render() { return this.$slots.content?.() } }' : null }
const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue(), noModal],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const button = { props: ['disabled'], render() { return h('button', { disabled: this.disabled }, this.$slots.default()) } }
export async function page(path, props, dashboard) {
  const { default: screen } = await vite.ssrLoadModule(path)
  const { provideDashboard } = await vite.ssrLoadModule('/dashboard/context.js')
  const inner = { render: () => h(screen, props) }
  const app = createSSRApp(dashboard ? { setup: () => (provideDashboard(), () => h(inner)) } : inner)
  if (dashboard) app.provide('dashboardModel', () => dashboard)
  app.component('UButton', button).component('Icon', { render: () => null })
  const html = await renderToString(app)
  return html.replaceAll(/<!--.*?-->| data-v-[0-9a-f]+/g, '').replaceAll(/\s+/g, ' ').replaceAll('&#39;', "'")
}
const form = (end) => ({ values: [{ name: 'DEPLOY_HOST' + end, kind: 'variable', value: '192.0.2.1' }, { name: 'IMAGE_REPOSITORY_SHOP_TEST', kind: 'variable', value: 'ghcr.io/a/b' }, { name: 'DEPLOY_KEY' + end, kind: 'secret', value: '' }],
  workflow: 'name: keelstead' + end, workflowPath: '.github/workflows/keelstead-shop.test.yml' })
const model = { kind: 'image', host: '192.0.2.1', port: 22, keys: [], ...form(''), environment: 'shop.test', repository: form('_SHOP_TEST'), branch: 'main', files: [{ path: 'Dockerfile', text: 'FROM scratch' }], runCommands: false, settings: {} }
const setup = (more) => page('/dashboard/CiSetup.vue', { model: { ...model, ...more }, generate: async () => null })
const key = { id: 'a', name: 'github', fingerprint: 'SHA256:x', state: 'active' }

test('the page of CI asks where the key will be, and starts with the environment', async () => {
  const html = await setup()
  assert.match(html, /Where will you keep the key at GitHub\?/)
  assert(html.indexOf('GitHub environment (recommended)') < html.indexOf('Repository secrets'))
  assert.match(html, /Private repositories need GitHub Pro or Team/)
  assert.match(html, /Make the environment <strong>shop\.test<\/strong> and allow only the branch main to deploy/)
  assert.match(html, /Repository variables[\s\S]*IMAGE_REPOSITORY_SHOP_TEST/)
  assert.doesNotMatch(html.split('Repository variables')[0], /IMAGE_REPOSITORY_SHOP_TEST/)
  assert.match(html, /Add this file to the branch main, because a push works only with the file on that branch/)
  assert.match(html, /Copy these files to the paths they name/)
  assert.match(html, /can read and change the data and the variables of this site/)
  assert(!html.includes('DEPLOY_HOST_SHOP_TEST'))
  const other = await setup({ branch: '' })
  assert.match(other, /Add this file to the default branch of the repository/)
  assert.doesNotMatch(other, /default branch as well/)
})
test('a stopped site keeps its keys on the page of CI, and only a new key waits', async () => {
  const html = await setup({ reason: 'site_stopped', keys: [key] })
  assert.match(html, /Start the site first\./)
  assert.match(html, /<button[^>]*aria-label="Stop github"[^>]*>|Stop</)
  assert.match(html, /<button disabled[^>]*> ?Make key/)
  assert.match(await setup({ ssh: 'keys_file' }), /keys is a link, belongs to someone else/)
  // Nothing else is there for a site without a container or an old inventory.
  assert.doesNotMatch(await setup({ reason: 'static' }), /Make key/)
  const locked = await setup({ reason: 'upgrade_needed', locked: 'Keys in the dashboard need a newer inventory.', lockCommand: 'keelstead inventory upgrade --to=34' })
  assert.equal(locked.split('Keys in the dashboard need a newer inventory.').length, 2, 'said once')
  assert.match(locked, /--to=34/)
  assert.match(locked, /<fieldset disabled/)
})
test('CI says why there is no workflow file', async () => {
  const html = await setup({ workflowReason: 'branch_name', workflow: '', workflowPath: '' })
  assert.match(html, /Save another branch for this site, or remove its repository/)
  assert.doesNotMatch(html, /Download</)
  assert.match(await setup({ workflowReason: 'project_folder', workflow: '' }), /name of the project folder/)
  assert.match(await setup({ workflowReason: 'pack_names', workflow: '' }), /name of a file or folder/)
  assert.match(await setup({ workflowReason: 'node_version', workflow: '' }), /version of Node\.js/)
})
test('the page of CI takes every path that the server writes, and refuses the rest', async () => {
  const previewWorkflow = (paths) => 'PACK ' + paths.join(' + ')
  const html = await setup({ kind: 'files', pack: ['.output/', 'pages/[id].js'], previewWorkflow })
  assert.match(html, /PACK \.output\/ \+ pages\/\[id\]\.js/)
  assert.doesNotMatch(html, /Enter a relative path/)
  assert.match(await setup({ kind: 'files', pack: ['../x'], previewWorkflow }), /Enter a relative path/)
  const many = (n) => setup({ kind: 'files', pack: Array.from({ length: n }, (_, i) => 'f' + i), previewWorkflow })
  assert.match(await many(200), /PACK f0/)
  const over = await many(201)
  assert.match(over, /up to 200 paths/)
  assert.doesNotMatch(over, /PACK f0/)
})
test('the switch of CI names what cannot be undone, and a copy without a backup', async () => {
  assert.match(await setup(), /A migration of a MySQL database cannot be undone/)
  const copy = await setup({ noBackup: 'Keelstead makes no backup of a staging copy.' })
  assert.match(copy, /Keelstead makes no backup of a staging copy\./)
  assert.doesNotMatch(copy, /MySQL|makes a backup first/)
  const dialog = (noBackup) => page('/dashboard/CiConfirm.vue', { dialog: { title: 'x', submit: 'Turn on', site: 'shop.test', text: 'y', password: true, noBackup } })
  const words = 'Keelstead makes no backup of a staging copy.'
  assert.match(await dialog(words), /Keelstead makes no backup of a staging copy\..*Operator password/)
  assert.doesNotMatch(await dialog(''), /backup/)
})
test('a waiting key shows its command after a reload, and never a private key', async () => {
  const waiting = { ...key, state: 'waiting', endsAt: '2026-12-29T10:00:00Z', install: "keelstead ci install shop.test --key='ssh-ed25519 AAAA'" }
  const html = await setup({ keys: [waiting] })
  assert.match(html, /keelstead ci install shop\.test/)
  assert.match(html, /The private key cannot be shown again/)
  assert.doesNotMatch(html, /BEGIN OPENSSH/)
  const old = await setup({ keys: [{ ...key, state: 'old', reason: 'no_line' }, { ...key, id: 'b', state: 'stopped', reason: 'address_changed' }] })
  assert.match(old, /its line is no longer in root’s file/)
  assert.match(old, /<button disabled[^>]*> ?Allow again/)
})
test('the last push says its sentence first, then the exact code, and no output', async () => {
  const html = await page('/dashboard/CiPush.vue', { push: { state: 'failed', keyName: 'github', commit: 'a1b2c3d', message: 'The new version did not go online.', code: 'commands_off', why: 'CI may no longer run commands.', command: 'php <b>artisan', noBackup: 'No backup.', sentAt: '2026-12-28T10:00:00Z' } })
  const at = ['stopped', 'github, a1b2c3d, reported by CI · 2026-12-28', 'The new version', 'CI may no longer', 'commands_off', 'php &lt;b&gt;artisan', 'No backup.'].map((x) => html.indexOf(x))
  assert(at.every((x, i) => x >= 0 && (!i || x > at[i - 1])), html)
})
test('a page that can be old says so, and the name of a key says how long it can be', async () => {
  assert.match(await setup({ stale: 'This page can be old.' }), /role="status"[^>]*>This page can be old\./)
  assert.doesNotMatch(await setup(), /can be old/)
  assert.match(await setup(), /at most 32/)
})
test('the keys of the server open the page of any site with a container', async () => {
  const html = await page('/dashboard/CiAccess.vue', { model: {}, sites: [{ id: '1', name: 'shop.test', container: true }], keys: [{ ...key, siteId: '1', siteName: 'shop.test' }] })
  assert.match(html, /shop\.test/)
  assert.match(await page('/dashboard/CiAccess.vue', { sites: [] }), /Not connected yet/)
})
test('a job of CI shows its push with its commands, and what was left out', async () => {
  const push = { state: 'failed', commit: 'a1b2c3d', message: 'Look at the site.', code: 'migration_doubt', why: 'Check the database first.', sentAt: '2026-12-28T10:00:00Z' }
  const html = await page('/dashboard/CommandResults.vue', { ci: true, result: { push, commands: [{ position: 0, migration: true, text: 'php artisan migrate', words: ['php'], state: 'command_failed', exitCode: 1, output: 'secret detail' }] } })
  assert.match(html, /Look at the site\.[^]*migration_doubt[^]*Review migration[^]*php artisan migrate/)
  const skipped = await page('/dashboard/CommandResults.vue', { ci: true, result: { push: { ...push, state: 'done', message: '', code: '' }, commands: [], ci_skipped_commands: true } })
  assert.match(skipped, /Deployed by CI/)
  assert.match(skipped, /Data commands · Did not run/)
  assert.doesNotMatch(skipped, /This version came from CI/)
})
test('the page of CI says why the check of its files failed', async () => {
  const html = await page('/dashboard/CiPush.vue', { push: { state: 'failed', message: 'See the reason.', sentAt: '2026-12-28T10:00:00Z' }, check: { code: 'package_harmful', package: 'bad/package' } })
  assert.match(html, /bad\/package/)
})
test('Deployments shows a push that CI sent and that never became a job, as its answer says', async () => {
  const last = { state: 'failed', message: 'The check of the files failed. The page Deployments shows the reason.', commit: 'a1b2c3d', sentAt: '2026-12-28T10:00:00Z' }
  const deployments = (ci) => page('/dashboard/CiDeployment.vue', {}, { s: { live: true, ci: {} }, curr: { ci: { keys: [], ...ci } }, go() {} })
  assert.match(await deployments({ last, check: { code: 'archive_refused', entry: '.env' } }), /The deployment by CI stopped.*This file cannot be used\. · \.env/)
  // A job has its own place on this page, and a good push needs none.
  assert.doesNotMatch(await deployments({ last: { ...last, jobId: 'b' } }), /The deployment by CI stopped/)
  assert.doesNotMatch(await deployments({ last: { ...last, state: 'done' } }), /Deployed by CI/)
})

test('a static site says which files a push removes', async () => {
  const text = 'After a push, only the two newest versions keep their files. You can no longer roll back to older ones.'
  assert((await setup({ outputFolder: 'dist' })).includes(text))
  assert(!(await setup({})).includes(text))
})

test('only an administrator changes the address, which every site shows', async () => {
  const fields = (html) => html.match(/<input id="ci(Host|Port)"[^>]*>/g).map((x) => / disabled/.test(x))
  assert.deepEqual(fields(await setup()), [false, false])
  const html = await page('/dashboard/CiSetup.vue', { model, generate: async () => null, addressLocked: true })
  assert.deepEqual(fields(html), [true, true])
  assert.match(html, /<small>Your role cannot do this\.<\/small>/)
})
