import { rootCommand, validCode, validRefusal, type Code, type FileRefusal } from './files.ts'
import { validPush, type CiPush } from './ci.ts'
import { validPerson, type Account, type PersonRef } from './accounts.ts'
import { may, readRight } from './rights.ts'
import { validPhp, type PhpModel } from './phpSettings.ts'
import { validFolder, validServed, validSiteFolder, type ServedFiles, type SiteFolder } from './folders.ts'
export interface Session {
  authenticated: boolean
  csrfToken: string
  expiresAt: string
  // Signing in and some changes also ask for a code.
  twoFactor?: boolean
  warning?: CodeWarning
  // Without an account there is only the page for the first one.
  setup?: boolean
  // Signing in needs an email. The one account from before v0.8.1 has none yet.
  emailLogin?: boolean
  account?: Account
  // Only at the public address: whether private sites open there too.
  previews?: boolean
}
// Wrong codes that were entered together with the right password.
export interface CodeWarning { code: 'wrong_codes'; count: number; lastAt: string }
export const validWarning = (w: unknown): w is CodeWarning => !!w && typeof w === 'object' && (w as CodeWarning).code === 'wrong_codes'
export interface Summary { id: string; domain: string; type: string; revision: number; private?: boolean }
export type WorkerHealth = 'none' | 'healthy' | 'below-target' | 'unknown'
// One row of GET /environments. See docs/milestones/v0.3.8-site-list.md.
export interface SiteItem extends Summary {
  expiryAlert?: 'renew' | 'overdue'
  environment: 'production' | 'staging'
  state: string
  lastBackupAt: string | null
  workers: WorkerHealth
  // A copy from a backup that is still private.
  restored?: boolean
  // Cron jobs that are on and whose last three runs failed.
  cronFailing?: string[]
  // Another address of the service of a proxy. A wrong value counts as none.
  newAddress?: FoundAddress
  // The end of the first own certificate in use. A wrong value counts as none.
  certificateExpiresAt?: string
}
export interface Page { items: SiteItem[]; nextCursor: string }
const workerHealth = ['none', 'healthy', 'below-target', 'unknown']
export const validSiteItem = (item: SiteItem) => validID(item.id) && typeof item.domain === 'string' &&
  typeof item.state === 'string' && (item.lastBackupAt === null || typeof item.lastBackupAt === 'string') &&
  (item.cronFailing === undefined || Array.isArray(item.cronFailing) && item.cronFailing.length <= 20 && item.cronFailing.every((name) => shortText(name))) &&
  (item.expiryAlert === undefined || ['renew','overdue'].includes(item.expiryAlert)) && workerHealth.includes(item.workers) && ['production', 'staging'].includes(item.environment)
export interface Environment extends Summary {
  state: string
  lastBackupAt: string | null
  schedulerState: string
  workers: Worker[]
  recovery?: Recovery | null
  // The version online came from CI, which does not run the saved commands.
  ci_skipped_commands?: boolean
}
// What a restore left to do. Saved commands stay on the server; suspended is
// null when they could not be read.
export interface SuspendedGroup {
  role: 'worker' | 'scheduler'
  group: string
  replicas: number
  drainSeconds: number
  state: 'suspended' | 'name-in-use' | 'manual-enable'
}
export interface Recovery {
  private: boolean
  publicName: string
  cutover: '' | 'not_eligible' | 'pending_change' | 'stop_web' | 'name_taken' | 'check'
  suspended: SuspendedGroup[] | null
}
const groupName = /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/
const hostName = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$/
const validSuspended = (g: SuspendedGroup) =>
  g.role === 'worker'
    ? groupName.test(g.group) && Number.isSafeInteger(g.replicas) && g.replicas >= 1 && g.replicas <= 32 && ['suspended', 'name-in-use'].includes(g.state)
    : g.role === 'scheduler' && g.group === '' && g.replicas === 0 && g.state === 'manual-enable'
// An absent field is an older agent: no recovery to show.
export const validRecovery = (r: Recovery | null | undefined) =>
  r == null ||
  (typeof r === 'object' && typeof r.private === 'boolean' &&
    (r.private
      ? typeof r.publicName === 'string' && r.publicName.length < 254 && hostName.test(r.publicName) &&
        ['not_eligible', 'pending_change', 'stop_web', 'name_taken', 'check'].includes(r.cutover)
      : r.publicName === '' && r.cutover === '') &&
    (r.suspended === null ||
      Array.isArray(r.suspended) && r.suspended.length <= 64 &&
        r.suspended.every((g) => typeof g === 'object' && g !== null && validSuspended(g) && count(g.drainSeconds))))
// A worker group. Its command stays on the server.
export interface Worker { group: string; running: number; desired: number; drainSeconds: number }
const count = (n: number) => Number.isSafeInteger(n) && n >= 0
export const validWorker = (w: Worker) => typeof w.group === 'string' && /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(w.group) &&
  count(w.running) && count(w.desired) && count(w.drainSeconds)
// One published revision of a site, newest first. No image.
export interface Release {
  revision: number
  publishedAt: string
  action: 'deploy' | 'rollback' | 'promote' | 'cutover' | 'publish' | 'restart' | 'runtime' | 'other'
  visibility: 'public' | 'local'
  source: 'ci' | 'operator' | 'keelstead' | 'terminal'
  person?: PersonRef
  live: boolean
  folder: string
  // The operator's name for this version, or ''.
  label: string
  // Only a version from files has these.
  code?: Code
  kept?: boolean
}
export const validRelease = (r: Release) => Number.isSafeInteger(r.revision) && r.revision > 0 &&
  typeof r.publishedAt === 'string' && !Number.isNaN(Date.parse(r.publishedAt)) &&
  ['deploy', 'rollback', 'promote', 'cutover', 'publish', 'restart', 'runtime', 'other'].includes(r.action) &&
  ['public', 'local'].includes(r.visibility) && ['ci', 'operator', 'keelstead', 'terminal'].includes(r.source) && (r.person === undefined || validPerson(r.person)) && typeof r.live === 'boolean' && validFolder(r.folder) &&
  typeof r.label === 'string' && [...r.label].length <= 128 && (r.code === undefined || validCode(r.code)) && ['undefined', 'boolean'].includes(typeof r.kept)
// A site address and the certificate local Caddy presents for it.
export interface Domain {
  domain: string
  status: 'issued' | 'expiring' | 'invalid' | 'none' | 'unknown' | 'waiting' | 'renew_by_hand'
  // A fixed word for an automatic certificate, or the name an imported one gives.
  issuer: string
  expiresAt: string | null
  name?: string
  main?: boolean
  mode?: 'redirect' | 'serve'
  source?: 'automatic' | 'imported'
  fingerprint?: string
  dns?: 'here' | 'elsewhere' | 'missing' | 'unknown'
}
const oneOf = (x: unknown, names: string[]) => x === undefined || names.includes(x as string)
export const validDomain = (d: Domain) => typeof d.domain === 'string' && d.domain.length > 0 &&
  ['issued', 'expiring', 'invalid', 'none', 'unknown', 'waiting', 'renew_by_hand'].includes(d.status) &&
  (d.source === 'imported' ? shortText(d.issuer, 1024) : ['', 'letsencrypt', 'zerossl', 'local', 'other'].includes(d.issuer)) &&
  (d.name === undefined || d.name === d.domain) && (d.main === undefined || typeof d.main === 'boolean') &&
  oneOf(d.mode, ['redirect', 'serve']) && oneOf(d.source, ['automatic', 'imported']) && oneOf(d.dns, ['here', 'elsewhere', 'missing', 'unknown']) &&
  (d.fingerprint === undefined || typeof d.fingerprint === 'string' && /^[0-9A-Fa-f:]{0,95}$/.test(d.fingerprint)) &&
  (d.expiresAt === null || typeof d.expiresAt === 'string' && !Number.isNaN(Date.parse(d.expiresAt)))
// A site's managed database, its users and the names of its connection
// variables. Passwords stay on the server.
export interface DatabaseUser {
  name: string
  permission: 'owner' | 'application' | 'read' | 'write' | 'migration'
  system: boolean
  status: 'ready' | 'incomplete'
  pendingAction?: 'adding' | 'removing' | 'password'
}
export interface Database {
  name: string
  // The name on the database server.
  connectionDatabase: string
  engine: 'postgresql-16' | 'mysql-8.0'
  main: boolean
  owner: string
  variables: string[]
  users: DatabaseUser[]
  removing?: boolean
  access?: 'unknown' | 'verified'
  applied?: boolean
  status: 'ready' | 'incomplete' | 'provisioning'
  sizeBytes: number | null
  // Missing when the active image is no Laravel application.
  migrations?: 'ready' | 'own_connection' | 'unverified'
}
const settingName = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
// Names made before v0.4.2 are longer than those a site can choose now.
const accountName = /^[a-z][a-z0-9_]{0,62}$/
const userFields = ['name', 'permission', 'system', 'status', 'pendingAction']
const validUser = (u: DatabaseUser) => !!u && Object.keys(u).every((key) => userFields.includes(key)) &&
  typeof u.name === 'string' && accountName.test(u.name) &&
  ['owner', 'application', 'read', 'write', 'migration'].includes(u.permission) && typeof u.system === 'boolean' &&
  ['ready', 'incomplete'].includes(u.status) &&
  (u.pendingAction === undefined || ['adding', 'removing', 'password'].includes(u.pendingAction))
export const validDatabase = (d: Database) => typeof d.name === 'string' && /^[a-z][a-z0-9_]{0,30}$/.test(d.name) &&
  typeof d.connectionDatabase === 'string' && accountName.test(d.connectionDatabase) &&
  typeof d.owner === 'string' && accountName.test(d.owner) && typeof d.main === 'boolean' &&
  (d.removing === undefined || typeof d.removing === 'boolean') &&
  Array.isArray(d.variables) && d.variables.length <= 32 && d.variables.every((v) => typeof v === 'string' && settingName.test(v)) &&
  Array.isArray(d.users) && d.users.length <= 32 && d.users.every(validUser) &&
  ['postgresql-16', 'mysql-8.0'].includes(d.engine) && ['ready', 'incomplete', 'provisioning'].includes(d.status) &&
  (d.access === undefined || ['unknown','verified'].includes(d.access)) &&
  (d.applied === undefined || typeof d.applied === 'boolean') &&
  (d.migrations === undefined || ['ready','own_connection','unverified'].includes(d.migrations)) &&
  (d.sizeBytes === null || Number.isSafeInteger(d.sizeBytes) && d.sizeBytes >= 0)
// A site's local backup and its last operator check. No checksum or contents.
export interface RecoveryPoint {
  id: string
  completedAt: string
  sizeBytes: number
  offsite: boolean
  check: 'passed' | 'failed' | 'unchecked'
  kept?: KeptWarning[]
  keptMore?: number
}
// A kept folder in a backup that lacks some of its files, or has them as they
// were while they changed. The numbers count all, files has the first ones.
export interface KeptWarning { site: string; folder: string; notSaved: number; changed: number; files: KeptFile[] }
export interface KeptFile { path: string; text: string; saved: boolean }
const whole = (n: unknown) => Number.isSafeInteger(n) && (n as number) >= 0
const validKept = (k: KeptWarning) => !!k && typeof k.site === 'string' && typeof k.folder === 'string' && whole(k.notSaved) && whole(k.changed) &&
  Array.isArray(k.files) && k.files.every(f => !!f && typeof f.path === 'string' && typeof f.text === 'string' && typeof f.saved === 'boolean')
export interface BackupSchedule {
  daily: string
  offsite: boolean
  destinationId?: string
  active: boolean
  installed: boolean
  enabled: boolean
  inconsistent: boolean
  lastFailed?: boolean
  next?: string
  last?: string
  settings: ScheduleSettings
  health: 'active' | 'attention' | 'failed' | 'disabled'
  healthText: string
}
export interface ScheduleSettings { frequency: '' | 'Hourly' | 'Daily' | 'Weekly'; time: string; minute: number; weekday: string; retention: number; enabled: boolean }
// The facts for the estimate. null if the server could not read them.
export interface ScheduleStats { lastBytes: number | null; freeBytes: number; count: number; scheduled: number; capacity: number }
export interface BackupList { items: RecoveryPoint[]; schedule: BackupSchedule | null; scheduleStats: ScheduleStats | null; scheduleUpgrade?: string
  // The places to choose for a copy.
  destinations?: { id: string; name: string }[] }
const clockText = /^([01][0-9]|2[0-3]):[0-5][0-9]$/
const weekdays = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']
// A timer that cannot be read has no frequency.
const validSchedule = (x: ScheduleSettings, unread: boolean) => !!x && typeof x.enabled === 'boolean' && (unread && x.frequency === '' ||
  whole(x.minute) && x.minute < 60 && [0, 7, 14, 30, 90].includes(x.retention) && (x.frequency === 'Hourly' && x.time === '' || ['Daily', 'Weekly'].includes(x.frequency) && clockText.test(x.time)) &&
  (x.frequency === 'Weekly' ? weekdays.includes(x.weekday) : x.weekday === ''))
const validStats = (x: ScheduleStats | null) => x === null || !!x && (x.lastBytes === null || whole(x.lastBytes)) && [x.freeBytes, x.count, x.scheduled, x.capacity].every(whole)
export const validRecoveryPoint = (b: RecoveryPoint) => validID(b.id) &&
  typeof b.completedAt === 'string' && !Number.isNaN(Date.parse(b.completedAt)) &&
  Number.isSafeInteger(b.sizeBytes) && b.sizeBytes >= 0 && typeof b.offsite === 'boolean' &&
  ['passed', 'failed', 'unchecked'].includes(b.check) &&
  (b.kept === undefined || Array.isArray(b.kept) && b.kept.every(validKept)) && (b.keptMore === undefined || whole(b.keptMore))
const validPlace = (d: { id: string; name: string }) => !!d && (validID(d.id) || d.id === 'offsite.json') && shortText(d.name)
export const validBackupList = (l: BackupList) => Array.isArray(l.items) && l.items.length <= 50 &&
  (l.destinations === undefined || Array.isArray(l.destinations) && l.destinations.every(validPlace)) &&
  l.items.every(validRecoveryPoint) && validStats(l.scheduleStats) && (l.scheduleUpgrade === undefined || rootCommand(l.scheduleUpgrade)) &&
  (l.schedule === null || typeof l.schedule === 'object' && validSchedule(l.schedule.settings, l.schedule.inconsistent) &&
  ['active', 'attention', 'failed', 'disabled'].includes(l.schedule.health) && typeof l.schedule.healthText === 'string' &&
  (l.schedule.next === undefined || typeof l.schedule.next === 'string') && (l.schedule.last === undefined || !Number.isNaN(Date.parse(l.schedule.last))) && typeof l.schedule.offsite === 'boolean' &&
  (l.schedule.destinationId === undefined || typeof l.schedule.destinationId === 'string') &&
  typeof l.schedule.active === 'boolean' && typeof l.schedule.installed === 'boolean' &&
  typeof l.schedule.enabled === 'boolean' && typeof l.schedule.inconsistent === 'boolean' &&
  (l.schedule.lastFailed === undefined || typeof l.schedule.lastFailed === 'boolean'))
// The running release and the recovery state.
export interface ServerSettings { version: string; inventorySchema: number; queueSchema: number; recovery: 'confirmed' | 'mounted'; arch?: string
  display?: string; region?: string; timeZone?: string; hostname?: string; system?: string; addresses?: string[]; hardware?: string }
export const validServerSettings = (x: ServerSettings) => !!x && typeof x.version === 'string' &&
  /^v\d+\.\d+\.\d+(-[0-9a-z.]{1,32})?$/.test(x.version) && Number.isSafeInteger(x.inventorySchema) && x.inventorySchema > 0 &&
  Number.isSafeInteger(x.queueSchema) && x.queueSchema > 0 && ['confirmed', 'mounted'].includes(x.recovery) &&
  [undefined, 'amd64', 'arm64'].includes(x.arch) &&
  [x.display, x.region, x.timeZone, x.hostname, x.system, x.hardware].every((v) => v === undefined || typeof v === 'string' && v.length <= 256) &&
  (x.addresses === undefined || Array.isArray(x.addresses) && x.addresses.every((v) => shortText(v, 64)))
// The newest audit events: fixed codes, times and IDs only.
export interface AuditEvent {
  time: string; event: string; actor: 'operator' | 'server' | 'keelstead' | 'anonymous' | 'ci'; target: string
  // Who did it, and whose account it is about.
  person?: PersonRef; about?: PersonRef
  revision: number; job: string; outcome: string; count: number
  // The key of CI that this is about.
  fingerprint?: string
  // The backup that its schedule deleted.
  backup?: string
  // The SFTP account.
  account?: string
}
// People are all who can be chosen in the filter.
export interface AuditList { items: AuditEvent[]; people: PersonRef[] }
export const deploymentActions = ['sftp-add','sftp-key','sftp-on','protection-save','cloudflare-accept','cache-save','access-add','access-replace','access-remove','source-save','folders-save','folder-delete','domain-add','domain-edit','domain-remove','domain-main','certificate-install','certificate-automatic','routing-apply','commands-save','cron-save','cron-remove','cron-pause','cron-resume','worker-save','credential-add','credential-replace','credential-remove','runtime','stage-runtime','stage-copy-uploads','stage-expire-7','stage-expire-14','stage-expire-30','stage-expire-off','site-schedule','host-schedule','site-unschedule','host-unschedule','host-backup','site-backup-offsite','site-verify','host-verify','site-push','host-push','database-create','database-user-add','database-user-password','database-user-remove','database-app-password','worker-scale','worker-disable','worker-enable','scheduler-enable','scheduler-disable','env-set','env-unset','uploads-enable','retire','stage-retire','stage-promote','stage-approve-repository','stage-approve-origin','stage-memory','stage-launch','stage-root','stage-discard','stage-activate', 'stage-prepare', 'stage-create', 'stage-seed', 'approve-repository','approve-origin','setup','setup-continue','publish','launch','update','activate','discard','start','stop','restart','memory', 'ci-allow', 'ci-commands-on', 'overlap-save', 'wordpress-password', 'wordpress-updates']
// Where an operator request goes, or '' when it does not exist. The first call
// reviews. The second has a key and submits.
const messageActions = ['check', 'messages/email/test', 'messages/email/save', 'messages/email/remove', 'messages/slack/connect', 'messages/slack/remove', 'messages/slack/test', 'alerts/save', 'alerts/remove', 'alerts/event']
const logActions = [...messageActions, 'sftp/edit', 'sftp/off', 'sftp/remove', 'logs/search', 'logs/export', 'logs/export/page', 'logs/export/stop']
export function actionPath(action: string, id: string, key?: string) {
  const known = ['register', 'rollback', 'job-cancel', 'reauth', 'env-set/cancel', 'env-set/lookup', 'setup/continue', 'images/lookup', 'upstream/check', 'address', 'open', 'wordpress/login', 'routing/draft', 'cron/run', 'cron/stop', 'cache/purge', ...logActions, ...deploymentActions].includes(action)
  const server = /^(host|credential|access|cloudflare)-|^(messages|alerts)\//.test(action)
  const noSite = server || ['setup', 'images/lookup', 'upstream/check', 'address'].includes(action)
  if (!known || (noSite ? id !== '' : action !== 'register' && !validID(id)) || key && !validID(key) || ['cron/run', 'cache/purge'].includes(action) && !key) return ''
  const base = action === 'job-cancel' ? 'jobs/' + id + '/cancel' : action === 'register' ? 'environments' : ['setup', 'address'].includes(action) ? 'environments/' + action
    : ['reauth', 'images/lookup', 'upstream/check'].includes(action) ? action : server ? 'server/' + action : 'environments/' + id + '/' + action
  return base + (key || ['job-cancel', 'env-set/cancel', 'images/lookup', 'upstream/check', 'address', 'open', 'wordpress/login', 'routing/draft', 'cron/stop', ...logActions].includes(action) ? '' : '/preview')
}
// The direct requests about files. They are not in the queue and have no key.
const fileRequests: Record<string, (id: string, piece: number) => string> = {
  upload: () => 'files/uploads',
  piece: (id, piece) => 'files/uploads/' + id + '/pieces/' + piece,
  finish: (id) => 'files/uploads/' + id + '/finish',
  cancel: (id) => 'files/uploads/' + id + '/cancel',
  check: (id) => id ? 'environments/' + id + '/files/check' : 'files/checks',
  stop: (id) => 'files/checks/' + id + '/stop',
  commits: (id) => 'environments/' + id + '/files/commits',
  php: () => 'files/php',
  // What wordpress.org has for a site that runs it.
  'wordpress/check': (id) => 'environments/' + id + '/wordpress/check',
  'wordpress/search': (id) => 'environments/' + id + '/wordpress/search'
}
export function filePath(action: string, id: string, piece = 0) {
  if (!Object.hasOwn(fileRequests, action) || !Number.isSafeInteger(piece) || piece < 0) return ''
  const open = ['upload', 'php'].includes(action)
  if (open ? id !== '' : !validID(id) && !(action === 'check' && id === '')) return ''
  return fileRequests[action](id, piece)
}
const diskEvents = ['edit', 'reset', 'create', 'rename', 'mode', 'move', 'copy', 'compress', 'extract', 'trash', 'restore', 'delete', 'empty', 'upload', 'open', 'download'].map((verb) => 'disk.' + verb)
const toolEvents = ['firewall.on', 'firewall.off', 'firewall.add', 'firewall.edit', 'firewall.remove', 'firewall.keep', 'firewall.undo', 'service.agent', 'service.api', 'service.sftp', 'panel.on', 'panel.off', 'panel.save']
const logExports = ['all', 'application', 'access', 'errors', 'caddy', 'worker', 'cron'].map((source) => 'logs-export.' + source)
export const auditEvents = ['stage-expiry.claimed', 'stage-expiry.blocked', 'reauth.verified', 'loopback.publish', 'preview.open', 'wordpress.login', 'cron.run', 'cron.stop', 'files.upload', 'files.cancel', 'files.check', 'files.stop', 'files.php', 'ci.key_add', 'ci.key_discard', 'ci.key_stop', 'ci.address', 'ci.commands_off', 'ci.install', 'ci.remove', 'ci.key', 'backup.deleted', 'destination.add', 'destination.replace', 'destination.remove', 'destination.test', 'disk.limit', 'server.details', 'cache.purge', 'sftp.edit', 'sftp.off', 'sftp.remove', 'messages.email_saved', 'messages.email_removed', 'messages.slack_connected', 'messages.slack_removed', 'alerts.save', 'alerts.remove', 'alerts.events', 'site.check', ...toolEvents, ...diskEvents, ...logExports, ...deploymentActions.flatMap(a => [a + '.accepted', a + '.transition']), 'session.login', 'session.logout', 'register.accepted', 'register.transition', 'rollback.accepted', 'rollback.transition', 'backup.accepted', 'backup.transition', 'operator.create',
  'operator.reset', 'operator.revoke', 'sessions.revoke', 'api.enable', 'api.disable', 'two_factor.on', 'two_factor.off', 'two_factor.remove', 'operator.setup_code', 'account.first', 'account.add', 'account.edit', 'account.role',
  'account.sites', 'account.enable', 'account.disable', 'account.password', 'account.remove', 'account.notify', 'sessions.end', 'denial']
export const validAudit = (x: AuditList) => !!x && Array.isArray(x.items) && x.items.length <= 100 && Array.isArray(x.people) && x.people.every(validPerson) &&
  x.items.every((e) => !!e && typeof e.time === 'string' && !Number.isNaN(Date.parse(e.time)) &&
    auditEvents.includes(e.event) && ['operator', 'server', 'keelstead', 'anonymous', 'ci'].includes(e.actor) &&
    (e.person === undefined || validPerson(e.person)) && (e.about === undefined || validPerson(e.about)) &&
    (e.backup === undefined || validID(e.backup)) && (e.fingerprint === undefined || /^SHA256:[A-Za-z0-9+/]{43}$/.test(e.fingerprint)) &&
    (e.account === undefined || /^[a-z][a-z0-9_-]{0,31}$/.test(e.account)) && (e.target === '' || validID(e.target)) && (e.job === '' || validID(e.job)) &&
    Number.isSafeInteger(e.revision) && e.revision >= 0 && typeof e.outcome === 'string' && /^[a-z_]{1,32}$/.test(e.outcome) &&
    Number.isSafeInteger(e.count) && e.count >= 0)
// Whole-server backups, the off-site state and retired sites.
export interface RetiredSite { id: string; domain: string; type: string; environment: 'production' | 'staging'; retiredAt: string; purgePending: boolean
  // Kept folders that still have data of a site from files.
  kept?: string[] }
export interface ServerBackups extends BackupList { offsite: 'configured' | 'missing' | 'invalid'; retired: RetiredSite[] }
export const validServerBackups = (x: ServerBackups) => !!x && validBackupList(x) &&
  ['configured', 'missing', 'invalid'].includes(x.offsite) && Array.isArray(x.retired) && x.retired.length <= 1000 &&
  x.retired.every((r) => !!r && validID(r.id) && typeof r.domain === 'string' && /^[a-z0-9.-]{1,253}$/.test(r.domain) &&
    typeof r.type === 'string' && /^[a-z]{1,16}$/.test(r.type) && ['production', 'staging'].includes(r.environment) &&
    typeof r.retiredAt === 'string' && (r.retiredAt === '' || !Number.isNaN(Date.parse(r.retiredAt))) &&
    typeof r.purgePending === 'boolean' && (r.kept === undefined || Array.isArray(r.kept) && r.kept.every((path) => typeof path === 'string')))
// The data disk by category; null where a category was not measured in time.
export type DiskName = 'images' | 'backups' | 'static' | 'uploads' | 'postgresql' | 'mysql' | 'other'
export interface DiskUsage { usedBytes: number; totalBytes: number; categories: { name: DiskName; sizeBytes: number | null }[] }
// MySQL has its own part once it is installed, and file transfer once it is used.
const diskNames: DiskName[] = ['images', 'backups', 'static', 'uploads', 'postgresql', 'mysql', 'other']
const optional = <T extends { name: string }>(names: string[], items: T[]) => {
  const expected = names.filter((name) => !['mysql', 'sftp'].includes(name) || items.some((item) => item?.name === name))
  return items.length === expected.length && items.every((item, i) => !!item && item.name === expected[i])
}
export const validDiskUsage = (x: DiskUsage) => !!x && Number.isSafeInteger(x.totalBytes) && x.totalBytes > 0 &&
  Number.isSafeInteger(x.usedBytes) && x.usedBytes >= 0 && x.usedBytes <= x.totalBytes &&
  Array.isArray(x.categories) && optional(diskNames, x.categories) &&
  x.categories.every((c) =>
    (c.sizeBytes === null || Number.isSafeInteger(c.sizeBytes) && c.sizeBytes >= 0))
// Settings Keelstead stores for a site. A secret has no value here. Hidden is a
// setting saved before its value could be shown again.
export interface Variable { name: string; secret: boolean; value: string | null; hidden: boolean; pending: boolean; from?: string }
const validVariable = (v: Variable) => !!v && typeof v.name === 'string' && settingName.test(v.name) &&
  typeof v.secret === 'boolean' && typeof v.hidden === 'boolean' && typeof v.pending === 'boolean' &&
  (v.from === undefined || v.secret && settingName.test(v.from)) &&
  (v.secret || v.hidden ? v.value === null && !(v.secret && v.hidden) : typeof v.value === 'string')
export interface SiteSettings {
  port: number
  healthPath: string
  memoryMiB: number
  liveMemoryMiB: number | null
  uploads: boolean
  spa: boolean
  variables: Variable[]
  // All variables, however many this page holds.
  savedConfig: number
  total: number
  // Names that only Keelstead sets, on a staging copy.
  managed?: string[]
  pending: boolean
  folder: SiteFolder
  runtime?: RuntimeSettings
}
// One runtime setting: what the running version has and what the next one
// gets. Active is null while nothing runs or nobody knows.
export interface Limit<T> { active: T | null; saved: T; editable: boolean; reason?: 'fixed' | 'upgrade_required' }
// Only the values this type of site has. Free is the server's memory in MiB.
export interface RuntimeSettings {
  port?: Limit<number>
  healthPath?: Limit<string>
  memory?: Limit<number>
  grace?: Limit<number>
  workers: number
  scheduler: boolean
  free: number | null
  // Only a PHP site has it.
  php?: PhpModel
  // Only a static site with a version online.
  static?: { htmlFiles: string[]; indexFile: string; spa: boolean; notFound: string }
  // Only a site that runs WordPress has its mode.
  wordpress?: 'standard' | 'managed' | 'project'
  // Only a Docker site has it.
  image?: { startCommand: string; overlap: boolean; stopsFirst: boolean; reason?: string }
  // Only a reverse proxy with a version online.
  proxy?: ProxySettings
}
// Another address that DNS gives now for the service of a proxy.
export interface FoundAddress { host: string; current: string; address: string; since: string; problem?: string }
export interface ProxySettings {
  upstream: string; address: string; healthPath: string; host: string
  keepHost: boolean; follow: boolean; local: boolean; private: boolean; canFollow: boolean; editable: boolean
  previousAddress?: string; changedAt?: string; found?: FoundAddress
}
const texts = (x: any, names: string[]) => names.every((name) => typeof x[name] === 'string')
const flags = (x: any, names: string[]) => names.every((name) => typeof x[name] === 'boolean')
export const validFound = (x: any) => !!x && texts(x, ['host', 'current', 'address', 'since']) && ['undefined', 'string'].includes(typeof x.problem)
const validProxy = (x: any) => !!x && texts(x, ['upstream', 'address', 'healthPath', 'host']) && flags(x, ['keepHost', 'follow', 'local', 'private', 'canFollow', 'editable']) &&
  [x.previousAddress, x.changedAt].every((v) => ['undefined', 'string'].includes(typeof v)) && (x.found === undefined || validFound(x.found))
const validImage = (x: any) => !!x && texts(x, ['startCommand']) && flags(x, ['overlap', 'stopsFirst'])
const validStatic = (x: any) => !!x && Array.isArray(x.htmlFiles) && x.htmlFiles.every((s: unknown) => typeof s === 'string') && typeof x.indexFile === 'string' && typeof x.spa === 'boolean' && ['', '404.html'].includes(x.notFound)
const validPort = (n: unknown) => Number.isSafeInteger(n) && (n as number) >= 0 && (n as number) <= 65535
const validHealth = (s: unknown) => typeof s === 'string' && (s === '' || /^\/[A-Za-z0-9._~/-]{0,1023}$/.test(s))
const validLimit = (l: Limit<any> | undefined, valid: (x: unknown) => boolean) => l === undefined || !!l &&
  (l.active === null || valid(l.active)) && valid(l.saved) && typeof l.editable === 'boolean' &&
  (l.editable ? l.reason === undefined : ['fixed', 'upgrade_required'].includes(l.reason!))
const validRuntime = (r: RuntimeSettings) => !!r && validLimit(r.port, validPort) && validLimit(r.healthPath, validHealth) &&
  validLimit(r.memory, count as (x: unknown) => boolean) && validLimit(r.grace, count as (x: unknown) => boolean) && count(r.workers) && typeof r.scheduler === 'boolean' &&
  (r.free === null || count(r.free)) && (r.php === undefined || validPhp(r.php)) && (r.static === undefined || validStatic(r.static)) &&
  (r.wordpress === undefined || ['standard', 'managed', 'project'].includes(r.wordpress)) &&
  (r.image === undefined || validImage(r.image)) && (r.proxy === undefined || validProxy(r.proxy))
// Where a version answers and its limits. A missing value is unknown, or the
// type of site has none.
export interface Serving { port?: number; healthPath?: string; memory?: number; grace?: number }
export const validServing = (v: unknown): v is Serving => !!v && typeof v === 'object' && Object.entries(v).every(([key, x]) =>
  key === 'port' ? validPort(x) : key === 'healthPath' ? validHealth(x) : ['memory', 'grace'].includes(key) && count(x as number))
export const validSettings = (x: SiteSettings) => Number.isSafeInteger(x.port) && x.port >= 0 && x.port <= 65535 &&
  validHealth(x.healthPath) && (x.runtime === undefined || validRuntime(x.runtime)) &&
  Number.isSafeInteger(x.memoryMiB) && x.memoryMiB >= 0 &&
  (x.liveMemoryMiB === null || (x.memoryMiB > 0 && Number.isSafeInteger(x.liveMemoryMiB) && x.liveMemoryMiB > 0)) &&
  typeof x.uploads === 'boolean' &&
  typeof x.spa === 'boolean' && typeof x.pending === 'boolean' && validSiteFolder(x.folder) && Array.isArray(x.variables) && x.variables.length <= 100 && x.variables.every(validVariable) &&
  Number.isSafeInteger(x.total) && x.total >= x.variables.length && Number.isSafeInteger(x.savedConfig) &&
  (x.managed === undefined || Array.isArray(x.managed) && x.managed.every((name) => typeof name === 'string' && settingName.test(name)))
// The host's facts and current readings; null when not taken.
export interface Usage { usedBytes: number; totalBytes: number }
export interface ServerFacts {
  hostname: string
  system: 'ubuntu-24.04' | 'other'
  cpus: number
  cpuPercent: number | null
  memory: Usage | null
  disk: Usage | null
  load1: number | null
}
const validUsage = (u: Usage | null) => u === null || !!u && Number.isSafeInteger(u.usedBytes) &&
  Number.isSafeInteger(u.totalBytes) && u.usedBytes >= 0 && u.totalBytes > 0 && u.usedBytes <= u.totalBytes
const reading = (n: number | null, max: number) => n === null || typeof n === 'number' && Number.isFinite(n) && n >= 0 && n <= max
export const validServer = (x: ServerFacts) => !!x && typeof x.hostname === 'string' &&
  (x.hostname === '' || x.hostname.length <= 253 &&
    /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/.test(x.hostname)) &&
  ['ubuntu-24.04', 'other'].includes(x.system) && Number.isSafeInteger(x.cpus) && x.cpus >= 1 && x.cpus <= 4096 &&
  reading(x.cpuPercent, 100) && reading(x.load1, 1e6) && validUsage(x.memory) && validUsage(x.disk)
// The services Keelstead installs and the runtimes its sites use.
export type ServiceName = 'caddy' | 'postgresql' | 'mysql' | 'docker' | 'agent' | 'api' | 'sftp' | 'network'
export interface Service { name: ServiceName; version: string; memoryBytes: number | null; state: string }
export interface RuntimeUse { runtime: 'php' | 'go' | 'node' | 'python'; version: string; sites: number; template: boolean }
// A server that a new database can be on. Name is what a form sends.
export interface DatabaseEngine {
  name: 'postgresql' | 'mysql'
  engine: Database['engine']
  version: string
  available: boolean
  reason?: 'not_installed' | 'stopped'
  // What an administrator runs on the server to install it.
  command?: string
}
export interface ServiceList { services: Service[]; runtimes: RuntimeUse[]; databaseEngines: DatabaseEngine[]
  // The service that restarts now, why the last restart did not happen, and the jobs that end first.
  restarting?: string
  restartFailed?: string
  running?: { operation: string; domain: string }[] }
const engineNames = [['postgresql', 'postgresql-16'], ['mysql', 'mysql-8.0']]
export const validEngines = (x: DatabaseEngine[]) => Array.isArray(x) && x.length === engineNames.length && x.every((e, i) => !!e &&
  e.name === engineNames[i][0] && e.engine === engineNames[i][1] && typeof e.available === 'boolean' &&
  (e.version === '' || typeof e.version === 'string' && shownVersion.test(e.version)) &&
  (e.available ? e.reason === undefined : ['not_installed', 'stopped'].includes(e.reason!)) &&
  (e.command === undefined || !e.available && typeof e.command === 'string' && /^keelstead [a-z ]{1,80}$/.test(e.command)))
const serviceNames: ServiceName[] = ['caddy', 'postgresql', 'mysql', 'docker', 'agent', 'api', 'sftp', 'network']
const shownVersion = /^[0-9]+(\.[0-9]+){0,2}(-[0-9A-Za-z.]{1,20})?$/
export const validServices = (x: ServiceList) => !!x && Array.isArray(x.services) && Array.isArray(x.runtimes) &&
  [x.restarting, x.restartFailed].every((v) => v === undefined || typeof v === 'string' && /^[a-z_]{1,32}$/.test(v)) &&
  (x.running === undefined || Array.isArray(x.running) && x.running.every((j) => !!j && typeof j.operation === 'string' && typeof j.domain === 'string')) &&
  validEngines(x.databaseEngines) && optional(serviceNames, x.services) && x.services.every((v) =>
    (v.version === '' || typeof v.version === 'string' && shownVersion.test(v.version)) &&
    (v.memoryBytes === null || Number.isSafeInteger(v.memoryBytes) && v.memoryBytes >= 0) &&
    (v.name === 'network' ? ['active', 'missing'] : ['running', 'stopped', 'failed', 'unknown']).includes(v.state)) &&
  x.runtimes.length <= 64 && x.runtimes.every((r) => !!r && ['php', 'go', 'node', 'python'].includes(r.runtime) &&
    typeof r.version === 'string' && shownVersion.test(r.version) && Number.isSafeInteger(r.sites) && r.sites >= 0 &&
    typeof r.template === 'boolean' && (r.sites > 0 || r.template))
// One chart range: 60 points, oldest first; null where nothing was recorded.
export type HistoryRange = '1h' | '6h' | '24h' | '7d'
export const historyRanges: HistoryRange[] = ['1h', '6h', '24h', '7d']
export interface MetricPoint { cpuPercent: number | null; memoryPercent: number | null; diskPercent: number | null; load1: number | null }
export interface MetricHistory { range: HistoryRange; end: string; stepSeconds: number; points: (MetricPoint | null)[] }
const steps: Record<HistoryRange, number> = { '1h': 60, '6h': 360, '24h': 1440, '7d': 10080 }
export const validHistory = (x: MetricHistory, range: HistoryRange) => !!x && x.range === range &&
  x.stepSeconds === steps[range] && typeof x.end === 'string' && !Number.isNaN(Date.parse(x.end)) &&
  Array.isArray(x.points) && x.points.length === 60 && x.points.every((p) => p === null || !!p &&
    reading(p.cpuPercent, 100) && reading(p.memoryPercent, 100) && reading(p.diskPercent, 100) && reading(p.load1, 1e6))
// A site's private staging copy, or for a copy its production source.
export interface StageCopy extends Summary {
  clonedFrom: number
  productionChanged: boolean
  database: 'separate' | 'none'
  uploads: boolean
}
interface StageArtifact { kind:string; runtime:string; digest:string; folder:string; files:ServedFiles | null }
interface StageFacts {
  config:number
  revision:number
  egress:string
  ledger:string
  memoryMiB?: number
  release?:StageArtifact
  candidate?:StageArtifact & {id:string; step:string}
}
const stageDigest = (s:string) => typeof s === 'string' && /^sha256:[0-9a-f]{64}$/.test(s)
const stageArtifact = (a:StageArtifact) => !!a && ['image','static','proxy'].includes(a.kind) &&
  typeof a.runtime === 'string' && a.runtime.length <= 64 && stageDigest(a.digest) && validFolder(a.folder) && validServed(a.files)
function validFacts(f:StageFacts) {
  return !!f && Number.isSafeInteger(f.config) && f.config>=0 && Number.isSafeInteger(f.revision) && f.revision>=0 &&
    ['blocked','unknown','no-container'].includes(f.egress) && ['aligned','pending','unknown'].includes(f.ledger) &&
    (f.memoryMiB===undefined || Number.isSafeInteger(f.memoryMiB) && f.memoryMiB>0) &&
    (f.release===undefined || stageArtifact(f.release)) &&
    (f.candidate===undefined || stageArtifact(f.candidate) && validID(f.candidate.id) && f.candidate.step==='ready')
}
export interface Staging {
  expiry?: string
  deadline?: number
  sourceDigest?:string
  facts?:StageFacts
  history?:{id:string;applied:boolean}[]
  historyTotal?:number
  stageDomain?: string
  baselineId?: string
  policyId?: string
  environment: 'production' | 'staging'
  copy: StageCopy | null
  production: Summary | null
}
const validSiteSummary = (x: Summary) => !!x && validID(x.id) && typeof x.domain === 'string' && !!x.domain &&
  typeof x.type === 'string' && Number.isSafeInteger(x.revision) && x.revision >= 0
export const validStaging = (x: Staging) => !!x &&
  (x.expiry === undefined || ['renew','pending','scheduled','blocked','retiring','manual','overdue'].includes(x.expiry)) &&
  (x.deadline === undefined || (Number.isSafeInteger(x.deadline) && x.deadline>0 && x.deadline<253402300800)) &&
  (x.expiry !== 'scheduled' || x.deadline !== undefined) &&
  (x.sourceDigest === undefined || stageDigest(x.sourceDigest)) &&
  (x.facts === undefined || validFacts(x.facts) && (!x.copy || x.copy.revision === x.facts.revision)) &&
  (x.historyTotal === undefined || Number.isSafeInteger(x.historyTotal) && x.historyTotal >= 0) &&
  (x.history === undefined || Array.isArray(x.history) && x.history.length <= Math.min(100,x.historyTotal || 0) &&
    x.history.every(h => !!h && validID(h.id) && typeof h.applied === 'boolean')) &&
  (x.policyId === undefined || validID(x.policyId)) &&
  (x.baselineId === undefined ? x.stageDomain === undefined : validID(x.baselineId) &&
    typeof x.stageDomain === 'string' && /^[a-z0-9.-]+\.test$/.test(x.stageDomain)) && (x.environment === 'production'
  ? x.production === null && (x.copy === null || validSiteSummary(x.copy) && Number.isSafeInteger(x.copy.clonedFrom) &&
    x.copy.clonedFrom >= 0 && typeof x.copy.productionChanged === 'boolean' &&
    ['separate', 'none'].includes(x.copy.database) && typeof x.copy.uploads === 'boolean')
  : x.environment === 'staging' && x.copy === null && (x.production === null || validSiteSummary(x.production)))
// A release in the server-wide history, with its site.
export interface SiteRelease extends Release {
  environmentId: string
  domain: string
  type: string
}
export const validSiteRelease = (r: SiteRelease) =>
  validID(r.environmentId) && typeof r.domain === 'string' && typeof r.type === 'string' && validRelease(r)
// A queue job. environmentId and domain are empty unless siteActive.
export interface JobSummary {
  id: string
  operation: string
  scope: string
  environmentId: string
  domain: string
  siteActive: boolean
  revision: number
  source: string
  // Who asked for it. CI, the terminal and Keelstead itself have none.
  person?: PersonRef
  state: string
  resultCode: string
  acknowledged: boolean
  submittedAt: string
  startedAt: string
  finishedAt: string
  // The registry that refused the image.
  registry?: string
  failure?: JobFailure
}
// Where a new version did not answer, or how much memory in MiB was missing.
export interface JobFailure { port?: number; healthPath?: string; status?: number; needed?: number; free?: number
  // The folder that the image or its program needs.
  folder?: string }
export interface JobPage { total: number; items: JobSummary[]; nextCursor: string }
export const jobViews = ['all', 'active', 'review', 'finished'] as const
export type JobView = typeof jobViews[number]
export const validSummary = (job: JobSummary) => validID(job.id) &&
  (job.siteActive ? validID(job.environmentId) && typeof job.domain === 'string' && !!job.domain : job.environmentId === '' && job.domain === '') &&
  (job.person === undefined || validPerson(job.person))
export interface Job extends JobSummary {
  canCancel?: boolean
  waitCode: string
  blocksLaterChanges: boolean
  holdId?: string
  committedRevision?: number
  // The file that a copy to staging stopped at. The site chose its name.
  resultPath?: string
  // What CI sent, for a deployment of CI.
  push?: CiPush
}

export const validID = (id: string) => typeof id === 'string' && /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/.test(id)
  && id !== '00000000-0000-0000-0000-000000000000'

export function delaySeconds(body: unknown, header: string | null, now = Date.now()) {
  const date = header && !/^\d+$/.test(header) ? Date.parse(header) : NaN
  const delay = Number.isFinite(date) ? Math.ceil((date - now) / 1000) : Number(header)
  return Math.max(0, Number.isSafeInteger(body) ? Number(body) : 0, Number.isSafeInteger(delay) ? delay : 0)
}

// What a refusal says besides its code. Only these, and only if well formed.
export interface Details {
  serverTime?: string
  credentials?: string[]
  registry?: string
  credential?: CredentialUse
  command?: string
  // The routing row that is wrong.
  area?: 'rules' | 'headers'
  row?: number
  // Why files cannot be used. Only text and numbers, see files.ts.
  refusal?: FileRefusal
}
// A saved registry login without its user name.
export interface CredentialUse { id: string; registry: string; owner: string; lastCheck: string }
export interface Credential extends CredentialUse { username: string; createdAt: string; changedAt: string; checkedAt?: string; sites: string[] }
const hostText = /^[a-z0-9.:[\]-]{1,253}$/
const shortText = (s: unknown, max = 255): s is string => typeof s === 'string' && s.length <= max && !/[\u0000-\u001f\u007f]/.test(s)
const validUse = (c: CredentialUse) => !!c && validID(c.id) && typeof c.registry === 'string' && hostText.test(c.registry) &&
  (c.owner === undefined || shortText(c.owner)) && ['ok', 'refused', 'none'].includes(c.lastCheck)
export const validCredential = (c: Credential) => validUse(c) && shortText(c.username) && !!c.username && !Number.isNaN(Date.parse(c.createdAt)) &&
  Array.isArray(c.sites) && c.sites.every((name) => shortText(name))
export const registryUse = (c: unknown): CredentialUse | undefined => validUse(c as CredentialUse)
  ? { id: (c as CredentialUse).id, registry: (c as CredentialUse).registry, owner: (c as CredentialUse).owner || '', lastCheck: (c as CredentialUse).lastCheck } : undefined
export function refusalDetails(data: any): Details {
  const out: Details = {}
  if (typeof data?.serverTime === 'string' && !Number.isNaN(Date.parse(data.serverTime))) out.serverTime = data.serverTime
  if (Array.isArray(data?.credentials) && data.credentials.length <= 100 && data.credentials.every((s: unknown) => shortText(s, 512))) out.credentials = data.credentials
  if (typeof data?.registry === 'string' && hostText.test(data.registry)) out.registry = data.registry
  const use = registryUse(data?.credential)
  if (use) out.credential = use
  if (rootCommand(data?.command)) out.command = data.command
  const refusal = validRefusal(data)
  if (refusal) out.refusal = refusal
  if (['rules', 'headers', 'accessRules', 'ipExceptions', 'openPaths', 'assetExcept'].includes(data?.area)) out.area = data.area
  if (out.area && Number.isSafeInteger(data.row) && data.row >= 0 && data.row < 100) out.row = data.row
  return out
}
const refusedFields = ['repository', 'branch', 'projectFolder', 'phpVersion', 'nodeVersion', 'pythonVersion', 'packageGroups', 'startCommand', 'writableFolders', 'kind', 'name', 'owner', 'databaseName', 'registry', 'username', 'token', 'port', 'healthPath', 'memoryMiB', 'graceSeconds',
  'schedule', 'command', 'commandSet', 'key', 'certificate', 'chain', 'names', 'publicKey', 'host',
  'type', 'path', 'dest', 'code', 'value', 'redirect', 'compression', 'limit', 'format', 'keep', 'index', 'version', 'connect', 'read', 'write', 'wait', 'stream', 'buffer', 'preserve', 'cache', 'errors', 'passwords', 'paths', 'match', 'action', 'engine', 'lifetime', 'day', 'lines', 'search', 'source', 'label', 'home', 'email', 'timezone', 'role', 'sites', 'password', 'newPassword',
  'Name', 'Type', 'Provider', 'Endpoint', 'Region', 'Bucket', 'Folder', 'Server', 'Port', 'User', 'Address', 'Access key', 'Secret key', 'Password']

export class Failure {
  constructor(readonly status = 0, readonly code = '', readonly delay = 0, readonly variable = '', readonly field = '', readonly details: Details = {}) {}
  get message() {
    switch (this.status) {
      case 400: return 'Invalid request. Check the address or reload this page.'
      case 401: return this.code === 'login' ? 'Sign-in failed. Check your password.' : 'Your session ended. Sign in again.'
      case 403: return this.code === 'forbidden' || this.code === 'role' ? 'Your role cannot do this.' : 'Request denied. Check the session and try again.'
      case 404: return 'This item is unavailable or you do not have access.'
      case 409: return this.code === 'stale_revision' ? 'The site revision changed. Refresh the site overview.' : 'This request conflicts with an earlier one. Check the original job.'
      case 421: return 'Wrong management address. Check the hostname and SSH tunnel.'
      case 429:
        if (this.code === 'throttled') return 'Too many sign-in attempts. Please wait before trying again.'
        if (this.code === 'code_throttled') return codeWarning
        if (this.code === 'backup_limit') return 'Backup limit reached. Check outstanding jobs with keelstead agent status.'
        return 'The service is busy. Try again later.'
      case 507: return 'Insufficient storage. No backup was accepted. Run keelstead doctor and keelstead backup history on the server.'
      case 502: case 503: return 'The management service is unavailable. Check the API and agent on the server.'
      default: return 'Connection interrupted. Check the SSH tunnel and try again.'
    }
  }
}

// The order matters: an attacker who knows the password could otherwise sign
// in as soon as two-factor login is removed.
export const codeWarning = 'Too many wrong codes were entered together with your password. If that was not you, run keelstead operator reset on the server first, and after it keelstead operator two-factor --remove.'

type Mutation = { proof: string; action: { body: object; key?: string }; password?: never; backup?: never }
  | { proof: string; piece: Blob; password?: never; backup?: never }
  // The answer is a part of a file.
  | { proof: string; action: { body: object; key?: never }; bytes: true; password?: never; backup?: never }
  | { proof: string; password?: string; email?: string; code?: string; backup?: never }
  | { proof: string; backup: { key: string; revision: number }; password?: never }

const storageSaves = ['server/destinations/remove', 'server/disk-limits', 'server/settings']
// The server waits 30 seconds for a piece of a ZIP. Its answer needs a moment.
const pieceTime = 38000
// Keep request bodies and server diagnostics out of errors.
export async function request<T>(path: string, signal: AbortSignal, auth?: Mutation): Promise<T> {
  // The server would refuse it too. Asking would only fill its list of refusals.
  if (!auth && !may(readRight(path))) throw new Failure(403, 'role')
  // Firefox otherwise redacts Origin on POST under the document's no-referrer
  // policy. Send only the origin to this same-origin, non-redirecting endpoint.
  const action = auth && 'action' in auth ? auth.action : undefined
  const piece = auth && 'piece' in auth ? auth.piece : undefined
  const response = await fetch('/api/v1/' + path, {
    mode: 'same-origin', credentials: 'same-origin', redirect: 'error', cache: 'no-store',
    signal: AbortSignal.any([signal, AbortSignal.timeout(piece ? pieceTime : 15000)]),
    ...(auth ? { referrerPolicy: 'origin' as const } : {}),
    method: auth ? 'POST' : 'GET',
    headers: auth ? { 'X-CSRF-Token': auth.proof, ...(auth.backup ? { 'Idempotency-Key': auth.backup.key } : {}),
      ...(action?.key ? { 'Idempotency-Key': action.key } : {}),
      ...(auth.password !== undefined || auth.backup || action ? { 'Content-Type': 'application/json' } : {}),
      ...(piece ? { 'Content-Type': 'application/octet-stream' } : {}) } : {},
    body: piece ? piece : action ? JSON.stringify(action.body) : auth?.backup ? JSON.stringify({ revision: auth.backup.revision }) : auth?.password !== undefined ? JSON.stringify({ password: auth.password, ...('email' in auth && auth.email ? { email: auth.email } : {}), ...('code' in auth && auth.code ? { code: auth.code } : {}) }) : undefined
  })
  if ((['logout', 'reauth', 'two-factor/confirm', 'two-factor/off'].includes(path) || /^(account|team)\//.test(path) || path === 'server/services/restart' || path.endsWith('/cancel') || storageSaves.includes(path)) && response.status === 204) return undefined as T
  if (auth && 'bytes' in auth && response.ok) {
    if (!response.headers.get('Content-Type')?.startsWith('application/octet-stream')) throw new Failure()
    return await response.arrayBuffer() as T
  }
  const data = response.headers.get('Content-Type')?.startsWith('application/json') ? await response.json().catch(() => null) : null
  if (!response.ok || !data || ((auth?.backup || action?.key) && ![200, 202].includes(response.status))) throw new Failure(response.status, data?.code, delaySeconds(data?.retryAfterSeconds, response.headers.get('Retry-After')),
    settingName.test(data?.variable) ? data.variable : '',
    refusedFields.includes(data?.field) ? data.field : '', refusalDetails(data))
  return data
}
