export const ciReasons = {
  upgrade_needed: 'Run the upgrade on the server first.',
  static: 'CI can deploy only sites with containers.',
  proxy: 'CI can deploy only sites with containers.',
  site_stopped: 'Start the site first.',
  stopped_key: 'This key is stopped. Allow it again or use another key.',
  wrong_kind: 'Send the type of release this site uses.',
  old_revision: 'Read the current revision before deploying again.',
  busy: 'Another deployment is in progress.',
  too_large: 'The ZIP is larger than 100 MiB.',
  disk_full: 'Free disk space before trying again.',
  vendor_missing: 'Install the Composer packages at CI and include vendor in the ZIP.',
  archive_refused: 'Check the ZIP contents and upload again.',
  check_failed: 'The new version failed its health check.',
  needs_operator: 'The last migration failed. CI is blocked until you look at it.'
}
export function ciState(key) {
  if (key.state === 'stopped' && key.reason === 'went_online')
    return 'Stopped when the site went online. A push now reaches every visitor.'
  return {
    waiting: 'Waiting for the key…',
    active: 'Installed',
    stopped: 'Stopped',
    old: 'Installed by hand'
  }[key.state]
}
export function ciLabel(result) {
  return (
    'Deployed by CI · ' + result.keyName + (result.commit ? ', ' + result.commit + ', reported by CI' : '')
  )
}
export function addressErrors(host, port) {
  return {
    host:
      !host ||
      host.length > 253 ||
      !host.split('.').every((x) => /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(x))
        ? 'Enter the server name or IP address, without a URL.'
        : '',
    port: !(Number.isInteger(+port) && +port >= 1 && +port <= 65535) ? 'Use a port from 1 to 65535.' : ''
  }
}
