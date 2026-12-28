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
export function ciDialog(action, k) {
  const [title, submit, text, password] = {
    stop: [
      'Stop ' + k?.name + '?',
      'Stop key',
      'This key will no longer deploy to this site. You can allow it again.',
      false
    ],
    allow: [
      'Allow ' + k?.name + ' again?',
      'Allow key',
      k?.reason === 'went_online'
        ? 'A push now reaches every visitor.'
        : 'This key can deploy to the site again.',
      true
    ],
    enable: [
      'Let CI run saved commands?',
      'Turn on',
      'A push can then change your database without you. This includes commands saved now and later. Keelstead makes a backup before each push that runs data commands, which uses disk space.',
      true
    ],
    disable: [
      'Stop running data commands?',
      'Turn off',
      'CI will skip migrations and saved data commands. File commands still run.',
      false
    ]
  }[action]
  return { title, submit, text, password }
}

function ipv6(host) {
  if (!host.includes(':') || !/^[a-fA-F0-9:.]+$/.test(host)) return false
  try {
    return new URL('http://[' + host + ']/').hostname.startsWith('[')
  } catch {
    return false
  }
}

export function addressErrors(host, port) {
  return {
    host:
      !host ||
      host.length > 253 ||
      (!ipv6(host) &&
        !host.split('.').every((x) => /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(x)))
        ? 'Enter the server name or IP address, without a URL.'
        : '',
    port: !(Number.isInteger(+port) && +port >= 1 && +port <= 65535) ? 'Use a port from 1 to 65535.' : ''
  }
}
