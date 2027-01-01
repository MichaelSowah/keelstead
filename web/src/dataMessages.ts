// Why WordPress cannot have its database, from what the server said about MySQL.
export const engineMissing = (mysql: { reason: string; command?: string }) =>
  'WordPress needs MySQL, which is ' + mysql.reason.toLowerCase() + ' on this server. ' + (mysql.command ? 'An administrator can install it once with ' + mysql.command + '.' : 'Start it in Services first.')
// Shared by the action review, the terminal job result and the design review.
export const dataMessages = {
  site_limit: 'This site has reached its disk limit. Nothing was changed.',
  name_taken: 'This database or user name is already used on this server. Choose another name.',
  name_reserved: 'This name is reserved by the server. Choose another name.',
  database_limit: 'This site already has the maximum of 10 databases.',
  user_limit: 'This database already has 20 added users. Remove a user before adding another.',
  database_upgrade: 'Upgrade the server inventory to version 30 before using this feature.',
  engine_missing: 'MySQL is not installed on this server. An administrator can install it with keelstead database install mysql.',
  mysql_driver_missing: 'The image is missing pdo_mysql. Add the PHP extension and try again. Nothing changed.',
  pdo_pgsql_missing: 'The image is missing pdo_pgsql. Add the PHP extension and try again. Nothing changed.',
  user_incomplete: 'The account change did not finish. Open Database users and repeat the unfinished change.',
  restart_failed:
    'The change was saved, but the restart failed. The current version is still online with the previous variables. Check the site and try Restart now.'
}
