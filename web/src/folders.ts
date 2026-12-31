// The folder a release is served from or starts in. The grammar follows
// internal/site/folder.go. The server decides; this only explains.
export interface ServedFiles { files: number; bytes: number }
export interface SiteFolder { ready: boolean; active: string; base: string; files: ServedFiles | null }

const grammar = /^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}(\/[A-Za-z0-9_][A-Za-z0-9._-]{0,63}){0,7}$/
const only = (x: unknown, keys: string[]) => typeof x === 'object' && x !== null && !Array.isArray(x) &&
  Object.keys(x).length === keys.length && keys.every(key => Object.hasOwn(x, key))
const count = (n: unknown) => Number.isSafeInteger(n) && (n as number) >= 0

// An empty name is the default: set by the image, or the whole bundle.
export const validFolder = (x: unknown): boolean =>
  typeof x === 'string' && (x === '' || x === '.' || x.length <= 200 && grammar.test(x))
export const validServed = (x: unknown): boolean =>
  x === null || only(x, ['files', 'bytes']) && count((x as ServedFiles).files) && count((x as ServedFiles).bytes)
export const validSiteFolder = (x: SiteFolder) => only(x, ['ready', 'active', 'base', 'files']) &&
  typeof x.ready === 'boolean' && validFolder(x.active) && validServed(x.files) &&
  typeof x.base === 'string' && (x.base === '' || x.base.length <= 4096 && /^\/[\w./-]*$/.test(x.base))

// Explain a refused name. Never correct it: the operator sees what is saved.
export function folderProblem(value: string) {
  if (validFolder(value)) return ''
  if (value.startsWith('/')) return 'Leave out the leading slash.'
  if (/\s/.test(value)) return 'Remove the spaces.'
  if (value.endsWith('/')) return 'Leave out the slash at the end.'
  if (value.split('/').includes('..')) return 'Choose a folder inside the release.'
  return 'Use a folder inside the release, such as public or dist/en. Up to 8 levels of letters, digits, dots, dashes and underscores.'
}
const direct = (type: string) => type === 'static' || type === 'proxy'
export const folderName = (folder: string, type: string) =>
  folder === '.' ? '. (release folder)' : folder || (direct(type) ? 'Whole bundle' : 'Set by the image')
// A proxy without uploaded files has no folder at all.
export const releaseFolder = (folder: string, files: ServedFiles | null | undefined, type: string) =>
  type === 'proxy' && !files ? 'No files' : folderName(folder, type)
export function folderPath(base: string, folder: string) {
  const top = base.replace(/\/+$/, '')
  if (folder === '' || folder === '.') return base || folder
  return base ? top + '/' + folder : folder
}
export function folderPlace(type: string, base: string, folder: string) {
  const verb = ['php', 'static', 'proxy'].includes(type) ? 'Serves files from ' : 'Starts in '
  if (direct(type)) return verb + (folder && folder !== '.' ? folder + ', inside the uploaded bundle' : 'the whole bundle')
  if (!folder) return verb + (type !== 'php' && base ? base : 'the folder set by the image')
  if (base) return verb + folderPath(base, folder)
  return verb + (folder === '.' ? 'the image’s working directory' : folder + ', inside the image’s working directory')
}
export function filesText({ files, bytes }: ServedFiles) {
  if (!files) return 'File list unavailable'
  const units = ['B', 'KiB', 'MiB', 'GiB']
  let size = bytes, unit = 0
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++ }
  return files + (files === 1 ? ' file · ' : ' files · ') + Number(size.toFixed(1)) + ' ' + units[unit]
}

export const upgradeCommand = 'keelstead inventory upgrade --to=28'
const filesCommand = 'keelstead site deploy DOMAIN --upstream=URL --files=DIR --private --expected-revision=N'

interface FolderSite {
  type: string
  revision: number
  staging: boolean
  private: boolean
  stopped: boolean
  copy: boolean
  candidate: { folder: string } | null
  folder: SiteFolder | null
  loading?: boolean
}
// What Domain settings may do now, and otherwise why not and where to go.
export function folderControl(site: FolderSite) {
  const f = site.folder
  const locked = (note: string, next: '' | 'staging' | 'copy' = '', command = '') =>
    ({ editable: false, value: f?.active ?? '', note, next, command })
  if (!f) return locked(site.loading ? 'Reading the current folder…' : 'Could not read the folder. Refresh to try again.')
  if (site.private) return locked('This private recovery keeps its restored folder.')
  if (!f.ready) return locked('Upgrade the saved data on the server to choose a folder.', '', upgradeCommand)
  if (!site.revision) return locked(site.staging ? 'Deploy this staging copy before choosing another folder.'
    : 'Choose the folder with the first deployment.')
  if (site.type === 'proxy' && !f.files) return locked('Upload files on the server first. The proxy then sends them before asking the application.', '', filesCommand)
  if (!site.staging) return site.copy ? locked('Production changes when you promote a tested release.', 'staging')
    : locked('Folders are changed on a staging copy, then promoted.', 'copy')
  if (site.stopped) return locked('Start this staging copy before choosing another folder.')
  if (site.candidate) return locked('Test the private candidate, or discard it in Deployments, before choosing another folder.')
  return { editable: true, value: f.active, note: '', next: '' as const, command: '' }
}

interface FolderPlan {
  revision?: number
  currentFolder?: string
  folder?: string
  targetFolder?: string
  currentServed?: ServedFiles
  served?: ServedFiles
  targetServed?: ServedFiles
  reload?: boolean
  startChange?: unknown
  targetCode?: { startCommand?: string; publicFolder?: string }
}
// The folder part of a deployment, promotion or rollback review.
export function folderReview(p: FolderPlan, type: string, action: string, staging: boolean) {
  const facts: [string, string][] = []
  const warnings: { title: string; text: string }[] = []
  const change = (label: string, from: string, to: string) => facts.push([label, from === to ? to : from + ' → ' + to])
  const folder = action === 'rollback' ? p.targetFolder : p.folder
  const served = action === 'rollback' ? p.targetServed : p.served
  if (p.currentFolder === undefined || folder === undefined) return { facts, warnings }
  // An image that starts a command has no folder to name. The command starts in
  // the project.
  const name = (at: string, files?: ServedFiles) =>
    releaseFolder(at || (['node', 'python', 'go'].includes(type) && (p.startChange || p.targetCode?.startCommand) ? '.' : ''), files, type)
  const next = name(folder, served)
  // Before the first version there is nothing to compare with.
  // The review names the public folder of a static site by itself.
  if (type !== 'static' || !p.targetCode?.publicFolder) change('Folder', p.revision === 0 ? next : name(p.currentFolder, p.currentServed), next)
  if (served || p.currentServed)
    change('Files served first', p.currentServed ? filesText(p.currentServed) : 'None', served ? filesText(served) : 'None')
  if (action.endsWith('discard')) return { facts, warnings }
  const amount = (s: ServedFiles) => s.files ? filesText(s) : 'files'
  if (served) warnings.push({
    title: (served.files ? filesText(served) : 'These files') + ' skip the application’s sign-in',
    text: 'Anyone who can reach this site can download them without signing in. ' +
      (served.files ? '' : 'Keelstead could not count them. ') + 'Keep private files out of this folder.'
  })
  else if (p.currentServed) warnings.push({
    title: 'This removes ' + amount(p.currentServed) + ' from ' + (staging ? 'staging' : 'production'),
    text: 'Keelstead stops serving them. The application answers those addresses instead and may return 404. The reviewed release has no files of its own.'
  })
  if (type === 'php' && folder === '.') warnings.push({
    title: 'This serves the whole project folder',
    text: 'Visitors may be able to download project files such as composer.json. Use the public folder if your application has one.'
  })
  if (p.reload) warnings.push({
    title: 'First folder for this site',
    text: 'Activation reloads Caddy once. Open connections on this server may drop briefly.'
  })
  return { facts, warnings }
}

// The same code can refuse a review or end a job.
export const folderRefusals: Record<string, string> = {
  folder_upgrade: 'Upgrade the saved data on the server to choose a folder: ' + upgradeCommand,
  folder_staging: 'Production already has a release. Change the folder on the staging copy, then promote it.',
  folder_same: 'The active release already uses this folder.',
  folder_files: 'This proxy has no uploaded files. Upload them with the CLI before choosing a folder.',
  folder_missing: 'This release has no folder with that name.',
  folder_index: 'This folder needs an index.html file.',
  folder_health: 'A file at the health path would hide the application’s own answer. Rename or remove it.',
  folder_link: 'That folder is a link. Choose the real folder.',
  folder_unreadable: 'The application cannot open that folder. Fix its permissions in the image.',
  folder_unsupported: 'This image does not support choosing a folder. It needs a working directory such as /app and, for PHP, the standard FrankenPHP configuration.',
  folder_setting: 'Remove SERVER_ROOT, SERVER_NAME, FRANKENPHP_CONFIG and Caddy settings from the environment first. The image sets them.'
}
