import test from 'node:test'
import assert from 'node:assert/strict'
import { importProblem, importRequest, importRows, linkFor, needsAttention, rowNotes } from '../dashboard/envImport.js'
import { harmless, fillAgain, setupRequest, siteDraft, validateDraft } from '../dashboard/siteDraft.js'

const row = (result, name) => result.rows.find((r) => r.name === name)

test('a connection variable of the application follows the site’s database', () => {
  for (const [name, engine, want] of [
    ['DB_PGSQL_HOST', 'postgresql', 'DB_HOST'], ['DB_PGSQL_PASSWORD', 'postgresql', 'DB_PASSWORD'], ['POSTGRES_DB', 'postgresql', 'DB_DATABASE'],
    ['POSTGRES_USER', 'postgresql', 'DB_USERNAME'], ['DB_NAME', 'mysql', 'DB_DATABASE'], ['MYSQL_URL', 'mysql', 'DATABASE_URL'], ['DB_USER', 'postgresql', 'DB_USERNAME'],
    ['DB_MYSQL_HOST', 'postgresql', ''], ['DB_PGSQL_HOST', 'mysql', ''], ['DB_PGSQL_HOST', '', ''], ['DB_PGSQL_SCHEMA', 'postgresql', ''],
    ['DB_HOST', 'postgresql', ''], ['DATABASE_URL', 'postgresql', ''], ['REDIS_HOST', 'postgresql', ''], ['OLD_DB_HOST', 'postgresql', '']
  ]) assert.equal(linkFor(name, engine), want, name + ' ' + engine)
})

test('an import shows what it replaces, leaves out and points to this computer', () => {
  const text = 'APP_NAME="My app"\nDB_HOST=127.0.0.1\nDB_PGSQL_HOST=localhost\nAPI_URL=http://localhost:8000\nTOKEN=new\nPGHOST=x\nnot a line\nCOLOR=ab#cd\nEMPTY=\nSITE=${MISSING}/x\n'
  const result = importRows(text, { saved: [{ name: 'TOKEN', secret: true }], supplied: ['DB_HOST'], engine: 'postgresql' })
  assert.deepEqual(result.left, ['Line 7: This is not a line of a .env file.'])
  assert.equal(row(result, 'DB_HOST').use, false)
  assert.equal(row(result, 'PGHOST').use, false)
  assert.deepEqual(rowNotes(row(result, 'PGHOST'), true), ['Managed by Keelstead.'])
  assert.deepEqual(rowNotes(row(result, 'API_URL'), true), ['Points to your own computer.'])
  assert.deepEqual(rowNotes(row(result, 'DB_PGSQL_HOST'), true), [])
  assert.deepEqual(rowNotes(row(result, 'DB_PGSQL_HOST'), false), ['Points to your own computer.'])
  assert.deepEqual(rowNotes(row(result, 'TOKEN'), true), ['Replaces the saved value.'])
  assert.deepEqual(result.rows.filter((r) => needsAttention(r, true)).map((r) => r.name), ['DB_HOST', 'API_URL', 'PGHOST', 'COLOR', 'SITE'])
  row(result, 'APP_NAME').type = 'Setting'
  assert.deepEqual(importRequest(result.rows, true), [
    { name: 'APP_NAME', kind: 'setting', mode: 'add', value: 'My app' }, { name: 'DB_PGSQL_HOST', kind: 'secret', mode: 'add', link: 'DB_HOST' },
    { name: 'API_URL', kind: 'secret', mode: 'add', value: 'http://localhost:8000' }, { name: 'TOKEN', kind: 'secret', mode: 'replace', value: 'new' },
    { name: 'COLOR', kind: 'secret', mode: 'add', value: 'ab' }, { name: 'EMPTY', kind: 'secret', mode: 'add', value: '' },
    { name: 'SITE', kind: 'secret', mode: 'add', value: '${MISSING}/x' }
  ])
  assert.deepEqual(importRequest(result.rows, false)[1], { name: 'DB_PGSQL_HOST', kind: 'secret', mode: 'add', value: 'localhost' })
})

test('an import keeps the type of a setting and never clears a saved value unasked', () => {
  const saved = [{ name: 'APP_NAME', value: 'Shop' }, { name: 'MAIL_PASSWORD', secret: true }]
  const result = importRows('APP_NAME=New\nMAIL_PASSWORD=\nOTHER=\n', { saved })
  assert.deepEqual(importRequest(result.rows, true), [
    { name: 'APP_NAME', kind: 'setting', mode: 'replace', value: 'New' }, { name: 'OTHER', kind: 'secret', mode: 'add', value: '' }
  ])
  assert.deepEqual(result.rows.filter((r) => needsAttention(r, true)).map((r) => r.name), ['MAIL_PASSWORD'])
  assert.match(rowNotes(row(result, 'MAIL_PASSWORD'), true).join(), /Empty in this file/)
  const link = row(importRows('DB_PGSQL_HOST=', { saved: [{ name: 'DB_PGSQL_HOST', secret: true }], engine: 'postgresql' }), 'DB_PGSQL_HOST')
  assert.deepEqual([link.use, needsAttention(link, true), needsAttention(link, false)], [true, false, true])
  assert.match(rowNotes(link, false).join(), /clears the saved value/)
})

test('a form that asks for some names takes only those', () => {
  const key = 'base64:' + 'A'.repeat(43) + '='
  const result = importRows('APP_ENV=x\nMAIL_HOST=m\nAPP_KEY=' + key, { asked: ['APP_ENV', 'APP_KEY'], laravel: true, adding: true })
  assert.deepEqual(result.rows.map((r) => [r.name, r.use, r.key]), [['APP_ENV', true, false], ['APP_KEY', true, true]])
})

test('Laravel’s own variables stay with Keelstead, and its key has its own field', () => {
  const key = 'base64:' + 'A'.repeat(43) + '='
  const text = 'APP_ENV=local\nAPP_KEY=' + key + '\n'
  const adding = importRows(text, { laravel: true, adding: true })
  assert.equal(row(adding, 'APP_ENV').use, false)
  assert.equal(row(adding, 'APP_KEY').key, true)
  assert.equal(row(importRows('APP_KEY=short', { laravel: true, adding: true }), 'APP_KEY').blocked, 'Not a valid Laravel key.')
  assert.equal(row(importRows(text, { laravel: true }), 'APP_KEY').use, false)
  assert.equal(row(importRows('APP_KEY=short', { laravel: true }), 'APP_KEY').blocked, 'Not a valid Laravel key.')
  assert.equal(row(importRows(text), 'APP_KEY').use, true)
})

test('an import stays within the limits of a site and of one request', () => {
  const many = Array.from({ length: 512 }, (_, i) => ({ name: 'V' + i, kind: 'secret', mode: 'add', value: '' }))
  assert.equal(importProblem(many, 0), '')
  assert.match(importProblem(many, 1), /512/)
  assert.equal(importProblem([{ ...many[0], mode: 'replace' }], 512), '')
  assert.match(importProblem([], 0), /at least one/)
  assert.match(importProblem(many.slice(0, 7).map((v) => ({ ...v, value: 'x'.repeat(16000) })), 0), /too large/)
})

test('the form for a new site keeps links and empty values, and saves no value in the browser', () => {
  const f = { ...siteDraft('site-1.localhost:9443'), type: 0, source: 'image', image: 'ghcr.io/a/b:1', database: true, private: true }
  f.vars = [{ name: 'DB_PGSQL_HOST', value: '', secret: true, link: 'DB_HOST' }, { name: 'EMPTY', value: '', secret: true, empty: true }, { name: 'COLOR', value: 'red', secret: false }, { name: 'OLD', value: 'x' }]
  assert.equal(validateDraft(f, () => ''), '')
  assert.deepEqual(setupRequest(f, 'd').variables, [
    { name: 'DB_PGSQL_HOST', value: '', secret: true, link: 'DB_HOST' }, { name: 'EMPTY', value: '', secret: true }, { name: 'COLOR', value: 'red', secret: false }, { name: 'OLD', value: 'x', secret: true }
  ])
  assert.match(validateDraft({ ...f, database: false }, () => ''), /DB_PGSQL_HOST is filled from the site’s database/)
  const again = siteDraft('')
  fillAgain(again, harmless(f))
  assert.deepEqual(again.vars, [{ name: 'DB_PGSQL_HOST', value: '', link: 'DB_HOST' }, { name: 'EMPTY', value: '' }, { name: 'COLOR', value: '' }, { name: 'OLD', value: '' }])
  f.vars = [{ name: 'A', value: '' }]
  assert.match(validateDraft(f, () => ''), /name and a value/)
})
