// Serve the compiled review from memory through Playwright, without a server.
// Build with vite build --mode review --outDir dist/review.
const engines = require(process.env.REVIEW_PLAYWRIGHT || 'playwright-core')
const { join } = require('node:path')
const origin = 'http://localhost:9445'
for (const engine of ['chromium', 'webkit', 'firefox'])
  exports[engine] = {
    async launch(options) {
      const b = await engines[engine].launch(process.env.REVIEW_BROWSER ? {...options,executablePath:process.env.REVIEW_BROWSER} : options)
      const open = b.newPage.bind(b)
      b.newPage = async (opts) => {
        const p = await open({ ...opts, serviceWorkers: 'block' })
        await p.route('**/*', (route) => {
          const r = route.request(),
            url = new URL(r.url())
          if (url.origin !== origin || r.method() !== 'GET' || !/^\/(assets\/[^/]+)?$/.test(url.pathname))
            return route.abort()
          return route.fulfill({
            path: join(__dirname, '../dist/review', url.pathname === '/' ? 'index.html' : url.pathname)
          })
        })
        return p
      }
      return b
    }
  }
