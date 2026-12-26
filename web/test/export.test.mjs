// The parts of a database export become one file, or none at all.
import test from 'node:test'
import assert from 'node:assert/strict'
import { collect, partSize, readPart } from '../src/export.ts'
import { Failure } from '../src/api.ts'

const job = '11111111-1111-4111-8111-111111111111'
const content = new Uint8Array(2 * partSize + 77).map((_, i) => i % 251)
const quick = async () => {}
const part = (n) => ({ data: new Blob([content.slice(n * partSize, (n + 1) * partSize)]), total: content.length })
const signal = () => new AbortController().signal

test('one part is asked for with the session’s proof and checked', async () => {
  const asked = []
  let answer
  globalThis.fetch = async (url, options) => { asked.push([url, options]); return answer }
  const headers = { 'Content-Type': 'application/octet-stream', 'X-Keelstead-Size': String(content.length) }
  answer = new Response(content.slice(2 * partSize), { headers })
  assert.deepEqual([(await readPart(job, 2, 'proof', signal())).data.size, asked[0][0]], [77, '/api/v1/jobs/' + job + '/export/parts/2'])
  const { method, body, headers: sent } = asked[0][1]
  assert.deepEqual([method, body, sent['X-CSRF-Token'], sent['Content-Type']], ['POST', '{}', 'proof', 'application/json'])
  for (const wrong of [
    new Response(content.slice(0, 50), { headers }),
    new Response(content.slice(2 * partSize), { headers: { ...headers, 'Content-Type': 'text/html' } }),
    new Response(content.slice(2 * partSize), { headers: { 'Content-Type': 'application/octet-stream' } })
  ]) {
    answer = wrong
    await assert.rejects(readPart(job, 2, 'proof', signal()), Failure)
  }
  answer = Response.json({ code: 'not_found' }, { status: 404 })
  await assert.rejects(readPart(job, 0, 'proof', signal()), (e) => e.status === 404 && e.code === 'not_found')
})

test('parts arrive in order, a lost one again, and progress never goes back', async () => {
  const asked = []
  const said = []
  let lose = 3
  const file = await collect(async (n) => {
    asked.push(n)
    if (n === 1 && lose-- > 0) throw new TypeError('network')
    return part(n)
  }, signal(), (received, total) => said.push([received, total]), quick)
  assert.deepEqual(asked, [0, 1, 1, 1, 1, 2])
  assert.deepEqual(new Uint8Array(await file.arrayBuffer()), content)
  assert.deepEqual(said, [partSize, 2 * partSize, content.length].map((n) => [n, content.length]))
})

test('a refusal, a dead connection, another file or signing out gives no file', async () => {
  let asked = 0
  await assert.rejects(collect(async () => { asked++; throw new Failure(404, 'not_found') }, signal(), () => {}, quick), (e) => e.status === 404)
  assert.equal(asked, 1)
  // A short break does not cost the prepared copy. A dead connection ends.
  asked = 0
  let waited = 0
  const wait = async (ms) => { waited += ms }
  await collect(async (n) => { if (waited < 100000) throw new TypeError('network'); return part(n) }, signal(), () => {}, wait)
  waited = 0
  await assert.rejects(collect(async () => { asked++; throw new TypeError('network') }, signal(), () => {}, wait), TypeError)
  assert.deepEqual([asked, waited], [27, 120000])
  await assert.rejects(collect(async (n) => ({ ...part(n), total: content.length + n }), signal(), () => {}, quick), Failure)
  const flight = new AbortController()
  await assert.rejects(collect(async (n) => { if (n === 1) flight.abort(); return part(n) }, flight.signal, () => {}, quick), { name: 'AbortError' })
})
