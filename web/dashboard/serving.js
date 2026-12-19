// Release-relative paths are resolved once for Settings, Overview and Routing.
export const serviceSite = (a) => a.container && !a.php
export const targetLabel = (a) =>
  a.php
    ? 'Root directory'
    : a.type === 2
      ? 'Public directory'
      : a.type === 4
        ? 'Upstream URL'
        : 'Application directory'
export function resolvedPath(a, folder, revision = a.rev) {
  const base = a.type === 2 ? '/srv/keelstead/' + a.id + '/releases/r' + revision : '/app'
  return folder === '.' ? base : base + '/' + folder
}
export function destination(a, changes = {}, revision = a.rev) {
  const settings = { ...a.settings, ...changes }
  if (a.type === 4) return settings.Upstream
  // Live sites do not report their directory or port yet.
  if (settings['Root directory'] === undefined) return ''
  const path = resolvedPath(a, settings['Root directory'], revision)
  return serviceSite(a) ? path + ' · Port ' + settings['HTTP port'] : path
}
export function upstreamError(value) {
  try {
    const url = new URL(value)
    if (/^https?:\/\/[^/?#@\s\\]+\/?$/i.test(value) && url.hostname && url.port !== '0') return ''
  } catch {}
  return 'Enter an HTTP or HTTPS origin with an optional port, such as https://origin.example.'
}
