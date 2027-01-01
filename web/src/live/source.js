// The installed console's data source: the management API through the console's
// session, CSRF, throttling and cross-tab sign-out. It supplies only facts the API
// returns. Actions it does not provide report that they are not connected yet.
import { denied } from '../../dashboard/team.js'
import { reactive, toRaw, watch, nextTick, provide } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useConsole } from '../console'
import { personLabel, personName } from '../accounts'
import { Failure, historyRanges, request, validFound, validSummary } from '../api'
import { environment } from '../useBackup'
import { readSources, readRelease } from '../deployments'
import { finished } from '../backups'
import { keptFolders, keptLines } from '../keptFiles'
import { openLogin, openSite } from '../preview'
import { wordpressPage } from './wordpress.js'
import { actionNames, auditAction, auditOutcome, human, jobLabel, jobName, jobResult, jobTarget, releaseTitle, schedulerDrainAdvice, sourceName, statusLabel, utc, waitReasons } from '../presentation'
import { filesText, folderControl, folderName, folderPlace, folderProblem, releaseFolder } from '../folders'
import { engines as engineLabels } from '../../dashboard/database.js'
import { asText, codeLabel, codeView } from '../files'
import { typeIndex, types } from '../../dashboard/data.js'
import { certificateEnd } from '../../dashboard/domainReview.js'
import { calendarDay, Icon, sl } from '../../dashboard/model.js'
import { serviceSite, targetLabel } from '../../dashboard/serving.js'
import { changeView, isDatabase, isVariable } from '../changes'
import { serverTools } from './firewall.js'
import { databaseFrom, variablesFrom } from './records.js'
import { siteAccess } from './access.js'
import { siteNotifications } from './notifications.js'
import { auditPeople, siteAccounts } from './accounts.js'
import { auditActors } from './auditActors.js'
import { createSignIn } from './signIn.js'
import { siteData } from './data.js'
import { siteDisk } from './disk.js'
import { backupElsewhere, serverFacts, serverStorage } from './storage.js'
import { backupPlaces, onlyHere, siteLimit } from '../storage'
import { siteProjects } from './projects.js'
import { siteSetup } from './setup.js'
import { commandResult } from '../commandResults'
import { updateView } from '../update'
import { ciPage } from './ci.js'
import { keepOps, siteOps } from './ops.js'
import { sitePhp } from './php.js'
import { chosenFiles, chosenImage, forgetFiles, stagingFiles } from './staging.js'
import { rollbackRecovery } from './recovery.js'
import { keepRuntimeState, siteRuntime } from './runtimeSettings.js'
import { siteUpdates, sleep } from './updates.js'
import { domainError } from '../../dashboard/siteDraft.js'
import { staticNow } from '../../dashboard/staticSite.js'
import { addressOf, pageNamed, pageOf } from '../../dashboard/sitePages.js'

const host = location.hostname
const stateLabel = (state) =>
  state === 'stopped'
    ? 'Stopped'
    : state === 'registered'
      ? 'Not deployed'
      : state.endsWith('-active')
        ? 'Running'
        : state.startsWith('private-')
          ? 'Updating'
          : 'Unknown'
const cutoverNotes = {
  check: 'No known blocker: the cutover check confirms the rest.',
  stop_web: 'Stop the private web container before cutover.',
  pending_change: 'Finish the open deployment or settings change first.',
  name_taken: 'Another site uses the public name. Retire it before cutover.',
  not_eligible: 'This copy cannot be cut over: staging copies and sites without a release stay private.'
}
const typeOf = site => Object.keys(typeIndex).find(key => typeIndex[key] === site.type) || ''
const publishers = { ci: 'CI', keelstead: 'Keelstead', terminal: 'Terminal' }
function releaseFrom(r, domain, type) {
  return {
    rev: r.revision,
    version: '',
    ...codeView(r.code),
    kept: r.kept,
    ...(r.source === 'ci' && { ci: { commit: asText(r.code?.revision, 7) } }),
    publishedAt: r.publishedAt,
    title: releaseTitle(r),
    actor: r.person ? personName(r.person) : publishers[r.source] || 'Operator',
    removed: !!r.person?.removed,
    age: minutesSince(r.publishedAt),
    live: r.live,
    facts: [
      ['Site', domain],
      ['Revision', 'r' + r.revision],
      ...(r.label ? [['Label', r.label]] : []),
      ['Published by', actionNames[r.action]],
      ...(r.person ? [['Actor', personLabel(r.person)]] : []),
      ['Source', r.person ? 'Dashboard' : publishers[r.source] || 'Operator'],
      ['Visibility', r.visibility === 'public' ? 'Public' : 'Private'],
      ...(r.code ? [['Files', codeLabel(r.code)]] : []),
      // A proxy's record does not say whether it had files.
      ...(type === 'proxy' && !r.folder || r.code?.origin === 'edited' ? [] : [r.code?.publicFolder ? ['Public folder', asText(r.code.publicFolder)] : ['Folder', folderName(r.folder, type)]]),
      ['Published', utc(r.publishedAt)],
      ['Live now', r.live ? 'Yes' : 'No']
    ]
  }
}
// The Domains panel: one row per address with its certificate.
const issuerNames = { letsencrypt: "Let's Encrypt", zerossl: 'ZeroSSL', local: 'Keelstead local', other: 'Other', '': '—' }
const certificateNames = { issued: 'Issued', expiring: 'Expiring soon', invalid: 'Invalid', none: 'Not issued', unknown: 'Unknown' }
const domainFrom = (d) => ({
  Domain: d.domain,
  Issuer: issuerNames[d.issuer],
  Expires: d.expiresAt ? calendarDay(d.expiresAt) : '—',
  Status: certificateNames[d.status]
})
const sizeLabel = (bytes) => {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let n = bytes,
    i = 0
  for (; n >= 1024 && i < units.length - 1; i++) n /= 1024
  return (i && n < 10 ? n.toFixed(1) : Math.round(n)) + ' ' + units[i]
}
// Backups: local encrypted sets; the check is the operator's last verify.
const checkNames = { passed: 'Verified', failed: 'Check failed', unchecked: 'Not checked' }
const recoveryFrom = (b, site) => ({
  id: b.id,
  short: b.id.slice(0, 8),
  name: site.name,
  site: site.id,
  age: minutesSince(b.completedAt),
  size: sizeLabel(b.sizeBytes),
  remote: b.offsite,
  status: checkNames[b.check],
  kept: keptLines(b, !site.id),
  facts: [
    ['Backup ID', b.id],
    ['Created', new Date(b.completedAt).toISOString().slice(0, 16).replace('T', ' ') + ' UTC'],
    ['Size', sizeLabel(b.sizeBytes)],
    ['Location', b.offsite ? 'Local + off-site' : 'Local'],
    ['Status', checkNames[b.check]]
  ],
  note: 'Encrypted archive. Check it with keelstead backup verify ' + b.id + '. The checksum stays on the server.'
})
// Settings: only what Keelstead stores. The value of a secret, images and
// proxy addresses stay on the server.
function settingsInto(site, x) {
  const onOff = (v) => (v ? 'Enabled' : 'Disabled')
  const pending = x.liveMemoryMiB !== null && x.liveMemoryMiB !== x.memoryMiB
  site.stored = x
  site.memoryMiB = x.memoryMiB
  site.settings = {
    'Document root': folderName(x.folder.active, 'php') + ' · Change it in Domain settings',
    'HTTP port': x.port ? String(x.port) : '',
    'Health path': x.healthPath,
    'Configured memory': x.memoryMiB ? x.memoryMiB + ' MiB' + (pending ? ' · Pending' : '') : '',
    'Live limit': x.liveMemoryMiB === null ? 'Unknown' : x.liveMemoryMiB + ' MiB',
    Uploads: onOff(x.uploads) + (x.uploads ? ' · ' + ({ mounted:'Mounted', pending:'Restart or deploy to apply' }[x.mount] || 'Mount unknown') + (x.processMount ? ' · Processes ' + x.processMount : '') : ''),
    'SPA fallback': onOff(x.spa)
  }
  site.runtimeFields = site.type === 2 ? ['Index file', 'SPA fallback'] :
    site.type === 4 ? ['Pinned address'] : [
      ...(site.type === 0 ? ['Engine', 'PHP version', 'Build preset', 'Document root'] : []), 'Uploads', 'Source',
      ...(site.type === 0 ? ['PHP threads', 'Max execution time', 'Max input time',
        'Max input vars', 'Upload limit', 'POST limit', 'PHP directives', 'Page optimization'] : [])
    ]
  site.vars = variablesFrom(x)
}
// Audit trail: fixed codes become words. A person is named as in the filter.
const otherActors = { ...auditActors, server: auditActors.terminal, operator: 'Operator' }
const auditTime = (t) => {
  const d = new Date(t)
  return d.getUTCDate() + ' ' + d.toLocaleString('en-GB', { month: 'short', timeZone: 'UTC' }) + ' ' + d.toISOString().slice(11, 16)
}
function auditFrom(e, domains, people) {
  const action = auditAction(e)
  const target = e.target ? domains[e.target] || 'Site ' + e.target.slice(0, 8) : e.about ? personLabel(e.about) : '—'
  const actor = e.person ? people.find((p) => p.id === e.person.id)?.label || personLabel(e.person) : otherActors[e.actor]
  const facts = [
    ['Event', action],
    ['Target', target],
    ['Actor', actor],
    ['Time (UTC)', e.time.slice(0, 16).replace('T', ' ')],
    ['Outcome', auditOutcome(e)]
  ]
  if (e.revision) facts.push(['Revision', 'r' + e.revision])
  if (e.fingerprint) facts.push(['Key', e.fingerprint])
  if (e.backup) facts.push(['Backup', e.backup])
  if (e.account) facts.push(['SFTP account', e.account])
  if (e.job) facts.push(['Job ID', e.job])
  return { action, target, actor, time: auditTime(e.time), facts }
}

// Storage & backups: whole-server recovery points share the site mapping.
// The off-site address and token stay on the server.
const fullServer = { name: 'Full server' }
const lineageOf = (r) => (r.purgePending ? 'Purge pending' : r.environment === 'staging' ? 'Staging copy' : 'Production')
const diskLabels = {
  images: 'Release images',
  backups: 'Backups',
  static: 'Static files',
  uploads: 'Uploads',
  postgresql: 'PostgreSQL',
  mysql: 'MySQL',
  other: 'Other'
}
function diskFrom(x) {
  if (!x) return []
  const share = (n) => (x.usedBytes ? ((100 * n) / x.usedBytes).toFixed(1) + '%' : '—')
  return x.categories.map((c) => [
    diskLabels[c.name],
    c.sizeBytes === null ? 'Not measured' : sizeLabel(c.sizeBytes),
    c.sizeBytes === null ? '—' : share(c.sizeBytes)
  ])
}

// System services and runtimes from the services read. Controls stay
// dimmed until runtime management is connected.
const serviceLabels = {
  caddy: ['Caddy', 'Web server'],
  postgresql: ['PostgreSQL', 'Database'],
  mysql: ['MySQL', 'Database'],
  docker: ['Docker Engine', 'Containers'],
  agent: ['Keelstead agent', 'Job processing'],
  api: ['Keelstead API', 'Management'],
  sftp: ['File transfer', 'SFTP'],
  network: ['Network isolation', 'Container firewall']
}
const runtimeNames = { php: 'PHP', go: 'Go', node: 'Node.js', python: 'Python' }
function megabytes(n) {
  if (n === null) return '—'
  return n < 2 ** 30 ? Math.max(1, Math.round(n / 2 ** 20)) + ' MB' : (n / 2 ** 30).toFixed(2) + ' GB'
}
function servicesFrom(x) {
  if (!x) return { services: [], engines: [], dbServers: [] }
  const states = { running: 'Running', stopped: 'Stopped', failed: 'Failed', unknown: 'Unknown', active: 'Active', missing: 'Not applied' }
  return {
    dbServers: x.databaseEngines.map((e) => ({ Name: 'Local ' + serviceLabels[e.name][0], Engine: engineLabels[e.engine] })),
    services: x.services.map((v) => ({
      name: serviceLabels[v.name][0],
      desc: serviceLabels[v.name][1],
      version: v.version || '—',
      mem: megabytes(v.memoryBytes),
      on: v.state === 'running' || v.state === 'active',
      state: states[v.state]
    })),
    engines: x.runtimes.map((r) => ({
      Name: runtimeNames[r.runtime],
      Version: r.version,
      Available: r.sites > 0,
      state: r.sites ? 'In use by ' + r.sites + (r.sites === 1 ? ' site' : ' sites') : 'Template ready'
    }))
  }
}

// The server card and metric cards from the host's facts. Address and region
// are not recorded; a reading that was not taken shows a dash.
function serverFrom(x) {
  const gib = (n) => (n / 2 ** 30).toFixed(n < 10 * 2 ** 30 ? 2 : 1)
  const size = (u) => (u ? Math.round(u.totalBytes / 2 ** 30) + ' GB' : '—')
  const cpus = x ? x.cpus + (x.cpus === 1 ? ' vCPU' : ' vCPUs') : '—'
  return {
    serverCard: {
      name: x ? x.hostname || 'This server' : 'This server',
      status: x ? 'Online' : 'Reading…',
      facts: [
        ['System', x ? (x.system === 'ubuntu-24.04' ? 'Ubuntu 24.04 LTS' : 'Unsupported system') : '—'],
        ['Address', 'Not recorded'],
        ['Region', 'Not recorded'],
        ['Hardware', x ? cpus + ' · ' + size(x.memory) + ' RAM' : '—']
      ]
    },
    metricRows: [
      ['CPU usage', 'cpu', '', '%', cpus],
      ['Memory', 'memory-stick', '', 'GB', size(x?.memory)],
      ['Disk usage', 'hard-drive', '', 'GB', size(x?.disk)],
      ['Load average', 'activity', '', '', '1 minute']
    ],
    metricValues: [
      x?.cpuPercent == null ? '—' : x.cpuPercent.toFixed(1),
      x?.memory ? gib(x.memory.usedBytes) : '—',
      x?.disk ? gib(x.disk.usedBytes) : '—',
      x?.load1 == null ? '—' : x.load1.toFixed(2)
    ]
  }
}

// Chart lines from the history's 60 points, in the approved 240 × 52 box:
// one segment per unbroken run, so a gap where nothing was recorded stays
// empty. Like the approved charts, a line fills the box between its lowest
// and highest value, over at least 10 points (1 for load) so a steady
// reading stays a calm line.
const chartKeys = ['cpuPercent', 'memoryPercent', 'diskPercent', 'load1']
function chartRuns(history, i) {
  const values = (history?.points || []).map((p) => (p ? p[chartKeys[i]] : null))
  const shown = values.filter((v) => v !== null)
  const span = Math.max(i === 3 ? 1 : 10, Math.max(...shown) - Math.min(...shown))
  const low = Math.max(0, (Math.max(...shown) + Math.min(...shown)) / 2 - span / 2)
  const runs = []
  let run = null
  values.forEach((v, j) => {
    if (v === null) return (run = null)
    if (!run) runs.push((run = []))
    run.push([(j * 240) / 59, 44 - ((v - low) / span) * 39])
  })
  return runs
}
const fixed = (n) => n.toFixed(2)
function chartLine(runs) {
  return runs
    .map((r) => 'M' + fixed(r[0][0]) + ' ' + fixed(r[0][1]) + (r.length === 1 ? ' h1' : r.slice(1).map(([x, y]) => ' L' + fixed(x) + ' ' + fixed(y)).join('')))
    .join(' ')
}
function chartArea(runs) {
  return runs
    .map((r) => {
      const last = r.length === 1 ? r[0][0] + 1 : r.at(-1)[0]
      return chartLine([r]) + ' L' + fixed(last) + ' 52 L' + fixed(r[0][0]) + ' 52Z'
    })
    .join(' ')
}

// What promotion changes, when the staged release uses another folder.
function stagedFolder(site, release) {
  const f = site.stored?.folder
  if (!f || !release) return ''
  const text = (folder, files) => releaseFolder(folder, files, typeOf(site)) + (files ? ' · ' + filesText(files) : '')
  const next = text(release.folder, release.files)
  return next === text(f.active, f.files) ? '' : next
}
// Never infer readiness from a revision or a successful private launch.
function stagingInto(site, x) {
  site.prepared = x?.baselineId ? { id:x.baselineId, domain:x.stageDomain, policy:x.policyId } : null
  site.migrationPage = 1
  site.migrationSize = 25
  site.migrationTotal = x?.historyTotal || 0
  site.migrationFacts = x?.history || []
  site.sourceDigest = x?.sourceDigest
  site.stageFacts = x?.facts
  const due = x?.deadline ? new Date(x.deadline*1000).toISOString().slice(0,19).replace('T',' ')+' UTC' : ''
  site.expiryState = x?.expiry || 'manual'
  site.lifetime = ({manual:'Manual',renew:'Needs renewing',pending:'Change pending',scheduled:due,blocked:'Blocked · Review required',retiring:'Retirement underway',overdue:'Overdue · Review required'})[site.expiryState]
  site.expiryAlert = ({renew:'renew',blocked:'overdue',overdue:'overdue'})[site.expiryState]
  site.stage = undefined
  site.stagingOf = undefined
  if (x?.environment === 'staging') site.staging = true
  if (x?.production) site.stagingOf = { id: x.production.id, name: x.production.domain }
  const c = x?.copy
  if (!c) return
  site.stage = {
    id: c.id,
    name: c.domain,
    revision: c.revision,
    version: [x.facts?.release?.runtime, x.facts?.release?.digest?.slice(7,19)].filter(Boolean).join(' · '),
    baseline: c.clonedFrom,
    checks: false,
    testing: false,
    mask: c.database === 'separate' ? 'Separate' : 'None',
    uploads: c.uploads ? 'Separate directory' : 'None',
    egress: ({ blocked:'Blocked', 'no-container':'No container' })[x.facts?.egress] || 'Unverified',
    expires: site.lifetime,
    folder: stagedFolder(site, x.facts?.release),
    migration: ({aligned:'No pending migrations',pending:'Migrations pending'})[x.facts?.ledger] || 'Unverified'
  }
}
const minutesSince = (stamp) => (stamp ? Math.max(0, Math.floor((Date.now() - Date.parse(stamp)) / 60000)) : null)

// The approved screens read the review's site shape. Every field the API does not
// supply stays empty: no sample values.
function siteFrom(x) {
  const type = typeIndex[x.type] ?? -1
  const [kind, icon] = types[type] || [x.type, 'box']
  return keepOps(keepRuntimeState({
    id: x.id,
    name: x.domain,
    user: '',
    type,
    kind,
    icon,
    version: x.type === 'php' && /^8\.\d+$/.test(x.phpVersion) ? x.phpVersion : '',
    hue: Math.max(0, type),
    rev: x.revision,
    visibility: x.state === 'public-active' ? 'public' : x.state === 'local-active' ? 'local' : '',
    registered: x.state === 'registered',
    privatePreview: x.private === true,
    privateRecovery: x.restored === true,
    age: minutesSince(x.lastBackupAt),
    php: false,
    container: !['static', 'proxy'].includes(x.type),
    state: stateLabel(x.state),
    created: '',
    runtime: kind,
    stage: null,
    stopped: x.state === 'stopped',
    retired: false,
    env: x.environment === 'staging' ? 'Staging' : 'Production',
    staging: x.environment === 'staging',
    settings: {},
    domains: [{ Domain: x.domain }],
    db: [],
    vars: [],
    redirects: [],
    cache: {},
    security: {},
    blocks: [],
    users: [],
    tasks: [],
    files: [],
    workers: [],
    workerHealth: x.workers,
    expiryAlert: x.expiryAlert,
    cronFailing: x.cronFailing || [],
    certificateExpiresAt: certificateEnd(x.certificateExpiresAt),
    newAddress: validFound(x.newAddress) ? x.newAddress : undefined,
    ciSkipped: x.ci_skipped_commands === true,
    backupFailed: x.backupFailed === true,
    scheduler: false,
    schedulerLabel: 'Unknown',
    releases: [],
    repo: {},
    logs: []
  }))
}

const s = reactive({
  live: true,
  sessionView: 'checking',
  authFailure: '',
  codeStep: false,
  authBusy: false,
  jobPage: null,
  releaseSites: null,
  jobView: 'all',
  jobNumber: 1,
  jobSize: 25,
  jobBusy: false,
  now: Date.now(),
  loading: false,
  siteProblem: '',
  wordpressPage: '',
  canCreateAdmin: false,
  adminCreated: true,
  sites: [],
  jobs: [],
  backups: [],
  paused: false,
  mode: false,
  mobile: false,
  range: 1,
  notice: '',
  read: false,
  login: true,
  register: false,
  expired: false,
  previewEmail: '',
  folder: '/',
  part: '',
  search: '',
  tab: '',
  filter: 'All',
  log: 'Application',
  logNote: '',
  logOlder: false,
  limit: '100',
  day: 'Today',
  role: '',
  alerts: true,
  page: 'Sites',
  sid: 0,
  server: host,
  services: [],
  engines: [],
  firewall: [],
  // Who has an account. See accounts.js.
  roles: [],
  schedules: [],
  destinations: [],
  retired: [],
  disk: [],
  diskNote: 'Measured when the page opened. Shared image layers count once. Other is the rest of the used disk.',
  destinations: [],
  snapshots: [],
  captures: [],
  partners: [],
  activity: [],
  // Sites reach the local PostgreSQL 16 over a mounted Unix socket.
  dbServers: [],
  // The dashboard shows every time in UTC.
  // Panel access is fixed by how Keelstead runs: loopback only, reached
  // through an SSH tunnel, password sign-in, 30-minute idle and 12-hour
  // session limits (internal/agent/auth.go).
  settings: {
    Hostname: 'Reading…',
    'Server region': 'Not recorded',
    'Display name': 'Operator',
    'Time zone': 'UTC',
    'Panel domain': location.hostname,
    'Basic authentication': 'Not used',
    'Tunnel only': 'Enabled',
    'Session timeout': '30 minutes idle · 12 hours at most'
  },
  quotas: {},
  tokens: [],
  alertsConfig: [],
  account: false,
  // The chart range, an index into the model's ranges: 6h first.
  range: 1,
  ...serverFrom(null),
  area: 'sites',
  scenario: '',
  error: null,
  remaining: 0,
  expiry: ''
})

// The approved progress card styles Waiting, Running and Succeeded.
// The live jobs view reaches the console's job views and pages here.
export const jobControls = {}

const aliases = {
  Applications: 'Sites',
  Jobs: 'Activity',
  'Activity log': 'Activity',
  Monitoring: 'Overview',
  Workers: 'Workers & Cron',
  Databases: 'Database'
}

function liveActions({ s, curr, cli, active, tabs, serverNav, serverTabs, open, dismiss, note, jump, centerActiveTab, confirm, modal, validDomain, exists, fsUI, form, editing, inlineAt, unsaved, openFile, leaveFile, auditFilter }) {
  const router = useRouter()
  const route = useRoute()
  const c = useConsole({ allSites: true, accepted: (id, jobId, revision) => follow(id, jobId, revision) })
  provide('deploymentFailure', c.lookupFailure)
  const updates = siteUpdates({ s, c, curr, note, go: (...args) => go(...args), openDialog: (site, action, candidate) => review(site, action, candidate),
    confirm, checkDomain: domain => domainError(domain, validDomain, exists) })
  siteProjects({ s, c, go: (...args) => go(...args) })
  s.projects.wordpressPage = (site, hash, tab) => tab ? go('Settings', site, tab) : router.push({ name: 'site', params: { id: site.id }, hash: '#' + hash })
  siteSetup({ s, c, go: (...args) => go(...args) })
  const data = siteData({ s, c, curr, act: updates.act })
  siteRuntime({ s, c, curr })
  const ops = siteOps({ s, c, curr })
  serverStorage({ s, c, started: (id) => trackAction(id) })
  s.backupPlaces = (a) => (a ? c.backupList.value : c.serverBackups.value)?.destinations || []
  const disk = siteDisk({ s, c, curr, fsUI, editing, note, confirm, form, modal, open, openFile, dismiss, inlineAt, Icon,
    publish: (site) => updates.open(site, 'Files & SSH', { working: true }) })
  ciPage({ s, router })
  rollbackRecovery({ s, c, ...ops })
  sitePhp({ s, c, curr, go: (...args) => go(...args), ...ops })
  stagingFiles({ s, go: (...args) => go(...args), deployment: (...args) => deployment(...args) })
  serverTools({ s, c })
  const accounts = siteAccounts({ s, c, auditFilter, logout: () => c.logout() })
  const access = siteAccess({ s, c, changePassword: () => accounts.open(go) })
  siteNotifications({ s, c, curr })
  const oneClick = site => (site.container || site.type === 2) && !site.staging && !site.privateRecovery && site.rev > 0
  const deployment = (site, verb, ...rest) => ['restart', 'start'].includes(verb) && oneClick(site) ? updates.act(site, verb) : review(site, verb, ...rest)
  const review = (site, verb, candidate, path, serving) => {
    const action = site.staging ? 'stage-' + verb : verb
    const production = site.staging ? site.stagingOf?.id || curr.value?.id : ''
    const files = verb === 'launch' && production ? chosenFiles(production) : null
    const image = verb === 'launch' && production ? chosenImage(production) : ''
    open({
    kind: 'deployment', action, site, candidate, production, files, image, path, serving, title: jobName({ operation: action }),
    send: c.applicationRequest, failure: c.lookupFailure, access: s.access, dropFiles: () => forgetFiles(production), source: () => curr.value?.ops?.source,
    accepted: trackAction
    })
  }
  provide('deploymentAction', deployment)
  function runtimeAction(site, action, runtime={}) {
    if (curr.value?.id !== site.id || site.privateRecovery) return
    if (action === 'force') return cli('Force worker removal', site.name, 'keelstead site worker --help')
    open({ kind:'deployment', action, site, runtime, title:jobName({operation:action}),
      send:c.applicationRequest, failure:c.lookupFailure, accepted:trackAction })
  }
  provide('runtimeAction',runtimeAction)
  async function releaseDetails(site, release) {
    const controller = new AbortController()
    open({ kind: 'confirm', label: 'Done', title: 'Release r' + release.rev, text: 'Reading release…' })
    const dialog = modal.value
    const stop = watch(modal, () => controller.abort(), { flush: 'sync' })
    try {
      const r = await readRelease(site.id, release.rev, controller.signal)
      if (controller.signal.aborted || s.login) return
      dialog.text = ''
      dialog.facts = [
        ...releaseFrom(r, site.name, typeOf(site)).facts,
        ['Artifact', { image: 'Container image', proxy: 'Proxy', static: 'Static snapshot' }[r.kind]],
        ...(r.kind === 'image' ? [['Verified runtime', r.runtime || 'Unknown']] : []),
        ...(r.port ? [['HTTP port', String(r.port)]] : []),
        ...(r.healthPath ? [['Health path', r.healthPath]] : []),
        ...(r.ranWith?.memory ? [['Ran with memory', r.ranWith.memory + ' MiB']] : []),
        ...(r.ranWith?.grace ? [['Ran with grace period', r.ranWith.grace + ' s']] : []),
        ...(r.files ? [['Files served first', filesText(r.files)]] : []),
        ['Digest', r.digest]
      ]
    } catch (error) {
      if (controller.signal.aborted) return
      dialog.text = error.status === 404 ? 'This release is no longer available.' : 'Could not read this release. Close and try again.'
      c.lookupFailure(error)
    } finally {
      stop()
    }
  }
  const shown = (id) => s.sites.find((a) => a.id === id)
  // The text is on the screen, so a question about it is seen.
  const fileShown = () => route.name === 'site' && route.params.id === openFile.value?.site && s.area === 'site' && s.page === 'Files & SSH' && !fsUI.picking
  let parked = null
  window.addEventListener('beforeunload', (e) => { if (parked) e.preventDefault() })

  watch(
    () => [c.session.value, c.canLogin.value, c.busy.value, c.cooldown.value, c.notice.value, c.page.value, c.refused.value, c.twoFactor.value, c.account.value, c.firstAccount.value, c.emailLogin.value, accounts.completing.value],
    () => {
      // The older account first gets its name and email. Until then nothing else opens.
      s.completeAccount = c.session.value && accounts.unnamed()
      s.register = c.firstAccount.value
      s.legacyAccount = !c.emailLogin.value
      s.login = !c.session.value || s.completeAccount
      // A locked view need not have a challenge. Never mount a password
      // form until the server has explicitly returned one.
      // The form stays while it is sent, so a refusal leaves the name and email in it.
      const entering = s.sessionView === 'challenge' && c.busy.value
      s.sessionView = s.completeAccount ? 'challenge' : c.session.value ? 'workspace' : c.canLogin.value || entering ? 'challenge'
        : c.busy.value || !c.notice.value ? 'checking' : 'locked'
      s.retrySeconds = c.cooldown.value
      s.authBusy = c.busy.value || c.cooldown.value > 0 || accounts.completing.value
      s.loading = c.busy.value && !c.page.value
      s.siteProblem = c.busy.value || c.cooldown.value ? '' : c.notice.value
      if (!s.completeAccount) s.authFailure = s.login ? access.signInProblem() : ''
      if (!s.login && document.title === 'Keelstead · Operator console') sync()
      // A text that was not saved when the session ended is there again.
      if (!s.login && parked) {
        openFile.value ??= parked
        parked = null
        if (!fileShown()) note('Your text in ' + openFile.value.title + ' is not saved. It is still open in Files of ' + openFile.value.of + '.')
      }
      if (!s.login && c.notice.value) note(c.notice.value)
      // Signed out: no dialog or record stays on screen behind the sign-in form.
      if (s.login) {
        document.title = 'Keelstead · Operator console'
        if (unsaved()) parked = openFile.value
        openFile.value = null
        dismiss()
        s.mobile = s.account = false
        s.settings.Hostname = 'Reading…'
        s.backups = []
        s.destinations = []
        s.retired = []
        s.activity = []
        s.recovery = s.release = undefined
        s.sites = []
        s.releaseSites = null
        s.jobPage = null
        s.error = null
      }
    },
    { immediate: true }
  )
  watch(c.expires, (v) => (s.expiry = v ? new Date(v).toISOString().slice(11, 16) + ' UTC' : ''))
  // Job history: the console reads a page on the Activity route.
  watch(
    () => [c.jobs.value, c.view.value, c.jobCursors.value, c.jobSize.value, c.busy.value, c.cooldown.value],
    () => {
      if (c.jobs.value) s.jobPage = c.jobs.value
      else if (route.name !== 'activity') s.jobPage = null
      s.jobView = c.view.value
      s.jobNumber = c.jobCursors.value.length
      s.jobSize = c.jobSize.value
      s.jobBusy = c.busy.value || c.cooldown.value > 0
    },
    { immediate: true }
  )
  watch(c.now, (v) => (s.now = v))
  // Activity → Deployments: the server-wide history, grouped by site for the
  // approved release table.
  watch(c.recent, (items) => {
    if (!items) return (s.releaseSites = null)
    const owners = new Map()
    for (const r of items) {
      if (!owners.has(r.environmentId))
        owners.set(r.environmentId, { ...siteFrom({ id: r.environmentId, domain: r.domain, type: r.type, revision: 0, state: '', workers: 'none', lastBackupAt: null }), releases: [] })
      owners.get(r.environmentId).releases.push(releaseFrom(r, r.domain, r.type))
    }
    s.releaseSites = [...owners.values()]
  })
  // Job details are the approved dialog over /jobs/:id. The console reads the
  // job there and keeps it current while it runs.
  function jobFacts(job) {
    return [
      ['Job ID', job.id],
      ...(job.safetyBackup ? [['Verified safety backup', job.safetyBackup]] : []),
      ...(job.committedRevision ? [['Committed revision', 'r' + job.committedRevision]] : []),
      ...(job.pendingFollowUps?.length ? [['Check next', job.pendingFollowUps.join(', ')]] : []),
      ['Site', jobTarget(job)],
      ...(job.person ? [['Actor', personLabel(job.person)]] : []),
      ['Source', sourceName(job.source)],
      ...(job.push?.commit ? [['Commit', asText(job.push.commit, 40) + ' · reported by CI']] : []),
      ...(job.scope === 'site' && job.revision > 0 ? [['Requested revision', 'r' + job.revision]] : []),
      ['Result', jobResult(job.state, job.resultCode, job.operation, job) + (job.acknowledged ? ' · Review acknowledged' : '')],
      // Everything else that deploys has a page of its own for these.
      ...(job.push ? updateView(job, job.domain).steps.map((x) => [x.label, x.note || 'Waiting']) : []),
      ...(job.resultPath ? [['File', asText(job.resultPath)]] : []),
      ['Submitted', job.submittedAt ? utc(job.submittedAt) : 'Unknown'],
      ...(job.startedAt ? [['Started', utc(job.startedAt)]] : []),
      ...(job.finishedAt ? [['Finished', utc(job.finishedAt)]] : []),
      [
        'Wait reason',
        (Object.hasOwn(waitReasons, job.waitCode) ? waitReasons[job.waitCode] : 'Unknown') +
          (job.holdId ? ' · Review hold ' + job.holdId : '')
      ],
      ['Delays later changes', job.blocksLaterChanges ? 'Yes' : 'No']
    ]
  }
  function jobText(job) {
    if (['queued', 'waiting', 'running'].includes(job.state))
      return c.paused.value ? 'Updates paused. Open the job again to refresh it.' : 'Updating automatically.'
    if (job.state === 'switched' && ['activate', 'stage-activate', 'stage-promote', 'restart', 'runtime', 'stage-runtime'].includes(job.operation) && job.committedRevision)
      return 'Traffic switched to revision ' + job.committedRevision + '. Check workers, scheduler and cleanup before acknowledging.'
    if (job.state === 'switched' && job.operation === 'rollback')
      return 'Traffic has moved. Check workers, scheduler and cleanup before acknowledging in the CLI. Rolling back again can restore the failing release.'
    if (job.push && job.next === 'continue')
      return 'The new version passed its private check and waits. Put it online or discard it on Deployments. CI cannot deploy before that.'
    if (job.resultCode === 'scheduler_legacy')
      return 'Run keelstead site scheduler DOMAIN --force --check to review the container. Forced removal can lose a running task.' + (job.state === 'review' ? ' Check the job before acknowledging it.' : '')
    const advice = schedulerDrainAdvice(job.operation, job.resultCode)
    if (advice) return advice + (job.state === 'review' ? ' Check the job before acknowledging it.' : '')
    if (['drain_pending','start_failed'].includes(job.resultCode))
      return 'Check Workers & Cron for outstanding slots. You can reduce the worker count without acknowledging this job.'
    if (job.operation === 'stage-root' && job.state === 'succeeded') return 'The private candidate is ready. Close this and choose Test in staging to switch to the new folder.'
    if (job.state === 'succeeded' && (isDatabase(job.operation) || isVariable(job.operation) && job.stages?.some((x) => x.id === 'restart')))
      return changeView(job).text
    if (job.resultCode === 'database_incomplete') return 'Check the Database tab. Continue setup with the original database name, owner and engine.'
    if (job.operation === 'register' && job.state === 'succeeded' && job.siteActive) return 'Registered, not yet deployed.'
    if (job.state === 'review' && /^(worker|scheduler)-/.test(job.operation))
      return 'Check the saved target and outstanding drains in Workers & Cron. Draining slots can still hold memory and network addresses. Reconcile before acknowledging.'
    if (job.state === 'succeeded' && ['env-set', 'env-unset', 'uploads-enable'].includes(job.operation))
      return 'Saved. Check Settings for pending changes. Restart or deploy to apply them.'
    if (['review', 'switched', 'incompatible'].includes(job.state))
      return 'Operator review required. Check keelstead agent status on the server.'
    if (job.state === 'cancelled') return 'Job cancelled before execution.'
    // The title and Result already say how a finished job ended.
    return ''
  }
  const registered = job => job.operation === 'register' && job.state === 'succeeded' && job.siteActive ? job.environmentId : ''
  // Follow the receipt independently of the current route. Never submit again
  // on a polling error or replace a dialog belonging to another operation.
  function trackAction(id, recoveredSite, processTarget, changed) {
    const target = recoveredSite || modal.value?.site
    const replacing = modal.value?.replacing
    const nextReview = modal.value?.nextReview
    const origin = route.fullPath
    const flight = new AbortController()
    const { signal } = flight
    confirm('Request accepted', 'Waiting for job status…', 'Done', null, {
      receipt: id, tracking: true, facts: [['Job ID', id]], viewJob: () => taskDetails({ id })
    })
    const panel = modal.value
    // Each visible interval owns its reads and timer. An aborted response
    // must not update a resumed dialog, even for the same job.
    let cycle
    const stop = watch(modal, () => {
      flight.abort()
      cycle?.abort()
      stop()
    }, { flush: 'sync' })
    function visibility() {
      cycle?.abort()
      if (document.hidden) {
        panel.tracking = false
        panel.text = 'Updates paused while this tab is hidden.'
        return
      }
      cycle = new AbortController()
      panel.tracking = true
      panel.text = 'Waiting for job status…'
      void poll(cycle.signal)
    }
    function resume() {
      if (signal.aborted) return
      panel.retryRead = null
      document.addEventListener('visibilitychange', visibility, { signal })
      visibility()
    }
    async function poll(signal) {
      try {
        for (let delay = 1000; !signal.aborted; delay = Math.min(delay * 2, 10000)) {
          const job = await request('jobs/' + id, signal)
          if (signal.aborted || origin !== route.fullPath) return
          if (job.id !== id || !validSummary(job)) throw new Failure()
          panel.title = jobName(job) + ' · ' + statusLabel(job.state)
          panel.facts = jobFacts(job)
          panel.commandResult = commandResult(job)
          panel.commandSite = target
          if (job.archiveId) panel.facts.push(['Archive',job.archiveId])
          panel.tracking = !finished(job) && job.state !== 'incompatible'
          panel.text = panel.tracking ? 'Closing this dialog leaves the job running. Find it in Activity.' : jobText(job)
          panel.registered = registered(job)
          // Check again at once after a cancellation, so the dialog reports
          // the recorded result.
          panel.cancelJob = offerCancel(job, visibility)
          if (!panel.cancelJob) panel.askCancel = false
          if (!panel.tracking) {
            panel.error = ''
            document.removeEventListener('visibilitychange', visibility)
            if (s.projects.recover(target, job)) { modal.value = null; return }
            if (processTarget && ['drain_pending','start_failed'].includes(job.resultCode)) {
              const { group, count } = processTarget
              panel.facts.push(['Saved target', group ? group + ' · ' + count : count ? 'Scheduler enabled' : 'Scheduler disabled'])
              if (group) {
                try {
                  const data = await request('environments/' + target.id + '/processes?group=' + encodeURIComponent(group), signal)
                  if (signal.aborted) return
                  const slots = data.groups.find(g => g.group === group)?.slots || []
                  const pending = slots.filter(s => s.state !== 'running').map(s => '#' + s.slot + ' ' + s.state)
                  if (pending.length) panel.facts.push(['Outstanding now', pending.join(', ')])
                } catch (error) {
                  if (signal.aborted) return
                  c.lookupFailure(error)
                }
              }
            }
            if (job.resultCode === 'retirement_pending') panel.text = 'Retirement is incomplete. Open the same retirement action again to review and continue.'
            if (job.state === 'succeeded' && ['retire','stage-retire'].includes(job.operation)) {
              panel.text = replacing ? 'Private copy retired. Prepare a new baseline and confirm a new copy separately.' : 'Retired. The name is available again. Backups and history are retained.'
              if (target?.id === curr.value?.id) {
                const parent = curr.value.stagingOf
                watch(modal, () => { if (!s.login && route.fullPath === origin && !modal.value) go(parent ? 'Staging' : 'Sites', parent) }, { once:true })
                return
              }
            }
            await refreshView()
            if (!signal.aborted && job.state === 'succeeded') {
              if (job.operation.startsWith('stage-expire-')) panel.text = 'Staging retirement · '+curr.value.lifetime
              if (job.operation === 'stage-copy-uploads') panel.text = 'Private files copied. Production stays stopped until you start it again.'
              if (nextReview) panel.text = 'Copy created. '+nextReview+' Review these separately on the Staging tab.'
            }
            if (!signal.aborted) changed?.()
            return
          }
          await sleep(delay, signal)
        }
      } catch (err) {
        if (signal.aborted) return
        document.removeEventListener('visibilitychange', visibility)
        panel.tracking = false
        panel.cancelJob = null
        c.lookupFailure(err)
        panel.text = 'Job accepted. Could not read its status. Check again or open Activity.'
        panel.retryRead = resume
      }
    }
    async function refreshView() {
      if (signal.aborted || origin !== route.fullPath) return
      panel.retryRead = null
      await c.refresh()
      if (signal.aborted) return
      panel.refreshError = !!(c.notice.value || c.cooldown.value)
      if (panel.refreshError) panel.retryRead = refreshView
    }
    resume()
  }
  function offerCancel(job, recheck) {
    if (!job.canCancel || !['queued','waiting'].includes(job.state)) return
    return async (panel) => {
      if (!panel.askCancel) { panel.askCancel=true; return }
      if (panel.cancelling) return
      panel.cancelling=true
      panel.error=''
      const flight=new AbortController()
      const stop=watch(modal,()=>flight.abort(),{flush:'sync'})
      try {
        await c.applicationRequest('job-cancel',job.id,flight.signal,{})
        if (!flight.signal.aborted) {
          panel.cancelJob=null
          panel.text='Job cancelled before execution.'
          if (recheck) recheck()
          else await c.refresh()
        }
      } catch(e) {
        if (!flight.signal.aborted) panel.error=e.code==='conflict'?'The job can no longer be cancelled. Refresh to see its status.':'Cancellation unconfirmed. Check the job or retry.'
      } finally { stop(); panel.cancelling=false }
    }
  }
  watch(c.job, (job) => {
    if (!job || route.name !== 'job') return
    const shown = modal.value?.jobId === job.id ? modal.value : null
    if (shown) {
      // Update in place so focus stays in the open dialog.
      shown.cancelJob = offerCancel(job)
      shown.title = jobName(job) + ' · ' + statusLabel(job.state)
      shown.facts = jobFacts(job)
      shown.commandResult = commandResult(job)
      shown.registered = registered(job)
      shown.text = jobText(job)
      return
    }
    confirm(jobName(job) + ' · ' + statusLabel(job.state), jobText(job), 'Done', () => {}, {
      jobId: job.id, cancelJob:offerCancel(job), registered: registered(job),
      facts: jobFacts(job), commandResult: commandResult(job), commandSite: { id: job.environmentId }
    })
  })
  // Idle or hidden pages stop refreshing: say so in the open dialog.
  watch(c.paused, () => {
    const job = c.job.value
    if (job && modal.value?.jobId === job.id) modal.value.text = jobText(job)
  })
  // Closing job details returns to the jobs list.
  watch(modal, (now, before) => {
    if (before?.jobId && !now && route.name === 'job' && !s.login) void router.replace('/server/activity')
  })
  async function taskDetails(job) {
    if (s.area === 'site' && await s.projects.reopen(curr.value, job)) return
    void router.push('/jobs/' + job.id)
  }
  jobControls.choose = (view) => c.chooseView(view)
  jobControls.page = (n, size) => c.pageJobs(n, size)

  watch(c.server, (facts) => {
    Object.assign(s, serverFrom(facts || null))
    if (facts) s.settings.Hostname = facts.hostname || 'Not a valid hostname'
    describe()
  })
  // What somebody saved about this server, and its addresses.
  function describe() {
    const x = c.serverSettings.value
    if (x?.addresses) Object.assign(s.serverCard, { name: x.display || s.serverCard.name, facts: serverFacts(x) })
  }
  // Each site has its own sources, so a source of one is not kept for another.
  watch(() => s.sid, () => { s.log = 'Application'; s.day = 'Today' })
  watch(c.serverSettings, (x) => {
    if (!x) return
    describe()
    s.recovery = {
      state: x.recovery === 'mounted' ? 'On mounted storage' : 'Download confirmed',
      command: 'keelstead recovery status\nkeelstead recovery verify --help'
    }
    s.release = {
      version: x.version,
      channel: x.version.includes('-') ? 'Preview' : 'Stable',
      inventory: String(x.inventorySchema),
      queue: String(x.queueSchema),
      note: 'Upgrade on the server with a verified full backup. Dashboard upgrades are not connected yet.'
    }
  })
  watch(c.services, (list) => Object.assign(s, servicesFrom(list || null)))
  watch(c.serverBackups, (x) => {
    if (!x) return
    s.backups = [...s.backups.filter((b) => b.site), ...x.items.map((b) => recoveryFrom(b, fullServer))]
    s.retired = x.retired.map((r) => ({
      id: r.id,
      name: r.domain,
      kind: types[typeIndex[r.type]]?.[0] ?? r.type,
      rev: 0,
      lineage: lineageOf(r),
      command: 'keelstead site purge ' + r.id,
      reason: 'A read-only preview: it lists what a purge would remove and any blockers. It never removes anything.' + keptFolders(r)
    }))
  })
  watch(c.storage, (usage) => (s.disk = diskFrom(usage || null)))
  watch([c.audit, c.page], ([list, page]) => {
    if (!list) return
    const domains = Object.fromEntries((page?.items || []).map((x) => [x.id, x.domain]))
    const people = auditPeople(list.people)
    s.activity = list.items.map((e) => auditFrom(e, domains, people))
  })
  // The model's ranges match the API's: a pick loads that range.
  watch(
    () => s.range,
    (i) => {
      c.chooseRange(historyRanges[i])
      // A busy console refuses the pick: show the range on screen.
      if (c.range.value !== historyRanges[i]) s.range = historyRanges.indexOf(c.range.value)
    }
  )
  watch(c.range, (r) => (s.range = historyRanges.indexOf(r)))
  // When each item of the list was read. Loading more keeps the first ones.
  const listed = new WeakMap()
  watch(c.page, (page) => {
    s.moreSites = !!page?.nextCursor
    for (const x of page?.items || []) if (!listed.has(toRaw(x))) listed.set(toRaw(x), Date.now())
    if (page) s.sites = page.items.map((x) => Object.assign(siteFrom(x), { listedAt: listed.get(toRaw(x)) }))
  })
  // A site's detail read replaces the list's summary of its workers.
  watch(c.site, (detail) => {
    if (!detail) return
    const site = siteFrom({ ...detail, workers: 'none' })
    // Worker commands stay on the server: the group shows without one.
    site.workers = detail.workers.map((w) => ({ Group: w.group, Replicas: w.desired, Running: w.unknown ? "Unknown" : w.running, Timeout: w.drainSeconds }))
    site.scheduler = detail.schedulerState !== 'disabled'
    site.schedulerLabel = statusLabelOf(detail.schedulerState)
    Object.assign(site, restoreFrom(site.name, detail.recovery, site.privatePreview))
    if (detail.recovery?.suspended?.some((g) => g.role === 'scheduler') && !site.scheduler) site.schedulerLabel = 'Suspended'
    site.releases = (c.releases.value || []).map((r) => releaseFrom(r, detail.domain, detail.type))
    site.staticConfig = staticNow(site.releases)
    if (c.domains.value) site.domains = c.domains.value.map(domainFrom)
    site.db = (c.databases.value || []).map(databaseFrom)
    const kept = c.backupList.value
    // Whole-server entries stay: the server read owns them.
    s.backups = [...(kept?.items || []).map((b) => recoveryFrom(b, site)), ...s.backups.filter((b) => !b.site)]
    if (c.settings.value) settingsInto(site, c.settings.value)
    stagingInto(site, c.staging.value)
    site.privateRecovery = !!detail.recovery?.private
    Object.assign(site, siteLimit(detail.disk))
    site.detailLoaded = true
    delete site.workerHealth
    const at = s.sites.findIndex((a) => a.id === detail.id)
    site.capture = s.sites[at]?.capture
    // Only the list knows which jobs keep failing and when a certificate ends.
    site.cronFailing = s.sites[at]?.cronFailing || []
    site.certificateExpiresAt = s.sites[at]?.certificateExpiresAt || ''
    site.listedAt = s.sites[at]?.listedAt
    if (at < 0) s.sites.push(site)
    else s.sites[at] = site
    ask()
  })
  // The detail arrives a moment before loading ends: ask once it has.
  watch(c.busy, (busy) => busy || ask())
  // What a restore left to do, from stored state only. Rows join Worker
  // groups; the note and commands go on the Restore tab.
  function restoreFrom(name, r, own) {
    if (!r) return {}
    const notes = []
    const steps = []
    // A private site has no public name to return to.
    if (own && r.private) notes.push('Restored copy of ' + r.publicName + '. Only you can open it until you put it online.')
    else if (r.private) {
      notes.push('Private recovery copy of ' + r.publicName + '. Public traffic is unchanged until cutover.', cutoverNotes[r.cutover])
      if (r.cutover === 'stop_web') steps.push('keelstead site stop ' + name)
      steps.push('keelstead backup cutover ' + name + ' --check')
    }
    const target = r.private ? r.publicName : name
    const saved = r.suspended
    const workers = (saved || []).filter((g) => g.role === 'worker')
    if (saved === null) notes.push('Saved workers could not be read. List them on the server.')
    else if (saved.length)
      notes.push(
        'Kept off after the restore: ' +
          [...workers.map((g) => g.group + ' (' + g.replicas + (g.replicas === 1 ? ' worker' : ' workers') + ')'), ...(workers.length < saved.length ? ['scheduler'] : [])].join(', ') +
          '. ' +
          (own && r.private ? 'Put the site online, then resume them on the server.' : r.private ? 'Resume them after cutover.' : 'Review and resume them on the server.')
      )
    if ((saved === null || saved.length) && !(own && r.private)) {
      if (r.private) steps.push('# After cutover:')
      steps.push('keelstead site worker ' + target + ' --suspended')
      for (const g of workers) if (g.state === 'suspended') steps.push('keelstead site worker ' + target + ' --group=' + g.group + ' --resume')
      if (workers.length < (saved || []).length) steps.push('keelstead site scheduler ' + target + ' --status')
    }
    return {
      suspended: workers.map((g) => ({ Group: g.group, Replicas: g.replicas, Running: 0, Timeout: g.drainSeconds, State: g.state === 'suspended' ? 'Suspended' : 'Name in use' })),
      restoreNote: notes.join(' '),
      restoreSteps: steps.join('\n')
    }
  }

  function statusLabelOf(state) {
    return state === 'disabled' ? 'Disabled' : human(state)
  }

  // Backups use the console's flow: one saved request per site in this tab,
  // the same request ID on retry, and the live revision checked on the server.
  let asking = ''
  function archiveAction(a, action, archiveId, changed, offsite=false) {
    if (a && (a.id!==curr.value?.id || a.privateRecovery)) return
    const site = a || { name: 'SERVER', id: '', rev: 0 }
    open({kind:'deployment',action,site,offsite,places:s.backupPlaces(a),archive:{archiveId,server:!a},title:jobName({operation:action}),
      send:c.applicationRequest, failure:c.lookupFailure, accepted:id=>trackAction(id, a, undefined, changed) })
  }
  provide('archiveAction', archiveAction)
  function backup(a) {
    if (!a) return archiveAction(null,'host-backup')
    if (a.all) return note('Not connected yet')
    asking = a.id
    // Changing tab closes open dialogs: ask once the Backups tab is showing.
    if (s.sid !== a.id || s.page !== 'Backups') void go('Backups', a).then(ask)
    else ask()
  }
  function ask() {
    const d = c.site.value
    const a = d && shown(d.id)
    // While the site's details load, the request waits for them.
    if (!asking || !a || asking !== d.id || s.sid !== d.id || c.busy.value) return
    asking = ''
    if ((a.capture && !a.capture.done) || s.error || c.backup.intent.value) return
    const places = s.backupPlaces(a)
    confirm(
      'Back up ' + d.domain + '?',
      'This backup can delay later changes to this site. It runs in the background, even if you sign out.',
      'Start backup',
      ({ Destination }) => Destination === onlyHere ? c.confirmBackup(d.id, d.revision) : elsewhere(d, places, Destination),
      {
        fields: [['Destination', backupPlaces(places)]], values: { Destination: onlyHere },
        facts: [
          ['Domain', d.domain],
          ['Environment ID', d.id],
          ['Live revision', 'r' + d.revision],
          ['Scope', 'This site only'], ['Includes','Database and uploads when configured']
        ]
      }
    )
  }
  // A backup that also goes to a destination has its own review.
  async function elsewhere(d, places, name) {
    try {
      const jobId = await backupElsewhere(c, d, places, name)
      if (!s.login) follow(d.id, jobId, d.revision)
    } catch (e) {
      if (!s.login) note(e.text)
    }
  }
  // Follow an accepted job on its site's Backups tab until it finishes.
  let following, followed
  function unfollow() {
    following?.abort()
    const a = shown(followed)
    // A recovered request resumes the card when the site is opened again.
    if (a?.capture && !a.capture.done) a.capture = null
    following = followed = undefined
  }
  function follow(id, jobId, revision) {
    unfollow()
    const flight = new AbortController()
    following = flight
    followed = id
    const a = shown(id)
    if (a) a.capture = { id: jobId, revision, state: 'Waiting', done: false }
    // Tab storage refused the job: the card keeps its ID on screen instead.
    let kept = false
    void (async () => {
      for (let delay = 2000; !flight.signal.aborted; delay = Math.min(15000, delay * 1.5)) {
        try {
          const job = await request('jobs/' + jobId, flight.signal)
          if (job.id !== jobId || job.environmentId !== id || !validSummary(job)) throw new Failure()
          const done = finished(job)
          await c.backup.observe(job, flight.signal)
          if (c.backup.issue.value.startsWith('Job accepted.')) {
            kept = true
            c.backup.issue.value = ''
          }
          const site = shown(id)
          if (site)
            site.capture = {
              id: jobId,
              revision: job.revision,
              state: jobLabel(job.state),
              done,
              summary:
                done && job.state !== 'succeeded'
                  ? jobResult(job.state, job.resultCode)
                  : kept
                    ? 'Job accepted. Keep this job ID: this tab could not save it.'
                    : ''
            }
          if (done) {
            if (job.state === 'succeeded' && s.sid === id) void c.refresh()
            return
          }
        } catch (err) {
          if (flight.signal.aborted) return
          c.lookupFailure(err)
          if (err instanceof Failure && [401, 403, 404].includes(err.status)) return
        }
        await sleep(delay, flight.signal)
      }
    })()
  }
  watch(
    () => s.sid,
    (id) => {
      if (followed && id !== followed) unfollow()
    }
  )
  // A saved request recovered for this site: a job still running, or a
  // request whose acceptance is unknown.
  watch(c.backup.intent, (intent) => {
    if (intent?.jobId && intent.environmentId === s.sid) follow(intent.environmentId, intent.jobId, intent.revision)
  })
  const problems = {
    blocked: ['Backup paused', 'I checked history'],
    retry: ['Backup not confirmed', 'Retry same request'],
    409: ['Live revision changed', 'Review new revision'],
    429: ['Backup cooldown', ''],
    issue: ['Backup not started', 'Dismiss']
  }
  watch(
    () => [c.backup.issue.value, c.backup.blocked.value, c.backup.intent.value, c.backup.wait.value, c.site.value, s.sid],
    () => {
      const b = c.backup
      const id = c.site.value?.id
      const unconfirmed = b.intent.value && !b.intent.value.jobId
      const key =
        id !== s.sid
          ? ''
          : b.blocked.value
            ? 'blocked'
            : unconfirmed
              ? 'retry'
              : b.wait.value
                ? '429'
                : b.issue.value.startsWith('Revision r')
                  ? '409'
                  : b.issue.value
                    ? 'issue'
                    : ''
      s.remaining = b.wait.value
      if (!key) return (s.error = null)
      const text =
        key === 'retry'
          ? 'We couldn’t confirm whether the server received this request. Retrying the same request won’t start a second backup.'
          : key === '429'
            ? 'This site was backed up recently. Wait before starting another backup.'
            : b.issue.value
      s.error = {
        key,
        site: id,
        copy: [problems[key][0], text, problems[key][1]],
        request: b.intent.value?.key,
        requested: Number(b.issue.value.match(/^Revision r(\d+)/)?.[1] ?? NaN) || undefined
      }
    },
    { immediate: true }
  )
  function resolveError() {
    const e = s.error
    const d = c.site.value
    if (!e || !d) return
    if (e.key === 'blocked') return c.backup.discard(d.id)
    if (e.key === 'retry') {
      const intent = c.backup.intent.value
      return confirm(
        'Retry this backup request?',
        'Keelstead will reuse the original request ID. If accepted earlier, the same job will open.',
        'Retry request',
        () => c.confirmBackup(d.id, intent.revision, intent),
        {
          facts: [
            ['Domain', d.domain],
            ['Environment ID', d.id],
            ['Requested revision', 'r' + intent.revision],
            ['Scope', 'This site only'], ['Includes','Database and uploads when configured']
          ]
        }
      )
    }
    c.backup.issue.value = ''
    // Ask about the new revision without waiting for the card to clear.
    s.error = null
    if (e.key === '409') backup(shown(d.id))
  }

  function sync() {
    const [hash, part] = /^#deployments\/ci(\/commands)?$/.test(route.hash) ? ['deployments', route.hash] : [decodeURIComponent(route.hash.slice(1)), '']
    s.ci.page = route.name === 'site' && !!part && s.rights?.manage !== false
    s.ci.focus = part.endsWith('/commands')
    s.ci.dialog = null
    s.sid = route.name === 'site' ? String(route.params.id) : 0
    s.area = route.name === 'site' ? 'site' : ['server', 'activity', 'job'].includes(route.name) ? 'server' : 'sites'
    if (route.name === 'sites' && (hash === 'add-site' || hash.startsWith('add-site/'))) {
      s.area = 'add-site'
      s.page = 'Add site'
    } else if (s.area === 'site' && /^deploy-update(\/|$)/.test(hash)) {
      s.area = 'update'
      s.page = 'Deploy update'
    } else if (s.area === 'site' && wordpressPage(hash)) {
      s.area = 'wordpress'
      s.page = { Plugins: 'Add a plugin', Themes: 'Add a theme' }[wordpressPage(hash)] || 'Deploy update'
      s.wordpressPage = wordpressPage(hash)
    } else if (s.area === 'site') ({ page: s.page, part: s.part } = pageOf(hash, curr.value))
    else if (s.area === 'server') {
      const [page, tab] = route.name === 'server' ? hash.split('/') : ['activity', hash]
      s.page = serverNav.find(([p]) => sl(p) === page)?.[0] || 'Overview'
      s.tab = serverTabs.value.find((t) => sl(t) === tab) || serverTabs.value[0] || ''
    } else s.page = 'Sites'
    if (s.area !== 'site') s.part = ''
    s.folder = '/'
    s.log = 'Application'
    s.search = ''
    const site = active.value.find((a) => a.id === s.sid)
    document.title = s.login ? 'Keelstead · Operator console' : (site ? site.name + ' · ' + s.page : s.page) + ' · Keelstead'
    dismiss()
    if (!unsaved()) openFile.value = null
    nextTick(centerActiveTab)
  }
  // The first sync waits for start: the model's dimmed-button check is not
  // ready while the source's actions are being created.
  watch(() => route.fullPath, () => {
    s.mobile = s.account = s.accountOpen = false
    sync()
  })
  // An address of a page that the role does not have.
  watch(() => [s.login, s.area, s.rights], () => {
    const r = s.rights
    if (s.login || !r) return
    if (s.area === 'add-site' && !r.add) void go()
    else if (s.area === 'update' && r.readOnly || s.area === 'wordpress' && !r.manage) void go('Overview', { id: s.sid })
  })
  // A text that is not saved asks before another page opens. The question needs
  // the text on the screen. Anywhere else it only waits.
  router.beforeEach((to, from) => {
    if (to.fullPath === from.fullPath || s.login || !unsaved() || !fileShown()) return
    leaveFile(() => router.push(to.fullPath))
    return false
  })
  // Replacing a site's details creates a fresh tab array. Only a real
  // navigation or changed tab set should dismiss the result dialog.
  watch(() => tabs.value.join('|'), () => s.area === 'site' && sync())

  function go(page = 'Sites', a = null, tab = '') {
    s.accountOpen = false
    page = aliases[page] || (page === 'Backups' && !a ? 'Storage & backups' : page)
    if (a) tab ||= pageNamed(page).part
    if (a)
      return router
        .push({ name: 'site', params: { id: a.id }, hash: page === 'Overview' ? '' : '#' + addressOf(page) })
        .then(() => tab && nextTick(() => jump(tab)))
    if (page === 'Sites') return router.push('/environments')
    if (page === 'Activity') return router.push({ path: '/server/activity', hash: tab ? '#' + sl(tab) : '' })
    return router.push({ path: '/server', hash: '#' + sl(page) + (tab ? '/' + sl(tab) : '') })
  }
  const { submit: signIn, back: signInBack } = createSignIn({ c, s })
  const login = (form) => s.completeAccount ? accounts.complete(form) : s.register ? accounts.enter(form) : signIn(form)
  async function shortcut(summary, verb, release) {
    const power = verb !== 'launch'
    const flight = new AbortController()
    const path = route.fullPath
    const reset = watch([modal, () => route.fullPath, () => s.login], () => flight.abort(), {flush:'sync'})
    try {
      const data = await environment(summary.id, flight.signal)
      if (s.login || path !== route.fullPath || data.domain !== summary.name || flight.signal.aborted) return
      const site = siteFrom(data)
      if (verb === 'launch' && (oneClick(site) || site.type === 4 && !site.staging && site.rev > 0) && !data.recovery?.private) return updates.open(site, undefined, release ? { release } : undefined)
      if (site.staging || data.recovery?.private || (power && !site.container && site.type !== 2) || (!power && site.type === 2 && !site.rev) || (verb === 'restart' && site.stopped))
        return go('Deployments', site)
      deployment(site, verb === 'power' ? (site.stopped ? 'start' : 'stop') : verb)
    } catch (err) {
      if (!flight.signal.aborted) { c.lookupFailure(err); note('Could not check this site. Refresh and try again.') }
    } finally { reset() }
  }
  async function showDestination(site) {
    if (curr.value?.id !== site.id || site.type !== 4) return
    const flight = new AbortController()
    confirm('Live destination', 'Reading approved destination…', 'Done', null)
    const panel = modal.value
    const reset = watch([modal, curr], () => flight.abort(), {flush:'sync'})
    try {
      const { active } = await readSources(site.id, flight.signal)
      if (flight.signal.aborted) return
      panel.text = active ? '' : 'No verified active destination.'
      if (active) panel.facts = [['Domain', site.name], ['Upstream URL', active.url], ['Pinned address', active.address]]
    } catch (err) {
      if (!flight.signal.aborted) { panel.text = 'Could not verify this destination.'; c.lookupFailure(err) }
    } finally { reset() }
  }
  function application(action, site) {
    open({
      kind: 'application', title: 'Roll back release',
      site, action, send: c.applicationRequest,
      accepted: trackAction
    })
  }
  return {
    deploy: (site, release) => shortcut(site, 'launch', release),
    stopSite: site => shortcut(site, 'power'),
    restartSite: site => shortcut(site, 'restart'),
    siteProgress: (site, result) => result.setup ? router.push('/environments#add-site/progress/' + result.job) : result.update ? router.push({ name: 'site', params: { id: site.id }, hash: '#deploy-update/' + result.job }) : taskDetails({ id: result.job }),
    publishSite: site => updates.publish(site),
    showDestination,
    sourceSettings(site) {
      const enabled = (!site.staging || site.stagingOf) && !site.privateRecovery && site.type !== 2
      return { config: 'Release source', fields: [['Source', site.container ? 'Approved image repository' :
        site.type === 2 ? 'Private static bundle' : 'Approved upstream']],
        tip: site.type === 2 ? 'Check a ZIP or a commit with Deploy.' : 'Review approved sources in the deployment panel.',
        attrs: enabled ? {} : { disabled:true, 'aria-disabled':'true', title:'Not connected yet' },
        edit: () => enabled && deployment(site, site.container ? 'approve-repository' : 'approve-origin') }
    },
    checkCapture(site) {
      if (site.id === followed && site.capture && !site.capture.done) follow(site.id, site.capture.id, site.capture.revision)
    },
    checkConnection: () => c.refresh(),
    // The Runtime panel edits through s.runtime. These are its other facts.
    runtimeSettings: (site, spec) => spec,
    create: () => router.push('/environments#add-site'),
    rollback: site => application('rollback', site),
    go,
    login,
    accountEdit: () => accounts.open(go),
    logout: () => fileShown() ? leaveFile(() => c.logout()) : c.logout(),
    loadMoreSites: c.moreSites,
    pageMigrations(a, n, size) {
      c.pageMigrations(a.id, n, size, page => {
        if (curr.value !== a || s.login) return
        a.migrationFacts = page.history || []
        a.migrationPage = n
        a.migrationSize = size
        a.migrationTotal = page.historyTotal || 0
      })
    },
    switchAuth() {},
    signInBack,
    backup, archiveAction,
    exportAudit() {
      open({kind:'auditExport',title:'Export audit history',read:c.auditRequest,send:c.applicationRequest})
    },
    logs: () => [],
    olderLogs: () => ops.olderLogs(),
    ...data,
    setupDestination() {
      cli(
        'Off-site destination',
        'Off-site collection',
        'sudoedit /etc/keelstead/offsite.json\nkeelstead backup push "$BACKUP_ID"',
        'Use an HTTPS collection outside this server, as set out in the backup and recovery guide. Keep the file root-owned with mode 0600. Push one backup to test it.'
      )
    },
    resolveError,
    taskDetails,
    releaseDetails,
    start: sync,
    // Current readings, and the chosen range's minute-by-minute history.
    metricVal: (i) => s.metricValues[i],
    metricData: (i) => chartLine(chartRuns(c.metricHistory.value, i)),
    metricArea: (i) => chartArea(chartRuns(c.metricHistory.value, i)),
    changeStage(a, test = false) {
      if (!a.staging && !a.stage) return go('Staging', a)
      const st = a.staging ? a : { ...a, id:a.stage.id, name:a.stage.name, rev:a.stage.revision, staging:true, memoryMiB:a.stageFacts?.memoryMiB }
      if (test === true && a.stageFacts?.candidate) return deployment(st, 'activate', a.stageFacts.candidate)
      if (test === 'save' && (a.type === 2 ? chosenFiles(a.staging ? a.stagingOf?.id : a.id) : !a.stageFacts?.candidate)) return deployment(st, 'launch')
      return go('Deployments', st)
    },
    retire(a) { if (!a.privateRecovery) deployment(a,'retire') },
    dropStage(a) {
      deployment({ id:a.stage.id, name:a.stage.name, rev:a.stage.revision, staging:true },'retire')
    },
    clone(a, op, _name, _migrate, serving, _image, files) {
      if (files) return s.projects.tryInStaging(a, files, serving)
      op ||= 'stage-prepare'
      if (!a.stage) return deployment(a, op)
      deployment({ id:a.stage.id, name:a.stage.name, rev:a.stage.revision, staging:true },'retire')
      modal.value.replacing = true
      modal.value.title = 'Replace private copy'
    },
    promote(a) {
      if (!a.stage?.checks) return
      deployment(a,'stage-promote')
      modal.value.promoting = true
      modal.value.checkedPlan = a.stage.checkedPlan
    },
    testStage(a) {
      a.stage.checks = false
      a.stage.testing = true
      deployment(a,'stage-promote')
      const dialog = modal.value
      dialog.title = 'Run checks'
      const stop = watch(modal, () => { a.stage.testing = false; stop() }, { flush:'sync' })
    },
    // Domain settings: a folder is saved as a private staging candidate.
    directory: reactive({
      drafts: {},
      get type() { return typeOf(curr.value) },
      get control() {
        const a = curr.value
        // The saved folder comes with the settings, which this role cannot read.
        if (s.rights?.manage === false) return { editable: false, value: '', note: denied, next: '', command: '' }
        return folderControl({ type: this.type, revision: a.rev, staging: !!a.staging, private: !!a.privateRecovery, stopped: a.stopped,
          copy: !!a.stage, candidate: a.staging ? a.stageFacts?.candidate || null : null,
          folder: a.stored?.folder || null, loading: c.busy.value })
      },
      get locked() { return !this.control.editable },
      get note() { return this.control.note },
      get command() { return this.control.command.replace('DOMAIN', curr.value.name).replace('=N', '=' + curr.value.rev) },
      get next() {
        const label = { staging: 'Change on staging', copy: 'Create a staging copy' }[this.control.next]
        return label && { label, go: () => this.control.next === 'copy' ? go('Staging', curr.value) : go('Settings', { id: curr.value.stage.id }) }
      },
      proxy: false,
      pending: false,
      portError: '',
      portLocked: true,
      get browseReason() { return this.locked ? '' : disk.picker.reason },
      get browseAttrs() { return s.rights?.manage === false ? { disabled: true, title: denied } : disk.picker.ready ? {} : { disabled: true, title: 'Reading the folders…' } },
      get selected() { return this.at(disk.picker.folder, true) },
      get service() { return serviceSite(curr.value) },
      // Live sites leave php unset (no version to show); PHP is type 0.
      get label() {
        return { 0: 'Root directory', 4: 'Files directory' }[curr.value.type] ?? targetLabel(curr.value)
      },
      get candidate() { return folderName(curr.value.stageFacts?.candidate?.folder || '', this.type) },
      get placeholder() { return folderName('', this.type) },
      get draft() { return this.locked ? this.control.value : this.drafts[curr.value.id] ?? this.control.value },
      set draft(value) { if (!this.locked) this.drafts[curr.value.id] = value },
      get changed() { return !this.locked && this.draft !== this.control.value },
      get error() { return this.changed ? folderProblem(this.draft) : '' },
      get resolved() { return this.at(this.draft, this.changed) },
      // The overview never shows a folder that is only typed.
      get live() { return this.at(this.control.value, false) },
      at(folder, changed) {
        const f = curr.value.stored?.folder
        if (!f || !curr.value.rev) return ''
        if (this.type === 'proxy' && !f.files) return 'Every request goes to the application.'
        const place = folderPlace(this.type, f.base, folder)
        return this.type === 'proxy' ? place + ' first' + (changed ? '' : ' · ' + filesText(f.files)) : place
      },
      get advice() {
        if (this.type === 'proxy') return 'Choose the folder of files sent before the application. Leave it empty for the whole bundle.'
        return (!['php', 'static'].includes(this.type) ? 'Choose the folder the application starts in, such as web.' : 'Choose the folder visitors should access, such as public.') +
          (this.type === 'static' ? ' Leave it empty for the whole bundle.' : ' Leave it empty for the image’s own folder.')
      },
      get port() { return curr.value.settings['HTTP port'] || '' },
      set port(_) {},
      reset() { delete this.drafts[curr.value.id] },
      async browse() {
        await go('Files & SSH', curr.value)
        await disk.picker.open(this.draft || '.')
      },
      async finish(select) {
        if (select) this.draft = disk.picker.folder
        await go('Settings', curr.value)
        await nextTick()
        document.getElementById('siteRoot')?.focus()
      },
      save() {
        const a = curr.value
        if (!this.changed || this.error) return
        // Keep the typed folder until a candidate exists, so a refusal or a
        // failed job can be corrected.
        open({ kind: 'deployment', action: 'stage-root', site: a, folder: this.draft, title: jobName({ operation: 'stage-root' }),
          send: c.applicationRequest, failure: c.lookupFailure,
          accepted: id => trackAction(id, a, undefined, () => { if (curr.value?.id === a.id && a.id && curr.value.stageFacts?.candidate) delete this.drafts[a.id] }) })
      }
    }),
    fm: disk.fm,
    fileActions: disk.fileActions,
    openSite: async (a) => {
      const problem = await openSite(c.applicationRequest, a)
      if (problem && !s.login) note(problem)
    },
    openAdmin: async (a) => {
      const problem = await openSite(c.applicationRequest, a, window, true)
      if (problem && !s.login) note(problem)
    },
    openLogin: async (a, administrator) => {
      const problem = await openLogin(c.applicationRequest, a, administrator)
      if (problem && !s.login) note(problem)
    },
    uuid: (id) => id
  }
}

// What the management API connects today. Every other page, tab and panel shows
// "Not connected yet" rather than sample or empty content.
const connected = {
  site: ['Overview', 'Staging', 'Deployments', 'Domains', 'Database', 'Environment', 'Workers & Cron', 'Files & SSH', 'Backups', 'Logs', 'Settings'],
  server: {
    Overview: ['Summary'],
    Services: ['System services', 'Runtimes'],
    Security: ['Panel access'],
    Users: ['Users & roles'],
    Settings: ['General', 'Recovery', 'Updates', 'Database servers', 'Integrations', 'CI access'],
    'Storage & backups': ['Disk usage', 'Server recovery points', 'Schedules', 'Destinations', 'Restore', 'Retired sites'],
    Activity: ['Jobs', 'Audit trail', 'Deployments']
  },
  panels: ['System services', 'Runtimes', 'Disk usage', 'Server recovery points', 'Destinations', 'Retired sites', 'Panel access', 'Users & roles', 'Audit trail', 'General', 'Recovery', 'Updates', 'Database servers', 'CI access', 'Release history', 'Build settings', 'Commands', 'Migrations', 'Deployments', 'Names and certificates', 'Databases', 'Database users', 'Worker groups', 'Scheduler', 'Cron jobs', 'Recovery points', 'Schedules', 'Restore', 'Runtime', 'Variables', 'SSH & SFTP']
}

export default { s, host, actions: liveActions, connected }
