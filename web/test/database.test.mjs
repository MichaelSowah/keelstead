import test from 'node:test'
import assert from 'node:assert/strict'
import {
  connectionFor,
  databaseRecords,
  importProblem,
  stagingOnly,
  applicationUser,
  nameProblem,
  suggestedOwner
} from '../dashboard/database.js'
import { databaseSnapshot, databaseActions, sampleDatabase } from '../review/databases.js'
import { dataMessages } from '../src/dataMessages.ts'
import { jobResult } from '../src/presentation.ts'

test('database and user names follow server length, prefix and reservation rules', () => {
  const long = 'a'.repeat(31)
  assert.equal(nameProblem(long, true), '')
  assert.match(nameProblem(long + 'x', true), /31/)
  assert.equal(nameProblem(long + 'x'), '')
  assert.match(nameProblem(long + 'xx'), /32/)
  assert.equal(suggestedOwner(long), 'a'.repeat(26) + '_owner')
  assert.equal(applicationUser(long), 'a'.repeat(28) + '_app')
  for (const name of ['pg_log', 'ks_system', 'postgres', 'mysql', 'root', 'template0'])
    assert.equal(nameProblem(name), dataMessages.name_reserved)
  for (const name of ['1site', 'my-account', 'UPPER', 'á']) assert.ok(nameProblem(name))
})

test('sample database caps, unique server names and one-time passwords', async () => {
  const site = { db: [], vars: [], php: true }
  const other = { db: [sampleDatabase('elsewhere')] }
  const flow = {}
  const jobs = []
  const action = databaseActions({ sites: [site, other] }, flow, (...args) => jobs.push(args))
  const create = (name) => {
    action('database-create', site)
    return flow.database.submit({ name, owner: suggestedOwner(name), engine: 'postgresql' })
  }
  assert.equal((await create('elsewhere')).error, dataMessages.name_taken)
  for (let i = 0; i < 10; i++) assert.ok((await create('db' + i)).created)
  assert.equal(site.db.filter((d) => d.main).length, 1)
  assert(site.db[1].variables.includes('DB1_DB_HOST'))
  assert.equal((await create('extra')).error, dataMessages.database_limit)
  const add = (name) => {
    action('database-user-add', site, site.db[0])
    return flow.database.submit({ database: 'db0', permission: 'migration', name })
  }
  assert.equal((await add('elsewhere_app')).error, dataMessages.name_taken)
  for (let i = 0; i < 20; i++) {
    const { password } = await add('user' + i)
    assert.ok(password)
    assert(!JSON.stringify([site, flow, jobs]).includes(password))
  }
  assert.equal((await add('extra')).error, dataMessages.user_limit)
  assert.equal(site.db[0].users.length, 22)
  assert.equal(jobs.length, 30)
})

test('job results explain the Step B refusal codes', () => {
  assert.match(jobResult('failed', 'restart_failed', 'database-app-password'), /Continue/)
  for (const [code, message] of Object.entries(dataMessages)) assert.equal(jobResult('failed', code), message)
})

test('import file types and the upload limit depend on the destination', () => {
  const size = 512 * 1024 * 1024
  for (const engine of ['mysql', 'postgresql-16']) {
    for (const name of ['demo.sql', 'a.SQL.GZ']) {
      assert.equal(importProblem({ name, size }, engine), '')
      assert.match(importProblem({ name, size: size + 1 }, engine), /512 MiB/)
      assert.ok(importProblem({ name, size: 0 }, engine))
    }
    assert.ok(importProblem({ name: 'demo.sql.zip', size }, engine))
    assert.equal(!importProblem({ name: 'db.dump', size }, engine), engine !== 'mysql')
  }
})
test('staging-only names and historical access are independent of current database users', () => {
  const site = { db: [sampleDatabase('orders')], stage: { databases: ['orders', 'analytics'] } }
  const reader = { name: 'reports', permission: 'read', password: 'never saved' }
  site.db[0].users.push(reader)
  const snapshot = databaseSnapshot(site)
  reader.permission = 'migration'
  assert.deepEqual(snapshot[0].users, [{ name: 'reports', permission: 'read' }])
  assert.deepEqual(stagingOnly(site), ['analytics'])
  for (const db of [site.db[0], sampleDatabase('shop', { engine: 'mysql-8.0' })]) {
    const { host, port, command } = connectionFor(db)
    assert.equal(host, '127.0.0.1')
    assert(command.includes(host + ':' + port + ':/run/'))
    assert(!command.includes(reader.password))
    const flow = {}
    databaseActions({ sites: [site] }, flow, () => {})('details', site, db)
    assert.equal(flow.database.connection.command, command)
  }
})

test('Continue setup uses exactly the reserved name, engine and owner, even at the database limit', async () => {
  const db = { ...sampleDatabase('events', { owner: 'events_admin', main: false }), status: 'incomplete' }
  const site = { db: [...Array.from({ length: 9 }, (_, i) => sampleDatabase('db' + i)), db], vars: [] }
  const flow = {}
  databaseActions({ sites: [site] }, flow, () => {})('database-create', site, db)
  assert.equal(flow.database.continuing, true)
  const original = { name: db.name, owner: db.owner, engine: 'postgresql' }
  for (const change of [{ owner: 'someone' }, { name: 'other' }, { engine: 'mysql' }, { file: {} }]) {
    assert.ok((await flow.database.submit({ ...original, ...change })).error)
    assert.equal(db.status, 'incomplete')
  }
  assert.ok((await flow.database.submit(original)).created)
  assert.equal(site.db.length, 10)
  assert.equal(db.status, 'ready')
  assert.equal(db.owner, original.owner)
  assert.equal(db.main, false)
  assert.ok((await flow.database.submit(original)).error)
})

test('An unfinished user only accepts the matching action and permission', async () => {
  const db = sampleDatabase('orders')
  const user = { name: 'report_reader', permission: 'read', status: 'incomplete', pendingAction: 'adding' }
  db.users.push(user)
  const site = { db: [db] }
  const flow = {}
  const open = databaseActions({ sites: [site] }, flow, () => {})
  const input = { database: db.name, name: user.name, permission: user.permission }
  for (const verb of ['database-user-password', 'database-user-remove']) {
    open(verb, site, db, user)
    assert.equal((await flow.database.submit(input)).error, dataMessages.user_incomplete)
  }
  open('database-user-add', site, db, user)
  assert.ok((await flow.database.submit({ ...input, permission: 'write' })).error)
  assert.ok((await flow.database.submit(input)).password)
  assert.equal(user.status, 'ready')
  assert.equal(db.users.length, 3)
  assert.ok((await flow.database.submit(input)).error)
  assert.equal(user.permission, 'read')
})

test('Unfinished setup and removal block new databases and existing imports before a job is started', async () => {
  for (const pending of [
    { status: 'incomplete' },
    { status: 'incomplete', removing: true },
    { status: 'provisioning' }
  ]) {
    const main = sampleDatabase('orders')
    const site = {
      id: 1,
      name: 'shop.test',
      db: [main, { ...sampleDatabase('events', { main: false }), ...pending }],
      vars: []
    }
    const flow = { transfers: [], deploying: () => false }
    const action = databaseActions({ sites: [site] }, flow, () => assert.fail('Unexpected job'))
    action('database-create', site)
    assert.match(
      (await flow.database.submit({ name: 'books', engine: 'postgresql', owner: 'books_owner' })).error,
      /events/
    )
    action('database-import', site, main)
    assert.match(
      (await flow.database.submit({ database: 'orders', file: { name: 'backup.sql', size: 20 } })).error,
      /events/
    )
    assert.equal(site.db.length, 2)
    assert.equal(flow.transfers.length, 0)
  }
})

// The table as the page builds it, without the page.
const parts = {
  table: (headers, rows, add) => ({ rows, add }), row: (cells, ...actions) => ({ cells, actions: actions.filter(Boolean) }),
  label: (name, sub) => ({ name, sub }), pill: (label) => ({ pill: label }),
  act: (name, fn) => ({ name, fn, attrs: {} }), backup() {}, newDB() {}, dbUser() {}, dbAction() {}
}
const liveSite = (more) => ({ name: 'shop.test', db: [sampleDatabase('shop')], ...more })

test('an action the server cannot run stays visible, disabled, with its reason', () => {
  const blocked = (site, action) => action === 'database-import' ? 'Not connected yet' : ''
  const { rows, add } = databaseRecords([liveSite()], liveSite(), false, { ...parts, blocked })
  const find = (name) => rows[0].actions.find((a) => a.name === name)
  assert.deepEqual([find('Import').attrs.disabled, find('Import').attrs.title], [true, 'Not connected yet'])
  assert.equal(find('Add user').attrs.disabled, undefined)
  assert.equal(find('Connect').attrs.disabled, undefined)
  assert.equal(add.attrs.disabled, undefined)
  const none = databaseRecords([liveSite()], liveSite(), false, { ...parts, blocked: (site, a) => a.startsWith('database-') ? 'Production only' : '' })
  assert.equal(none.add.attrs.title, 'Production only')
  const users = databaseRecords([liveSite()], liveSite(), true, { ...parts, blocked: (site, a) => a.startsWith('database-') ? 'Production only' : '' })
  assert.equal(users.add.attrs.disabled, true)
  assert.equal(users.rows[0].actions.find((a) => a.name === 'Inspect').attrs.disabled, undefined)
  assert.equal(users.rows[0].actions.find((a) => a.name === 'Change password').attrs.disabled, true)
})

test('a database of a site without a release is not said to need a restart', () => {
  const status = (more, db) => databaseRecords([liveSite({ ...more, db: [{ ...sampleDatabase('shop'), ...db }] })], liveSite(), false, parts).rows[0].cells[3].pill
  assert.equal(status({ registered: true }, { applied: false }), 'Not deployed')
  assert.equal(status({}, { applied: false }), 'Restart required')
  assert.equal(status({}, { applied: true }), 'Ready')
})
