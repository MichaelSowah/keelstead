// What the server answers about the files of a site. The names come from the
// site and from strangers who upload something, so they are only text.
import { Failure, validID } from './api.ts'
import { validRefusal } from './files.ts'
import { limitText } from './storage.ts'

const count = (n: unknown): n is number => Number.isSafeInteger(n) && (n as number) >= 0
const text = (x: unknown): x is string => typeof x === 'string'
const when = (x: unknown): x is string => text(x) && !Number.isNaN(Date.parse(x))
// Characters that change the direction of a line could hide the end of a name.
const shown = (x: string) => x.replace(/[\u0000-\u001f\u007f-\u009f\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, '�')
const kinds = ['folder', 'image', 'text', 'archive', 'binary', 'special']

export interface Item {
  id: string; parent: string; name: string; kind: string; mode: string; owner?: string; size: number; items?: number; modified: string; version?: string; path?: string
}
export const validItem = (x: Item) => !!x && text(x.id) && !!x.id && text(x.parent) && text(x.name) && kinds.includes(x.kind) && /^[0-7]{4}$/.test(x.mode) &&
  count(x.size) && (x.items === undefined || count(x.items)) && when(x.modified) && [x.owner, x.version, x.path].every((v) => v === undefined || text(v))
const itemView = (x: Item) => ({ ...x, name: shown(x.name), ...(x.path !== undefined && { path: shown(x.path) }) })

const waiting: Record<string, string> = {
  staging: 'A staging copy is being made. Files can be changed when it is done.',
  folder: 'A writable folder is being deleted. Files can be changed when it is done.',
  retire: 'This site is being retired. Its files cannot be changed.',
  work: 'Keelstead is working with the files of this site. They can be changed when it is done.'
}
const busyText = (code: unknown) => text(code) && code ? waiting[code] || waiting.work! : ''
const next = (n: unknown) => n === null || count(n)

export function diskPlaces(x: any) {
  if (!Array.isArray(x?.places) || !x.places.every((p: any) => p && text(p.id) && p.id && ['uploads', 'kept', 'version', 'release', 'working'].includes(p.kind) && text(p.path) && typeof p.writable === 'boolean') ||
    ![x.maxFile, x.maxText, x.pieceSize, x.readSize].every((n) => count(n) && n > 0)) throw new Failure()
  return {
    places: x.places.map((p: any) => {
      const own = ['uploads', 'release'].includes(p.kind)
      // SFTP calls the working copy of a static site by the same path.
      if (p.kind === 'working') return { id: p.id as string, kind: p.kind as string, writable: p.writable as boolean, at: '/site', name: 'Working copy' }
      return { id: p.id as string, kind: p.kind as string, writable: p.writable as boolean, at: '/' + (own ? p.kind : shown(p.path)),
        name: p.kind === 'uploads' ? 'Uploads' : p.kind === 'release' ? 'Release' : shown(p.path) }
    }),
    busy: busyText(x.busy), image: !!x.image, editable: !!x.editable, uploadsOff: !!x.uploadsOff, upgrade: text(x.upgradeCommand) ? x.upgradeCommand : '',
    maxFile: x.maxFile as number, maxText: x.maxText as number, pieceSize: x.pieceSize as number, readSize: x.readSize as number
  }
}
// How the working copy of a static site compares with the version online. A copy
// without changes follows a new version by itself.
export function workingView(x: any) {
  if (!['none', 'same', 'behind', 'changed', 'outdated'].includes(x?.state) || !count(x.online) || x.revision !== undefined && !count(x.revision)) throw new Failure()
  const changed = ['changed', 'outdated'].includes(x.state), online = 'r' + x.online, entry = text(x.entry) ? shown(x.entry) : ''
  return {
    state: x.state as string, changed, entry,
    text: x.state === 'outdated' ? 'Unpublished changes, begun with r' + (x.revision || 0) + '. Since then ' + online + ' went online. Publishing replaces it.'
      : x.state === 'changed' ? 'Unpublished changes. Visitors still get ' + online + '.'
        : x.state === 'behind' ? online + ' is online. This copy takes its files within a minute.' : 'The same files as ' + online + '. Visitors see a change after you publish it.',
    problem: entry ? 'This cannot be published: ' + entry + '. Rename or remove it.' : ''
  }
}
export function diskPage(x: any) {
  if (!Array.isArray(x?.items) || !x.items.every(validItem) || !next(x.next) || !Array.isArray(x.path) || !x.path.every((p: any) => text(p?.id) && text(p.name))) throw new Failure()
  return { items: x.items.map(itemView), next: x.next as number | null, truncated: !!x.truncated, busy: busyText(x.busy), path: x.path.map((p: any) => ({ id: p.id as string, name: shown(p.name) })) }
}
export function diskTrash(x: any) {
  if (!Array.isArray(x?.items) || !next(x.next) || !x.items.every((f: any) => text(f?.id) && text(f.name) && kinds.includes(f.kind) && count(f.size) && text(f.oldPath) && when(f.deletedAt) && when(f.expiresAt))) throw new Failure()
  return {
    items: x.items.map((f: any) => ({ id: f.id as string, parent: '', name: shown(f.name), kind: f.kind as string, size: f.size as number, mode: '', trash: true, star: false, reason: text(f.reason) ? f.reason : '',
      at: shown(f.oldPath), folder: '', oldPath: shown(f.oldPath), modified: f.deletedAt as string, expiresAt: f.expiresAt.slice(0, 10) as string })),
    next: x.next as number | null, busy: busyText(x.busy)
  }
}
export function diskTasks(x: any) {
  if (!Array.isArray(x?.items) || !x.items.every((t: any) => validID(t?.id) && ['upload', 'copy', 'compress', 'extract'].includes(t.kind) && text(t.name) && text(t.folder) &&
    ['running', 'done', 'failed', 'cancelled'].includes(t.state) && [t.bytes, t.done, t.next].every(count))) throw new Failure()
  return x.items.map((t: any) => ({
    id: t.id as string, kind: t.kind as string, name: shown(t.name), state: t.state as string, bytes: t.bytes as number, done: t.done as number, next: t.next as number, folder: t.folder as string,
    // The line of a transfer.
    text: t.state === 'running' ? 'running' : t.state === 'cancelled' ? 'Cancelled'
      : t.state === 'failed' ? diskProblem({ code: t.refusal?.code, details: { refusal: validRefusal(t.refusal), command: t.refusal?.command } })
        : count(t.skipped) && t.skipped ? 'Done. Left out ' + t.skipped + (t.skipped === 1 ? ' link or special file.' : ' links or special files.') : 'Done'
  }))
}

export const diskMessages: Record<string, string> = {
  files_busy: waiting.work!,
  helper_missing: 'The part of Keelstead that reads files is not running on the server. Run keelstead doctor there.',
  not_found: 'This is not there any more.',
  folder_gone: 'This folder is not there any more.',
  name_taken: 'That name is already in use here.',
  read_only: 'This folder is read-only.',
  file_changed: 'This file changed since you opened it.',
  no_permission: 'The site has no right to this. Change its permissions first.',
  special_file: 'This is a link or a special file.',
  not_a_folder: 'This is not a folder.',
  inside_itself: 'A folder cannot go into itself.',
  not_text: 'This is not a text.',
  bad_archive: 'This ZIP cannot be extracted.',
  too_large: 'This is too large.',
  too_many: 'Choose up to 500 items for this.',
  disk_full: 'The server does not have enough free disk space for this.',
  site_limit: 'This site has reached its disk limit.',
  task_limit: 'Other copies or uploads still run. Try again when one has ended.',
  piece_order: 'The upload was interrupted. Try again.',
  wrong_size: 'The upload was interrupted. Try again.',
  stopped: 'This was interrupted. Try again.',
  invalid: 'The server did not accept this. Check the name.'
}
const archive: Record<string, string> = {
  path: 'has a path that leaves its folder', link: 'has a link', size: 'has a file with a wrong size', format: 'is damaged or not a ZIP', password: 'has a password'
}
const size = (n: number) => n >= 1e9 ? Math.round(n / 1e8) / 10 + ' GB' : Math.round(n / 1e5) / 10 + ' MB'
export function diskProblem(e: any): string {
  const code = e?.code || '', { refusal: r = {}, command } = e?.details || {}
  if (code === 'files_busy') return busyText(r.reason || 'work')
  if (code === 'upgrade_required') return command ? 'Run ' + command + ' on the server first.' : 'Upgrade the server’s inventory first.'
  if (code === 'helper_missing' && command) return 'The part of Keelstead that reads files is not running. Run ' + command + ' on the server.'
  if (code === 'bad_archive' && Object.hasOwn(archive, r.reason)) return 'This ZIP ' + archive[r.reason] + (r.entry ? ': ' + r.entry : '') + '. Nothing was extracted.'
  if (code === 'too_large' && r.limit) return r.reason === 'files' ? 'This has more than ' + r.limit.toLocaleString('en') + ' files.'
    : r.reason === 'levels' ? 'This has more than ' + r.limit + ' folders inside each other.' : 'This is larger than ' + size(r.limit) + '.'
  if (code === 'disk_full' && r.found) return 'This needs ' + size(r.found) + ' and only ' + size(r.limit || 0) + ' is free on the server.'
  if (code === 'site_limit' && r.limit) return limitText(r)
  if (Object.hasOwn(diskMessages, code)) return diskMessages[code]!
  return e instanceof Failure ? e.message : new Failure().message
}
// Where a request goes, or '' if there is none.
const verbs = ['working', 'edit', 'reset', 'places', 'list', 'open', 'read', 'trash-list', 'tasks', 'directories', 'targets', 'look', 'trash-open', 'create', 'rename', 'mode', 'move', 'trash', 'restore', 'delete', 'empty', 'copy', 'compress', 'extract', 'upload', 'finish', 'cancel', 'clear']
export function diskPath(verb: string, id: string, piece?: { task: string; number: number }) {
  if (!validID(id)) return ''
  if (verb === 'piece') return piece && validID(piece.task) && count(piece.number) ? 'environments/' + id + '/disk/pieces/' + piece.task + '/' + piece.number : ''
  return verbs.includes(verb) ? 'environments/' + id + '/disk/' + verb : ''
}
