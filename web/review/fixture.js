import {proxyInfo} from './proxy.js'
// In-memory operator session. This module is excluded from the installed dashboard.
import { sampleDatabase, databaseSnapshot } from './databases.js'
import { reactive } from 'vue'
import { types, rows, servers, versions } from '../dashboard/data.js'
import { calendarDay } from '../dashboard/model.js'

const certificate = (days) => ({ Issuer: "Let's Encrypt", Expires: calendarDay(Date.now() + days * 86400000), Status: 'Issued' })
const host = 'prod-01'
let seq = 100
const newID = () => ++seq
function site(name, type, rev, age, count, title, hue = type % 8) {
  const [kind, icon, , version] = types[type]
  const container = ![2, 4].includes(type),
    php = type === 0
  const now = new Date().toISOString().slice(0, 10)
  const base = name.split('.')[0].replaceAll('-', '_')
  return {
    id: newID(),
    name,
    user: base,
    type,
    kind,
    icon,
    version,
    hue,
    rev,
    age,
    php,
    container,
    state: 'Running',
    created: now,
    runtime: php ? 'FrankenPHP' : kind,
    stage: null,
    stopped: false,
    retired: false,
    env: 'Production',
    settings: {
      'Health path': '/health',
      'HTTP port': '8080',
      'Memory limit': '256 MB',
      ...(type === 4
        ? { Upstream: 'https://origin.example' }
        : { 'Root directory': php || type === 2 ? 'public' : '.' }),
      'Grace period': '30 seconds',
      'Max execution time': '30',
      'Upload limit': '64 MB',
      'PHP threads': '2',
      'Max input vars': '1000',
      'POST limit': '64 MB',
      'Max input time': '60',
      'PHP directives': 'display_errors = Off',
      'Pinned address': '192.0.2.17',
      'SPA fallback': 'Disabled',
      'Index file': 'index.html',
      'Page optimization': 'Disabled',
      'Build preset': 'Generic PHP',
      Source: 'ghcr.io/demo/' + base
    },
    domains: [{ Domain: name, ...certificate(74) }],
    db: count ? [sampleDatabase(base, { php, sizeBytes: (count > 2 ? 1434 : 325) * 1048576 })] : [],
    vars: container
      ? [
          { name: 'APP_ENV', value: 'production', secret: false, hidden: false, pending: false },
          { name: 'APP_KEY', value: null, secret: true, hidden: false, pending: false },
          { name: 'LOG_LEVEL', value: null, secret: false, hidden: true, pending: false }
        ]
      : [],
    redirects: [{ Source: '/home', Destination: '/', Code: '308' }],
    cache: {
      Engine: 'Disabled',
      Lifetime: '30 minutes',
      'Excluded paths': '/admin, /login',
      'Tag prefix': base,
      'Excluded parameters': 'utm_source'
    },
    security: {
      'Basic authentication': 'Disabled',
      'Cloudflare only': 'Disabled',
      'Bot filtering': 'Disabled',
      'IP exceptions': 'None'
    },
    blocks: [],
    users: [],
    tasks: count
      ? [{ Task: 'Refresh reports', Schedule: 'Daily', Command: './bin/reports', Status: 'Enabled' }]
      : [],
    files: [
      { Name: 'uploads', Type: 'Folder', Size: '—', Permissions: '0750', Path: '/' },
      { Name: 'public', Type: 'Release', Size: '42 MB', Permissions: '0550', Path: '/' },
      { Name: 'banner.webp', Type: 'Image', Size: '182 KB', Permissions: '0640', Path: '/uploads' },
      { Name: 'index.html', Type: 'Release', Size: '2 KB', Permissions: '0440', Path: '/public' }
    ],
    workers: count
      ? [
          {
            Group: 'default',
            Replicas: String(count),
            Running: name === 'dispatch.io' ? count - 1 : count,
            Command: './bin/worker',
            Timeout: '60'
          }
        ]
      : [],
    scheduler: count > 0,
    releases: [
      { rev, version, title, age: age ?? 0, by: 'Michael Sowah' },
      ...(rev > 1
        ? [
            { rev: rev - 1, version, title: 'Routine service update', age: 1560 + rev, by: 'CI pipeline' },
            { rev: rev - 2, version, title: 'Production release', age: 4330 + rev, by: 'CI pipeline' }
          ]
        : [])
    ],
    repo: {
      Repository: 'github.com/demo/' + base,
      Branch: 'main',
      'Build method': 'CI image',
      'Deploy approval': 'Required'
    },
    logs: [
      ['Application', 'INFO', 'Health check passed'],
      ['Access', '200', 'GET /health'],
      ['Access', '200', 'GET /'],
      ['Worker', 'INFO', 'Worker started'],
      ['Caddy', 'INFO', 'HTTPS listener ready'],
      ['Application', 'INFO', 'Release r' + rev + ' activated'],
      ['Application', 'WARN', 'Cache warming delayed']
    ]
  }
}
const sites = rows.map((r, i) => site(...r, i))
sites[0].domains.push({ Domain: 'www.' + sites[0].name, ...certificate(74) })
sites[0].domains.push({ ...sites[0].domains[1], Domain: 'www1.' + sites[0].name })
sites[0].age = 32
sites[0].sourceKind = 'git'
sites[0].settings['Build preset'] = 'Laravel'
sites[0].workers.push({ Group: 'imports', Replicas: '2', Running: 2, Command: 'Hidden', hidden:true, Timeout: '60' })
sites[5].proxy={...proxyInfo(sites[5].settings.Upstream,'/health'),next:'192.0.2.24'}
sites[5].releases[0].proxy={...sites[5].proxy}
sites[2].age = null
sites[2].sourceKind = 'git'
sites[2].repo.Repository = sites[2].settings.Source = 'foundry/studio'
sites[2].repo.Branch = 'gh-pages'
sites[2].staticConfig = {root:'public',indexFile:'index.html',spa:false,notFound:'404.html',
  htmlFiles:['index.html','gallery.html','404.html'],digest:'portfolio-v24'}
sites[4].settings['Build preset'] = 'WordPress'
sites[4].db = [sampleDatabase('journal', { engine: 'mysql-8.0', sizeBytes: 325 * 1048576 })]
sites[0].db[0].users.push({ name: 'reports', permission: 'read', system: false, status: 'ready' })
sites[0].db.push(sampleDatabase('orders', { main: false, sizeBytes: 82 * 1048576 }))
// Interrupted operations can be inspected separately from the normal walkthrough.
const api = sites[1].db[0]
api.connectionDatabase = 'ks_9c246e170f554732a9798c8db63ebbb1'
api.owner = api.connectionDatabase + '_ddl'
api.users[0].name = api.owner
api.users[1].name = api.connectionDatabase + '_app'
api.users[1].status = 'incomplete'
api.users.push(
  { name: 'auditor', permission: 'read', status: 'incomplete', pendingAction: 'adding' },
  { name: 'former_writer', permission: 'write', status: 'incomplete', pendingAction: 'removing' },
  { name: 'analyst', permission: 'read', status: 'incomplete', pendingAction: 'password' }
)
sites[1].db.push({
  ...sampleDatabase('events', { owner: 'events_admin', main: false, applied: false }),
  status: 'incomplete', sizeBytes: null, users: []
})
sites[3].db.push({ ...sampleDatabase('legacy', { main: false }), removing: true, status: 'incomplete', sizeBytes: null })
sites[4].wp = { Title: 'Journal', Administrator: 'editor', Email: 'editor@example.test', Multisite: 'Disabled' }

function makeStage(a, name, ver, mask = 'Masked copy') {
  return {
    name,
    version: ver,
    databases:a.db.filter(d=>!d.removing).map(d=>d.name),
    baseline: a.rev,
    revision: 1,
    checks: true,
    mask,
    uploads: 'Private copy',
    egress: 'Blocked',
    expires: '7 days',
    source: 'Production image',
    migration: 'No migration',
    id: newID()
  }
}
sites[0].stage = makeStage(sites[0], 'stage.northline.app', '8.5')
sites[0].stage.databases.push('sandbox')
sites[3].stage = makeStage(sites[3], 'stage.dispatch.io', 'OCI', 'Empty database')
sites[3].stage.baseline--
const jobs = [
  ['Deploy release', 'northline.app', 'Succeeded', 14],
  ['Capture backup', 'api.northline.app', 'Succeeded', 28],
  ['Inspect worker', 'dispatch.io', 'Review', 43],
  ['Promote release', 'journal.studio', 'Succeeded', 89],
  ['Verify backup', 'foundry.studio', 'Succeeded', 99]
].map(([name, target, state, age]) => ({
  id: newID(),
  ci_skipped_commands:name==='Deploy release',
  name,
  target,
  state,
  age,
  source: name === 'Capture backup' ? 'dashboard' : 'terminal'
}))
const backups = sites
  .filter((a) => a.age !== null)
  .map((a) => ({
    id: newID(),
    name: a.name,
    site: a.id,
    age: a.age,
    databases:databaseSnapshot(a),
    size: '456 MB',
    verified: true,
    rev: a.rev,
    remote: false
  }))
backups.push({ id: newID(), name: 'Full server', schedule: 'Daily · 02:00 UTC', age: 140, size: '6.2 GB', verified: true, remote: true })
const old = site('archive.foundry.studio', 2, 3, 4100, 0, 'Retired preview')
old.retired = true
sites.push(old)
const state = reactive({
  adminCreated: false,
  get canCreateAdmin() {
    return !this.expired && !this.adminCreated
  },
  sites,
  jobs,
  backups,
  paused: false,
  mode: false,
  mobile: false,
  range: 1,
  notice: '',
  read: false,
  login: false,
  register: false,
  expired: false,
  previewEmail: 'operator@example.test',
  codeStep: false,
  folder: '/',
  part: '',
  search: '',
  tab: '',
  filter: 'All',
  log: 'All',
  limit: '100',
  day: 'Today',
  role: 'Operator',
  alerts: true,
  page: 'Overview',
  sid: 0,
  server: host,
  get disk(){
    return [
      ['Release images','19.2 GB','39.5%'],
      ['Backups','13.8 GB','28.4%'],
      ['PostgreSQL',this.flow?.mysqlMissing?'8.1 GB':'7.3 GB',this.flow?.mysqlMissing?'16.7%':'15.0%'],
      ...(!this.flow?.mysqlMissing?[['MySQL','0.8 GB','1.7%']]:[]),
      ['Uploads','5.4 GB','11.1%'],
      ['System','2.1 GB','4.3%']
    ]
  },
  services: servers.map(([name, desc, version, mem], i) => ({ name, desc, version, mem, on: i !== 6 && !['Redis','Varnish'].includes(name) })).concat({name:'MySQL',desc:'Database',version:'8.0',mem:'390 MB',on:true}),
  engines: Object.entries(versions)
    .flatMap(([Name, v]) => v.map((Version, i) => ({ Name, Version, Available: i < 2 }))),
  firewall: [
    {
      Rule: 'SSH',
      Preset: 'SSH',
      Family: 'IPv4',
      Port: '22',
      Protocol: 'TCP',
      Source: 'Office network',
      Action: 'Allow'
    },
    {
      Rule: 'HTTP',
      Preset: 'HTTP',
      Family: 'Both',
      Port: '80',
      Protocol: 'TCP',
      Source: 'Anywhere',
      Action: 'Allow'
    },
    {
      Rule: 'HTTPS',
      Preset: 'HTTPS',
      Family: 'Both',
      Port: '443',
      Protocol: 'TCP',
      Source: 'Anywhere',
      Action: 'Allow'
    }
  ],
  roles: [
    {
      Name: 'Michael Sowah',
      Email: 'operator@example.test',
      Zone: 'UTC',
      Role: 'Administrator',
      Sites: 'All sites',
      Status: 'Active'
    },
    {
      Name: 'Ada Mensah',
      Email: 'ada@example.test',
      Zone: 'Africa/Accra',
      Role: 'Site manager',
      Sites: 'northline.app',
      Status: 'Active'
    }
  ],
  schedules: [
    {
      Scope: 'Full server',
      Frequency: 'Daily',
      Time: '02:00',
      Retention: 'Manual',
      Destination: 'Local + S3',
      Status: 'Enabled'
    }
  ],
  destinations: [{ Name: 'Production vault', Provider: 'S3', Region: 'eu-west-1', Status: 'Connected' }],
  snapshots: [],
  captures: [],
  partners: [
    { Name: 'GitHub', Use: 'Repository builds', Status: 'Connected' },
    { Name: 'Hetzner', Use: 'Scheduled snapshots', Status: 'Disconnected' },
    { Name: 'Cloudflare', Use: 'DNS integration', Status: 'Disconnected' },
    { Name: 'Slack', Use: 'Incident notifications', Status: 'Disconnected' }
  ],
  activity: jobs.map((j) => ({
    action: j.name,
    target: j.target,
    age: j.age,
    actor: j.id % 2 ? 'Michael Sowah' : 'Agent'
  })),
  dbServers: [
    { Name: 'Local MySQL', Engine: 'MySQL 8.0', Host: 'Local socket', Port: '—', TLS: 'Local' },
    { Name: 'Local PostgreSQL', Engine: 'PostgreSQL 16', Host: 'Local socket', Port: '5432', TLS: 'Local' }
  ],
  settings: {
    Hostname: host,
    'Time zone': 'UTC',
    'Basic authentication': 'Disabled',
    'Panel domain': 'ks-prod-01.localhost',
    'Tunnel only': 'Enabled',
    'Alert email': 'operator@example.test',
    'Disk warning': '85%',
    'Two-factor login': 'Disabled',
    'Session timeout': '30 minutes',
    'Display name': 'Michael Sowah',
    'Server region': 'Frankfurt · DE',
    'Email notifications': 'Enabled'
  },
  quotas: { Memory: '8 GB', 'Reserved memory': '1 GB', 'Minimum free disk': '5 GB' },
  tokens: [],
  alertsConfig: [{ Metric: 'Disk usage', Threshold: '85%', Destination: 'Email', Status: 'Enabled' }]
})
const s = state
Object.assign(s, {
  account: false,
  area: 'sites',
  page: 'Sites',
  scenario: '',
  error: null,
  remaining: 0,
  expiry: '',
  login: false
})

export { s, site, makeStage, host, newID, certificate }
