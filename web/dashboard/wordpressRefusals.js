// One sentence for each code of WordPress, in a review, in a check and as the
// result of a job.
export const wordpressMessages = {
  wordpress_unreachable: 'wordpress.org does not answer. Try again later.',
  wordpress_not_found: 'wordpress.org does not have this package.',
  wordpress_too_large: 'This package is larger than the limit.',
  wordpress_wrong_file: 'This package differs from the checksums of wordpress.org. Nothing was installed.',
  wordpress_language: 'This WordPress has no translation for this language yet. Choose another one.',
  wordpress_php: 'This needs a newer PHP version than the one of this site.',
  wordpress_mysql: 'WordPress needs MySQL.',
  wordpress_network: 'A network needs a public domain without a port.',
  wordpress_password: 'Enter an administrator password with at least 12 characters.',
  wordpress_no_administrator: 'WordPress has no administrator with this name. Nothing was changed.',
  wordpress_install_failed: 'WordPress could not be installed. Choose Continue to try again.',
  wordpress_files: 'The files of this WordPress come from Keelstead. Change it under Settings, WordPress.',
  wordpress_missing: 'There is no WordPress in these files.',
  wordpress_program_missing: 'A part of Keelstead that manages WordPress is missing. Run keelstead doctor on the server.',
  wordpress_broken: 'The site did not answer after this change, so Keelstead took it back.',
  wordpress_command_failed: 'WordPress did not accept this change.',
  wordpress_database_failed: 'WordPress could not update its database.',
  wordpress_address_failed: 'The new address could not be written to the database. The old address stays.',
  wordpress_changed: 'A plugin or theme changed since this check. Check again.',
  wordpress_moved: 'This plugin or theme has another version now. Check for updates again.',
  wordpress_present: 'This plugin or theme is already installed.',
  wordpress_no_part: 'This ZIP has no plugin or theme.',
  wordpress_own: 'This plugin or theme does not come from wordpress.org. Send a new ZIP to update it.',
  wordpress_older: 'This plugin or theme needs a newer WordPress.',
  wordpress_theme_active: 'This theme is active. Activate another one first.',
  wordpress_link: 'A plugin or theme has a link, which a version cannot have.',
  wordpress_updates_off: 'Automatic security releases are off for this site, so nothing was changed.',
  apps_upgrade: 'Upgrade the server’s inventory first. Refresh to see the command.',
  files_changing: 'A file changed during this check. Wait until it ends, then check again.'
}
// The same with the plugin, theme or file that it is about.
export function wordpressRefusal({ code, entry, version }) {
  if (!Object.hasOwn(wordpressMessages, code)) return ''
  if (version && ['wordpress_php', 'wordpress_older'].includes(code))
    return (entry || 'This') + ' needs ' + (code === 'wordpress_php' ? 'PHP ' : 'WordPress ') + version + ' or newer.'
  return [wordpressMessages[code], entry].filter(Boolean).join(' · ')
}
