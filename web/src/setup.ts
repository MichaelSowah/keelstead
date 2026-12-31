// The words, limits and requests of the one-page setup. The server decides
// which stages ran and whether a setup can continue. Values never reach a
// message on this page.
import { jobResult, waitReasons } from './presentation.ts'
import { validID, type Failure, type Job } from './api.ts'
import { notes } from './update.ts'
import { privateName } from './preview.ts'
import { imageMessages, upstreamMessages, wordpressMessages } from './appMessages.ts'
// @ts-ignore The dashboard's own words, in plain JavaScript.
import { startErrors, startErrorsFor } from '../dashboard/project.js'

export const setupUpgrade = 'keelstead inventory upgrade --to=29'
export const setupsReady = (inventorySchema: number) => inventorySchema >= 29
export const commandsReady = (inventorySchema: number) => inventorySchema >= 32
export const filesReady = (inventorySchema: number) => inventorySchema >= 33

export const nodeReady = (inventorySchema: number) => inventorySchema >= 36
export const staticReady = (inventorySchema: number) => inventorySchema >= 37
// Python sites, and Go sites from files.
export const typesReady = (inventorySchema: number) => inventorySchema >= 38
export const appsReady = (inventorySchema: number) => inventorySchema >= 39

// What the server creates today. Every other choice stays a local draft.
export const creates = (f: { type: number; preset: string; source: string }) =>
  f.type === 3 ? f.source === 'image' : f.type === 4 ? f.source === 'proxy' : f.type === 0 && ['WordPress', 'WooCommerce'].includes(f.preset) ? ['wordpress', 'git', 'files'].includes(f.source) :
  [1, 5].includes(f.type) ? ['image', 'files'].includes(f.source) : f.type === 6 ? ['image', 'git', 'files'].includes(f.source) : f.type === 2 ? ['git', 'files'].includes(f.source) : f.type === 0 && ['Laravel', 'Generic PHP'].includes(f.preset) && ['image', 'git', 'files'].includes(f.source)

const imageProblems: Record<string, string> = {
  image_not_found: 'The registry has no image with this name and tag. Check both.',
  image_private: 'This image does not exist or is private.',
  credential_refused: 'The registry did not accept the saved user name and token.',
  wrong_platform: 'This image was not built for this server’s processor. Build it for the right platform.',
  registry_unreachable: 'The registry did not answer. Nothing was changed. Try again.'
}
// Where an image is, and the first part of its path. Docker Hub has no host.
export function registryOf(image: string) {
  const [first, ...rest] = image.trim().split('@')[0].split('/')
  const host = rest.length > 0 && (/[.:]/.test(first) || first === 'localhost')
  const path = host ? rest : [first, ...rest]
  return { registry: host ? first.toLowerCase() : 'docker.io', owner: path.length > 1 ? path[0].toLowerCase() : '' }
}
export const imageProblem = (code: string) => Object.hasOwn(imageProblems, code) ? imageProblems[code] : ''

const problems: Record<string, string> = {
  setup_too_large: 'The setup form exceeds 64 KiB. Shorten the values or add some variables later.',
  too_many_variables: 'Add up to 500 variables when creating a site.',
  encryption_key_invalid: 'Enter the original Laravel key, starting with base64: and encoding 32 bytes (16 for AES-128).',
  draft_expired: 'The review is no longer valid. Nothing was created. Try again.',
  setup_upgrade: 'Upgrade the saved data on the server first: ' + setupUpgrade,
  address_expired: 'The temporary address expired. A new one is ready, so try again.',
  domain_taken: 'This domain is already in use. Choose another one.',
  invalid: 'The server did not accept these settings. Check the domain, folder, port and memory.',
  stale_plan: 'The server reviewed something else than this form. Nothing was created. Try again.',
  folder_setting: 'A variable sets the same folder. Remove it or clear the folder.'
}
const wordpressFields: Record<string, string> = {
  'wordpress.title': 'Check the site title. Use one line of up to 200 characters.',
  'wordpress.administrator': 'Check the name of the administrator. Use letters, digits, spaces and _ . @ -',
  'wordpress.email': 'Check the admin email.',
  'wordpress.password': wordpressMessages.wordpress_password
}
// Text for a refusal, or '' when a general message fits better.
// The type of the site gives the right example for a start command.
export function setupProblem(e: Failure, type?: number) {
  const starts: Record<string, string> = type === undefined ? startErrors : startErrorsFor(type)
  if (e.field && Object.hasOwn(wordpressFields, e.field)) return e.code === 'wordpress_password' ? wordpressMessages.wordpress_password : wordpressFields[e.field]
  if (e.field === 'upstream' && Object.hasOwn(upstreamMessages, e.code)) return upstreamMessages[e.code]
  if (e.code === 'value_too_large') return (e.variable || 'A variable') + ' exceeds 16 KiB. Use the CLI for longer values.'
  if (e.variable && e.code === 'migration_target') return e.variable + ' connects the site to another database. Remove it, or turn off Run database migrations.'
  if (e.variable && e.code === 'managed_setting') return e.variable + ' is set by Keelstead. Remove it.'
  if (Object.hasOwn(starts, e.code) && (e.variable || type !== undefined)) return (e.variable ? e.variable + ': ' : '') + starts[e.code]
  if (e.variable && e.code === 'setting_conflict') return e.variable + ' is set twice. Keep one.'
  if (e.field === 'commandSet') return e.code === 'migration_target' ? 'A migration needs the database that Keelstead creates. Add it, or leave the migration out.' : 'Check each command and its time limit.'
  if (e.variable && e.code === 'invalid') return 'Check the value of ' + e.variable + '. It must be on one line.'
  return imageProblem(e.code) || (Object.hasOwn(problems, e.code) ? problems[e.code] : '')
}

const labels = {
  register: 'Registering the site', repository: 'Approving the source', database: 'Creating your database',
  variables: 'Saving your variables', wordpress: 'Installing WordPress', check: 'Checking the site', migrate: 'Running database migrations',
  online: 'Putting the site online', workers: 'Starting workers and the scheduler', schedule: 'Setting the daily backup'
}
type SetupStage = { id: keyof typeof labels; state: string }
const order = Object.keys(labels)
export const validSetupStages = (x: unknown): x is SetupStage[] => Array.isArray(x) && x.every((s, i) =>
  Object.hasOwn(labels, s?.id) && Object.hasOwn(notes, s.state) && (!i || order.indexOf(s.id) > order.indexOf(x[i - 1].id)))

const stopped: Record<string, string> = {
  readiness_failed: 'The application did not answer its health check.',
  start_failed: 'A process could not start or stay running.',
  pdo_pgsql_missing: 'The image cannot reach PostgreSQL. Add the pdo_pgsql extension to it.',
  php_unsupported: 'This PHP version is not supported. Use a newer image.',
  migration_failed: 'A database migration failed and some tables may have changed.',
  database_not_empty: 'The database already has tables. Continue asks for your password before it changes them.',
  database_incomplete: 'The database could not be created.',
  switch_failed: 'The site passed its checks but could not be put online.',
  schedule_failed: 'The daily backup could not be set.',
  setup_interrupted: 'The server stopped during this step.',
  stale_plan: 'The site changed. Review it again.'
}
export const setupResult = (code: string) => Object.hasOwn(stopped, code) ? stopped[code] : ''
// The server cannot tell these apart, so the page names each one.
const imageHints = [
  'It must listen on the container port you entered, on 0.0.0.0.',
  'The health path must answer without a sign-in or a redirect.',
  'It must run without root and write only to /tmp.',
  'To use another image, deploy it on Deployments, then continue here.'
]

// For a site from files. The image is Keelstead's own, so none of the others
// can be the cause. Only the form for a repository has a Project folder.
type Kind = boolean | 'static' | 'docker' | 'proxy' | 'wordpress' | undefined
const dockerHints = [
  imageHints[0], imageHints[1],
  'It must run without root. Every folder it writes to must be a kept folder, except /tmp.',
  imageHints[3]
]
const fileHints = (from: string, node: Kind) => node === 'wordpress' ? [] : node === 'static' ? ['To change the files or the public folder, retire this site and create it again.'] : node ? [
  'The application must listen on the port and the address in PORT and HOST.',
  'The health path must answer without a sign-in or a redirect.',
  'To change the build or the start command, retire this site and create it again.'
] : [
  ...(node === false ? ['The served folder must hold the start page, usually index.php.'] : []),
  ...(from === 'github' ? ['Project folder must name the folder that holds your project, if it is not at the top.'] : []),
  'The health path must answer without a sign-in or a redirect.',
  'To change the folders, retire this site and create it again.'
]

// What the application answered says more than the list of usual causes.
const answered = (status: number) => status >= 500 ? 'The application reported an error. Check its variables and its writable folders.'
  : status === 404 ? 'The application has no page at this health path.'
    : 'The health path must answer without a sign-in or a redirect.'

export type SetupJob = Job & { stages?: unknown; next?: string; safetyBackup?: string; filesFrom?: string }
// Node says whether it is a Node.js site, or a static one. Unknown until the
// sites are read.
export function setupView(job: SetupJob, name: string, node: Kind = false) {
  const own = privateName(name)
  const all = validSetupStages(job.stages) ? job.stages : []
  const steps = all.map(s => ({ id: s.id, state: s.state, label: own && s.id === 'online' ? 'Opening your private preview' : labels[s.id], note: notes[s.state] }))
  const files = ['github', 'zip', 'ci'].includes(job.filesFrom!) ? job.filesFrom! : ''
  const view = (kind: string, title: string, text: string, actions: string[] = [], hints: string[] = [], correct?: { port?: number; healthPath?: string; folder?: string; keep?: boolean }) =>
    ({ kind, title, text, actions, hints, correct, check: files ? 'Check the files' : node === 'proxy' ? 'Check the service' : 'Check the image', steps, done: steps.filter(s => s.state === 'done').length })
  if (['queued', 'waiting', 'running', 'background'].includes(job.state)) {
    const wait = job.state !== 'running' && job.waitCode && job.waitCode !== 'none' ? waitReasons[job.waitCode] : ''
    return view('working', 'Creating ' + name, wait || 'You can return to Sites while we finish setting things up.')
  }
  if (job.state === 'succeeded') return view('done', 'Ready ' + name, own ? 'Your private preview is ready.' : 'Your site is online.')
  if (!['failed', 'cancelled'].includes(job.state))
    return view('review', 'Keelstead could not confirm the result', 'Do not try again. Check the job and the site first.', ['job'])
  const cause = (job.state === 'cancelled' ? 'It was cancelled.' : (own && job.resultCode === 'switch_failed' ? 'The site passed its checks but the private preview could not be opened.' : (job.failure?.healthPath || node === 'proxy' && job.resultCode === 'readiness_failed' ? '' : setupResult(job.resultCode))) || jobResult(job.state, job.resultCode, job.operation, job)) +
    (job.resultCode === 'migration_failed' && validID(job.safetyBackup!) ? ' The backup made before it is ' + job.safetyBackup + '.' : '')
  if (!job.siteActive) return view('stopped', 'The site wasn’t created', cause + ' Nothing was created.', ['change'])
  const actions = job.next === 'continue' ? ['continue', 'overview'] : ['overview']
  if (all.some(s => s.id === 'online' && s.state === 'done'))
    return view('stopped', (own ? 'Your private preview is ready' : 'Your site is online') + ', but setup isn’t finished', cause, actions)
  const at = all.find(s => s.state === 'failed')?.id
  const again = job.next === 'continue', needed = again && ['volume_missing', 'read_only_folder'].includes(job.resultCode) && job.failure?.folder
  if (needed) return view('stopped', own ? 'Your private preview isn’t ready' : 'The site didn’t go online', cause + (own ? '' : ' Nothing was put online.') + ' Finished steps are kept.', actions, [], { folder: needed, keep: true })
  const f = ['readiness_failed', 'upstream_status'].includes(job.resultCode) ? job.failure : undefined
  const checked = !!at && ['check', 'migrate', 'online'].includes(at) && ['readiness_failed', 'start_failed', 'upstream_status', 'container_stopped'].includes(job.resultCode)
  const correct = checked && f?.healthPath && again ? { ...(!files && node !== 'proxy' && f.port && { port: f.port }), healthPath: f.healthPath } : undefined
  return view('stopped', own ? 'Your private preview isn’t ready' : 'The site didn’t go online', cause + (own ? '' : ' Nothing was put online.') + ' Finished steps are kept.', actions,
    !checked || node === 'proxy' ? [] : f?.status ? [answered(f.status)] : files ? fileHints(files, node) : node === 'docker' ? dockerHints : imageHints, correct)
}
