// Form choices and labels shared by the database list and its dialogs.
import { dataMessages } from '../src/dataMessages.ts'

export const permissions = {
  owner: 'Owner',
  application: 'Application',
  read: 'Read only',
  write: 'Read and write',
  migration: 'Migration'
}
export const engines = { 'postgresql-16': 'PostgreSQL 16', 'mysql-8.0': 'MySQL 8.0' }
export const suggestedOwner = (name) => (name ? name.slice(0, 26) + '_owner' : '')
export const applicationUser = (name) => name.slice(0, 28) + '_app'
const reserved = new Set([
  'postgres',
  'template0',
  'template1',
  'public',
  'none',
  'all',
  'sameuser',
  'samerole',
  'samegroup',
  'replication',
  'mysql',
  'sys',
  'information_schema',
  'performance_schema',
  'root'
])
export function nameProblem(name, database = false) {
  const max = database ? 31 : 32
  if (!/^[a-z][a-z0-9_]*$/.test(name) || name.length > max)
    return 'Start with a lowercase letter. Use up to ' + max + ' lowercase letters, digits or underscores.'
  return reserved.has(name) || /^(ks|pg)_/.test(name) ? dataMessages.name_reserved : ''
}

export function unfinishedDatabase(site) {
  return site?.db?.find((db) => db.removing || db.status === 'incomplete' || db.status === 'provisioning')
}

export function databaseBlock(site) {
  const db = unfinishedDatabase(site)
  if (!db) return ''
  if (db.removing) return 'Finish removing ' + db.name + ' on ' + site.name + ' in the terminal first.'
  if (db.status === 'provisioning')
    return 'Wait for ' + db.name + ' on ' + site.name + ' to finish setting up.'
  return 'Finish setting up ' + db.name + ' on ' + site.name + ' first.'
}

export function guardDatabaseAction(site, action) {
  return disableAction(action, databaseBlock(site))
}

// Keep the button visible and say why it cannot be used.
export function disableAction(action, reason) {
  if (reason) action.attrs = { ...action.attrs, disabled: true, title: reason, 'aria-description': reason }
  return action
}

export function databaseRecords(
  sites,
  current,
  users,
  { table, row, label, pill, act, backup, newDB, dbUser, dbAction, blocked = () => '' }
) {
  const open = (title, verb, site, db, user) =>
    disableAction(act(title, () => dbAction(verb, site, db, user)), blocked(site, verb))
  const available = (site, db) => !site.importing && !site.protection && !db.removing && db.status === 'ready'
  if (users) {
    const rows = sites.flatMap((site) =>
      site.db.flatMap((db) =>
        db.users.map((user) => {
          const app = user.permission === 'application'
          const ready = user.status === 'ready'
          const change = ready ? '' : user.pendingAction
          const canEdit = available(site, db)
          const password = app ? 'database-app-password' : 'database-user-password'
          return row(
            [
              label(user.name, user.status === 'incomplete' ? 'Change unfinished' : ''),
              label(db.name, current ? '' : site.name),
              permissions[user.permission]
            ],
            open('Inspect', 'inspect', site, db, user),
            canEdit && ready && open('Change password', password, site, db, user),
            canEdit && ready && !user.system && open('Remove', 'database-user-remove', site, db, user),
            canEdit && change === 'adding' && open('Continue adding', 'database-user-add', site, db, user),
            canEdit &&
              change === 'removing' &&
              open('Finish removing', 'database-user-remove', site, db, user),
            canEdit &&
              !ready &&
              (user.system || change === 'password') &&
              open('Continue password change', password, site, db, user)
          )
        })
      )
    )
    return table(
      'User|Database|Permission',
      rows,
      sites.some((site) => site.db.some((db) => available(site, db)))
        ? disableAction(act('Add user', () => dbUser(current), 'plus'), current && blocked(current, 'database-user-add'))
        : null,
      'Create a database to add users.'
    )
  }
  const rows = sites.flatMap((site) =>
    site.db.map((db) => {
      const setup = !db.removing && db.status === 'incomplete'
      const app = db.users.find((u) => u.permission === 'application')
      const password = app?.status === 'incomplete'
      let status = db.applied ? 'Ready' : site.registered ? 'Not deployed' : 'Restart required'
      if (site.stopped) status = 'Site stopped'
      if (password) status = 'Application password unfinished'
      if (db.status === 'provisioning') status = 'Setting up'
      if (setup) status = 'Setup incomplete'
      if (db.removing) status = 'Removal unfinished'
      if (site.importing === db.name) status = 'Importing'
      if (site.protection?.database === db.name) status = 'Recovery required'
      return row(
        [
          label(
            db.name,
            [db.main && 'Main', engines[db.engine], !current && site.name].filter(Boolean).join(' · ')
          ),
          db.owner,
          db.sizeBytes == null
            ? '—'
            : (db.sizeBytes / 1048576).toLocaleString('en-US', { maximumFractionDigits: 1 }) + ' MiB',
          db.removing ? label(status, 'Finish removal in the terminal.') : pill(status)
        ],
        setup && !site.protection && !site.importing && open('Continue setup', 'database-create', site, db),
        !setup && open('Connect', 'details', site, db),
        available(site, db) &&
          password &&
          open('Continue password change', 'database-app-password', site, db, app),
        available(site, db) && open('Add user', 'database-user-add', site, db),
        available(site, db) && guardDatabaseAction(site, open('Import', 'database-import', site, db)),
        available(site, db) && open('Export', 'database-export', site, db),
        available(site, db) &&
          guardDatabaseAction(
            site,
            act('Back up', () => backup(site))
          )
      )
    })
  )
  return table(
    'Database|Owner|Size|Status',
    rows,
    guardDatabaseAction(
      current,
      disableAction(act('New database', () => newDB(current), 'plus'), current && blocked(current, 'database-create'))
    ),
    'No databases yet. The first database will be the main one.'
  )
}

// The operator's own computer opens the port. The server opens none.
export function connectionFor(db) {
  const mysql = db.engine.startsWith('mysql')
  const port = mysql ? 13306 : 15432
  const socket = mysql ? '/run/mysqld/mysqld.sock' : '/run/postgresql/.s.PGSQL.5432'
  return {
    database: db.connectionDatabase,
    host: '127.0.0.1',
    port,
    command: 'ssh -N -L 127.0.0.1:' + port + ':' + socket + ' operator@server.example'
  }
}

export const importTypes = (engine) => (engine.startsWith('mysql') ? '.sql,.sql.gz' : '.sql,.sql.gz,.dump')

export function importProblem(file, engine) {
  if (!file) return 'Choose a file to import.'
  if (file.size > 512 * 1024 * 1024)
    return 'This file exceeds 512 MiB. Use Connect to import it from your computer through SSH.'
  const types = importTypes(engine).split(',')
  if (!types.some((ext) => file.name.toLowerCase().endsWith(ext)) || !file.size)
    return 'Choose a nonempty file in one of these formats — ' + types.join(', ') + '.'
  return ''
}

export const driverMessage = dataMessages.mysql_driver_missing
export function databaseConflict(db, others) {
  const taken = (name) => others.some((item) => item.users.some((u) => u.name === name))
  if (others.some((item) => item.name === db.name) || taken(applicationUser(db.name))) return 'name'
  if (taken(db.owner)) return 'owner'
  return ''
}

export function databaseProblem(db, others) {
  return databaseConflict(db, others) ? dataMessages.name_taken : ''
}

export function stagingOnly(site) {
  return (site.stage?.databases || []).filter((name) => !site.db.some((d) => d.name === name))
}
