// The form of a project and the PHP runtimes, as they are written on the page.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from '@vue/server-renderer'

// Only the browser can show a window of the component library.
const noModal = { name: 'no-modal', enforce: 'pre', resolveId: (id) => id.startsWith('@nuxt/ui/') ? '\0modal' : null, load: (id) => id === '\0modal' ? 'export default { render: () => null }' : null }
const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue(), noModal],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const button = { props: ['disabled'], render() { return h('button', { disabled: this.disabled }, this.$slots.default()) } }
async function page(path, props) {
  const { default: screen } = await vite.ssrLoadModule(path)
  const app = createSSRApp({ render: () => h(screen, props) })
  app.component('UCheckbox', {render:()=>null}).component('UButton', button).component('Icon', { render: () => null })
  return renderToString(app)
}

test('the name of a chosen ZIP cannot turn around or hide a part of itself', async () => {
  const html = await page('/dashboard/ProjectFiles.vue', { form: { source: 'files', file: 'shop-\u202efdp.zip' }, model: { upload: { sent: 1, size: 2, state: 'sending' } } })
  assert.match(html, /<strong[^>]*>shop-\ufffdfdp\.zip</)
  assert(!html.includes('\u202e'))
  assert((await page('/dashboard/ProjectFiles.vue', { form: { source: 'files', file: '' }, model: {} })).includes('Choose a ZIP archive'))
})

test('a PHP version can only be used once there is a site from files', async () => {
  const runtimes = (sites) => page('/dashboard/PhpRuntimes.vue', { model: { rows: [{ version: '8.6', sites: [], state: 'available' }], sites } })
  const none = await runtimes([])
  assert.match(none, /<button disabled[^>]*>Use version</)
  assert(none.includes('Create a PHP site from files first.'))
  const some = await runtimes([{ id: '1', name: 'shop.test' }])
  assert.match(some, /<button[^>]*>Use version</)
  assert.doesNotMatch(some, /disabled[^>]*>Use version|Create a PHP site/)
  assert.doesNotMatch(await page('/dashboard/PhpRuntimes.vue', { model: { loading: true, rows: [], sites: [] } }), /Create a PHP site/)
})

test('loading and failed reads show no stale traffic or SFTP controls or empty placeholders', async () => {
  for (const component of ['TrafficRestrictions', 'TrafficRules', 'SftpAccounts']) {
    for (const state of [{ loading: true }, { readError: 'Cannot read this site.' }]) {
      const html = await page('/dashboard/' + component + '.vue', { model: { ...state, rows: [], homes: [] } })
      assert.match(html, state.loading ? /Reading/ : /Cannot read this site\./)
      assert.doesNotMatch(html, /<form|No rules yet|Turn on Force HTTPS|No SFTP accounts|no folder to share/)
    }
  }
})

test('a check names the files in writable folders that Node.js could load', async () => {
  const check = (notices, totals) => page('/dashboard/FileCheck.vue', { type: 5, model: { result: { count: 2, bytes: 3, file: 'api.zip', notices, totals } } })
  const html = await check({ writable_code: ['data/a.js', 'data/b.mjs'] }, { writable_code: 9 })
  assert.match(html, /The site can change these files and run them: data\/a\.js, data\/b\.mjs …/)
  assert.doesNotMatch(await check({ writable_code: ['data/a.js'] }, { writable_code: 1 }), /…/)
  assert.doesNotMatch(await check({}, {}), /can change these files/)
})

test('a failed read of the Cloudflare networks says why and offers nothing', async () => {
  const html = await page('/dashboard/CloudflareReview.vue', { model: { readError: 'Cannot read the list.', added: [], removed: [] } })
  assert.match(html, /Cannot read the list\./)
  assert.doesNotMatch(html, /<button(?! disabled)[^>]*>Review and use/)
})
