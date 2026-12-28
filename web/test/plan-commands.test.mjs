// The commands in the review of a deployment, as they are written on the page.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from '@vue/server-renderer'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom', plugins: [vue()],
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { default: PlanCommands } = await vite.ssrLoadModule('/src/live/PlanCommands.vue')
const text = 'php artisan <b>sync</b>', shown = 'php artisan &lt;b&gt;sync&lt;/b&gt;'
async function page(props, more) {
  const app = createSSRApp({ render: () => h(PlanCommands, { review: { approved: true, commands: [{ position: 1, text, include: true, finished: true, ...more }] }, ...props }) })
  app.component('UCheckbox', { props: ['label'], template: '', render() { return h('label', this.label) } })
  return renderToString(app)
}

test('a finished command says what the review can still do about it', async () => {
  const again = 'Already finished for this version: ' + shown + '. '
  assert((await page({ choose: true })).includes(again + 'It runs again with this deployment. Leave it out if it must not run twice.'))
  const launch = await page({})
  assert(launch.includes(again + 'It runs again with this deployment.') && !launch.includes('Leave it out'))
  const promotion = await page({ promotion: true })
  assert(promotion.includes(again + 'Promoting again runs it again.') && !promotion.includes('Leave it out'))
})
test('only a finished command that will run says so', async () => {
  assert(!(await page({ choose: true }, { include: false })).includes('Already finished'))
  for (const props of [{ choose: true }, {}, { promotion: true }]) {
    const html = await page(props, { finished: undefined })
    assert(html.includes(shown) && !html.includes('Already finished') && !html.includes('<b>'))
  }
})
