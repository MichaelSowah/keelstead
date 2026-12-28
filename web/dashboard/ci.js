import { ciKeyMessages, ciPageMessages, ciServerMessages, ciWorkflowMessages } from '../src/ciMessages.ts'

export { ciServerMessages, ciWorkflowMessages }
export const ciReasons = {
  ...ciPageMessages,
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
// The page has nothing to show then. With every other reason the keys stay,
// because a key can always be stopped.
export const ciClosed = (model) => ['upgrade_needed', 'static', 'proxy'].includes(model?.reason)
// Why no new key can be made now, beside the limits of the list.
export const ciWaits = (model) => ciPageMessages[model?.reason] || ciServerMessages[model?.ssh] || ''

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
// went_online is part of the state above.
export const ciKeyNote = (key) => (key.reason === 'went_online' ? '' : ciKeyMessages[key.reason] || '')
export function ciLabel(result) {
  return ['Deployed by CI', [result.keyName, result.commit && result.commit + ', reported by CI'].filter(Boolean).join(', ')]
    .filter(Boolean)
    .join(' · ')
}
// What became of the key that this page sent. The list can be older than the
// answer, so nothing is refused only because the row is not there yet.
export function addedKey(page, { previous, name }) {
  if (page.busy || page.loading) return 'waits'
  if (page.error || page.locked || ciClosed(page)) return 'refused'
  const row = page.created && page.created !== previous && page.keys?.find((k) => k.id === page.created)
  return row && row.name === name ? row : 'waits'
}
// What GitHub gets: for its environment, or for the whole repository.
export const ciPlaces = {
  environment: {
    label: 'GitHub environment (recommended)',
    text: 'Only the branch that deploys can read the key. Private repositories need GitHub Pro or Team.'
  },
  repository: {
    label: 'Repository secrets',
    text: 'Works for every repository, also private ones on GitHub Free. Anyone who can push to the repository can read the key.'
  }
}
// Where the values are entered at GitHub, for a repository that is known.
export const githubPages = (repository) => {
  if (!/^[\w.-]+\/[\w.-]+$/.test(repository)) return {}
  const settings = 'https://github.com/' + repository + '/settings/'
  return { environment: settings + 'environments', repository: settings + 'secrets/actions' }
}
export const ciForm = (model, place) => (place === 'repository' && model.repository) || model
export const ciBranch = (model) => (model.branch ? 'the branch ' + model.branch : 'the default branch of the repository')
// The build reads this name, and it has no environment.
export const ofRepository = (name) => name.startsWith('IMAGE_REPOSITORY_')

export function ciDialog(action, k, noBackup = '') {
  const [title, submit, text, password] = {
    stop: [
      'Stop ' + k?.name + '?',
      'Stop key',
      'This key will no longer deploy to this site. If it deploys now, that stops too. You can allow it again.',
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
      noBackup
        ? 'A push can then change the database of this copy without you. This includes commands saved now and later.'
        : 'A push can then change your database without you. This includes commands saved now and later. Keelstead makes a backup before each push that runs data commands, which uses disk space.',
      true
    ],
    disable: [
      'Stop running data commands?',
      'Turn off',
      'CI will skip migrations and saved data commands. If a push runs now, the commands that are left do not start. File commands still run.',
      false
    ]
  }[action]
  return { title, submit, text, password, noBackup: action === 'enable' ? noBackup : '' }
}

export function addressErrors(host, port) {
  return {
    host:
      !host ||
      host.length > 253 ||
      !host.split('.').every((x) => /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(x))
        ? host?.includes(':') && !host.includes('/')
          ? 'Enter the server name or its IPv4 address. The computers of GitHub have no IPv6.'
          : 'Enter the server name or IP address, without a URL.'
        : '',
    port: !(Number.isInteger(+port) && +port >= 1 && +port <= 65535) ? 'Use a port from 1 to 65535.' : ''
  }
}
