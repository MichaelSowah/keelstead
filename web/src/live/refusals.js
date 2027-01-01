// Why the server refused a review or a submission.
import { dataMessages } from '../dataMessages'
import { fileMessages } from '../fileMessages'
import { folderRefusals } from '../folders'
import { sharedMessages, siteMessages } from '../siteMessages'
import { limitText } from '../storage'

// The sentence of the screen that asked, then the one for every screen, then
// the general one of the answer.
export const refusal = (e, action) => {
  const own = siteMessages(action)
  if (e.variable && ['node_setting', 'node_setting_unclear', 'program_setting'].includes(e.code)) return e.variable + ': ' + errors[e.code]
  if (e.code === 'upgrade_required' && e.details?.command) return 'Upgrade the server’s inventory first: ' + e.details.command
  if (e.code === 'site_limit' && e.details?.refusal?.limit) return limitText(e.details.refusal)
  return Object.hasOwn(own, e.code) ? own[e.code] : Object.hasOwn(errors, e.code) ? errors[e.code]
    : e.status === 429 && e.delay ? 'Please wait ' + e.delay + (e.delay === 1 ? ' second' : ' seconds') + ' before trying again.' : e.message
}
export const errors = {
  ...sharedMessages,
  ...folderRefusals,
  ...fileMessages,
  ...dataMessages,
  database_exists:'This database already exists or its setup details have changed. Refresh the Database tab.',
  setup_pending:'This site’s setup is not finished. Choose Continue on the site to finish it.',
  migration_target:'This site uses its own database settings, so Keelstead cannot run its migrations. Remove those variables first.',
  database_incomplete:'The site’s database is not finished. Finish it on the Database tab first.',
  candidate_pending:'A private release is waiting. Activate or discard it on Deployments first.',
  change_pending:'Another change to this site is waiting or running. Try again when it finishes, or cancel it in Jobs.',
  managed_setting:'This setting is managed or restricted in this environment.',
  setting_conflict:'Check the current names, variable type and settings limits. A secret cannot become a plain setting.',
  link_unavailable:'The site’s database cannot fill this variable. Finish the database first, or import the value from the file.',
  too_many_variables:'A site can have 512 variables.',
  value_too_large:'The value exceeds 16 KiB. Use the CLI for longer values.',
  import_too_large:'These variables are too large to import at once. Untick some and import them afterwards.',
  draft_expired:'This value expired. Edit the variable and re-enter it.',
  network_capacity:'The site network has too few free addresses. Redeploy a site on an old bridge before adding workers.',
  drain_pending:'A previous drain is still pending. Check Workers & Cron before enabling or disabling again. You can still reduce the worker count.',
  definition_missing:'The selected program is missing or cannot be executed in the active image.',
  image_unverified:'Could not verify the active image. Check the deployment.',
  php_missing:'PHP is missing from the executable search path.',
  artisan_missing:'The active image needs an artisan file in its working directory.',
  stage_candidate_pending: 'Staging has a private candidate. Activate it locally or discard it before running checks.',
  production_candidate_pending: 'Production has a private candidate. Activate or discard it before continuing.',
  site_stopped: 'A site is stopped. Start it before continuing.',
  deployment_required: 'An active release is required. Deploy and activate it before continuing.',
  settings_pending: 'Settings have not been applied. Restart or deploy the affected site before continuing.',
  production_changed: 'Production changed since this copy was made. Refresh staging and run checks again.',
  stage_attached: 'Remove the staging copy before retiring production.',
  schedule_active: 'Check the backup timer. Disable the site schedule and wait for any running backup to finish.',
  capacity: 'Insufficient capacity for this release.',
  checks_failed: 'The route, release or health check failed. Inspect both sites before trying again.',
  ledger_pending: 'Migration work is pending. Review the ledger and use the CLI for expansion.',
  same_release: 'Production already serves this release. A memory change alone cannot be promoted.',
  domain_taken: 'That domain is already in use. Choose another staging name.',
  invalid: 'Check the inputs and the exact site name.',
  stale_plan: 'The site or destination changed. Close this window and review it again.',
  review_hold: 'Resolve the review hold in Activity before trying again.',
  dispatch_paused: 'Job dispatch is paused.',
  dispatch_blocked: 'Job dispatch is blocked. Check agent status.',
  port_reserved: 'A managed container uses this port. Choose another service.',
  port_range_overlap: 'The server’s temporary port range overlaps the local service range.',
  repository_locked: 'Changing the repository would change which code this site can run. The current binding is permanent.',
  image_private: 'This image is private, or its name is wrong. Add a registry credential.',
  credential_refused: 'The registry did not accept the saved user name and token. Replace the credential.',
  upgrade_required: 'Upgrade the server’s inventory first. Refresh to see the command.',
  code_required: 'Enter the code from your authenticator too.',
  code_used: 'This code was already used. Wait for the next one.',
  reauth_denied: 'Password incorrect. Enter your operator password again.',
  reauth_required: 'Confirm your password again to continue.'
}
