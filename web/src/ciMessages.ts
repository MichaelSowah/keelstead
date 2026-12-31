// One sentence for each reason about CI. docs/CI-CD.md has the same table.
export const ciPageMessages: Record<string, string> = {
  upgrade_needed: 'Keys in the dashboard need a newer inventory.',
  static: 'CI deploys an image, and this site has none.',
  proxy: 'CI deploys an image, and this site has none.',
  not_online: 'Put the first version online yourself. A key never decides who sees a site.',
  site_stopped: 'Start the site first.'
}
export const ciServerMessages: Record<string, string> = {
  root_login: 'Root cannot log in with a key on this server, or not run this program with one.',
  keys_program: 'Another program supplies root’s keys, so a line in the file could be ignored.',
  accept_env: 'The SSH service takes variables from a client that could change what the program does.',
  keys_file: 'Root’s file with keys is a link, belongs to someone else, or others can write to it.',
  ssh_unavailable: 'The settings of the SSH service cannot be read.'
}
export const ciKeyMessages: Record<string, string> = {
  went_online: 'The site went online since. Allow the key again, or make a new one.',
  address_changed: 'The line names the earlier address or visibility. Make a new key.',
  no_line: 'The key deployed before, but its line is no longer in root’s file.'
}
export const ciWorkflowMessages: Record<string, string> = {
  project_folder: 'The name of the project folder has characters that a workflow cannot use safely. Use only letters, numbers, ., _, - and /.',
  public_folder: 'The name of the public folder has characters that a workflow cannot use safely. Use only letters, numbers, ., _, - and /.',
  branch_name: 'The name of the saved branch has characters that a workflow cannot use safely. Save another branch for this site, or remove its repository. Then the default branch deploys.',
  pack_names: 'The name of a file or folder at the top of this version has characters that a workflow cannot use safely, or there are more than 200. Rename them and put another version online.',
  node_version: 'This release of Keelstead has no build image for the version of Node.js of this site. Update Keelstead, or choose another version of Node.js.',
  python_version: 'This release of Keelstead has no build image for the version of Python of this site. Update Keelstead, or choose another version of Python.',
  own_build: 'Keelstead has no workflow that builds a Python image. Build it in your own workflow, and deploy it with a key from this page.'
}
// What the server answers to a change of the keys. unavailable is for a review,
// before anything is sent. A change that is sent at once can be saved all the
// same, see live/ci.js.
export const ciAnswers: Record<string, string> = {
  ...ciPageMessages,
  address_changed: ciKeyMessages.address_changed,
  stopped_key: 'This key was stopped. Allow it again, or make a new one.',
  key_known: 'This key was already used in Keelstead. Make a new one.',
  key_missing: 'There is no such key any more.',
  key_not_waiting: 'The 24 hours are over. Make a new key.',
  too_many_waiting: '5 keys wait, or 10 are active. Discard or stop one.',
  too_many_keys: '5 keys wait, or 10 are active. Discard or stop one.',
  invalid: 'Check this field.',
  unavailable: 'The change was not made.',
  stale_plan: 'The site or the key changed. Nothing was done. Try again.'
}
// Why a deployment of CI stopped. Any page can show the job.
export const ciJobMessages: Record<string, string> = {
  stopped_key: 'The key was stopped, so the deployment stopped too. The earlier version is still online.',
  commands_off: 'CI may no longer run commands that can change data. The commands that were left did not start.',
  backup_missing: 'Keelstead found no finished backup of this deployment. No command was started.',
  copy_not_ready: 'This staging copy is being promoted, restored or deleted, or its database is not complete. No further command was started.',
  commands_finished: 'The commands of this version finished before, and CI does not run them twice. Deploy this version again in the dashboard.',
  migration_doubt: 'The last migration failed, or nobody knows how it ended. Check the database first. Then deploy the version in the dashboard, or with Try in staging for a staging copy. It asks for your password.',
  needs_review: 'Somebody has to look at the last change of this site first. See Activity.',
  key_missing: ciAnswers.key_missing,
  address_changed: ciKeyMessages.address_changed,
  insufficient_storage: 'The disk of the server does not have enough room. Nothing was changed.'
}
