// The words for a saved variable or a database change, from the job alone.
import test from 'node:test'
import assert from 'node:assert/strict'
import { changeView } from '../src/changes.ts'
import { jobName, jobResult, waitReasons } from '../src/presentation.ts'
import { dataMessages } from '../src/dataMessages.ts'
import { driverMessage } from '../dashboard/database.js'

const job = (operation, state, more) => ({ operation, state, resultCode: 'pending', waitCode: 'none', ...more })
const saving = (save, restart) => ({ stages: [{ id: 'save', state: save }, { id: 'restart', state: restart }] })

test('database and variable jobs have names', () => {
  assert.equal(jobName({ operation: 'database-user-add' }), 'Add database user')
  assert.equal(jobName({ operation: 'database-user-password' }), 'Change database password')
  assert.equal(jobName({ operation: 'database-user-remove' }), 'Remove database user')
  assert.equal(jobName({ operation: 'database-app-password' }), 'Change application password')
  assert.equal(jobName({ operation: 'database-create' }), 'Create database')
  assert.equal(jobName({ operation: 'database-export' }), 'Export database')
})

test('a change that waits says what it waits for', () => {
  assert.equal(waitReasons.deployment, 'Waiting for the deployment to finish.')
  const held = changeView(job('env-set', 'waiting', { waitCode: 'deployment' }))
  assert.deepEqual([held.kind, held.text, held.waiting], ['working', 'Waiting for the deployment to finish.', true])
  const queued = changeView(job('env-set', 'waiting', { waitCode: 'another_site' }))
  assert.deepEqual([queued.text, queued.waiting], [waitReasons.another_site, false])
})

test('saving and restarting are two steps', () => {
  assert.equal(changeView(job('env-set', 'running')).text, 'Saving…')
  assert.equal(changeView(job('env-set', 'running', saving('running', 'pending'))).text, 'Saving…')
  assert.equal(changeView(job('env-set', 'running', saving('done', 'running'))).text, 'Saved. Restarting…')
  assert.equal(changeView(job('env-unset', 'running')).text, 'Removing…')
})

test('a saved variable is not called live before a restart', () => {
  const only = changeView(job('env-set', 'succeeded', { resultCode: 'complete' }), 'MAIL_HOST')
  assert.deepEqual([only.kind, only.text], ['done', 'Saved MAIL_HOST.'])
  assert.equal(changeView(job('env-unset', 'succeeded', { resultCode: 'complete' }), 'MAIL_HOST').text, 'Removed MAIL_HOST.')
  // A reload knows no name.
  assert.equal(changeView(job('env-set', 'succeeded', { resultCode: 'complete' })).text, 'Variable saved.')
  assert.equal(changeView(job('env-unset', 'succeeded', { resultCode: 'complete' })).text, 'Variable removed.')
  const both = changeView(job('env-set', 'succeeded', { resultCode: 'complete', ...saving('done', 'done') }), 'MAIL_HOST')
  assert.deepEqual([both.kind, both.text], ['done', 'Restart complete. All saved variables are in use.'])
})

test('a failed restart says the change is saved', () => {
  const view = changeView(job('env-set', 'failed', { resultCode: 'restart_failed', ...saving('done', 'failed') }), 'MAIL_HOST')
  assert.deepEqual([view.kind, view.text], ['stopped', dataMessages.restart_failed])
})

test('nothing is claimed when the result is unknown', () => {
  for (const operation of ['env-set', 'database-create', 'database-user-add', 'database-app-password']) {
    const view = changeView(job(operation, 'review', { resultCode: 'unknown' }))
    assert.equal(view.kind, 'review')
    assert.match(view.text, /could not confirm/)
  }
  const traffic = changeView(job('env-set', 'switched', { committedRevision: 8, ...saving('done', 'done') }))
  assert.equal(traffic.kind, 'review')
  assert.match(traffic.text, /online.*workers, the scheduler and cleanup/)
})

test('a cancelled change did nothing', () => {
  assert.equal(changeView(job('env-set', 'cancelled')).text, 'Cancelled. Nothing was changed.')
})

test('database changes say what happened', () => {
  const done = (operation) => changeView(job(operation, 'succeeded', { resultCode: 'complete' })).text
  assert.equal(done('database-create'), 'Database created. Restart the site to use it.')
  assert.equal(done('database-user-add'), 'User added.')
  assert.equal(done('database-user-remove'), 'User removed.')
  assert.equal(done('database-user-password'), 'Password changed.')
  assert.equal(done('database-app-password'), 'Application password changed. The site is using it.')
  assert.match(changeView(job('database-app-password', 'running')).text, /restarts twice/)
  assert.equal(changeView(job('database-app-password', 'failed', { resultCode: 'restart_failed' })).text,
    jobResult('failed', 'restart_failed', 'database-app-password'))
})

test('a missing engine or driver is explained', () => {
  assert.match(dataMessages.engine_missing, /keelstead database install mysql/)
  assert.equal(dataMessages.mysql_driver_missing, driverMessage)
  assert.match(dataMessages.pdo_pgsql_missing, /pdo_pgsql/)
})
