// One sentence for each refusal of the site screens: domains, routing,
// commands, cron jobs and workers. Reviews and job results share them.
import { ciAnswers, ciJobMessages } from './ciMessages.ts'

// SFTP accounts, in a review, as the result of a job and beside an account.
export const sftpMessages: Record<string, string> = {
  username_taken: 'This username already exists on the server.',
  too_many_accounts: 'This site has 10 accounts, the maximum.',
  account_missing: 'This account does not exist any more.',
  no_folder: 'This site has no folder to share.',
  upgrade_needed: 'Upgrade the server’s inventory first. Refresh to see the command.',
  sftp_port_taken: 'Another program on the server uses port 2222. No SFTP account works until it is free.',
  sftp_missing: 'A part of SFTP is not installed on the server. Run keelstead doctor there.',
  sftp_failed: 'The SFTP service does not run. Run journalctl -u keelstead-sftp on the server to see why.',
  invalid: 'The server did not accept this account. Check its username, label, home and public key.',
  stale_plan: 'This account changed in the meantime. Nothing was done. Try again.'
}
const lastStep = 39
export const nextStep = (schema: number) => 'keelstead inventory upgrade --to=' + Math.min(schema + 1, lastStep)
// Files need this inventory. The other site screens need the one before it.
export const filesStep = 33
export const nodeStep = 36
export const staticStep = 37
export const typesStep = 38
// WordPress, sites from finished images and reverse proxies from one form.
export const appsStep = 39
export function upgradeNote(command?: string, needed = 32) {
  if (!command) return ''
  const to = Number(/^keelstead inventory upgrade --to=(\d+)$/.exec(command)?.[1])
  if (!to) return 'Upgrade the server’s inventory to use this here.'
  return 'Run ' + command + (to < needed ? ' on the server first. Another upgrade follows.' : ' on the server to use this here.')
}
const needs32 = 'Upgrade the server’s inventory first. Refresh to see the command.'

export const domainMessages: Record<string, string> = {
  domain_taken: 'Another site already uses this domain.',
  dns_missing: 'No DNS record. Add a record before continuing.',
  certificate_waiting: 'Wait for its certificate.',
  key_mismatch: 'This key does not belong to this certificate.',
  expired: 'The certificate is not valid today.',
  chain_broken: 'The chain is incomplete or in the wrong order.',
  key_protected: 'Remove the password from the key first.',
  covers_other_site: 'It also covers names of another site on this server.',
  not_covered: 'The certificate does not cover every chosen name.',
  still_listed: 'The certificate also covers other names of this site. Return them together.',
  name_taken: 'This domain already belongs to this site.',
  not_found: 'This domain no longer belongs to this site. Refresh the list.',
  invalid: 'The server did not accept this domain or certificate. Check it and try again.',
  domain_limit: 'You can have up to 20 aliases.',
  dns_unavailable: 'The server could not look up the domain. Try again in a moment.',
  draft_expired: 'The checked certificate expired. Nothing was saved. Enter it again.',
  domain_failed: 'The change did not finish. Check the domains of this site before you try again.',
  https_failed: 'HTTPS did not start for the domain. Check that it reaches this server on ports 80 and 443, then try again.',
  value_too_large: 'The key, certificate and chain together must fit in 64 KiB.',
  stale_plan: 'The site changed. Nothing was done. Try again.',
  needs_32: needs32
}
// What a rule covers is known only where the health path is.
export const routeMessages: Record<string, string> = {
  draft_changed: 'Someone changed this draft in another window.',
  rule_health: 'A rule covers the health path of this site.',
  rule_overlap: 'Choose a path that does not overlap an existing rule.',
  rule_loop: 'This path would create a loop.',
  route_failed: 'Caddy did not accept the change. The previous configuration is online, and your draft is kept.',
  not_connected: 'This setting comes later. Keep its default for now.',
  page_outdated: 'Keelstead was updated while this page was open. Reload the page. Your last change is not saved.',
  routing_too_large: 'The routing draft must fit in 64 KiB.',
  invalid: 'The server did not accept a value. Check it and try again.',
  stale_plan: 'The site changed. Review the changes again.',
  needs_32: needs32
}
export const commandMessages: Record<string, string> = {
  command_failed: 'A command failed. The output says why. What the commands before it changed stays in place.',
  command_timeout: 'A command reached its time limit. What it already changed stays in place.',
  command_unknown: 'The result of a command is unknown because the server stopped. Check your database, then try again.',
  program_missing: 'A program is not in this image. Nothing was changed.',
  commands_unapproved: 'Confirm the saved commands with your password first, under Deployments → Commands.',
  migration_untested: 'This migration did not run on staging yet. Run it there first.',
  migration_needs_deployment: 'A migration needs a backup that runs first. Use Deploy update, or leave the migration out.',
  value_too_large: 'The commands are too long. Use up to 4 KiB for each line.',
  invalid: 'The server did not accept a command. Check each line and time limit.',
  stale_plan: 'The commands or the site changed. Review them again.',
  needs_32: needs32
}
export const cronMessages: Record<string, string> = {
  name_taken: 'Another job of this site already uses this name.',
  cron_limit: 'You can have up to 20 cron jobs for each site.',
  cron_unapproved: 'Save this job again with your password before it runs.',
  job_running: 'This job is running. Stop it or wait for it to finish.',
  not_found: 'This job no longer exists. Refresh the list.',
  not_online: 'The site is not online, so its jobs cannot run.',
  not_running: 'This job is not running.',
  busy: 'The server is busy. Try again in a moment.',
  site_stopped: 'The site is stopped. Start it first.',
  invalid: 'The server did not accept this job. Check its name, schedule, command and time limit.',
  stale_plan: 'The site or this job changed. Try again.',
  needs_32: needs32
}
export const workerMessages: Record<string, string> = {
  group_taken: 'This group name is already in use.',
  definition_missing: 'The program is not in the active version, or it cannot be executed.',
  drain_pending: 'A worker of this group is still finishing. Try again when it has stopped.',
  invalid: 'The server did not accept this worker group. Check its name, command, queues and numbers.',
  stale_plan: 'The site changed. Review this group again.',
  needs_32: needs32
}
const changed = { stale_plan: 'The site changed. Nothing was done. Try again.' }
export const sourceMessages: Record<string, string> = {
  invalid: 'The server did not accept this source. Check the repository, the branch and the project folder.', ...changed
}
export const folderMessages: Record<string, string> = {
  invalid: 'The server did not accept these folders. Check each path.', not_found: 'This folder has no data any more. Refresh the page.', ...changed
}
// Traffic restrictions, IP and bot rules and the networks of Cloudflare.
export const protectionMessages: Record<string, string> = {
  names_required: 'Nobody has a name and a password for this site. Add one under Settings, Security, or choose another version.',
  password_missing: 'A new name needs a password. Enter it again.',
  https_required: 'Turn on Force HTTPS in Routing first.',
  cloudflare_current: 'These networks are already in use.',
  invalid: 'The server did not accept a value, or nothing changed. Check the names, paths, addresses and rules.',
  draft_expired: 'The review expired and nothing was saved. Enter the passwords again and confirm.',
  stale_plan: 'Someone else changed this in the meantime. Nothing was saved. Check the settings and try again.',
  route_failed: 'Caddy did not accept the change. The rules from before are in use.'
}
// Cache policy and the command that clears the cache of the application.
export const cacheMessages: Record<string, string> = {
  invalid: 'The server did not accept this policy. Check the paths and the command.',
  job_running: 'The clear command is still running. Try again when it has ended.',
  command_missing: 'This site has no clear command. Add one first.',
  cron_unapproved: 'Save this command again with your password before it runs.',
  not_online: 'The site is not online, so the command cannot run.',
  stale_plan: 'Someone else changed this in the meantime. Nothing was saved. Check the policy and try again.',
  route_failed: 'Caddy did not accept the change. The policy from before is in use.'
}
export const logMessages: Record<string, string> = {
  busy: 'Someone else is reading or exporting logs. Try again in a moment.',
  logs_slow: 'This took too long. Choose one source.',
  invalid: 'The server did not accept this search. Check its text and the day.',
  export_incomplete: 'Not complete. No file was saved.',
  export_too_large: 'Choose one day or a search.',
  insufficient_storage: 'Too little space on the server to prepare the file. Choose one day or a search.'
}
// The list of backups and the free space can change after the page was read.
export const scheduleMessages: Record<string, string> = {
  invalid: 'The server did not accept this schedule. Check the frequency, time and retention.',
  insufficient_storage: 'Too little space on the server for these backups and one more. Choose a shorter retention period or free space on the server.',
  backup_list_full: 'Too many backups on the server for this schedule. Choose a shorter retention period.',
  not_found: 'This schedule was already removed. Refresh the page.',
  stale_plan: 'The schedule changed, or a backup is running now. Nothing was saved. Try again.',
  unavailable: 'The server could not read its timer files, its free space or the off-site destination. Nothing was saved.'
}
// A promotion takes files that were checked for its staging copy.
const promotionMessages: Record<string, string> = {
  prepared_changed: 'The files of the staging copy changed. Nothing was promoted. Deploy them to staging again.',
  file_command_failed: 'A command that creates files failed, so nothing was promoted. Production still runs its old version. The output says why.'
}
export function siteMessages(operation: string): Record<string, string> {
  return operation === 'stage-promote' ? promotionMessages
    : operation === 'cache-save' ? cacheMessages
    : operation === 'logs' ? logMessages
    : ['protection-save', 'cloudflare-accept'].includes(operation) ? protectionMessages
    : /^(site|host)-(un)?schedule$/.test(operation) ? scheduleMessages
    : operation.startsWith('sftp') ? sftpMessages
    : operation.startsWith('ci-') ? ciAnswers
    : /^(domain|certificate)-/.test(operation) ? domainMessages
    : operation.startsWith('routing') ? routeMessages
      : operation === 'commands-save' ? commandMessages
        : operation.startsWith('cron') ? cronMessages
          : operation === 'worker-save' ? workerMessages
            : operation === 'source-save' ? sourceMessages
              : ['folders-save', 'folder-delete'].includes(operation) ? folderMessages : {}
}
// Codes that say the same wherever they come from. The others need their screen.
const { value_too_large: _a, invalid: _b, stale_plan: _c, ...commands } = commandMessages
export const sharedMessages: Record<string, string> = {
  ...commands,
  ...ciJobMessages,
  ...Object.fromEntries(['names_required', 'password_missing', 'https_required', 'cloudflare_current'].map(code => [code, protectionMessages[code]])),
  definition_missing: workerMessages.definition_missing,
  ...Object.fromEntries(['draft_changed', 'rule_health', 'rule_overlap', 'rule_loop', 'route_failed', 'not_connected', 'routing_too_large', 'page_outdated'].map(code => [code, routeMessages[code]])),
  ...Object.fromEntries(['certificate_waiting', 'key_mismatch', 'expired', 'chain_broken', 'key_protected', 'covers_other_site', 'not_covered', 'still_listed', 'domain_limit', 'domain_failed'].map(code => [code, domainMessages[code]])),
  ...Object.fromEntries(['cron_limit', 'cron_unapproved', 'not_online', 'not_running'].map(code => [code, cronMessages[code]])),
  // Every other change waits a while for the cron jobs of the site.
  job_running: 'A cron job of this site was still running, so this change did not go through. Stop the job or wait until it ends, then try again.'
}
