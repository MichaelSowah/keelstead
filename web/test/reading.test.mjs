// A page reads itself once when it opens. One lost read must not leave it empty.
import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'

const vite = await createServer({ configFile: false, logLevel: 'error', appType: 'custom',
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true } })
after(() => vite.close())
const { reread } = await vite.ssrLoadModule('/src/console.ts')
const { Failure } = await vite.ssrLoadModule('/src/api.ts')

// A clock that moves only when the reader waits.
function reader(...answers) {
  const flight = new AbortController()
  const seen = { reads: 0, waited: 0, flight }
  const run = () => reread(async () => {
    seen.reads++
    const next = answers.length > 1 ? answers.shift() : answers[0]
    if (next instanceof Error || next instanceof Failure) throw next
    return next
  }, flight.signal, async (ms) => { seen.waited += ms; seen.onWait?.() }, () => seen.waited)
  return { seen, run }
}

test('reads again after a lost connection or a short outage', async () => {
  for (const lost of [new TypeError('Failed to fetch'), new Failure(), new Failure(502), new Failure(503, 'unavailable')]) {
    const { seen, run } = reader(lost, 'the site')
    assert.equal(await run(), 'the site')
    assert.equal(seen.reads, 2)
  }
})

test('reports an outage that lasts, within seconds', async () => {
  const { seen, run } = reader(new Failure(503, 'unavailable'))
  await assert.rejects(run(), (e) => e.status === 503)
  assert.ok(seen.reads > 2 && seen.waited >= 3000 && seen.waited <= 5000, JSON.stringify(seen))
})

test('waits as long as a busy server asks, when that is short', async () => {
  const { seen, run } = reader(new Failure(429, 'busy', 2), 'the site')
  assert.equal(await run(), 'the site')
  assert.equal(seen.waited, 2000)
  await assert.rejects(reader(new Failure(429, 'throttled', 30)).run(), (e) => e.delay === 30)
})

test('never repeats an answer', async () => {
  for (const status of [400, 401, 403, 404, 409, 421]) {
    const { seen, run } = reader(new Failure(status))
    await assert.rejects(run(), (e) => e.status === status)
    assert.equal(seen.reads, 1)
  }
})

test('stops when the page changes', async () => {
  const { seen, run } = reader(new Failure(503, 'unavailable'))
  seen.onWait = () => seen.flight.abort()
  await assert.rejects(run())
  assert.equal(seen.reads, 1)
})
