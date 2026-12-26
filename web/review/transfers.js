// Local walkthrough only. Do not open the selected file, contact a host or include any site data in a download.
import { importProblem } from '../dashboard/database.js'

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

export const importOutcomes = {
  success: 'Successful import',
  unreadable: 'Unreadable file',
  no_space: 'Insufficient space',
  import_failed: 'Import fails, backup restored',
  recovery_failed: 'Import and recovery fail'
}

export async function transfer({ site, db, outcome, file, creating, job, makeBackup, progress, download }) {
  const importing = !!file
  const issue = importing && importProblem(file, db.engine)
  if (issue) return { error: issue }
  const task = job((importing ? 'Import into ' : 'Export ') + db.name, site.name, 'Running')
  let phase = 0
  const steps = !importing ? 2 : creating ? 3 : outcome === 'import_failed' ? 7 : 6
  const step = async (label) => {
    progress(label, ++phase, steps)
    await new Promise((resolve) => setTimeout(resolve, 550))
  }
  function failed(message, detail) {
    task.state = 'Failed'
    return { message, detail, failed: true }
  }
  if (!importing) {
    await step('Preparing a private copy…')
    await step('Checking the export…')
    task.state = 'Succeeded'
    const fileName = db.name + '-sample.sql'
    download(fileName, '-- Keelstead design review. Example data only.\nSELECT 1 AS example;\n')
    return {
      message: 'Download started',
      detail: fileName + ' · Export again if you need another copy.'
    }
  }
  await step('Uploading file…')
  await step('Checking file and free space…')
  if (outcome === 'unreadable' || outcome === 'no_space')
    return failed(
      'File not used',
      (outcome === 'no_space' ? 'There is not enough disk space.' : 'The file could not be read.') +
        ' Nothing changed.'
    )
  const wasStopped = site.stopped
  let backup
  if (!creating) {
    await step('Stopping work and blocking database logins…')
    site.stopped = true
    await step('Saving and verifying a backup…')
    backup = makeBackup(site)
    backup.verified = true
  }
  await step('Importing data…')
  const success = outcome === 'success'
  if (!success) {
    if (creating)
      return failed(
        'Import failed',
        'The new database was removed. Existing databases and the site were left alone.'
      )
    await step('Restoring and checking backup #' + backup.id + '…')
    if (outcome === 'recovery_failed') {
      site.protection = { backup: backup.id, database: db.name, wasStopped }
      task.state = 'Review'
      return {
        message: 'Recovery failed',
        failed: true,
        detail:
          'The site is stopped and database logins are blocked. Restore verified backup #' +
          backup.id +
          ' in the terminal and verify the data before allowing access.'
      }
    }
  }
  if (!creating) {
    await step(wasStopped ? 'Restoring database access…' : 'Resuming the site and database access…')
    site.stopped = wasStopped
  }
  const state = wasStopped ? ' The site is still stopped.' : ' The site is running.'
  if (!success)
    return failed(
      'Import failed',
      'The database was restored from backup #' + backup.id + ' and checked.' + state
    )
  task.state = 'Succeeded'
  db.sizeBytes += file.size
  if (creating)
    return {
      imported: true,
      message: 'Database created and file imported',
      detail: 'Restart to use the new connection.'
    }
  return {
    message: 'Import complete',
    detail: 'Imported into ' + db.name + '. Backup #' + backup.id + ' was verified.' + state
  }
}
