// One sentence for each code about sites from files, in a review and as the
// result of a job. The check of files has its own words in dashboard/project.js.
const folder = 'Choose a folder inside the project, outside vendor.'
export const fileMessages: Record<string, string> = {
  files_upgrade: 'Upgrade the server’s inventory first. Refresh to see the command.',
  files_only: 'This site runs files on an image of Keelstead. Deploy files, not a finished image.',
  files_image: 'A site made from an image stays one. Create a new site to use files.',
  files_type: 'Only a PHP site can run files, and it needs a root folder such as public.',
  files_missing: 'Files no longer kept. Deploy this commit again.',
  files_unavailable: 'This is not possible for a site from files yet.',
  files_unsaved: 'A backup of this site does not hold its kept folders yet, so this is not possible. A backup of the whole server has its files, database and settings.',
  files_setting: 'Keelstead sets this variable for a site from files. Remove it from the environment first.',
  file_command_failed: 'A command that creates files failed, so the new version did not start. The output says why.',
  prepared_changed: 'The branch or the settings changed since this check. Check the files again.',
  writable_invalid: folder,
  writable_vendor: folder,
  writable_served: 'The web root cannot be writable.',
  writable_file: 'A writable folder is a file in the project. Choose a folder.',
  writable_nested: 'A writable folder cannot be inside another one.',
  writable_used: 'A version that can still start needs this folder.',
  writable_many: 'A site can have up to 8 writable folders.',
  writable_missing: 'A writable folder is not in the checked files. Check the files again.',
  writable_address: 'Visitors would reach a writable folder at an address that Keelstead cannot protect. Change or remove that link in the project.',
  writable_unsafe: 'This folder could not be copied safely.',
  writable_conflict: 'A kept folder of this version does not fit the writable folders of the site. Change that list first.',
  writable_waiting: 'A version that waits to go online keeps data in a folder that does not fit beside this list. Put that version online or discard it, then save again.',
  no_php_image: 'This release of Keelstead has no image for this PHP version.',
  no_repository: 'This site has no repository. Change its release source first.',
  helper_missing: 'A part of Keelstead that reads archives is not running on the server. Run keelstead doctor there.'
}
