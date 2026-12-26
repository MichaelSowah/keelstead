// In-memory responses only. Keep generated passwords out of the site and job records.
import { reactive } from 'vue'
import { transfer } from './transfers.js'
import {
  applicationUser,
  connectionFor,
  suggestedOwner,
  databaseConflict,
  driverMessage,
  databaseBlock
} from '../dashboard/database.js'
import { databaseNames } from '../dashboard/siteDraft.js'
import { dataMessages } from '../src/dataMessages.ts'

export function sampleDatabase(
  name,
  {
    main = true,
    php = true,
    owner = suggestedOwner(name),
    engine = 'postgresql-16',
    applied = true,
    sizeBytes = 0
  } = {}
) {
  const variables = main
    ? [
        ...(engine === 'postgresql-16'
          ? ['PGHOST', 'PGPORT', 'PGUSER', 'PGPASSWORD', 'PGDATABASE']
          : ['DB_SOCKET']),
        ...(php ? databaseNames : [])
      ]
    : [...databaseNames, ...(engine === 'mysql-8.0' ? ['DB_SOCKET'] : [])].map(
        (key) => name.toUpperCase() + '_' + key
      )
  return {
    name,
    connectionDatabase: name,
    owner,
    sizeBytes,
    engine,
    main,
    variables,
    applied,
    removing: false,
    status: 'ready',
    users: [
      { name: owner, permission: 'owner', system: true, status: 'ready' },
      { name: applicationUser(name), permission: 'application', system: true, status: 'ready' }
    ]
  }
}

export function applySaved(site) {
  // Only applied changes belong in a rollback review. Keep names alone.
  const names = site.vars
    .filter((v) => v.pending)
    .map((v) => v.name)
    .concat(site.removedVariables || [])
  for (const release of site.releases)
    release.changedVariables = [...new Set([...(release.changedVariables || []), ...names])].sort()
  site.removedVariables = []
  site.restartRequired = false
  for (const v of site.vars) v.pending = false
  for (const db of site.db) if (db.status === 'ready') db.applied = true
}

export function databaseActions(s, flow, job, helpers) {
  function dbAction(action, site, database, user) {
    const application = action === 'database-app-password'
    const continuing =
      action === 'database-create'
        ? database?.status === 'incomplete' && !database.removing
        : user?.status === 'incomplete'
    flow.database = {
      action,
      site,
      database,
      user,
      continuing,
      connection: action === 'details' ? connectionFor(database) : null,
      sample: true,
      mysql: flow.mysql,
      requires: [
        'database-import',
        'database-export',
        'database-user-add',
        'database-user-password'
      ].includes(action)
        ? ['password']
        : [],
      async submit(input, progress) {
        if (site.protection || site.importing)
          return { error: 'Finish the import or recovery before making another change.' }
        async function runTransfer(db, creating = false) {
          const previous = flow.transfers.findIndex((t) => t.siteId === site.id && t.name === db.name)
          if (previous >= 0 && flow.transfers[previous].running)
            return { error: 'A transfer is already running for this database.' }
          const outcome = flow.importOutcome || 'success'
          if (input.file) {
            flow.importOutcome = 'success'
            site.importing = db.name
          }
          // Keep progress with the site when a dialog closes. Never retain a file or password here.
          const state = reactive({
            id: crypto.randomUUID(),
            siteId: site.id,
            name: db.name,
            running: true,
            message: input.file ? 'Importing' : 'Exporting',
            detail: '',
            current: 0,
            total: 0
          })
          if (previous >= 0) flow.transfers.splice(previous, 1)
          flow.transfers.unshift(state)
          const report = (text, current, total) => {
            Object.assign(state, { detail: text, current, total })
            progress(text, current, total)
          }
          try {
            const result = await transfer({
              ...helpers,
              site,
              db,
              outcome,
              file: input.file,
              creating,
              job,
              progress: report
            })
            state.message = result.message || result.error
            state.detail = result.detail
            state.warning = !!(result.error || result.failed)
            return result
          } catch {
            state.warning = true
            state.message = 'Could not read the transfer result'
            state.detail = 'Check Activity before trying again.'
            return { error: state.detail }
          } finally {
            state.running = false
            if (input.file) site.importing = false
          }
        }
        const all = s.sites.flatMap((a) => a.db)
        const taken = (name) => all.some((db) => db.users.some((u) => u.name === name))
        const db = site.db.find((d) => d.name === input.database)
        if (action === 'database-create') {
          if (!continuing && databaseBlock(site)) return { error: databaseBlock(site) }
          if (continuing) {
            if (
              !site.db.includes(database) ||
              database.removing ||
              database.status !== 'incomplete' ||
              input.name !== database.name ||
              input.owner !== database.owner ||
              input.engine !== database.engine.split('-')[0] ||
              input.file
            )
              return { error: 'Setup details changed. Refresh the Database tab.' }
          } else if (site.db.length >= 10) return { error: dataMessages.database_limit }
          const conflict = databaseConflict(
            input,
            all.filter((d) => d !== database)
          )
          if (conflict) return { error: dataMessages.name_taken, field: conflict }
          if (input.engine === 'mysql' && !flow.mysql?.available)
            return { error: 'MySQL is unavailable. Check Services.' }
          if (input.engine === 'mysql' && site.php && flow.driverMissing) return { error: driverMessage }
          const item = sampleDatabase(input.name, {
            owner: input.owner,
            engine: input.engine === 'mysql' ? 'mysql-8.0' : 'postgresql-16',
            main: continuing ? database.main : !site.db.length,
            php: site.php,
            applied: false
          })
          if (item.variables.some((key) => site.vars.some((v) => v.name === key)))
            return {
              error:
                'A connection variable is already set. Check the site’s variables or choose a different database name.'
            }
          if (input.file) {
            const result = await runTransfer(item, true)
            if (!result.imported) return result
          }
          if (continuing) Object.assign(database, item)
          else site.db.push(item)
          site.variableRevision = (site.variableRevision || 0) + 1
          site.restartRequired = true
          site.environmentMessage = 'Restart to use the saved database connection settings.'
          if (!input.file) job('Created database ' + item.name, site.name)
          return {
            message: input.file ? 'Database created and file imported' : 'Database created',
            created: item
          }
        }
        if (!db || db.removing || db.status !== 'ready')
          return { error: 'Check the database status before trying again.' }
        if (action === 'database-import' || action === 'database-export') {
          if (action === 'database-import' && databaseBlock(site)) return { error: databaseBlock(site) }
          if (action === 'database-import' && flow.deploying(site))
            return { error: 'Wait for the deployment to finish.' }
          return runTransfer(db)
        }
        if (user && (!db.users.includes(user) || (user.status === 'incomplete') !== continuing))
          return { error: dataMessages.user_incomplete }
        if (continuing && !user.system) {
          const expected = {
            adding: 'database-user-add',
            removing: 'database-user-remove',
            password: 'database-user-password'
          }
          if (
            action !== expected[user.pendingAction] ||
            input.name !== user.name ||
            (action === 'database-user-add' && input.permission !== user.permission)
          )
            return { error: dataMessages.user_incomplete }
        }
        if (application) {
          if (site.stopped || flow.deploying(site))
            return { error: 'The site must be running with no deployment in progress.' }
          if (site.changingPassword) return { error: 'A password change is already running.' }
          site.changingPassword = true
          try {
            for (const message of [
              'First restart · Switching to temporary access…',
              'Second restart · Applying the new password…'
            ]) {
              progress(message)
              await new Promise((resolve) => setTimeout(resolve, 1100))
            }
            user.status = 'ready'
            job('Changed the application password for ' + db.name, site.name)
            return {
              message: 'Application password changed',
              detail: 'Both restarts finished. The site is using the new password.'
            }
          } finally {
            site.changingPassword = false
          }
        }
        if (action === 'database-user-remove') {
          if (user.system || !db.users.includes(user)) return { error: dataMessages.user_incomplete }
          db.users.splice(db.users.indexOf(user), 1)
          job('Removed ' + input.name + ' from ' + db.name, site.name)
          return {
            message: 'User removed',
            detail: 'The database connections for ' + input.name + ' are closed.'
          }
        }
        if (action === 'database-user-add') {
          if (continuing) {
            user.status = 'ready'
            delete user.pendingAction
          } else {
            if (db.users.filter((u) => !u.system).length >= 20) return { error: dataMessages.user_limit }
            if (taken(input.name)) return { error: dataMessages.name_taken }
            db.users.push({ name: input.name, permission: input.permission, status: 'ready', system: false })
          }
          job('Added ' + input.name + ' to ' + db.name, site.name)
        } else {
          user.status = 'ready'
          delete user.pendingAction
          job('Changed the password for ' + input.name, site.name)
        }
        return {
          password: 'sample-' + crypto.randomUUID(),
          message: action === 'database-user-add' ? 'User added' : 'Password changed'
        }
      }
    }
  }
  return dbAction
}

// Capture at backup time so later edits cannot rewrite a restore review.
export function databaseSnapshot(site) {
  return site.db.map((db) => ({
    name: db.name,
    engine: db.engine,
    users: db.users
      .filter((user) => !user.system)
      .map((user) => ({ name: user.name, permission: user.permission }))
  }))
}
