// What the server says about destinations, the space of each site and itself,
// in the words of the screens.
import { Failure, validID, type BackupList } from './api.ts'
import { rootCommand } from './files.ts'

export const onlyHere = 'Only on this server'
// The one of /etc/keelstead/offsite.json. Only root changes it.
export const fileDestination = 'offsite.json'

const copies: Record<string, string> = {
  copy_unreachable: 'No answer. Check the address, the port and the network.',
  copy_certificate: 'The certificate is not valid for this address.',
  copy_denied: 'Permission denied. Check the access and its rights.',
  copy_full: 'No space left there.',
  copy_changed: 'What came back is not what was sent.',
  copy_interrupted: 'The connection was cut off. Try again.',
  copy_host_key: 'The server showed another host key. Nothing was sent to it.',
  copy_region: 'The bucket is in another region or at another endpoint.',
  copy_folder: 'This folder or bucket does not exist.',
  copy_clock: 'The clock of this server is wrong.',
  copy_failing: 'The provider has a problem. Try again later.',
  copy_stopped: 'This was stopped. Nothing was saved.',
  copy_refused: 'The provider refused the request.'
}
const messages: Record<string, string> = {
  ...copies,
  name_taken: 'This name is already in use.',
  destination_used: 'A backup schedule uses this destination.',
  destination_busy: 'A copy to this destination is running. Try again when it ends.',
  not_found: 'This is not there any more. Refresh the page.',
  stale_plan: 'This changed meanwhile. Refresh the page.',
  busy: 'A test or a backup is running. Try again when it ends.',
  reauth_denied: 'The password or code is not correct.',
  code_required: 'Enter the code from your authenticator too.',
  code_used: 'This code was already used. Wait for the next one.',
  invalid: 'The server did not accept this. Check the fields.'
}
const fields = ['Name', 'Type', 'Provider', 'Endpoint', 'Region', 'Bucket', 'Folder', 'Server', 'Port', 'User', 'Address', 'Access key', 'Secret key', 'Password']

export const copyProblem = (code: string) => Object.hasOwn(copies, code) ? copies[code]! : 'The last copy failed. See Recent activity.'
export function storageProblem(e: any): string {
  const code = e?.code || '', command = e?.details?.command
  if (code === 'upgrade_required') return command ? 'Run ' + command + ' on the server first.' : 'Upgrade the server’s inventory first.'
  if (code === 'invalid' && fields.includes(e.field)) return e.field + ' · Check this field.'
  if (Object.hasOwn(messages, code)) return messages[code]!
  if (e?.status === 429 && e.delay) return 'Please wait ' + e.delay + ' s before trying again.'
  return e instanceof Failure ? e.message : new Failure().message
}

const text = (x: unknown, max = 1024): x is string => typeof x === 'string' && x.length <= max && !/[\u0000-\u001f\u007f]/.test(x)
const maybe = (x: unknown, max?: number) => x === undefined || text(x, max)
const bytes = (x: unknown) => Number.isSafeInteger(x) && (x as number) >= 0
const moment = (x: unknown) => x === undefined || typeof x === 'string' && !Number.isNaN(Date.parse(x))
const upgrade = (x: unknown) => x === undefined || rootCommand(x)

export interface Task { id: string; step: string; state: 'running' | 'done' | 'failed'; code?: string; field?: string; left?: boolean }
export const validTask = (t: Task) => !!t && validID(t.id) && text(t.step, 32) && ['running', 'done', 'failed'].includes(t.state) && maybe(t.code, 64) && maybe(t.field, 64)
const validRow = (d: any) => !!d && (validID(d.id) || d.fixed === true && d.id === fileDestination) && text(d.name, 128) && ['S3', 'SFTP', 'WebDAV'].includes(d.type) &&
  text(d.address) && [0, 7, 14, 30, 90].includes(d.keepDays) && moment(d.lastCopyAt) && maybe(d.failed, 64) && Array.isArray(d.schedules) && d.schedules.every((s: unknown) => text(s, 253)) &&
  ['provider', 'endpoint', 'region', 'bucket', 'folder', 'server', 'user', 'auth'].every((k) => maybe(d[k])) && (d.port === undefined || bytes(d.port))
// One row of the table, and what its form starts with.
function row(d: any) {
  const S3 = d.type === 'S3', SFTP = d.type === 'SFTP'
  return { id: d.id as string, Name: d.name as string, Type: d.type as string, Address: d.address as string, keep: d.keepDays ? d.keepDays + ' days' : 'Always', last: d.lastCopyAt as string | undefined,
    schedules: d.schedules as string[], fixed: d.fixed === true, Status: d.failed ? d.failed === 'invalid' ? 'Check ' + fileDestination : copyProblem(d.failed) : d.fixed ? 'Configured' : 'Connected',
    ...(S3 && { provider: d.provider || '', endpoint: d.endpoint || '', region: d.region || '', bucket: d.bucket || '' }),
    ...(SFTP && { server: d.server || '', port: d.port || 22, auth: d.auth || 'Password' }),
    ...(!S3 && { user: d.user || '' }), ...(d.type === 'WebDAV' ? { address: d.address } : { folder: d.folder || '' }) }
}
export function destinations(x: any) {
  if (!Array.isArray(x?.items) || !x.items.every(validRow) || !text(x.publicKey) || !upgrade(x.upgradeCommand) || x.task !== undefined && !validTask(x.task)) throw new Failure()
  return { rows: x.items.map(row), publicKey: x.publicKey as string, upgrade: x.upgradeCommand as string | undefined, task: x.task as Task | undefined }
}
// The form as the server reads it. Only the fields of its type go along.
export function destinationForm({ id, Name, Type, keep, provider, endpoint, region, bucket, folder, server, port, user, auth, address }: any, { accessKey, secretKey, remotePassword, fingerprint }: any) {
  const own = Type === 'S3' ? { provider, endpoint, region, bucket, folder: folder || '', accessKey, secretKey }
    : Type === 'SFTP' ? { server, port, user, auth, folder: folder || '', fingerprint, ...(auth === 'Password' && { remotePassword }) }
      : { address, user, remotePassword }
  return Object.fromEntries(Object.entries({ id, name: Name, type: Type, keepDays: parseInt(keep) || 0, ...own }).filter(([, v]) => v !== undefined))
}

const gb = (n: number | null) => n === null ? null : n / 1e9
const parts = ['versions', 'files', 'database', 'backups', 'images']
export function siteDisks(x: any) {
  if (!Array.isArray(x?.items) || typeof x.measuring !== 'boolean' || !moment(x.measuredAt) || !upgrade(x.upgradeCommand) ||
    !x.items.every((r: any) => validID(r?.id) && text(r.domain, 253) && parts.every((k) => r[k] === null || bytes(r[k])) && bytes(r.total) && (r.limit === undefined || bytes(r.limit)))) throw new Failure()
  return { measuring: x.measuring as boolean, upgrade: x.upgradeCommand as string | undefined,
    rows: x.items.map((r: any) => ({ site: { id: r.id, name: r.domain, diskUsed: gb(r.total), diskLimit: r.limit ? gb(r.limit) : null },
      Versions: gb(r.versions), Files: gb(r.files), Database: gb(r.database), Backups: gb(r.backups), Images: gb(r.images),
      // Before the first look there is no total, and not a total of 0.
      Total: parts.every((k) => r[k] === null) ? null : gb(r.total) })) }
}
export const siteLimit = (x: any) => x?.limitBytes ? { diskUsed: x.usedBytes / 1e9, diskLimit: x.limitBytes / 1e9 } : {}

// Found is what the site has together with what should come.
export const limitText = ({ limit = 0, found = 0 }: { limit?: number; found?: number }) =>
  'This site has a disk limit of ' + limit / 1e9 + ' GB.' + (found ? ' With this it would have ' + Number((found / 1e9).toFixed(2)) + ' GB.' : '')

// The places to choose for a backup. This server is always the first.
export const backupPlaces = (list?: BackupList['destinations']) => [onlyHere, ...(list || []).map((d) => d.name)]
// What a backup to this place is asked for. Without a name it stays here.
export function placeChoice(list: BackupList['destinations'], name: string) {
  const id = (list || []).find((d) => d.name === name)?.id
  return id === undefined ? { mode: 'local' } : { mode: 'offsite', ...(id !== fileDestination && { destinationId: id }) }
}
