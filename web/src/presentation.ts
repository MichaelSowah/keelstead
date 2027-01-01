import { personLabel, roleNames, type PersonRef, type Role } from './accounts.ts'
import { dataMessages } from './dataMessages.ts'
import { appFailure } from './appMessages.ts'
import { fileMessages } from './fileMessages.ts'
import { sharedMessages, siteMessages } from './siteMessages.ts'
// @ts-ignore The dashboard's own words, in plain JavaScript.
import { noAnswer } from '../dashboard/runtime.js'
import { deploymentActions, type JobFailure, type Release } from './api.ts'
import { folderRefusals } from './folders.ts'
import { sectionIcons, siteIcons, stateIcons } from './icons.ts'

export const types = { go: 'Go', node: 'Node.js', python: 'Python', php: 'PHP', docker: 'Docker', static: 'Static', proxy: 'Reverse proxy' }
export const typeName = (type: string) => Object.hasOwn(types, type) ? types[type as keyof typeof types] : 'Unknown'
export const typeIcon = (type: string) => Object.hasOwn(siteIcons, type) ? siteIcons[type as keyof typeof siteIcons] : stateIcons.unknown

export function statusKind(state: string): keyof typeof stateIcons {
  switch (state) {
    case 'public-active': case 'local-active': case 'succeeded': case 'private-ready': return 'active'
    case 'running': return 'running'
    case 'queued': case 'waiting': case 'registered': case 'private-starting':
    case 'private-pulling': case 'private-probing': case 'private-creating': case 'private-removing': return 'waiting'
    case 'stopped': return 'stopped'
    case 'failed': return 'failed'
    case 'review': case 'switched': case 'incompatible': return 'attention'
    case 'cancelled': return 'cancelled'
    default: return 'unknown'
  }
}
export const pending = (state: string) => ['queued', 'waiting', 'running'].includes(state)
export const human = (s: string) => s ? s[0].toUpperCase() + s.slice(1).replace(/[-_]/g, ' ') : 'Unknown'
const labels: Record<string, string> = {
  'public-active': 'Live', 'local-active': 'Private', registered: 'Awaiting deployment',
  'private-ready': 'Ready for activation', 'private-pulling': 'Downloading image',
  'private-creating': 'Creating container', 'private-starting': 'Starting container',
  'private-probing': 'Checking health', 'private-removing': 'Removing candidate',
  review: 'Needs review', switched: 'Follow-up needed', incompatible: 'Version mismatch'
}
export const statusLabel = (s: string) => Object.hasOwn(labels, s) ? labels[s] : human(s)
export function schedulerDrainAdvice(operation: string, result: string) {
  if (result !== 'scheduler_drain_pending' && !(operation === 'scheduler-disable' && result === 'drain_pending')) return ''
  return 'Wait for tasks to finish, then run keelstead site reconcile. For a stuck Laravel task, use keelstead site scheduler DOMAIN --force --check only as a last resort. Forced removal can lose work.'
}
// Why a promotion stopped after its migration. The sentences of other screens
// can say that nothing was changed, so only these are used here.
const stops: Record<string, string> = {
  readiness_failed: 'The new version did not pass its health check.',
  checks_failed: 'The new version did not pass its health check.',
  start_failed: 'The new version did not start.',
  capacity: 'There was not enough memory or network addresses for the new version.',
  image_pull_failed: 'Could not pull or verify the image of the new version.',
  image_private: 'The image is private, or its name is wrong.',
  credential_refused: 'The registry did not accept the saved user name and token.',
  registry_unreachable: 'The registry could not be reached.',
  worker_drain_pending: 'A worker was still finishing a job.',
  storage: 'The server could not store a file. Check its free space.'
}
const migratedNotSwitched = (cause: unknown, failure?: JobFailure) =>
  'The saved migration already ran on the production database, and its changes stay there. The old version is still online. No other command of the new version will run. ' +
  (typeof cause !== 'string' || !Object.hasOwn(stops, cause) ? '' : (cause === 'readiness_failed' && failure?.healthPath ? noAnswer(failure) : stops[cause]) + ' ') +
  'A verified backup was made before the migration. Find it under Backups.'
const reasons: Record<string, string> = {
  not_found: 'What this change needed no longer exists. Refresh the page.',
  access_exists: 'Access for this name is already saved. Replace it instead.',
  token_refused: 'The token was refused. Nothing was saved. Check it and its repository access.',
  pending_approval: 'The organization has not approved this token yet. Nothing was saved.',
  rate_limited: 'GitHub has paused requests. Try again later.',
  github_unreachable: 'GitHub did not answer. Nothing was changed. Try again.',
  database_incomplete: 'The database of this site is not finished. Finish it on the Database tab first.',
  retirement_pending: 'The retirement is not finished. Open the same action again to go on.',
  php_missing: 'PHP is missing from the executable search path of the image.',
  image_unverified: 'Could not verify the active image. Check the deployment.',
  managed_setting: 'This setting is managed or restricted in this environment.',
  setting_conflict: 'The settings of this site changed, or a secret would become a plain setting. Check their names and types.',
  draft_expired: 'What you entered expired. Nothing was saved. Enter it again.',
  migration_failed: 'The database migration failed. Some tables may have changed.',
  database_not_empty: 'The database already has tables, so its first migration did not run.',
  switch_failed: 'The new version passed its checks, but visitors could not be switched to it.',
  schedule_failed: 'The site is online, but its daily backup could not be set. Set it under Backups.',
  setup_interrupted: 'The setup was interrupted. Choose Continue on the site.',
  setup_upgrade: 'Upgrade the server’s inventory first. Refresh to see the command.',
  site_stopped: 'The site is stopped. Start it first.',
  candidate_pending: 'A private release is waiting. Activate or discard it on Deployments first.',
  php_unsupported: 'The project needs another PHP version than the one chosen.',
  deployment_required: 'An active release is required. Deploy and activate it first.'
}
export const unnamed = 'This did not work, and this page does not know the reason. Check the site before you try again.'
export function jobResult(state: string, result: string, operation = '', { failure, registry, cause }: { failure?: JobFailure; registry?: string; cause?: unknown } = {}) {
  if (result === 'migrated_not_switched') return migratedNotSwitched(cause, failure)
  if (appFailure(result, failure)) return appFailure(result, failure)
  // The server keeps the release when none of its commands began.
  if (result === 'job_running' && /^(stage-)?activate$/.test(operation))
    return 'A cron job of this site was still running, so nothing was switched. The private release was kept. Stop the job or wait until it ends, then try again.'
  if (Object.hasOwn(siteMessages(operation), result)) return siteMessages(operation)[result]
  if (operation === 'credential-remove' && result === 'not_found') return 'This credential was already removed.'
  if (operation === 'credential-replace' && result === 'not_found') return 'This credential no longer exists. Nothing was saved. Add it again.'
  if (operation === 'database-app-password' && (result === 'restart_failed' || result === 'user_incomplete'))
    return 'The application password change did not finish. In Database users, choose Change password for the application and then Continue.'
  if (Object.hasOwn(dataMessages, result)) return dataMessages[result as keyof typeof dataMessages]
  if (result === 'transfer_failed') return 'The transfer failed. Check the local archive and send it again without taking a new backup.'
  if (result === 'copy_failed') return 'The backup is saved on this server, but its copy did not reach the destination. Destinations says why. Send it again from Recovery points.'
  if (result === 'verification_failed') return 'Could not verify the local ciphertext. Check the archive before using it.'
  if (result === 'partial_backup') return 'Full server backup failed. Review the individual sets and skipped sites in Archives and attempts.'
  if (result === 'backup_failed') return 'Capture failed. Review the attempt history.'
  if (result === 'stale_plan') return 'The reviewed plan changed. Preview again.'
  if (result === 'image_pull_failed') return 'Could not pull or verify the requested image. Check registry access, the digest and the server architecture.'
  if (result === 'ready_to_continue') return 'The new version passed its private check. Choose Continue or Keep current version.'
  if (result === 'artisan_missing') return 'The image has no artisan file in its working directory, so it cannot run Laravel migrations.'
  if (result === 'migration_target') return 'No migration ran. The image could not confirm that it would use the database Keelstead created. Its configuration may be cached, or a migration may name another connection.'
  if (result === 'checks_failed') return failure ? noAnswer(failure) : 'The new version did not answer its health check. The site still runs with its old settings.'
  if (result === 'credential_refused') return 'The registry did not accept the saved user name and token.' + (registry ? ' Replace the credential for ' + registry + '.' : '')
  if (result === 'credential_exists') return 'A credential for this registry and owner is already saved. Replace it instead.'
  if (result === 'image_private') return 'This image is private, or its name is wrong.' + (registry ? ' Add a credential for ' + registry + '.' : '')
  if (result === 'registry_unreachable') return 'The registry could not be reached. Nothing was saved. Try again.'
  if (result === 'two_factor_required') return 'This was refused by an earlier version because two-factor login was off. Try again.'
  if (result === 'upgrade_required') return 'Upgrade the server’s inventory first. Refresh to see the command.'
  if (result === 'restart_failed') return 'The site could not restart with the new settings. Check the site before trying again.'
  if (result === 'readiness_failed') return failure?.healthPath ? noAnswer(failure) : 'The container or upstream did not pass readiness checks.'
  if (result === 'port_reserved') return 'This port is reserved or in use by a managed container.'
  if (result === 'port_range_overlap') return 'The server’s temporary ports overlap the local service range.'
  if (result === 'unavailable') return 'A required check was unavailable. Review the site before trying again.'
  if (result === 'dns_missing') return 'The domain does not point to a server yet. Add its DNS record, wait a few minutes and try again.'
  if (result === 'dns_unavailable') return 'The server could not look up the domain. Try again in a moment.'
  if (result === 'https_failed') return 'HTTPS did not start for the domain, usually because no certificate was issued. Check that the domain reaches this server on ports 80 and 443, then try again.'
  if (result === 'publish_failed') return 'The change did not finish. Try again.'
  if (result === 'settings_pending') return 'Saved settings are not in use yet. Restart the site first.'
  if (result === 'setup_pending') return 'The setup of this site is not finished. Finish it first.'
  if (result === 'capacity') return failure?.needed ? 'Not enough free memory: ' + failure.needed + ' MiB needed' + (failure.free === undefined ? '' : ', ' + failure.free + ' MiB free') + '.' : 'There is not enough memory for this change.'
  if (result === 'network_capacity') return 'There are not enough free addresses on the release network.'
  if (result === 'scheduler_legacy') return 'The Laravel scheduler did not stop. This older container needs a reviewed replacement from the CLI.'
  if (result === 'scheduler_drain_pending') return 'The scheduler did not stop.'
  if (result === 'worker_drain_pending') return 'A worker is still finishing a job. Nothing was switched.'
  if (result === 'drain_pending') return 'Target saved. Some processes are still draining.'
  if (result === 'start_failed') return 'Target saved. One or more processes could not start or stay running.'
  if (result === 'settings_limit') return 'The combined environment would exceed 128 KiB. Reduce the settings and try again.'
  if (result === 'domain_taken') return 'Another site claimed the domain.'
  if (result === 'storage') return 'Storage failure after acceptance. Check free space and run keelstead doctor.'
  if (Object.hasOwn(folderRefusals, result)) return folderRefusals[result]
  if (Object.hasOwn(fileMessages, result)) return fileMessages[result]
  if (Object.hasOwn(sharedMessages, result)) return sharedMessages[result]
  if (pending(state) && (!result || result === 'pending' || result === 'unknown')) return 'Not finished yet'
  if (Object.hasOwn(reasons, result)) return reasons[result]
  // The other words that the server uses for a job. Never show a code.
  if (['', 'unknown', 'failed', 'completed', 'cancelled', 'switched', 'review_required'].includes(result)) return human(result)
  return unnamed
}
export function utc(value: string) {
  const t = Date.parse(value)
  return Number.isFinite(t) ? new Date(t).toISOString().slice(0, 19).replace('T', ' ') + ' UTC' : 'Unknown'
}
export function age(value: string | null, now: number) {
  if (value === null) return 'No retained site backup'
  const minutes = Math.floor((now - Date.parse(value)) / 60000)
  if (!Number.isFinite(minutes) || minutes < 0) return 'Unknown'
  if (!minutes) return 'Just now'
  const [number, unit] = minutes < 60 ? [minutes, 'minute'] : minutes < 1440 ? [Math.floor(minutes / 60), 'hour'] : [Math.floor(minutes / 1440), 'day']
  return number + ' ' + unit + (number === 1 ? '' : 's') + ' ago'
}
// Job names follow the Refined preview.
const operations: Record<string, string> = {
  'protection-save': 'Change site protection',
  'cloudflare-accept': 'Use new Cloudflare networks',
  'cache-save': 'Save cache policy',
  'ci-allow': 'Allow CI key',
  'ci-commands-on': 'Let CI run data commands',
  'credential-add': 'Add registry credential',
  'credential-replace': 'Replace registry credential',
  'credential-remove': 'Remove registry credential',
  'access-add': 'Add access secret',
  'access-replace': 'Replace access secret',
  'access-remove': 'Remove access secret',
  'source-save': 'Change release source',
  'folders-save': 'Save writable folders',
  'folder-delete': 'Delete folder data',
  runtime: 'Change runtime settings',
  'stage-runtime': 'Staging · Change runtime settings',
  'overlap-save': 'Change how versions replace each other',
  'proxy-address': 'Use the new address',
  'wordpress-password': 'Set WordPress password',
  'wordpress-updates': 'Change WordPress security releases',
  'domain-add': 'Add domains',
  'domain-edit': 'Edit domain',
  'domain-remove': 'Remove domain',
  'domain-main': 'Change main domain',
  'certificate-install': 'Install certificate',
  'certificate-automatic': 'Return to automatic HTTPS',
  'routing-apply': 'Apply routing',
  'commands-save': 'Save commands',
  'cron-save': 'Save cron job',
  'cron-remove': 'Remove cron job',
  'cron-pause': 'Turn off cron job',
  'cron-resume': 'Turn on cron job',
  'sftp-add': 'Add SFTP account',
  'sftp-key': 'Replace SFTP key',
  'sftp-on': 'Turn on SFTP account',
  'worker-save': 'Save worker group',
  'worker-scale': 'Scale workers',
  'worker-disable': 'Disable worker group',
  'worker-enable': 'Enable worker group',
  'scheduler-enable': 'Enable scheduler',
  'scheduler-disable': 'Disable scheduler',
  'env-set': 'Save variable',
  'env-unset': 'Remove variable',
  'site-schedule':'Save site schedule',
  'host-schedule':'Save server schedule',
  'site-unschedule':'Remove site schedule',
  'host-unschedule':'Remove server schedule',
  'host-backup': 'Start server backup',
  'site-backup-offsite': 'Back up and send off-site',
  'host-verify': 'Verify server archive',
  'site-verify': 'Verify site archive',
  'host-push': 'Send server archive off-site',
  'site-push': 'Send site archive off-site',
  'database-create': 'Create database',
  'database-user-add': 'Add database user',
  'database-user-password': 'Change database password',
  'database-user-remove': 'Remove database user',
  'database-app-password': 'Change application password',
  'uploads-enable': 'Enable persistent uploads',
  'stage-approve-repository': 'Staging · Approve repository',
  'stage-approve-origin': 'Staging · Approve origin',
  'stage-memory': 'Staging · Change memory',
  'stage-launch': 'Staging · Deploy privately',
  'stage-root': 'Staging · Change folder',
  'stage-discard': 'Staging · Discard candidate',
  'stage-activate': 'Staging · Activate locally',
  'retire': 'Retire application', 'stage-copy-uploads': 'Copy private uploads',
  'stage-expire-7':'Retire after 7 days', 'stage-expire-14':'Retire after 14 days',
  'stage-expire-30':'Retire after 30 days', 'stage-expire-off':'Switch to manual retirement',
  'stage-retire': 'Remove private copy', 'stage-promote': 'Promote release', 'stage-prepare': 'Prepare staging', 'stage-create': 'Create private copy', 'stage-seed': 'Create masked copy',
  register: 'Register application', backup: 'Capture backup', deploy: 'Deploy release', rollback: 'Roll back release', promote: 'Promote release',
  setup: 'Create site', 'setup-continue': 'Continue site setup', update: 'Deploy update', migrate: 'Run migration', discard: 'Discard candidate', launch: 'Deploy privately', activate: 'Activate release',
  'approve-repository': 'Approve repository', 'approve-origin': 'Approve origin',
  publish: 'Put site online', start: 'Start site', stop: 'Stop site', restart: 'Restart site', memory: 'Change memory'
}
export function jobName(job: { operation: string; scope: string }) {
  if (job.operation === 'backup' && job.scope === 'server') return 'Full backup'
  return Object.hasOwn(operations, job.operation) ? operations[job.operation] : 'Other job'
}
export const sourceName = (source: string) => source === 'terminal' ? 'Terminal' : source === 'dashboard' ? 'Dashboard' : source === 'ci' ? 'CI' : source === 'keelstead' ? 'Keelstead' : 'Unknown'
// The person, or what asked instead of one.
export const jobActor = (job: { source: string; person?: PersonRef }) => job.person ? personLabel(job.person) : sourceName(job.source)
export const jobTarget = (job: { operation?: string; state?: string; scope: string; siteActive: boolean; domain: string }) =>
  job.siteActive ? job.domain : ['register', 'setup'].includes(job.operation!) && job.state !== 'succeeded' ? 'New application' : job.scope === 'server' ? 'Whole server' : 'Retired or removed site'
export const viewNames = { all: 'All jobs', active: 'Active', review: 'Needs review', finished: 'Finished' }
export const serverSections = [{ group: 'Admin area', name: 'Activity', path: '/server/activity', icon: sectionIcons.activity }]
export const waitReasons: Record<string, string> = {
  none: 'None', paused: 'The queue is paused.', dispatch_blocked: 'Dispatch is blocked. Check keelstead agent status.',
  another_site: 'Waiting for another site’s change to finish.',
  older_job: 'An earlier job must finish.', writer: 'Another change is in progress.',
  backup_slot: 'Another backup is running.', site_reserved: 'This site is reserved by a backup.',
  review_hold: 'Operator review required. Check keelstead agent status.',
  deployment: 'Waiting for the deployment to finish.'
}

// How each release was published.
export const actionNames = { deploy: 'Deploy', rollback: 'Rollback', promote: 'Promotion from staging', cutover: 'Cutover', publish: 'Put online', restart: 'Restarted', runtime: 'Runtime settings', other: 'Other change' }
export function releaseTitle(r: Pick<Release, 'label' | 'action' | 'source'>) {
  const plain = r.action === 'deploy' && r.source !== 'ci'
  const action = actionNames[r.action] + (r.source === 'ci' ? ' (CI)' : '')
  return !r.label ? action : plain ? r.label : r.label + ' · ' + action
}
export const jobLabel = (state: string) =>
  (({ queued: 'Waiting', waiting: 'Waiting', running: 'Running', succeeded: 'Succeeded', review: 'Needs review' } as Record<string, string>)[state]) ||
  human(state)

// Audit trail: fixed codes become words; the operator's ID never arrives.
const auditActions: Record<string, string> = {
  'reauth.verified': 'Password confirmed',
  'loopback.publish': 'Local service publication requested',
  'preview.open': 'Private preview opened',
  'wordpress.login': 'Logged in to WordPress from Keelstead',
  'cron.run': 'Cron job started by hand',
  'cron.stop': 'Cron job stopped',
  'files.upload': 'ZIP upload started',
  'files.cancel': 'ZIP upload removed',
  'files.check': 'Check of files started',
  'files.stop': 'Check of files stopped',
  'files.php': 'Image download started',
  'ci.key_add': 'CI key added',
  'ci.key_discard': 'CI key discarded',
  'ci.key_stop': 'CI key stopped',
  'ci.address': 'Server address for CI changed',
  'ci.commands_off': 'CI may no longer run data commands',
  'ci.install': 'CI key installed',
  'ci.remove': 'CI key removed from the server',
  'ci.key': 'CI key made on the server',
  'backup.deleted': 'Old backup deleted by its schedule',
  'destination.add': 'Destination added',
  'destination.replace': 'Destination changed',
  'destination.remove': 'Destination removed',
  'destination.test': 'Destination tested',
  'disk.limit': 'Disk limit changed',
  'server.details': 'Server settings changed',
  'cache.purge': 'Cache purged',
  'sftp.edit': 'SFTP account changed',
  'sftp.off': 'SFTP account turned off',
  'sftp.remove': 'SFTP account removed',
  'messages.email_saved': 'Email for alerts saved',
  'messages.email_removed': 'Email for alerts removed',
  'messages.slack_connected': 'Slack connected',
  'messages.slack_removed': 'Slack disconnected',
  'alerts.save': 'Alert saved',
  'alerts.remove': 'Alert removed',
  'alerts.events': 'What to report changed',
  'site.check': 'Check of the site changed',
  'panel.on': 'Public address turned on',
  'panel.off': 'Public address turned off',
  'panel.save': 'Panel access changed',
  'firewall.on': 'Firewall turned on',
  'firewall.off': 'Firewall turned off',
  'firewall.add': 'Firewall rule added',
  'firewall.edit': 'Firewall rule changed',
  'firewall.remove': 'Firewall rule removed',
  'firewall.keep': 'Firewall change kept',
  'firewall.undo': 'Firewall change undone',
  'service.agent': 'Restart of the Keelstead agent requested',
  'service.api': 'Restart of the Keelstead API requested',
  'service.sftp': 'Restart of file transfer requested',
  'disk.edit': 'Working copy made',
  'disk.reset': 'Unpublished changes discarded',
  'disk.create': 'File or folder created',
  'disk.rename': 'File or folder renamed',
  'disk.mode': 'File permissions changed',
  'disk.move': 'Files moved',
  'disk.copy': 'Files copied',
  'disk.compress': 'Files compressed',
  'disk.extract': 'ZIP extracted',
  'disk.trash': 'Files moved to trash',
  'disk.restore': 'Files restored from trash',
  'disk.delete': 'Files deleted for good',
  'disk.empty': 'Trash emptied',
  'disk.upload': 'File upload started',
  'disk.open': 'Text of a file opened',
  'disk.download': 'File download started',
  ...Object.fromEntries(Object.entries({ all: 'All logs', application: 'Application logs', access: 'Access logs', errors: 'Error logs', caddy: 'Caddy logs', worker: 'Worker logs', cron: 'Logs of cron jobs' }).map(([source, name]) => ['logs-export.' + source, name + ' exported'])),
  ...Object.fromEntries(deploymentActions.flatMap(op => [
    [op + '.accepted', jobName({ operation: op, scope: 'site' }) + ' requested'],
    [op + '.transition', jobName({ operation: op, scope: 'site' }) + ' status changed']
  ])),
  'stage-expiry.claimed': 'Automatic staging removal started',
  'stage-expiry.blocked': 'Automatic staging removal blocked',
  'session.login': 'Signed in',
  'session.logout': 'Signed out',
  'register.accepted': 'Registration requested',
  'register.transition': 'Registration status changed',
  'rollback.accepted': 'Rollback requested',
  'rollback.transition': 'Rollback status changed',
  'backup.accepted': 'Backup requested',
  'operator.create': 'Operator created',
  'operator.reset': 'Password reset',
  'operator.revoke': 'Sessions revoked',
  'sessions.revoke': 'Sessions revoked',
  'api.enable': 'Management API turned on',
  'api.disable': 'Management API turned off',
  'two_factor.on': 'Two-factor login turned on',
  'two_factor.off': 'Two-factor login turned off',
  'two_factor.remove': 'Two-factor login removed',
  'operator.setup_code': 'Setup code made for the first account',
  'account.first': 'First account created',
  'account.add': 'User added',
  'account.edit': 'Name, email or time zone changed',
  'account.role': 'Role changed',
  'account.sites': 'Sites of a user changed',
  'account.enable': 'User enabled',
  'account.disable': 'User disabled',
  'account.password': 'Password changed',
  'account.remove': 'User removed',
  'account.notify': 'Own alerts changed',
  'sessions.end': 'Sessions ended'
}
const refusals: Record<string, string> = {
  login: 'Wrong password',
  forbidden: 'Role is not enough',
  setup_invalid: 'Wrong setup code',
  setup_expired: 'Setup code too old',
  throttled: 'Too many attempts',
  session: 'Session expired',
  anonymous: 'Not signed in',
  origin: 'Wrong origin',
  csrf: 'Missing request token',
  invalid: 'Invalid request',
  not_found: 'Not found',
  two_factor_denied: 'Wrong password or code',
  reauth_denied: 'Wrong password or code',
  code_required: 'Authentication code missing',
  code_used: 'Code was already used',
  code_wrong: 'Wrong code',
  code_throttled: 'Too many wrong codes',
  clock_wrong: 'Code for another time',
  two_factor_required: 'Two-factor login is off',
  credentials_stored: 'Registry credentials are still saved',
  upgrade_required: 'Inventory upgrade needed'
}
// A change of the role has both roles as its result: manager_to_user.
function roleChange(outcome: string) {
  const [from, to] = outcome.split('_to_').map((role) => roleNames[role as Role])
  return from && to ? from + ' → ' + to : ''
}
export const auditOutcome = (e: { event: string; outcome: string }) => e.event === 'account.role' && roleChange(e.outcome)
  || e.event.startsWith('account.') && roleNames[e.outcome as Role] || human(e.outcome)
export const auditAction = (e: { event: string; outcome: string; count?: number }) =>
  e.event === 'denial' ? 'Request refused · ' + (refusals[e.outcome] || human(e.outcome)) + (e.count! > 1 ? ' (' + e.count + '×)' : '')
    : e.event === 'backup.transition' ? 'Backup ' + jobLabel(e.outcome).toLowerCase()
    : auditActions[e.event] + (e.event === 'account.role' && roleChange(e.outcome) ? ' · ' + roleChange(e.outcome) : '')
