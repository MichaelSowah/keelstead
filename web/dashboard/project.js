import {localTime} from './team.js'
import { wordpressRefusal } from './wordpressRefusals.js'
import { programFor } from './programs.js'

export const wordpressFolders = () => [
  {path:'wp-content/uploads',kind:'kept',leaveOut:[],bytes:0,used:true,public:true}
]
// What visitors can do with the files of a kept folder inside the public one.
export const publicNote = path => 'Visitors can see these files. ' + (/^wp-content\/(plugins|themes|languages)(\/|$)/.test(path)
  ? 'PHP files in it run only as part of WordPress.' : 'PHP files in it never run.')
export const laravelFolders = () => [
  {
    path: 'storage',
    kind: 'kept',
    leaveOut: ['framework/sessions', 'framework/cache', 'logs'],
    bytes: 0,
    used: true,
    public: true
  },
  { path: 'bootstrap/cache', kind: 'version', bytes: 0, leaveOut: [], used: true }
]
export const phpVersions = ['8.4', '8.5', '8.6']
export const repositoryName = (value) =>
  value
    ?.trim()
    .replace(/^(https:\/\/)?github\.com\//i, '')
    .replace(/\/$/, '')
    .replace(/\.git$/, '') || ''
export const repositoryProblem = (value) =>
  /^[\w-]+\/[\w.-]+$/.test(repositoryName(value)) ? '' : 'Enter owner/name or a GitHub repository address.'
export const safePath = (value) =>
  !!value &&
  !value.includes('\\') &&
  value.split('/').every((p) => p && p !== '.' && p !== '..' && !/[\x00-\x1f]/.test(p))
export const projectProblem = (value) =>
  !value || safePath(value.replace(/^\//, '')) ? '' : 'Choose a folder inside the project.'
// Where a site that is online opens. A local name has a port of its own.
export const siteURL = (name) => 'https://' + name + (name.endsWith('.test') ? ':8443' : '')
export const fileSize = (n) =>
  n == null
    ? '—'
    : n < 1024
      ? n + ' B'
      : n < 1048576
        ? Math.ceil(n / 1024) + ' KiB'
        : +(n / 1048576).toFixed(1) + ' MiB'
export const ownerOf = (v) => repositoryName(v).split('/')[0]
export const insideProject = (path) => (path || '').trim().replace(/^\/+|\/+$/g, '')
// The rows as the server reads them.
export const writableRows = (rows) =>
  (rows || []).map(({ path, kind, leaveOut }) => ({
    path: insideProject(path),
    kind,
    ...(kind === 'kept' && leaveOut?.length && { leaveOut: [...leaveOut] })
  }))
export const fileIdentity = (f) =>
  JSON.stringify([
    f.source,
    f.source === 'git' ? [f.repository, f.branch, f.projectFolder, f.commit] : f.file,
    f.version,
    ...(f.type === 6 ? [f.packageGroups] : [])
  ])
// For a new site: the folder in the form can change after the check, so the
// server names all that have an index.php. Empty if it does not know.
export function startWarning(result, { source, root }) {
  const starts = result?.starts
  // Other names are refused when the site is created.
  if (!starts || !/^(\.|\w[\w.-]*(\/\w[\w.-]*)*)$/.test(root ?? '')) return ''
  const levels = root === '.' ? 0 : root.split('/').length
  return levels > starts.levels || starts.folders.includes(root) ? ''
    : 'No index.php in the served folder. The site may not start. ' +
        (source === 'git' ? 'Check Project folder and Public folder.' : 'Check Public folder and your ZIP.')
}
export const folderErrors = {
  program_protected: 'Keep programs outside writable folders.',
  python_protected: 'python_packages belongs to Keelstead and cannot be writable.',
  node_protected: 'Keep node_modules and the start file outside writable folders.',
  not_in_project: 'Choose a folder inside the project, outside vendor.',
  web_root: 'The web root cannot be writable.',
  is_file: 'This path is a file. Choose a folder.',
  unclear_start: 'With writable folders, the start command must name its file and write options as --name=value.',
  overlaps: 'A writable folder cannot be inside another one.',
  in_use: 'A version that can still start needs this folder.',
  too_many: 'A site can have up to 8 writable folders.',
  missing: 'This folder is not in the checked files. Check the files again, and Keelstead adds it.',
  not_checked: 'A writable folder is not in the checked files. Check the files again, and Keelstead adds it.',
  bad_link: 'Visitors would reach this folder at an address that Keelstead cannot protect. Change or remove that link in the project.',
  unsafe: 'This folder could not be copied safely.',
  waiting_folder:
    'A version that waits to go online keeps data in a folder that does not fit beside this list. Put that version online or discard it, then save again.',
  other_folders: 'A kept folder of this version does not fit the writable folders of the site. Change that list first.'
}
// The same rules by the names of the server.
const folderCodes = {
  writable_invalid: 'not_in_project',
  writable_vendor: 'not_in_project',
  writable_modules: 'node_protected',
  writable_start: 'node_protected',
  writable_unclear: 'unclear_start',
  writable_served: 'web_root',
  writable_file: 'is_file',
  writable_nested: 'overlaps',
  writable_used: 'in_use',
  writable_many: 'too_many',
  writable_missing: 'not_checked',
  writable_address: 'bad_link',
  writable_unsafe: 'unsafe',
  writable_waiting: 'waiting_folder',
  writable_conflict: 'other_folders'
}
export function folderRefusal(code, type) {
  if (code === 'writable_modules' && type === 6) return folderErrors.python_protected
  return Object.hasOwn(folderCodes, code) ? folderErrors[folderCodes[code]] : ''
}
// Known are the folders of the checked files, down to so many levels.
export function folderProblem(r, rows, root, known, start, type) {
  const p = r.path
  if (!safePath(p) || p.split('/')[0] === 'vendor') return 'not_in_project'
  if (type === 6 && p.split('/')[0] === 'python_packages') return 'python_protected'
  if (Array.isArray(start) && start.some(file => file === p || file.startsWith(p + '/'))) return 'program_protected'
  if (typeof start === 'string' && (p.split('/').includes('node_modules') || p === start || start.startsWith(p + '/'))) return 'node_protected'
  if (p === root || root?.startsWith(p + '/')) return 'web_root'
  if (rows.some((v) => v !== r && (v.path === p || v.path.startsWith(p + '/') || p.startsWith(v.path + '/'))))
    return 'overlaps'
  if (r.kind === 'kept' && r.leaveOut?.some((v) => !safePath(v))) return 'not_in_project'
  return known && p.split('/').length <= known.levels && !known.folders.includes(p) ? 'missing' : ''
}
export const checkSteps = ['Get the files', 'Unpack and check', 'Install packages']
export function utcTime(value) {
  if (!value) return ''
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : localTime(date)
}
export function checkedTime(value) {
  if (!value) return ''
  const minutes = Math.floor((Date.now() - Date.parse(value)) / 60000)
  if (minutes < 1) return 'Checked just now'
  if (minutes < 60) return 'Checked ' + minutes + ' minute' + (minutes === 1 ? '' : 's') + ' ago'
  return 'Checked ' + utcTime(value)
}
const archiveReasons = {
  unreadable: 'It is damaged, or it is not an archive.',
  encrypted: 'It is protected with a password.',
  compression: 'It uses a compression that is not supported.',
  unsafe_name: 'This name is not safe.',
  twice: 'Two entries have this name.',
  capitals: 'Two names differ only in capital letters.',
  special: 'This entry is neither a file nor a folder.',
  link_outside: 'This link points outside the project.',
  wrong_size: 'An entry has another size than the archive says.',
  file_and_folder: 'This name is a file and also a folder.',
  no_files: 'It has no files.',
  project_folder: 'It does not have the project folder.',
  other_commit: 'It belongs to another commit.'
}
// What a limit counts, if it is not simply bytes or seconds.
const limits = {
  files: ['Number of files', (n) => n.toLocaleString('en')],
  levels: ['Folders inside each other', (n) => n.toLocaleString('en')],
  memory: ['Memory limit'],
  image: ['Time limit for the PHP image']
}
// The same words after a review and for the result of a job.
export function startErrorsFor(type) {
  const program = programFor(type) || programFor(5)
  const example = program.startExample || program.placeholder
  const setting = 'This variable lets ' + program.name + ' load code from a folder that the site can write. Choose another place, or remove it.'
  return {
    start_invalid: 'Write the start command in one line, for example ' + program.placeholder + '.',
    start_shell: 'Write the program itself, for example ' + example + '. Keelstead starts it without a shell.',
    start_package: type === 6
      ? 'This server has no pip, uv or poetry. Write the command behind it, for example ' + example + '.'
      : program.built ? 'Write the program itself, for example ' + example + '.'
        : 'This server has no npm, npx, yarn or pnpm. Write the command behind the script, for example ' + example + '.',
    start_required: 'Enter a start command, for example ' + program.placeholder + '.',
    start_missing: 'The start command names a file that is not in the build.',
    program_setting: setting,
    start_address: type === 1 || type === 6
      ? 'Write the program itself, for example ' + example + '.'
      : 'Write a file that Node.js loads first as a plain path, for example --import=./instrument.mjs.',
    node_setting: setting,
    node_setting_unclear: 'Write options for Node.js as --name=value, and files that it loads as plain paths, for example --import=./instrument.mjs.'
  }
}
// Existing Node.js callers read the messages as a table.
export const startErrors = startErrorsFor(5)
const own = (list, key) => (Object.hasOwn(list, key) ? list[key] : '')
// The first ones by name, then how many more.
function packageNames({ packages = [], total = 0 }) {
  const names = packages.slice(0, 10).map((p) => p.name), more = Math.max(total, packages.length) - names.length
  return names.join(', ') + (names.length && more > 0 ? ' and ' + more + ' more' : '')
}
export function fileRefusal(e = {}, type = e.type) {
  if (e.code !== 'files_changing' && wordpressRefusal(e)) return wordpressRefusal(e)
  if (e.code === 'wrong_platform' && e.program) return e.program + ' was built for ' + e.platform + '. Build it for your server:'
  if (e.code === 'program_missing') return 'There is no program in the ZIP. Build it first.'
  if (e.code === 'libc_missing') return e.program + ' uses C libraries that this server does not have. Build it with CGO_ENABLED=0.'
  if (e.code === 'package_list_missing') return 'There is no list of packages. Add uv.lock, pylock.toml or requirements.txt.'
  if (e.code === 'wheel_missing') return 'These packages have no finished file for this server:'
  if (e.code === 'python_required') {
    // The project writes a rule, such as >=3.15 or >=3.10,<3.13.
    const [, least] = /^(?:>=\s*)?(\d+\.\d+)$/.exec(e.version) || []
    return 'This project needs Python ' + (least ? least + ' or newer.' : e.version + '.')
  }
  if (e.code === 'outside_pypi') return 'These packages do not come from PyPI:'
  if (e.code === 'module_missing') return 'The start command names a module that is not in the project.'
  if(e.code==='packages_missing') return ['The build needs packages that are not in the ZIP. Add node_modules without development packages, or bundle them.', packageNames(e)].filter(Boolean).join(' · ')
  if(e.code==='static_project') return 'This looks like a project, not a finished build. Build it first, on your computer or in CI, and send the finished files.'
  if(e.code==='static_program') return ['Programs such as .php files cannot run on a static site.', e.entry].filter(Boolean).join(' · ')
  if(e.code==='static_link') return ['A static site cannot have links in its files.', e.entry].filter(Boolean).join(' · ')
  if(e.code==='files_changing') return 'A file changed during this check. Wait until every upload has ended, then check again.'
  if(e.code==='folder_gone') return 'There is no working copy any more. Choose Edit files on Files & SSH again.'
  if(e.code==='files_busy') return 'Keelstead is working with the files of this site. Try again when it is done.'
  if(e.code==='static_folder') return 'There is no finished site in these files. One folder needs an index.html.'
  if(e.code==='wrong_platform') return 'These packages were built for another system:'
  if(e.code==='start_missing') return ['The start command names a file that is not in the build.', e.entry].filter(Boolean).join(' · ')
  const { code, host, limit, measured } = e
  const once = 'Run this once as root on the server:'
  const [counted, amount] = own(limits, e.reason) || []
  const available = e.available?.length ? e.available : phpVersions
  const messages = {
    php_unsupported:
      (e.version ? 'The project needs PHP ' + e.version + '.' : 'Unsupported PHP version.') +
      ' Available: ' +
      available.join(', ') +
      '.',
    extension_missing:
      'The project needs ' +
      (e.extension ? 'the PHP extension ' + e.extension + ',' : 'a PHP extension') +
      ' which our PHP image does not have. Use your own Docker image.',
    lock_missing: 'composer.lock is missing. Add it to the project, or send the vendor folder.',
    package_access: (host || 'This package host') + ' needs an access secret.',
    host_blocked: type !== 6
      ? 'A package is downloaded from ' + (host || 'a host') + ' which the project does not name.'
      : ['pypi.org', 'files.pythonhosted.org'].includes(host)
        ? 'This server cannot reach ' + host + '. Try again later.'
        : 'A package comes from ' + (host || 'another host') + '. Keelstead installs only from PyPI. Send it with CI.',
    package_needs_git: (e.package || 'This package') + ' can only be installed with Git.',
    package_harmful:
      [e.package || 'A package', e.packageVersion].filter(Boolean).join(' ') +
      ' is on the list of harmful packages of Packagist' +
      (e.reason ? ': ' + e.reason : '.') +
      ' Nothing of it was downloaded.',
    composer_failed: ['Composer stopped.', e.package, e.reason].filter(Boolean).join(' · '),
    packages_failed: ['The packages could not be installed.', e.reason].filter(Boolean).join(' · '),
    archive_refused: ['This file cannot be used.', e.entry, own(archiveReasons, e.reason)].filter(Boolean).join(' · '),
    token_refused: 'GitHub refused this token. Replace it and check repository access.',
    pending_approval: 'The organization has not approved this token yet.',
    not_found: 'GitHub did not find it. The repository or the branch does not exist, or the repository is private and needs a token.',
    commit_not_on_branch: (e.branch ? 'The branch ' + e.branch : 'The branch') + ' does not have this commit. It can come from a fork.',
    rate_limited: e.retryAt
      ? 'GitHub allows more requests at ' + utcTime(e.retryAt) + '.'
      : 'GitHub has paused requests. Try again later.',
    github_unreachable: 'GitHub did not answer. Try again.',
    network_policy: e.command ? once : e.reason ? e.reason[0].toUpperCase() + e.reason.slice(1) + '.' : 'Check the server network policy.',
    helper_missing: e.command ? once : 'A part of Keelstead that reads archives is not running on the server.',
    ...startErrorsFor(type),
    no_python_image: 'This release of Keelstead has no image for this Python version.',
    no_go_image: 'This release of Keelstead has no image for Go programs.',
    python_upgrade: 'Python sites from files need a newer inventory. Upgrade it on the server first. Refresh to see the command.',
    go_upgrade: 'Go sites from files need a newer inventory. Upgrade it on the server first. Refresh to see the command.',
    no_node_image: 'This release of Keelstead has no image for this Node.js version.',
    no_php_image: 'This release of Keelstead has no image for this PHP version.',
    no_repository: 'This site has no repository. Change its release source first.',
    files_missing: 'The files of this version are no longer kept. Deploy the commit or ZIP again.',
    prepared_changed: 'The site, the branch or the settings changed since this check.',
    check_running: 'Another check of this site is running. Wait until it ends.',
    check_limit: 'Other checks are running on this server. Try again when one ends.',
    upload_limit: 'Two other ZIP files are on their way to this server. Try again when one is done.',
    upload_gone: 'The server no longer has this ZIP. Continue sends it from the start.',
    upload_damaged: 'The ZIP did not arrive complete. Continue sends it from the start.',
    upload_changed: 'This file changed or cannot be read any more. Choose it again.',
    upload_slow: 'The connection is too slow. A part of the ZIP did not arrive in 30 seconds. Try it on a faster connection.',
    not_ready: 'The ZIP is not complete on the server. Choose it again.',
    busy: 'The server is busy. Try again in a moment.',
    check_gone: 'This check is no longer on the server. Check the files again.',
    upload_missing: 'The server no longer has this ZIP. Choose it again.',
    interrupted: 'The server stopped during this check. Check the files again.',
    too_large: counted || 'Size limit',
    disk_full: 'Free disk space',
    site_limit: 'Disk limit of this site',
    time_limit: counted || 'Time limit'
  }
  const folder = folderRefusal(code, type)
  const reason =
    own(messages, code) ||
    [folder, folder && e.entry].filter(Boolean).join(' · ') ||
    e.message ||
    (typeof e === 'string' && e) ||
    'The file check failed. Try again.'
  const format = (n) =>
    typeof n !== 'number' ? n : amount ? amount(n) : code === 'time_limit' ? n + ' s' : fileSize(n)
  return [reason, limit != null && format(limit), measured != null && 'Needed ' + format(measured)]
    .filter(Boolean)
    .join(' · ')
}
// A version whose files were removed can only be deployed again.
export const filesGone = (r) => 'Files no longer kept.' + (r?.file ? ' Send this ZIP again.' : r?.commit ? ' Deploy this commit again.' : '')
