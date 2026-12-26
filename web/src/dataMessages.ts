// Shared by the action review, the terminal job result and the design review.
export const dataMessages = {
  name_taken: 'This database or user name is already used on this server. Choose another name.',
  name_reserved: 'This name is reserved by the server. Choose another name.',
  database_limit: 'This site already has the maximum of 10 databases.',
  user_limit: 'This database already has 20 added users. Remove a user before adding another.',
  database_upgrade: 'Upgrade the server inventory to version 30 before using this feature.',
  engine_missing: 'MySQL is not installed on this server. An administrator can install it with keelstead database install mysql.',
  mysql_driver_missing: 'The image is missing pdo_mysql. Add the PHP extension and try again. Nothing changed.',
  pdo_pgsql_missing: 'The image is missing pdo_pgsql. Add the PHP extension and try again. Nothing changed.',
  export_failed: 'Keelstead could not copy this database. Check that the database server is running and has free disk space. The database was not changed.',
  transfer_busy: 'Another export is running. Try again when it finishes.',
  user_incomplete: 'The account change did not finish. Open Database users and repeat the unfinished change.',
  restart_failed:
    'The change was saved, but the restart failed. The current version is still online with the previous variables. Check the site and try Restart now.'
}

// What keeps a database from being exported, after the name of it.
export const exportObstacles = {
  export_own_name: 'names this database in a way that cannot be left out safely. Take the database name out of it, then export again.',
  export_built_name: 'runs a query with a database or table name that comes from somewhere else. Use DATABASE() for the database name there, then export again.',
  export_same_name: 'uses a function or table of this database that has the same name as a MySQL function or something else in the same statement. Rename one of them, then export again.',
  export_needs_account: 'depends on the account in brackets. An export has no accounts, so on another server it would fail or protect the rows differently. Write it without an account name, or use a site backup, which keeps it.'
}
