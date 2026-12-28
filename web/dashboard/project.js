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
export const fileSize = (n) =>
  n == null
    ? '—'
    : n < 1024
      ? n + ' B'
      : n < 1048576
        ? Math.ceil(n / 1024) + ' KiB'
        : +(n / 1048576).toFixed(1) + ' MiB'
export const ownerOf = (v) => repositoryName(v).split('/')[0]
export const fileIdentity = (f) =>
  JSON.stringify([
    f.source,
    f.source === 'git' ? [f.repository, f.branch, f.projectFolder, f.commit] : f.file,
    f.version
  ])
export const folderErrors = {
  not_in_project: 'Choose a folder inside the project, outside vendor.',
  web_root: 'The web root cannot be writable.',
  is_file: 'This path is a file. Choose a folder.',
  overlaps: 'A writable folder cannot be inside another one.',
  in_use: 'A version that can still start needs this folder.'
}
export function folderProblem(r, rows, root) {
  const p = r.path
  if (!safePath(p) || p.split('/')[0] === 'vendor') return 'not_in_project'
  if (p === root || root?.startsWith(p + '/')) return 'web_root'
  if (rows.some((v) => v !== r && (v.path === p || v.path.startsWith(p + '/') || p.startsWith(v.path + '/'))))
    return 'overlaps'
  if (r.kind === 'kept' && r.leaveOut?.some((v) => !safePath(v))) return 'not_in_project'
  return ''
}
export const checkSteps = ['Get the files', 'Unpack and check', 'Install packages']
export function utcTime(value) {
  if (!value) return ''
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
}
export function checkedTime(value) {
  if (!value) return ''
  const minutes = Math.floor((Date.now() - Date.parse(value)) / 60000)
  if (minutes < 1) return 'Checked just now'
  if (minutes < 60) return 'Checked ' + minutes + ' minute' + (minutes === 1 ? '' : 's') + ' ago'
  return 'Checked ' + utcTime(value)
}
export function fileRefusal(e = {}) {
  const { code, host, limit, measured } = e
  const messages = {
    php_unsupported:
      (e.version ? 'The project needs PHP ' + e.version + '.' : 'Unsupported PHP version.') +
      ' Available: ' +
      phpVersions.join(', ') +
      '.',
    extension_missing:
      'The project needs a PHP extension' +
      (e.extension ? ' (' + e.extension + ')' : '') +
      ' which our PHP image does not have. Use your own Docker image.',
    lock_missing: 'composer.lock is missing. Add it to the project, or send the vendor folder.',
    package_access: (host || 'This package host') + ' needs an access secret.',
    host_blocked: 'A package is downloaded from ' + (host || 'a host') + ' which the project does not name.',
    package_needs_git: (e.package || 'This package') + ' can only be installed with Git.',
    composer_failed: 'Composer stopped.',
    archive_refused: ['This file cannot be used.', e.entry, e.reason].filter(Boolean).join(' · '),
    token_refused: 'GitHub refused this token. Replace it and check repository access.',
    not_found: 'GitHub could not find this repository or branch.',
    rate_limited: e.retryAt
      ? 'GitHub allows more requests at ' + utcTime(e.retryAt) + '.'
      : 'GitHub has paused requests. Try again later.',
    network_policy: e.command ? 'Run this once as root on the server:' : 'Check the server network policy.',
    prepared_changed: 'The branch or the settings changed since this check.',
    too_large: 'Size limit',
    disk_full: 'Free disk space',
    time_limit: 'Time limit'
  }
  const reason =
    (Object.hasOwn(messages, code) && messages[code]) ||
    e.message ||
    (typeof e === 'string' && e) ||
    'The file check failed. Try again.'
  const format = (n) => (typeof n !== 'number' ? n : code === 'time_limit' ? n + ' s' : fileSize(n))
  return [reason, limit != null && format(limit), measured != null && 'Needed ' + format(measured)]
    .filter(Boolean)
    .join(' · ')
}
