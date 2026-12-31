// Files of a project: a ZIP on its way, its check and what the check says. The
// server decides. Every name here comes from somebody's project and is only text.
import { Failure, validID } from './api.ts'

const count = (n: unknown): n is number => Number.isSafeInteger(n) && (n as number) >= 0
const when = (s: unknown): s is string => typeof s === 'string' && !Number.isNaN(Date.parse(s))
// Control characters could hide a part of a name.
const shown = (s: string, max = 1024) => s.replace(/[\u0000-\u001f\u007f-\u009f\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, '�').slice(0, max)
export const asText = (s: unknown, max?: number) => typeof s === 'string' ? shown(s, max) : ''

// What an administrator runs as root: a command of Keelstead, or the start of
// one of its services.
export const rootCommand = (x: unknown): x is string =>
  typeof x === 'string' && /^(keelstead [a-z0-9 =-]{1,80}|systemctl enable --now keelstead-[a-z.-]{1,40})$/.test(x)

export interface Upload { id: string; name: string; size: number; sent: number; state: 'sending' | 'done'; pieceSize: number; next: number; expiresAt: string }
export const validUpload = (u: Upload, size: number) => !!u && validID(u.id) && u.size === size && count(u.sent) && u.sent <= size &&
  ['sending', 'done'].includes(u.state) && count(u.pieceSize) && u.pieceSize > 0 && count(u.next)

export interface FileRefusal {
  code: string; reason?: string; entry?: string; limit?: number; found?: number; until?: string; command?: string
  host?: string; package?: string; version?: string; extension?: string; needs?: string; available?: string[]; output?: string
  packages?: { name: string; platform: string; alternative?: string }[]
  // A finished program, and what it was built for.
  program?: string; platform?: string
}
// How the server names a system that a package was compiled for. The numbers are
// those of the interface for such packages.
const systems: Record<string, string> = { macos: 'macOS', windows: 'Windows', alpine: 'Alpine Linux', amd64: 'Intel/AMD', arm64: 'ARM64', 'node-137': 'Node.js 24', 'node-147': 'Node.js 26' }
const systemName = (s: unknown) => typeof s !== 'string' || !/^[a-z0-9.-]{1,32}$/.test(s) ? '' : Object.hasOwn(systems, s) ? systems[s] : s.startsWith('node-') ? 'another Node.js version' : s.startsWith('python-') ? 'Python ' + s.slice(7) : s
// What somebody runs in the project, not on the server. It only stands on the
// page, to be copied.
const projectCommand = (x: unknown): x is string => typeof x === 'string' && x.length <= 1024 && shown(x) === x && /^(CGO_ENABLED=0 GOOS=linux GOARCH=(amd64|arm64) go build |uv lock$|poetry export |pipenv requirements )/.test(x)
// A refusal as the screen names its parts. Undefined if it says nothing more
// than its code.
export function validRefusal(data: any): FileRefusal | undefined {
  if (!data || typeof data !== 'object') return
  const out: Record<string, unknown> = {}
  for (const key of ['reason', 'entry', 'host', 'package', 'version', 'extension', 'needs', 'program'])
    if (typeof data[key] === 'string' && data[key]) out[key] = shown(data[key])
  for (const key of ['limit', 'found']) if (count(data[key])) out[key] = data[key]
  if (systemName(data.platform)) out.platform = systemName(data.platform)
  if (when(data.until)) out.until = data.until
  if (Array.isArray(data.available)) out.available = data.available.filter((v: unknown) => typeof v === 'string').map((v: string) => shown(v, 16)).slice(0, 20)
  if (typeof data.output === 'string' && data.output) out.output = data.output.slice(-65536)
  if (Array.isArray(data.packages)) out.packages = data.packages.filter((p: any) => typeof p?.name === 'string').slice(0, 100)
    .map((p: any) => ({ name: shown(p.name, 255), platform: (Array.isArray(p.systems) ? p.systems : []).map(systemName).filter(Boolean).join(', '), ...(typeof p.alternative === 'string' && p.alternative && { alternative: shown(p.alternative, 255) }) }))
  if (!Object.keys(out).length) return
  if (rootCommand(data.command) || projectCommand(data.command)) out.command = data.command
  return { code: asText(data.code, 64), ...out }
}

export interface Commit { id: string; shortId: string; message: string; author: string; at: string; url: string; online: boolean }
export const validCommit = (c: Commit) => !!c && /^[0-9a-f]{40}([0-9a-f]{24})?$/.test(c.id) && !!c.shortId && c.id.startsWith(c.shortId) &&
  [c.message, c.author, c.at, c.url].every(s => typeof s === 'string') && typeof c.online === 'boolean'
export const commitView = (c: Commit) => ({ ...c, message: shown(c.message.split('\n')[0]), author: shown(c.author, 256) })

// What a version from files runs: a ZIP or a commit, and its version of PHP or
// of its language. A PHP site has no start command.
export interface Code { files: string; origin: 'zip' | 'github' | 'ci' | 'edited'; revision?: string; name?: string; phpVersion?: string; nodeVersion?: string; pythonVersion?: string; startCommand?: string; publicFolder?: string }
export const validCode = (c: Code) => !!c && typeof c.files === 'string' && ['zip', 'github', 'ci', 'edited'].includes(c.origin) &&
  [c.revision, c.name, c.phpVersion, c.nodeVersion, c.pythonVersion, c.startCommand, c.publicFolder].every(s => s === undefined || typeof s === 'string')
// The files of a static site that somebody changed on the server.
const editedFiles = 'Edited files'
// As the history names it. A version from CI is sent again by CI, and one that
// was edited here cannot be sent again.
export const codeView = (c?: Code) => !c ? {} : { version: asText(c.phpVersion || c.nodeVersion || c.pythonVersion, 16), ...(c.startCommand && { startCommand: asText(c.startCommand) }),
  // What a static site publishes, and the folder that it came from.
  ...(c.publicFolder && { staticConfig: { digest: c.files, root: asText(c.publicFolder) } }),
  ...(c.origin === 'edited' && { edited: editedFiles }),
  ...(c.origin === 'zip' && { file: asText(c.name) || 'ZIP archive' }),
  ...(c.origin === 'github' && c.revision && { commit: { id: c.revision, shortId: asText(c.revision, 7) }, repository: asText(c.name) }) }
export const programOf = (x: { phpVersion?: string; nodeVersion?: string; pythonVersion?: string; goVersion?: string }) =>
  x.phpVersion ? 'PHP ' + asText(x.phpVersion, 16) : x.nodeVersion ? 'Node.js ' + asText(x.nodeVersion, 16) :
    x.pythonVersion ? 'Python ' + asText(x.pythonVersion, 16) : x.goVersion ? 'Go ' + asText(x.goVersion, 32) : ''
export const codeLabel = (c: Code) => [c.origin === 'edited' ? editedFiles : asText(c.name), asText(c.revision, 7), programOf(c)].filter(Boolean).join(' · ')

// The start command of a new version, if it is another one.
export function startRow(p: any, own = p?.type === 'docker'): [string, string][] {
  const { current = p?.currentCode?.startCommand, next = p?.targetCode?.startCommand } = p?.startChange || {}
  // Only a Docker site can go back to the command of its image.
  const image = own && p?.startChange ? 'Set by the image' : ''
  if (typeof next !== 'string' || !next && !image || current === next) return []
  return [['Start command', [asText(current) || image, asText(next) || image].filter(Boolean).join(' → ')]]
}
// Where a reverse proxy sends its visitors now and afterwards.
export function proxyRows(p: any): [string, string][] {
  const { current, next } = p?.proxy || {}
  if (!next) return []
  const row = (label: string, key: string, show = asText): [string, string] => [label, [...new Set([current ? show(current[key]) : '', show(next[key])])].filter(Boolean).join(' → ')]
  return [row('Upstream URL', 'upstream'), row('Pinned address', 'address'), row('Preserve original Host', 'keepHost', (v: any) => v ? 'On' : 'Off')]
}

// How a static site answers now and afterwards, and the versions whose files go.
const staticNames: [string, (v: any) => string][] = [['Index file', v => asText(v.indexFile)], ['SPA fallback', v => v.spa ? 'On' : 'Off'], ['Page for missing addresses', v => asText(v.notFound) || 'None']]
export function staticRows(p: any): [string, string][] {
  // Edited files have no folder around them.
  const folderOf = (c: any) => c?.origin === 'edited' ? '' : c?.publicFolder
  const from = folderOf(p?.currentCode), to = folderOf(p?.targetCode), now = p?.currentStatic, next = p?.static
  const change = (a: string, b: string) => a && a !== b ? a + ' → ' + b : b
  const gone = removedVersions(p)
  return [
    ...(typeof to === 'string' && to ? [['Public folder', change(asText(from), asText(to))]] : []),
    ...(next ? staticNames.map(([name, of]) => [name, change(now ? of(now) : '', of(next))]) : []),
    ...(gone.length ? [['Files that will be removed', gone.map(r => 'r' + r.rev).join(', ') + '. You can no longer roll back to them.']] : [])
  ] as [string, string][]
}
export const removedVersions = (p: any): { rev: number; title: string }[] => (Array.isArray(p?.removesFiles) ? p.removesFiles : [])
  .filter((r: any) => Number.isSafeInteger(r?.revision)).map((r: any) => ({ rev: r.revision, title: asText(r.label, 128) || 'Release r' + r.revision }))

// What a review replaces: the files with their command, or an image. Versions
// from files have the same image, so its digest cannot tell them apart.
export const codeRows = (p: any, image: string): any[] => [...(validCode(p.targetCode)
  ? [['Current files', validCode(p.currentCode) && codeLabel(p.currentCode)], ['New files', codeLabel(p.targetCode)]]
  : p.release ? [[image, p.release]] : []), ...startRow(p), ...staticRows(p)]

export interface Folder { path: string; kind: 'kept' | 'version'; leaveOut?: string[] }
export interface Line { text: string; limit: number }
// A finished program among the files. Without a version it was not made with Go.
export interface Program { path: string; version: string; arch: string; mainPackage: string; unsupported?: string }
const validProgram = (p: Program) => !!p && [p.path, p.version, p.arch, p.mainPackage].every(s => typeof s === 'string') && !!p.path && maybeText(p.unsupported)
// The path goes back in the start command, so it stays as it is.
const programRow = (p: Program) => ({ path: p.path, version: asText(p.version, 32), arch: asText(p.arch, 16), mainPackage: asText(p.mainPackage), unsupported: asText(p.unsupported, 16) })
// A finished site among the files. Its name goes back to the server as it is.
export interface PublicFolder { path: string; htmlFiles: string[]; spa: boolean; digest: string }
const validPublic = (f: PublicFolder) => !!f && typeof f.path === 'string' && !!f.path && shown(f.path) === f.path && texts(f.htmlFiles) && typeof f.spa === 'boolean' && /^[0-9a-f]{64}$/.test(f.digest)
export interface FileCheck {
  id: string; environmentId?: string; source: 'git' | 'files' | 'online' | 'working' | 'wordpress'; state: 'running' | 'ready' | 'failed' | 'stopped'
  steps: { id: string; state: string }[]; expiresAt: string; phpVersion: string; nodeVersion?: string; pythonVersion?: string
  // The command whose file was looked for.
  startCommand?: string; repository?: string; branch?: string; projectFolder?: string
  commit?: Commit; fileName?: string; files: number; bytes: number; packages?: { state: 'sent' | 'installed' | 'none'; count: number; list?: string; changed?: number }
  migrations: string[]; notices: { code: string; items: string[]; total: number }[]; writableFolders: Folder[]
  detected?: { preset: string; rootFolder: string; writableFolders: Folder[]; fileCommands: Line[]; migration: Line | null; healthPath: string; startCommand?: string; framework?: string; pythonPath?: string }
  programs?: Program[]
  // Folders with an index.php, down to so many levels. Only for a new site.
  startFolders?: { folders: string[]; levels: number }
  // All folders but vendor, in the same way.
  projectFolders?: { folders: string[]; levels: number }
  // The folders of the version, for choosing its root folder.
  directories?: string[]
  publicFolders?: PublicFolder[]
  refusal?: { code: string }; changed?: string
  // What CI says about its ZIP. Nobody can prove it.
  reportedCommit?: string; startedAt?: string
  // Which variables the project's wp-config.php reads. Never a value.
  wpConfig?: { reads: string[]; hasPassword: boolean }
  // Changes of the WordPress that is online. Direct ones make no version.
  wordPress?: { changes: { kind: string; action: string; title?: string; from?: string; version?: string }[]; mode?: string; direct?: boolean }
}
const texts = (x: unknown): x is string[] => Array.isArray(x) && x.every(s => typeof s === 'string')
export const validFolderRow = (f: Folder) => !!f && typeof f.path === 'string' && ['kept', 'version'].includes(f.kind) && (f.leaveOut === undefined || texts(f.leaveOut))
const phpVersion = /^8\.\d{1,2}$/, nodeVersion = /^[1-9]\d$/, pythonVersion = /^3\.\d{2}$/
// One version of one language, or none for finished files and programs.
const oneVersion = (x: FileCheck) => x.nodeVersion !== undefined ? nodeVersion.test(x.nodeVersion) && !x.phpVersion && x.pythonVersion === undefined
  : x.pythonVersion !== undefined ? pythonVersion.test(x.pythonVersion) && !x.phpVersion
    : x.phpVersion === '' ? x.state !== 'ready' || !!x.publicFolders || !!x.programs : phpVersion.test(x.phpVersion)
const maybeText = (s: unknown) => s === undefined || typeof s === 'string'
const validLine = (c: Line) => !!c && typeof c.text === 'string' && Number.isSafeInteger(c.limit)
export const validCheck = (x: FileCheck) => !!x && validID(x.id) && ['git', 'files', 'online', 'working', 'wordpress'].includes(x.source) &&
  ['running', 'ready', 'failed', 'stopped'].includes(x.state) && Array.isArray(x.steps) && x.steps.every(s => typeof s?.state === 'string') &&
  oneVersion(x) && maybeText(x.startCommand) && count(x.files) && count(x.bytes) && texts(x.migrations) && Array.isArray(x.notices) &&
  x.notices.every(n => typeof n?.code === 'string' && texts(n.items) && count(n.total)) &&
  Array.isArray(x.writableFolders) && x.writableFolders.every(validFolderRow) && (x.commit === undefined || validCommit(x.commit)) &&
  (x.packages === undefined || ['sent', 'installed', 'none'].includes(x.packages?.state) && count(x.packages.count) && maybeText(x.packages.list) && (x.packages.changed === undefined || count(x.packages.changed))) &&
  (x.wpConfig === undefined || texts(x.wpConfig?.reads) && typeof x.wpConfig.hasPassword === 'boolean') &&
  (x.wordPress === undefined || Array.isArray(x.wordPress?.changes) && maybeText(x.wordPress.mode) && ['undefined', 'boolean'].includes(typeof x.wordPress.direct)) &&
  (x.programs === undefined || Array.isArray(x.programs) && x.programs.every(validProgram)) &&
  (x.publicFolders === undefined || Array.isArray(x.publicFolders) && x.publicFolders.every(validPublic)) &&
  (x.detected === undefined || !!x.detected && typeof x.detected.rootFolder === 'string' && typeof x.detected.healthPath === 'string' &&
    Array.isArray(x.detected.writableFolders) && x.detected.writableFolders.every(validFolderRow) &&
    [x.detected.startCommand, x.detected.framework, x.detected.pythonPath].every(maybeText) && (!x.detected.migration || validLine(x.detected.migration)) && Array.isArray(x.detected.fileCommands) && x.detected.fileCommands.every(validLine))

// The step that goes on now. All three are over with 3.
export function checkStep(x: FileCheck) {
  const at = x.steps.findIndex(s => !['done', 'skipped'].includes(s.state))
  return at < 0 ? 3 : at
}
export const folderRow = (f: Folder) => ({ path: shown(f.path), kind: f.kind, leaveOut: (f.leaveOut || []).map(s => shown(s)), bytes: 0, used: true })
// The words of the screens for a refusal. Its names for the parts are older.
export function checkError(r: { code: string; command?: string } | undefined, about: { repository?: string; branch?: string } = {}) {
  const { code: _, found, until, needs, version, ...rest }: Partial<FileRefusal> = validRefusal(r) || {}
  // The number of all packages, of which the server names the first ones.
  const listed = rest.packages && { total: found }
  return {
    code: asText(r?.code, 64) || 'unavailable', ...rest, ...((rootCommand(r?.command) || projectCommand(r?.command)) && { command: r!.command }),
    ...(listed || { measured: found }), retryAt: until, version: needs, packageVersion: version,
    owner: (about.repository || '').split('/')[0], branch: about.branch || ''
  }
}
// Only a warning depends on it, so a wrong one is the same as none.
// The server checks a writable folder again before it creates the site.
const startFolders = (s: FileCheck['startFolders']) => s && texts(s.folders) && count(s.levels) ? s : null
const presets: Record<string, string> = { laravel: 'Laravel', wordpress: 'WordPress' }
const frameworks: Record<string, string> = { django: 'Django', fastapi: 'FastAPI', flask: 'Flask' }
export function checkResult(x: FileCheck) {
  const d = x.detected, node = x.nodeVersion, python = x.pythonVersion, own = node || python || x.programs
  const lines = d?.fileCommands.map(({ text, limit }) => ({ text, limit }))
  return {
    id: x.id, count: x.files, bytes: x.bytes, version: node || python || x.phpVersion, ...(own && { startCommand: asText(x.startCommand) }), ...(node && { npmStart: asText(d?.startCommand) }),
    ...(python && { framework: frameworks[d?.framework!] || '', packageList: asText(x.packages?.list, 64), ...(x.packages?.changed !== undefined && { changedPackages: x.packages.changed }) }),
    ...(x.programs && { programs: x.programs.map(programRow) }), commit: x.commit ? commitView(x.commit) : null, file: x.source === 'working' ? editedFiles : asText(x.fileName, 255),
    vendor: x.packages?.state === 'sent', packages: x.packages?.state === 'installed' ? x.packages.count : null,
    migrations: x.migrations.map(s => shown(s)), starts: startFolders(x.startFolders), folders: startFolders(x.projectFolders), ...(texts(x.directories) && { directories: x.directories }), ...(x.publicFolders && { publicFolders: x.publicFolders }),
    ...(x.wordPress && { wordPress: { mode: asText(x.wordPress.mode, 16), direct: x.wordPress.direct === true } }),
    ...(x.wpConfig && { wpConfig: { reads: x.wpConfig.reads, hasPassword: x.wpConfig.hasPassword } }),
    notices: Object.fromEntries(x.notices.map(n => [n.code, n.items.length ? n.items.map(s => shown(s)) : true])) as Record<string, any>,
    totals: Object.fromEntries(x.notices.map(n => [n.code, n.total])),
    suggestions: d && {
      ...(node ? { version: node, startCommand: asText(d.startCommand) }
        : python ? { version: python, startCommand: asText(d.startCommand), fileCommands: lines, migration: asText(d.migration?.text), pythonPath: asText(d.pythonPath) }
          : x.programs ? { startCommand: asText(d.startCommand) } : { preset: Object.hasOwn(presets, d.preset) ? presets[d.preset] : 'Generic PHP', fileCommands: lines }),
      root: d.rootFolder, health: d.healthPath, folders: d.writableFolders.map(folderRow)
    }
  }
}

// A saved token of GitHub or for Composer packages. The token itself never
// leaves the server.
interface Access { id: string; kind: string; name: string; token: boolean; username?: string; savedAt: string; checkedAt?: string; sites: string[] }
const validAccess = (a: Access) => !!a && validID(a.id) && ['github', 'composer'].includes(a.kind) && typeof a.name === 'string' && !!a.name && typeof a.token === 'boolean' &&
  when(a.savedAt) && (a.checkedAt === undefined || when(a.checkedAt)) && texts(a.sites)
export function accessRows(x: { items?: Access[]; upgrade?: string }) {
  if (!Array.isArray(x?.items) || !x.items.every(validAccess)) throw new Failure()
  const rows = (kind: string) => x.items!.filter(a => a.kind === kind).map(a => ({
    id: a.id, [kind === 'github' ? 'owner' : 'host']: shown(a.name, 255), username: asText(a.username, 255), onlyHost: kind === 'composer' && !a.token,
    createdAt: a.savedAt, lastCheck: a.checkedAt || '', sites: a.sites.map(s => shown(s, 255))
  }))
  return { github: rows('github'), composer: rows('composer'), command: rootCommand(x.upgrade) ? x.upgrade : '' }
}

// The versions of each language that Keelstead brings, and which sites run on them.
export const phpImages = (list: any) => ownImages(list, 'phpVersion', phpVersion)
export const nodeImages = (list: any) => ownImages(list, 'nodeVersion', nodeVersion)
export const pythonImages = (list: any) => ownImages(list, 'pythonVersion', pythonVersion)
function ownImages(list: any, key: 'phpVersion' | 'nodeVersion' | 'pythonVersion', form: RegExp) {
  if (list === undefined || list === null) return []
  if (!Array.isArray(list) || !list.every((v) => form.test(v?.[key]) && typeof v.state === 'string' && Array.isArray(v.sites) && v.sites.every((x: any) => validID(x?.id) && typeof x.domain === 'string'))) throw new Failure()
  return list.map((v) => ({
    version: v[key] as string, imageDate: asText(v.imageDate, 32), supportUntil: when(v.supportUntil) ? v.supportUntil : '',
    state: ['available', 'installing', 'installed'].includes(v.state) ? v.state as string : 'Unknown',
    sites: v.sites.map((x: any) => shown(x.domain, 253)) as string[], ids: v.sites.map((x: any) => x.id) as string[],
    error: v.reason ? 'The download did not work. Try again.' : ''
  }))
}

// The source of a site, its folders and the commits of its branch.
export function siteFiles(x: any) {
  if (!x || !texts(x.phpVersions) || typeof x.phpVersion !== 'string' || [x.nodeVersions, x.pythonVersions, x.packageGroups].some(v => v !== undefined && !texts(v)) || !maybeText(x.nodeVersion) || !maybeText(x.pythonVersion) ||
    x.programs !== undefined && !(Array.isArray(x.programs) && x.programs.every(validProgram)) || !maybeText(x.startCommand) ||
    !Array.isArray(x.checks)) throw new Failure()
  const { from, to } = x.newerImage || {}
  const { repository, branch, projectFolder } = x.source || {}
  return {
    // Empty for a site that takes files.
    reason: asText(x.reason, 64), upgrade: rootCommand(x.upgrade) ? x.upgrade : '', versions: (x.nodeVersions || x.pythonVersions || x.phpVersions) as string[], version: (x.nodeVersion || x.pythonVersion || x.phpVersion) as string,
    ...(x.programs && { programs: (x.programs as Program[]).map(programRow) }), groups: ((x.packageGroups || []) as string[]).map(v => shown(v, 255)),
    // Why the check of what CI sent failed, the newest first. CI hears only one word.
    pushed: (x.checks as FileCheck[]).filter(v => !!v && v.state === 'failed' && typeof v.reportedCommit === 'string' && !!v.refusal)
      .sort((a, b) => String(b.startedAt).localeCompare(String(a.startedAt))).map(v => ({ commit: v.reportedCommit!, ...checkError(v.refusal) })),
    newerImage: from && to ? { from: shown(from, 32), to: shown(to, 32) } : null,
    source: { source: repository ? 'git' : 'files', repository: asText(repository, 255), branch: asText(branch, 255), projectFolder: asText(projectFolder), ...(x.startCommand && { startCommand: asText(x.startCommand) }) }
  }
}
const size = (n: unknown) => n === null || count(n)
export function folderList(x: any) {
  if (!Array.isArray(x?.folders) || !x.folders.every((f: any) => validFolderRow(f) && size(f.bytes)) || !Array.isArray(x.unused) || !x.unused.every((f: any) => typeof f?.path === 'string' && size(f.bytes))) throw new Failure()
  return {
    root: asText(x.root),
    rows: x.folders.map((f: any) => ({ ...folderRow(f), bytes: f.bytes as number | null, used: !!f.used, public: !!f.public })),
    unused: x.unused.map((f: any) => ({ path: shown(f.path), bytes: f.bytes as number | null, used: !!f.used }))
  }
}
export function commitList(x: any) {
  if (typeof x?.repository !== 'string' || !Array.isArray(x.items) || !x.items.every(validCommit) || !when(x.checkedAt)) throw new Failure()
  return { commits: (x.items as Commit[]).map(commitView), checked: x.checkedAt as string }
}

// Why a request about files did not work, for the same component.
const fields: Record<string, string> = {
  repository: 'Enter owner/name or a GitHub repository address.', branch: 'Check the name of the branch.', projectFolder: 'Choose a folder inside the project.',
  phpVersion: 'Choose another PHP version.', nodeVersion: 'Choose another Node.js version.', pythonVersion: 'Choose another Python version.', packageGroups: 'Check the package groups. Write their names with commas between them.', startCommand: 'Check the start command. It is one program with its arguments.', writableFolders: 'Check the writable folders. Each must be a folder inside the project.'
}
export function askedError(e: unknown, about = {}) {
  if (!(e instanceof Failure)) return { code: 'connection', message: new Failure().message }
  const { refusal, command } = e.details
  const message = e.field && Object.hasOwn(fields, e.field) ? fields[e.field] : [0, 401, 403, 421, 502, 503].includes(e.status) ? e.message : undefined
  return { ...checkError({ ...refusal, command, code: e.code || 'connection' }, about), ...(message && { message }) }
}

export type FilesRequest = (action: string, id: string, signal: AbortSignal, body: object | Blob, piece?: number) => Promise<any>
export interface Sending { id: string; sent: number; size: number }
// Sends a ZIP one piece at a time and goes on where the server stopped. Every
// answer says how much has arrived, so a lost answer does not matter.
export async function sendZip(ask: FilesRequest, read: (id: string, signal: AbortSignal) => Promise<Upload>, file: File, u: Sending, signal: AbortSignal,
  wait: (ms: number, signal: AbortSignal) => Promise<unknown>) {
  const take = (up: Upload) => {
    if (!validUpload(up, file.size) || u.id && up.id !== u.id) throw new Failure()
    u.id = up.id
    u.sent = up.sent
    return up
  }
  let up = take(u.id ? await read(u.id, signal) : await ask('upload', '', signal, { name: file.name, size: file.size }))
  const sum = file.arrayBuffer().then(all => crypto.subtle.digest('SHA-256', all))
  sum.catch(() => {}) // It is awaited below, maybe much later.
  for (let again = 0; up.state !== 'done' && up.sent < file.size;) {
    const piece = up.next, at = piece * up.pieceSize
    try {
      up = take(await ask('piece', up.id, signal, file.slice(at, Math.min(at + up.pieceSize, file.size)), piece))
      if (up.next <= piece) throw new Failure()
      again = 0
    } catch (e) {
      if (!(e instanceof Failure) || signal.aborted || ++again > 20) throw e
      if (e.code === 'busy') await wait(1000 * Math.max(1, e.delay), signal)
      else if (e.code === 'piece_order') up = take(await read(up.id, signal))
      else throw e
      signal.throwIfAborted()
    }
  }
  const hex = Array.from(new Uint8Array(await sum), b => b.toString(16).padStart(2, '0')).join('')
  signal.throwIfAborted()
  take(await ask('finish', u.id, signal, { size: file.size, sha256: hex }))
}
