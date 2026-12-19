import { serviceSite, targetLabel, resolvedPath, destination, upstreamError } from '../dashboard/serving.js'
import { workspace } from '../dashboard/workspace.js'
import { reactive, ref, computed, nextTick, h, watch } from 'vue'

import {
  types,
  versions,
  metrics,
  marks,
  presets,
  schedule,
  statuses,
  about,
  privateOps,
  badges
} from '../dashboard/data.js'

import { Icon as Lucide } from '@iconify/vue'
const Icon = {
  props: ['name', 'size'],
  setup: (p) => () =>
    h(Lucide, {
      icon: 'lucide:' + p.name,
      class: 'icon',
      width: p.size || 17,
      height: p.size || 17,
      'aria-hidden': true
    })
}
const Mark = {
  props: ['site'],
  setup: (p) => () =>
    h('span', { class: 'mark mark' + (p.site?.hue || 0) }, [h(Icon, { name: marks[p.site?.hue || 0], size: 20 })])
}
const editorFields = (...items) => items.map((x) => (typeof x === 'string' ? [x] : x))
const clock = (m) => new Date(Date.now() - m * 60000).toISOString().slice(11, 16)
const when = (m) =>
  m === null
    ? 'Never'
    : m === 0
      ? 'Just now'
      : m < 60
        ? m + ' min ago'
        : m < 1440
          ? Math.floor(m / 60) + ' hr ago'
          : Math.floor(m / 1440) + ' days ago'
const snapshot = (x) => JSON.parse(JSON.stringify(x))
const enabled = ['Enabled', 'Disabled'],
  yes = ['Yes', 'No']
import { s, site, makeStage, host, newID } from './fixture.js'
const tabs = computed(() => [
  'Overview',
  'Staging',
  'Deployments',
  'Domains & SSL',
  'Routing',
  ...(curr.value?.container ? ['Database', 'Workers & Cron'] : []),
  ...(curr.value?.type === 4 ? [] : ['Files & SSH']),
  'Backups',
  'Logs',
  'Settings'
])
const serverNav = [
  ['Overview', 'layout-dashboard'],
  ['Services', 'boxes'],
  ['Storage & backups', 'hard-drive'],
  ['Security', 'shield-check'],
  ['Users', 'users'],
  ['Activity', 'activity'],
  ['Settings', 'settings-2']
]
const active = computed(() => s.sites.filter((a) => !a.retired))
const curr = computed(() => active.value.find((a) => a.id === s.sid))
const stages = computed(() => active.value.filter((a) => a.stage))
const focused = computed(() => (curr.value ? [curr.value] : active.value))
const sl = (x) => x.toLowerCase().replaceAll(' & ', '-').replaceAll(' ', '-')
const stamp = (m) =>
  m === null
    ? 'Never'
    : m === undefined
      ? 'Unknown'
      : new Date(Date.now() - m * 60000).toISOString().replace('T', ' ').slice(0, 16) + ' UTC'
const uuid = (id) => '718a6210-75da-426a-b1cb-' + String(id).padStart(12, '0')
function route() {
  fsUI.picking = false
  const [, area, id, sub] = location.hash.split('/')
  if (area === 'sign-in' || area === 'create-account') {
    dismiss()
    s.mobile = false
    s.account = false
    s.login = true
    s.error = null
    s.expired = !!history.state?.expired
    readAdminSetup()
    s.register = area === 'create-account' && s.canCreateAdmin
    if (area === 'create-account' && !s.register) history.replaceState(history.state, '', '#/sign-in')
    s.scenario = s.expired ? 'expired' : 'login'
    document.title = (s.register ? 'Create account' : 'Sign in') + ' · Keelstead'
    window.scrollTo(0, 0)
    return
  }
  if (s.login) return logout(s.expired)
  const a = area === 'site' ? active.value.find((a) => String(a.id) === id) : null
  if (a) {
    a.disk ??= fileSet(a)

    if (s.sid !== a.id) {
      fsUI.dir = 1
      fsUI.expanded = [1]
      fsUI.checked = []
      fsUI.tree = false
      fsUI.query = ''
    }
  }
  s.sid = a?.id || 0
  s.area = a ? 'site' : area === 'server' ? 'server' : 'sites'
  s.page = a
    ? tabs.value.find((p) => sl(p) === sub) || 'Overview'
    : s.area === 'server'
      ? serverNav.find(([p]) => sl(p) === id)?.[0] || 'Overview'
      : 'Sites'
  s.tab = serverTabs.value.find((t) => sl(t) === sub) || serverTabs.value[0] || ''
  s.mobile = false
  s.account = false
  s.notice = ''
  s.folder = '/'
  s.log = 'All'
  s.search = ''
  s.limit = '100'
  s.day = 'Today'
  document.title =
    (a ? a.name + ' · ' + s.page : s.page + (sub && s.tab ? ' · ' + s.tab : '')) + ' · Keelstead · Design review'
  window.scrollTo(0, 0)
  dismiss()
  nextTick(centerActiveTab)
}
function centerActiveTab() {
  document
    .querySelector('.section-tabs [role="tab"][data-state="active"]')
    ?.scrollIntoView({ inline: 'nearest', block: 'nearest' })
}
function go(page = 'Sites', a = null, tab = '') {
  if (page === 'Applications') page = 'Sites'
  page =
    {
      Jobs: 'Activity',
      'Activity log': 'Activity',
      Monitoring: 'Overview',
      Workers: 'Workers & Cron',
      Files: 'Files',
      Databases: 'Database',
      Backups: a ? 'Backups' : 'Storage & backups'
    }[page] || page
  const hash =
    '#/' +
    (a ? 'site/' + a.id + '/' : '') +
    (a ? '' : page === 'Sites' ? '' : 'server/') +
    sl(page) +
    (!a && tab ? '/' + sl(tab) : '')
  if (location.hash !== hash) history.pushState(null, '', hash)
  route()
  if (a && tab) nextTick(() => jump(tab))
}
function jump(t) {
  const el = document.getElementById(sl(t))
  if (el) {
    el.querySelector('.panel-toggle[aria-expanded=false]')?.click()
    el.scrollIntoView({ block: 'start' })
  }
}
function tab(t) {
  jump(t === 'Redirects' ? 'Routing' : t)
}
window.addEventListener('popstate', route)
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') s.account = false
})
function expiry() {
  s.expiry = new Date(Date.now() + 1800000).toISOString().slice(11, 16) + ' UTC'
}
expiry()
// The preview remembers only that initial setup finished, never the form values.
const setupKey = 'keelstead-refined-admin-created'
function readAdminSetup() {
  try {
    s.adminCreated ||= localStorage.getItem(setupKey) === '1'
  } catch {
    /* Storage unavailable. Keep in memory. */
  }
}
function syncAdminSetup() {
  readAdminSetup()
  if (s.register && s.adminCreated) route()
}
window.addEventListener('storage', (e) => {
  if (e.key === setupKey) syncAdminSetup()
})
window.addEventListener('pageshow', syncAdminSetup)

// These routes simulate access to sample data. Only navigation state goes in history.
function logout(expired = false) {
  const returnTo = history.state?.returnTo || location.hash
  history.replaceState({ returnTo, expired }, '', '#/sign-in')
  route()
}
function switchAuth() {
  history.replaceState(history.state, '', s.register ? '#/sign-in' : '#/create-account')
  route()
}
function leaveAuth() {
  const target = history.state?.returnTo || '#/sites'
  s.login = false
  s.register = false
  s.expired = false
  s.scenario = ''
  history.replaceState(null, '', target)
}
function login({ name, email }) {
  if (name) {
    readAdminSetup()
    if (!s.register || !s.canCreateAdmin) return route()
    s.adminCreated = true
    try {
      localStorage.setItem(setupKey, '1')
    } catch {
      /* Keep setup closed for this page. */
    }
    s.settings['Display name'] = name
  }
  s.previewEmail = email
  leaveAuth()
  expiry()
  route()
  if (name) note('Main administrator created in preview')
}
let tick
function cooldown(seconds) {
  clearInterval(tick)
  s.remaining = seconds
  tick = setInterval(() => {
    if (s.remaining <= 1) {
      clearInterval(tick)
      s.remaining = 0
      if (s.error?.key === '429') {
        const a = active.value.find((x) => x.id === s.error.site)
        if (a) a.age = 15
        s.error = null
        s.scenario = ''
        note('Cooldown ended. You can request a backup.')
      }
    } else s.remaining--
  }, 1000)
}
const problems = {
  429: [
    'Backup cooldown',
    'The last request was accepted less than 15 minutes ago. Wait before starting another backup.',
    ''
  ],
  507: [
    'Insufficient disk space',
    'No job was accepted. Check capacity with keelstead doctor and review keelstead backup history before trying again.',
    'Check disk again'
  ],
  409: [
    'Live revision changed',
    'The request was refused. Review the latest revision and confirm a new backup.',
    'Review new revision'
  ],
  offline: [
    'Connection lost',
    'The SSH tunnel closed before a response arrived. The backup may already be running. Reconnect to check the same request.',
    'Reconnect'
  ],
  down: [
    'Agent unavailable',
    'Keelstead cannot reach the server agent. Customer sites can continue serving. Check the agent before reconnecting.',
    'Check connection'
  ]
}
function simulate(key) {
  if (s.login) leaveAuth()
  clearInterval(tick)
  s.remaining = 0
  s.scenario = key
  s.error = null
  dismiss()
  if (!key) {
    if (curr.value?.capture?.done) curr.value.capture = null
    route()
    return
  }
  if (key === 'expired' || key === 'login') return logout(key === 'expired')
  const a = curr.value || active.value[0]
  s.notice = ''
  if (a.capture && !a.capture.done) a.capture.finish()
  a.capture = null
  go('Backups', a)
  s.error = { key, site: a.id, copy: problems[key], request: crypto.randomUUID() }
  if (key === '429') cooldown(45)
}
function resolveError() {
  const e = s.error
  s.error = null
  s.scenario = ''
  if (e.key === 'offline') {
    s.error = {
      ...e,
      key: 'retry',
      copy: [
        'Connection restored',
        'The backup outcome is unknown. Retry with the original request ID to retrieve or start the same job.',
        'Retry same request'
      ]
    }
    return
  }
  if (e.key === 'retry') {
    capture(curr.value, e.request)
    return
  }
  if (e.key === '409') return backup(curr.value)
  note(e.key === '507' ? 'Free space is now above the reserve.' : 'Agent reconnected.')
}
function capture(a, request) {
  if (a.capture && !a.capture.done) return
  const j = job('Capture backup', a.name, 'Waiting')
  s.notice = ''
  a.capture = { id: j.id, revision: a.rev, request, done: false, state: 'Waiting' }
  const c = a.capture
  c.finish = () => {
    if (c.done) return
    makeBackup(a)
    c.done = true
    c.state = 'Succeeded'
    j.state = 'Succeeded'
    record('Backup completed', a.name)
  }
  setTimeout(() => {
    if (!c.done) {
      c.state = 'Running'
      j.state = 'Running'
    }
  }, 1900)
  setTimeout(c.finish, 6500)
}
function startBackup(a) {
  const fromSites = s.area === 'sites'
  if (!fromSites || s.error?.site === a.id || (a.capture && !a.capture.done)) go('Backups', a)
  if (s.error?.site === a.id || (a.capture && !a.capture.done)) return
  const rev = a.rev
  confirm(
    'Back up ' + a.name + '?',
    'This backup can delay later changes to this site. It runs in the background, even if you sign out.',
    'Start backup',
    () => {
      if (a.rev !== rev) {
        go('Backups', a)
        return simulate('409')
      }
      capture(a, crypto.randomUUID())
      if (fromSites) note('Backup requested · ' + a.name)
    },
    {
      facts: [
        ['Domain', a.name],
        ['Environment ID', uuid(a.id)],
        ['Live revision', 'r' + rev],
        ['Scope', 'This site only']
      ]
    }
  )
}
const dialog = ref(null),
  modal = ref(null)
let timer
function note(message) {
  clearTimeout(timer)
  s.notice = message
  timer = setTimeout(() => (s.notice = ''), 3600)
}
function closePanel() {
  const m = modal.value
  if (m?.kind === 'inspect' && m.editing && m.file.body !== m.values.content) {
    m.exit = true
    return
  }
  dismiss()
}
function dismiss() {
  modal.value = null
}
function open(m) {
  modal.value = { values: {}, ...m }
}
function record(action, target = curr.value?.name || host) {
  s.activity.unshift({ action, target, age: 0, actor: 'Michael Sowah' })
  note(action + ' · ' + target)
}
function job(name, target, state = 'Succeeded') {
  const j = { id: newID(), name, target, state, age: 0 }
  s.jobs.unshift(j)
  record(name, target)
  return s.jobs[0]
}
function confirm(title, text, label, run, opts = {}) {
  open({ title, text, label, run, kind: 'confirm', ...opts })
}
function form(title, fields, values, run, label = 'Save changes', text = '') {
  open({ title, fields: editorFields(...fields), values: snapshot(values), kind: 'form', run, label, text })
}
function submit() {
  const m = modal.value
  if (!m) return
  if (m.match && m.values.confirm !== m.match) {
    m.error = 'Enter ' + m.match + ' to confirm.'
    return
  }
  if (m.validate) {
    const e = m.validate(m.values)
    if (e) {
      m.error = e
      return
    }
  }
  dismiss()
  m.run?.(m.values)
}
function taskDetails(j) {
  const modes = {
    Review: 'Inspect the affected site before acknowledging this hold. A running migration must settle first.',
    Waiting: s.paused ? 'Waiting for the agent to resume.' : 'Waiting for an earlier operation.',
    Succeeded: 'The job finished in the sample environment.',
    Running: 'The capture is running. It will finish in a few seconds.',
    Cancelled: 'This request was withdrawn.'
  }
  const can = j.state === 'Review' || (j.state === 'Waiting' && j.capture)
  confirm(
    j.name,
    modes[j.state] || 'Inspect the operation before retrying.',
    can ? (j.state === 'Review' ? 'Acknowledge' : 'Cancel job') : 'Done',
    () => {
      if (can) {
        j.state = j.state === 'Review' ? 'Acknowledged' : 'Cancelled'
        record('Job ' + j.state.toLowerCase(), j.target)
      }
    },
    {
      facts: [
        ['Job', '#' + j.id],
        ['Target', j.target],
        ['Status', j.state],
        ['Requested', when(j.age)]
      ]
    }
  )
}
function filtered(items) {
  return items.filter(
    (a) => (s.filter === 'All' || s.filter === a.kind) && a.name.toLowerCase().includes(s.search.toLowerCase())
  )
}
function metricData(i, large = false) {
  let n = large ? 72 : 48,
    p = 0,
    pts = []
  const r = s.range
  for (let j = 0; j < n; j++) {
    const v =
      Math.sin((j + r * 9) * (0.45 + i * 0.021)) + Math.sin((j + i) * 0.87) * 0.46 + Math.cos(j * 0.14 + r) * 0.48
    const noise = Math.sin((j + 33) * (i + 5.74) * 1.913) * 0.37
    const y = [
      27 - (v + noise) * 7 - ((j + 5) % 18 === 0 ? 13 : 0),
      34 - (j / n) * 15 - 4 * v - 5 * noise,
      36 - (17 * Math.floor((j / n) * 7)) / 7 - 1.6 * v - 2 * noise,
      28 - v * 6 - 9 * noise - ((j + 3) % 24 === 0 ? 9 : 0)
    ][i]
    pts.push([(j * 240) / (n - 1), Math.min(44, Math.max(5, y))])
  }
  return pts.map(([x, y], i) => (i ? 'L' + x.toFixed(2) + ' ' + y.toFixed(2) : 'M0 ' + y.toFixed(2))).join(' ')
}
function metricVal(i) {
  return [
    [21.2, 23.8, 18.6, 20.7],
    [3.1, 3.42, 3.28, 3.62],
    [48.7, 48.6, 48.4, 46.5],
    [0.68, 0.82, 0.76, 0.73]
  ][i][s.range]
}
function health(a) {
  return a.workers.some((w) => w.Running < Number(w.Replicas))
}
function markStatus(a) {
  return a.stopped ? 'Stopped' : health(a) ? 'Attention' : 'Running'
}
const ranges = ['1h', '6h', '24h', '7d']
function showMetric(i) {
  open({ title: metrics[i][0], kind: 'metric', index: i })
}

function create() {
  open({
    kind: 'create',
    title: 'Add site',
    step: 1,
    values: {
      type: 0,
      user: '',
      wpTitle: 'My site',
      wpAdmin: 'editor',
      wpEmail: 'editor@example.test',
      multi: false,
      domain: '',
      database: true,
      version: '8.4',
      engine: 'FrankenPHP',
      preset: 'Generic PHP',
      port: 8080,
      health: '/health',
      image: '',
      upstream: '',
      bundle: 'dist',
      spa: false
    }
  })
}
function setType(i) {
  const f = modal.value.values
  Object.assign(f, {
    type: i,
    version: types[i][3],
    database: [0, 7].includes(i),
    preset: i === 7 ? 'WordPress' : 'Generic PHP',
    port: i === 5 ? 3000 : 8080
  })
}
function validDomain(d) {
  return /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/i.test(d) && d.length < 150
}
function exists(name) {
  return active.value.some((a) => a.domains.some((d) => d.Domain === name) || a.stage?.name === name)
}
function advance() {
  const m = modal.value,
    v = m.values
  m.error = ''
  v.domain = v.domain.trim().toLowerCase()
  if (m.step === 2 && (!validDomain(v.domain) || exists(v.domain))) {
    m.error = 'Choose a valid, unused domain.'
    return
  }
  if (m.step < 2) {
    m.step++
    return
  }
  if (v.type === 4 && (m.error = upstreamError(v.upstream))) return
  const a = site(v.domain, v.type, 1, null, 0, 'Initial release')
  a.user = v.user || a.user
  if (v.type === 7)
    a.wp = {
      Title: v.wpTitle,
      Administrator: v.wpAdmin,
      Email: v.wpEmail,
      Multisite: v.multi ? 'Enabled' : 'Disabled'
    }
  a.version = v.version
  a.settings['HTTP port'] = String(v.port)
  a.settings['Health path'] = v.health
  if (a.php) {
    a.runtime = v.engine
    a.settings['Build preset'] = v.preset
  }
  if (v.type === 2) {
    a.settings['SPA fallback'] = v.spa ? 'Enabled' : 'Disabled'
    a.settings['Bundle'] = v.bundle
  }
  if (v.type === 4) a.settings.Upstream = new URL(v.upstream).origin
  if (v.image) a.settings.Source = v.image
  if (v.database && a.container)
    a.db.push({
      Database: 'app_' + a.id,
      Engine: v.type === 7 ? 'MySQL 8' : 'PostgreSQL 16',
      Owner: 'role_' + a.id,
      Size: '0 MB'
    })
  s.sites.unshift(a)
  job('Application created', a.name)
  go('Overview', a)
}
function clone(a, candidate = null) {
  const existing = a.stage
  const fields = [
    'Staging domain',
    ...(versions[a.kind] ? [['Runtime version', versions[a.kind]]] : []),
    ...(a.db.length ? [['Database', ['Masked copy', 'Empty database']]] : []),
    ['Uploads', ['Private copy', 'Empty directory']],
    ['Expiry', ['7 days', '14 days', '30 days', 'Manual']],
    ...(a.type === 4 && !candidate?.Upstream ? ['Separate upstream'] : [])
  ]
  form(
    existing ? 'Refresh staging' : 'Clone to staging',
    fields,
    {
      'Staging domain': existing?.name || 'stage.' + a.name,
      'Runtime version': existing?.version || a.version,
      Database: a.db.length ? 'Masked copy' : 'None',
      Uploads: 'Private copy',
      Expiry: '7 days',
      'Separate upstream': 'https://sandbox.example'
    },
    (v) => {
      const stage = makeStage(a, v['Staging domain'], v['Runtime version'], v.Database)
      Object.assign(stage, {
        uploads: v.Uploads,
        expires: v.Expiry,
        checks: false,
        source: a.type === 4 ? candidate?.Upstream || v['Separate upstream'] : a.settings.Source,
        revision: (existing?.revision || 0) + 1
      })
      if (candidate) {
        stage.pending = candidate
        delete a.pending
      }
      a.stage = stage
      job('Created private clone', stage.name)
      go('Staging', a)
    },
    existing ? 'Replace private copy' : 'Create private copy',
    (existing ? 'This replaces the previous staging copy. ' : '') +
      'Separate storage and credentials. External integrations, workers and schedules start disabled.'
  )
  modal.value.validate = (v) =>
    !validDomain(v['Staging domain']) || (v['Staging domain'] !== existing?.name && exists(v['Staging domain']))
      ? 'Choose an unused staging hostname.'
      : a.type === 4 && !candidate?.Upstream
        ? upstreamError(v['Separate upstream']) ||
          (new URL(v['Separate upstream']).origin === a.settings.Upstream ? 'Choose a separate upstream.' : '')
        : ''
}
function testStage(a) {
  const st = a.stage
  st.checks = false
  st.testing = true
  const j = job('Staging checks', st.name, 'Running')
  setTimeout(() => {
    st.testing = false
    st.checks = true
    j.state = 'Succeeded'
    note('Staging checks passed')
  }, 1400)
}
function changeStage(a) {
  const st = a.stage
  form(
    'Staging release',
    [
      ...(versions[a.kind] ? [['Runtime version', versions[a.kind]]] : []),
      'Release label',
      ['Migration', ['No migration', 'Additive migration', 'Incompatible migration']],
      ['Outbound traffic', ['Blocked', 'Test services only']]
    ],
    {
      'Runtime version': st.version,
      'Release label': st.source,
      Migration: st.migration,
      'Outbound traffic': st.egress
    },
    (v) => {
      Object.assign(st, {
        version: v['Runtime version'],
        source: v['Release label'],
        migration: v.Migration,
        checks: false,
        revision: st.revision + 1,
        egress: v['Outbound traffic']
      })
      job('Staging release changed', st.name)
    },
    'Update staging',
    'Settings apply only to the private environment. Rerun checks after changing the release.'
  )
}
function makeBackup(a) {
  const copy = {
    id: newID(),
    site: a?.id,
    name: a?.name || 'Full server',
    age: 0,
    rev: a?.rev,
    size: a ? '468 MB' : '6.3 GB',
    verified: false,
    remote: false
  }
  s.backups.unshift(copy)
  if (a) a.age = 0
}
function activate(a, title, version = a.version, source = 'Michael Sowah') {
  if (title === 'Promoted from staging' && a.stage?.pending) {
    Object.assign(a.settings, a.stage.pending)
    a.runtime = a.stage.pending.Engine || a.runtime
  }
  a.rev++
  a.version = version
  a.stopped = false
  a.releases.unshift({ rev: a.rev, title, age: 0, version, by: source })
  a.logs.unshift(['Application', 'INFO', 'Activated r' + a.rev])
  job(title, a.name)
}
function promote(a) {
  const st = a.stage
  if (!st || a.rev !== st.baseline || !st.checks || st.migration === 'Incompatible migration') return
  confirm(
    'Promote to production',
    'A safety backup runs first. The tested image replaces the live code. Production orders, uploads and secrets stay in place. Code rollback does not undo database changes.',
    'Promote release',
    () => {
      makeBackup(a)
      if (st.migration !== 'No migration')
        a.migrations = [...(a.migrations || []), 'Expand schema · r' + (a.rev + 1)]
      activate(a, 'Promoted from staging', st.version)
      a.stage = null
      go('Overview', a)
    },
    {
      facts: [
        ['Production', a.name],
        ['Live revision', 'r' + a.rev],
        ['Tested release', a.kind + ' ' + st.version + ' · s' + st.revision],
        ['Database', st.migration],
        ['Workers', 'Drain and restart']
      ],
      match: a.name
    }
  )
}
function rollback(a, r = a.releases[1]) {
  if (!r) return
  confirm(
    'Roll back release',
    'Routes will switch to the selected code. Database changes and current uploads remain. A second rollback may bring back a failing release.',
    'Roll back',
    () => {
      activate(a, 'Rollback to r' + r.rev, r.version)
      go('Deployments', a)
    },
    {
      facts: [
        ['Application', a.name],
        ['Current', 'r' + a.rev],
        ['Target', 'r' + r.rev + ' · ' + r.title]
      ],
      match: a.name
    }
  )
}
function deploy(a) {
  if (!a) {
    choose('Deploy an application', deploy)
    return
  }
  form(
    'Deploy release',
    [
      'Release label',
      a.type === 4 ? 'Upstream' : a.type === 2 ? 'Bundle' : 'Image',
      ...(versions[a.kind] ? [['Version', versions[a.kind]]] : []),
      ['Health check', ['Pass', 'Simulate failure']]
    ],
    {
      'Release label': 'Production hotfix',
      Image: a.settings.Source + ' · pinned build #' + (a.rev + 1),
      Bundle: 'site-' + (a.rev + 1) + '.tar.gz',
      Upstream: a.settings.Upstream,
      Version: a.version,
      'Health check': 'Pass'
    },
    (v) => {
      if (v['Health check'] !== 'Pass') {
        job('Candidate failed health check', a.name, 'Failed')
        note('Health check failed. Traffic remains on r' + a.rev)
        return
      }
      if (a.type === 4) a.settings.Upstream = new URL(v.Upstream).origin
      activate(a, v['Release label'], v.Version)
      go('Deployments', a)
    },
    'Deploy release',
    'Only a healthy candidate receives traffic. This will make existing staging baselines stale.'
  )
  if (a.type === 4) modal.value.validate = (v) => upstreamError(v.Upstream)
  if (s.area === 'sites')
    modal.value.facts = [
      ['Domain', a.name],
      ['Live revision', 'r' + a.rev],
      ...(a.stopped ? [['On success', 'Site starts receiving traffic']] : [])
    ]
}
function choose(title, fn, list = active.value) {
  open({ title, kind: 'choose', fn, list })
}
function backup(a) {
  if (a && !a.all) return startBackup(a)
  confirm(
    'Back up this server?',
    'Create one encrypted archive covering all sites. This can delay other changes.',
    'Start server backup',
    () => {
      const j = job('Full backup', host, s.paused ? 'Waiting' : 'Running')
      if (s.paused) {
        j.capture = 'all'
        return taskDetails(j)
      }
      runCapture(j, null)
      open({ kind: 'progress', title: 'Server backup', job: j })
    }
  )
}
function runCapture(j, target) {
  j.state = 'Running'
  setTimeout(() => {
    makeBackup(target)
    j.state = 'Succeeded'
    record('Backup finished', j.target)
  }, 3500)
}
function pause() {
  if (s.paused) {
    s.paused = false
    s.jobs
      .filter((j) => j.state === 'Waiting' && j.capture)
      .forEach((j) =>
        runCapture(
          j,
          s.sites.find((a) => a.id === j.capture)
        )
      )
    record('Resumed dispatch')
  } else
    confirm(
      'Pause job dispatch',
      'Current operations can finish. New backup requests will wait for resume.',
      'Pause',
      () => {
        s.paused = true
        record('Dispatch paused')
      }
    )
}
function stopSite(a) {
  confirm(
    a.stopped ? 'Start site' : 'Stop site',
    a.name +
      ' will ' +
      (a.stopped ? 'receive' : 'stop receiving') +
      ' traffic. The release and data stay in place.',
    a.stopped ? 'Start site' : 'Stop site',
    () => {
      a.stopped = !a.stopped
      record(a.stopped ? 'Site stopped' : 'Site started', a.name)
    }
  )
}
function retire(a) {
  confirm(
    'Retire application',
    'Traffic stops. Data, release history and recovery points stay available. A retired site is not permanently deleted.',
    'Retire application',
    () => {
      a.retired = true
      job('Site retired', a.name)
      go('Storage & backups', null, 'Retired sites')
    },
    { match: a.name, danger: true }
  )
}
function cli(action, target, command, reason = '') {
  open({ kind: 'cli', title: action, text: privateOps, command, target, reason })
}
function edit(title, obj, fields, after = () => {}, text = '') {
  form(
    title,
    fields,
    obj,
    (v) => {
      Object.assign(obj, v)
      after(v)
      record(title + ' saved')
    },
    'Save changes',
    text
  )
}
function editList(label, list, fields, defaults = {}, item = null, after = () => {}) {
  form(
    (item ? 'Edit ' : 'Add ') + label,
    fields,
    item || defaults,
    (v) => {
      if (v.Type === 'Secret') v.Value = '••••••••'
      if (item) Object.assign(item, v)
      else list.push(v)
      after(item || v)
      record(label.charAt(0).toUpperCase() + label.slice(1) + (item ? ' updated' : ' added'))
    },
    item ? 'Save changes' : 'Add ' + label
  )
}
function remove(label, list, item) {
  confirm(
    'Remove ' + label + '?',
    'This removes the selected entry from the preview.',
    'Remove',
    () => {
      const i = list.indexOf(item)
      if (i >= 0) list.splice(i, 1)
      record('Removed ' + label)
    },
    { danger: true }
  )
}
function editWorker(a, w) {
  editList(
    'worker group',
    a.workers,
    ['Group', 'Command', ['Replicas', 'number', 1, 32], ['Timeout', 'number', 1, 600]],
    { Group: 'imports', Command: './bin/import', Replicas: '2', Timeout: '60' },
    w,
    (x) => (x.Running = Number(x.Replicas))
  )
  modal.value.validate = (v) =>
    a.workers.some((j) => j !== w && j.Group === v.Group) ? 'This group name is already in use.' : ''
}
function manualSnapshot() {
  confirm(
    'Create server snapshot',
    'Save a sample provider snapshot of prod-01. Snapshots do not replace verified application backups.',
    'Create snapshot',
    () => {
      s.captures.unshift({ id: newID(), time: clock(0) })
      job('Snapshot created', host)
    }
  )
}
function editDomains(a, d) {
  editList(
    'domain',
    a.domains,
    ['Domain', ['Certificate', ['Automatic', 'Manual']]],
    { Certificate: 'Automatic', Status: 'Issued', Expiry: '90 days' },
    d
  )
  modal.value.validate = (v) =>
    !validDomain(v.Domain) || (v.Domain !== d?.Domain && exists(v.Domain)) ? 'Enter a valid, unused hostname.' : ''
}
function fileAdd(a, folder, blank = false) {
  form(
    folder ? 'New folder' : blank ? 'New file' : 'Upload file',
    ['Name'],
    { Name: folder ? 'assets' : blank ? 'sample.txt' : 'sample.webp' },
    (v) => {
      a.files.push({
        Name: v.Name,
        Type: folder ? 'Folder' : 'File',
        Size: folder ? '—' : blank ? '0 KB' : '62 KB',
        Permissions: folder ? '0750' : '0640',
        Path: s.folder
      })
      record('File listing updated')
    },
    folder ? 'Create folder' : blank ? 'Create file' : 'Simulate upload',
    'Enter a sample name. No file is read from your device.'
  )
  modal.value.validate = (v) =>
    v.Name.includes('/') || a.files.some((f) => f.Name === v.Name && f.Path === s.folder)
      ? 'Enter a different name.'
      : ''
}
function newDB(a) {
  if (!a)
    return choose(
      'Choose an application',
      newDB,
      active.value.filter((x) => x.container)
    )
  editList('database', a.db, ['Database', ['Engine', ['PostgreSQL 16', 'MySQL 8 (concept)']], 'Owner'], {
    Database: 'analytics',
    Engine: 'PostgreSQL 16',
    Owner: 'analytics_app',
    Size: '0 MB'
  })
  modal.value.validate = (v) =>
    a.db.some((db) => db.Database === v.Database) ? 'This database already exists.' : ''
}
function dbUser(a) {
  if (!a)
    return choose(
      'Choose an application',
      dbUser,
      active.value.filter((x) => x.db.length)
    )
  a.dbUsers ??= []
  editList(
    'database user',
    a.dbUsers,
    [
      'Role',
      ['Database', a.db.map((x) => x.Database)],
      ['Permission', ['Read only', 'Read and write', 'Migration']]
    ],
    { Database: a.db[0]?.Database, Permission: 'Read only' }
  )
}
function scheduleBackup(a, item) {
  editList(
    'schedule',
    s.schedules,
    [
      ['Scope', a ? [a.name] : ['Full server']],
      ['Frequency', ['Hourly', 'Daily', 'Weekly']],
      ['Time', 'time'],
      ['Retention', ['7 days', '14 days', '30 days', '90 days']],
      ['Destination', ['Local', ...s.destinations.map((x) => 'Local + ' + x.Provider)]],
      ['Status', enabled]
    ],
    {
      Scope: a?.name || 'Full server',
      Frequency: 'Daily',
      Time: '02:00',
      Retention: '14 days',
      Destination: 'Local',
      Status: 'Enabled'
    },
    item
  )
}
function service(v, action) {
  confirm(
    action + ' ' + v.name,
    action === 'Stop'
      ? 'Applications using this service could become unavailable. This preview changes only the sample state.'
      : 'This simulates a service operation on ' + host + '.',
    action,
    () => {
      v.on = action !== 'Stop'
      job(v.name + ' · ' + action, host)
    },
    { danger: action === 'Stop' }
  )
}
function logs(a) {
  const lines = (
    s.day === 'Today'
      ? a.logs
      : [
          ['Application', 'INFO', 'Previous release ready'],
          ['Access', '200', 'GET /'],
          ['Caddy', '200', 'GET /health']
        ]
  )
    .filter(
      (l) => (s.log === 'All' || s.log === l[0]) && l.join(' ').toLowerCase().includes(s.search.toLowerCase())
    )
    .slice(0, +s.limit)
  return lines.map(([source, status, text], i) => [
    s.day === 'Today' ? clock(i * 2 + 1) : '21:0' + (9 - i),
    source,
    status,
    text
  ])
}
function download(name, content) {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([content], { type: 'text/plain' }))
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}

const act = (name, fn, icon = '') => ({ name, fn, icon })
const pill = (label) => ({ pill: label })
const label = (name, sub, site) => ({ name, sub, site })
const table = (headers, rows, add = null, empty = 'No entries yet.') => ({
  headers: headers.split('|'),
  rows,
  add,
  empty
})
const row = (cells, ...actions) => ({ cells, actions: actions.filter(Boolean) })
const info = (title, facts, text = '') => open({ kind: 'confirm', title, facts, text, label: 'Done' })
const add = (name, fn) => act(name, fn, 'plus')
const update = (...args) => act('Edit', () => edit(...args))
const del = (n, l, r) => act('Remove', () => remove(n, l, r))
const conf = (title, obj, fields, tip = '') => ({
  config: title,
  fields: fields.map((f) => {
    const k = typeof f === 'string' ? f : f[0]
    return [k, obj[k] ?? '—']
  }),
  tip,
  edit: () => edit(title, obj, fields, undefined, tip)
})
function collection(title, items, fields, defaults, sub = '') {
  const keys = fields.map((f) => (typeof f === 'string' ? f : f[0]))
  const action = (item) => editList(title, items, fields, defaults, item)
  return table(
    keys.join('|'),
    items.map((i) =>
      row(
        keys.map((k) => (['Status', 'Action'].includes(k) ? pill(i[k]) : i[k])),
        act('Edit', () => action(i)),
        del(title, items, i)
      )
    ),
    add('Add ' + title, () => action()),
    sub || 'No ' + title + ' entries yet.'
  )
}
function recordsFor(p, t) {
  const a = curr.value,
    ls = focused.value,
    bs = s.backups.filter((x) => (a ? x.site === a.id : !x.site))
  if (p === 'Deployments' && t === 'Build settings')
    return conf(
      'Release source',
      a.repo,
      [
        'Repository',
        'Branch',
        ['Build method', ['CI image', 'Static bundle', 'Prebuilt image']],
        ['Deploy approval', ['Required', 'Automatic']]
      ],
      'Release images stay immutable. Environment values are injected separately.'
    )
  if (p === 'Deployments' && t === 'Migrations')
    return table(
      'Migration|Status|Runs',
      (a.migrations || []).map((x) => row([x, pill('Completed'), 1])),
      act('Reconcile', () =>
        cli(
          'Reconcile migrations',
          a.name,
          'keelstead site reconcile',
          'Check the application ledger before acknowledging any uncertain migration.'
        )
      ),
      'No migration has run in this sample.'
    )
  if (p === 'Deployments')
    return table(
      'Release|Application|Deployed|Status',
      ls
        .flatMap((site) => site.releases.map((r, i) => ({ r, i, site })))
        .sort((x, y) => x.r.age - y.r.age)
        .map(({ r, i, site }) =>
          row(
            [
              label(r.title, 'r' + r.rev + ' · ' + site.kind + ' ' + r.version),
              site.name,
              when(r.age),
              pill(i ? 'Previous' : 'Live')
            ],
            act('Details', () =>
              info(
                'Release r' + r.rev,
                [
                  ['Site', site.name],
                  [
                    'Artifact',
                    site.type === 2
                      ? 'Validated bundle'
                      : site.type === 4
                        ? 'Approved upstream'
                        : site.settings.Source
                  ],
                  ['Build', site.container ? 'Pinned digest · ' + site.id + '-' + r.rev : 'Revision ' + r.rev],
                  ['Actor', r.by],
                  ['Revision', r.rev],
                  ['Version', r.version],
                  ['State', i ? 'Previous' : 'Live']
                ],
                r.title
              )
            ),
            i ? act('Roll back', () => rollback(site, r)) : act('Deploy', () => deploy(site))
          )
        ),
      a ? act('Deploy release', () => deploy(a), 'rocket') : null
    )
  if (p === 'Databases') {
    if (t === 'Servers')
      return collection(
        'server',
        s.dbServers,
        ['Name', ['Engine', ['PostgreSQL 16', 'MySQL 8']], 'Host', 'Port', ['TLS', ['Required', 'Local']]],
        { Engine: 'PostgreSQL 16', Port: '5432', TLS: 'Required' }
      )
    if (t === 'Users')
      return table(
        'Role|Database|Permission|Site',
        ls.flatMap((x) => [
          ...x.db.map((db) =>
            row(
              [db.Owner, db.Database, 'Owner', x.name],
              act('Inspect', () =>
                info(
                  'Database owner',
                  [
                    ['Owner', db.Owner],
                    ['Site', x.name]
                  ],
                  'Managed PostgreSQL role. Use the local CLI for credentials.'
                )
              )
            )
          ),
          ...(x.dbUsers || []).map((u) =>
            row([u.Role, u.Database, u.Permission, x.name], del('role', x.dbUsers, u))
          )
        ]),
        !a || a.db.length ? add('Add user', () => dbUser(a)) : null,
        'Add a database before granting access.'
      )
    return table(
      'Database|Application|Size|Owner',
      ls.flatMap((x) =>
        x.db.map((db) =>
          row(
            [label(db.Database, db.Engine), x.name, db.Size, db.Owner],
            act('Connect', () =>
              info(
                'Connection details',
                [
                  ['Database', db.Database],
                  ['Application', x.name],
                  ['Role', db.Owner],
                  ['Transport', 'Private socket']
                ],
                'Credentials are available only through the administrator CLI.'
              )
            ),
            act('Back up', () => backup(x))
          )
        )
      ),
      add('New database', () => newDB(a))
    )
  }
  if (p === 'Backups') {
    if (t === 'Destinations')
      return collection(
        'destination',
        s.destinations,
        [
          'Name',
          ['Provider', ['S3', 'Wasabi', 'DigitalOcean Spaces', 'Dropbox', 'Google Drive', 'SFTP', 'Custom rclone']],
          'Region',
          ['Status', ['Connected', 'Disconnected']]
        ],
        { Provider: 'S3', Region: 'eu-west-1', Status: 'Connected' }
      )
    if (t === 'Schedules')
      return table(
        'Scope|Schedule|Destination|Retention',
        s.schedules
          .filter((x) => (a ? a.name === x.Scope : x.Scope === 'Full server'))
          .map((x) =>
            row(
              [label(x.Scope, x.Status), x.Frequency + ' · ' + x.Time, x.Destination, x.Retention],
              act('Edit', () => scheduleBackup(a, x)),
              del('schedule', s.schedules, x)
            )
          ),
        add('New schedule', () => scheduleBackup(a))
      )
    return table(
      'Recovery point|Created|Size|Status',
      bs.map((b) =>
        row(
          [
            label(b.name, (b.remote ? 'Off-site' : 'Local') + ' · #' + b.id),
            when(b.age),
            b.size,
            pill(b.verified ? 'Verified' : 'Pending')
          ],
          act(t === 'Restore' ? 'Review restore' : 'Details', () => {
            if (t === 'Restore')
              return cli(
                b.site ? 'Restore a private copy' : 'Whole-server recovery',
                b.name,
                'keelstead backup restore --help',
                'Recovery point #' +
                  b.id +
                  ' · Restore privately, verify records and uploads, then review cutover and resume workers separately.'
              )
            info(
              'Backup #' + b.id,
              [
                ['Scope', b.name],
                ['Revision', b.rev ? 'r' + b.rev : 'Multiple'],
                ['Status', b.verified ? 'Verified' : 'Pending verification'],
                ['Size', b.size],
                ['Location', b.remote ? 'Local + S3' : 'Local']
              ],
              'Encrypted sample archive. Verification checks the archive separately from job success.'
            )
          }),
          act('Verify', () => {
            b.verified = true
            job('Backup verified', b.name)
          })
        )
      ),
      !a && t !== 'Restore' ? act('Back up server', () => backup(a), 'cloud-upload') : null
    )
  }
  if (p === 'Jobs') return null
  if (p === 'Services')
    return table(
      'Service|Version|Memory|State',
      s.services.map((v) =>
        row(
          [label(v.name, v.desc), v.version, v.on ? v.mem : '—', pill(v.on ? 'Running' : 'Stopped')],
          v.on && act('Restart', () => service(v, 'Restart')),
          act(v.on ? 'Stop' : 'Start', () => service(v, v.on ? 'Stop' : 'Start'))
        )
      ),
      act(
        'Reboot server',
        () => cli('Server reboot', host, 'Administrator console', 'Schedule downtime before restarting a host.'),
        'power'
      )
    )
  if (p === 'Runtimes')
    return table(
      'Runtime|Version|Delivery|Availability',
      s.engines.map((v) =>
        row(
          [
            v.Name,
            v.Version,
            v.Name === 'PHP' ? 'FrankenPHP image' : 'Build template',
            pill(v.Available ? 'Installed' : 'Available')
          ],
          act(v.Available ? 'Use version' : 'Install', () => {
            if (!v.Available)
              return confirm(
                'Install ' + v.Name + ' ' + v.Version,
                'Make the runtime available for future builds. Running sites remain unchanged.',
                'Install',
                () => {
                  v.Available = true
                  job('Runtime installed', v.Name + ' ' + v.Version)
                }
              )
            create()
            setType(types.findIndex((k) => k[0] === v.Name))
            modal.value.values.version = v.Version
            advance()
          })
        )
      )
    )
  if (p === 'Storage' && t === 'Disk usage')
    return table(
      'Category|Size|Share',
      [
        ['Release images', '19.2 GB', '39.5%'],
        ['Backups', '13.8 GB', '28.4%'],
        ['PostgreSQL', '8.1 GB', '16.7%'],
        ['Uploads', '5.4 GB', '11.1%'],
        ['System', '2.1 GB', '4.3%']
      ].map(([n, size, share]) =>
        row(
          [n, size, share],
          act('Inspect', () =>
            info(
              n,
              [
                ['Stored', size],
                ['Share of usage', share]
              ],
              'Sample accounting includes retained data. Shared images and current releases are protected.'
            )
          )
        )
      ),
      act('Disk limits', () => edit('Capacity', s.quotas, Object.keys(s.quotas)), 'settings-2')
    )
  if (p === 'Storage' || (p === 'Applications' && t === 'Retired'))
    return table(
      'Retired site|Type|Revision|Lineage',
      s.sites
        .filter((x) => x.retired)
        .map((x) =>
          row(
            [x.name, x.kind, 'r' + x.rev, pill(x.stage ? 'Linked' : 'Pending check')],
            act('Purge review', () =>
              cli(
                'Retired site review',
                x.name,
                'keelstead site retired',
                x.stage
                  ? 'Blocked by staging lineage.'
                  : 'Future CLI preview only. Check dependencies, archive coverage, immutable identity and typed confirmation before any removal.'
              )
            )
          )
        ),
      null,
      'No retired applications. Retiring an application retains its data.'
    )
  if (p === 'Monitoring' && t === 'Alerts')
    return collection(
      'alert',
      s.alertsConfig,
      [
        ['Metric', ['CPU', 'Memory', 'Disk usage', 'Load average']],
        'Threshold',
        ['Destination', ['Email', 'Slack']],
        ['Status', enabled]
      ],
      { Metric: 'CPU', Threshold: '90%', Destination: 'Email', Status: 'Enabled' }
    )
  if (p === 'Security' && !a && t === 'Firewall')
    return collection(
      'rule',
      s.firewall,
      [
        'Rule',
        ['Preset', ['Custom', 'HTTP', 'HTTPS', 'SSH']],
        'Port',
        ['Family', ['IPv4', 'IPv6', 'Both']],
        ['Protocol', ['TCP', 'UDP']],
        'Source',
        ['Action', ['Allow', 'Deny']]
      ],
      { Rule: 'Custom', Family: 'IPv4', Preset: 'Custom', Protocol: 'TCP', Action: 'Allow', Source: '192.0.2.0/24' }
    )
  if (p === 'Security' && t === 'Panel access')
    return conf(
      'Management access',
      s.settings,
      [
        'Panel domain',
        ['Basic authentication', enabled],
        ['Tunnel only', ['Enabled']],
        ['Two-factor login', enabled],
        ['Session timeout', ['15 minutes', '30 minutes', '60 minutes']]
      ],
      'Private SSH tunnel only. Two-factor login is a future control. No public listener is opened.'
    )
  if (p === 'Users & roles')
    return collection(
      'user',
      s.roles,
      [
        'Name',
        'Email',
        ['Zone', ['UTC', 'Africa/Accra', 'Europe/London']],
        ['Role', ['Administrator', 'Site manager', 'User', 'Viewer']],
        ['Sites', ['All sites', ...active.value.map((x) => x.name)]],
        ['Status', ['Active', 'Invited', 'Disabled']]
      ],
      { Zone: 'Africa/Accra', Role: 'Site manager', Sites: 'All sites', Status: 'Invited' }
    )
  if (p === 'Activity log' || (p === 'Security' && t === 'Audit'))
    return table(
      'Action|Target|Actor|Time (UTC)',
      s.activity.map((x) =>
        row(
          [x.action, x.target, x.actor, clock(x.age)],
          act('Details', () =>
            info(
              'Activity details',
              Object.entries(x)
                .slice(0, 2)
                .concat([
                  ['Actor', x.actor],
                  ['Time (UTC)', clock(x.age)]
                ])
            )
          )
        )
      ),
      act('Export sample', () => download('activity.json', JSON.stringify(s.activity, null, 2)), 'download')
    )
  if (p === 'Integrations') {
    if (t === 'CI access')
      return collection(
        'grant',
        s.tokens,
        ['Name', ['Application', active.value.map((x) => x.name)], ['Access', ['Deploy only']]],
        { Application: active.value[0]?.name, Access: 'Deploy only' }
      )
    if (t === 'Snapshots')
      return collection(
        'snapshot policy',
        s.snapshots,
        [
          ['Provider', ['Hetzner', 'Custom']],
          ['Frequency', ['Hourly', 'Every 6 hours', 'Daily']],
          ['Retention', ['1 day', '7 days', '14 days', '30 days']]
        ],
        { Provider: 'Hetzner', Frequency: 'Daily', Retention: '7 days' }
      )
    return table(
      'Service|Purpose|Connection',
      s.partners.map((v) =>
        row(
          [v.Name, v.Use, pill(v.Status)],
          act(v.Status === 'Connected' ? 'Disconnect' : 'Connect', () =>
            confirm(
              v.Name,
              v.Use + '. The demo uses a sample connection and requests no API token.',
              'Confirm',
              () => {
                v.Status = v.Status === 'Connected' ? 'Disconnected' : 'Connected'
                record('Connection updated', v.Name)
              }
            )
          )
        )
      )
    )
  }
  if (p === 'Settings' && !a) {
    if (t === 'Notifications')
      return conf('Notification settings', s.settings, [
        'Alert email',
        ['Email notifications', enabled],
        'Disk warning'
      ])
    if (t === 'Recovery')
      return table('Item|State', [
        row(
          ['Off-host key', pill('Verified')],
          act('Recovery guide', () =>
            cli('Recovery materials', host, 'keelstead recovery --help', 'Keep recovery keys off the managed host.')
          )
        ),
        row(
          ['Full backup', when(s.backups.find((x) => !x.site).age)],
          act('Restore plan', () => go('Storage & backups', null, 'Restore'))
        )
      ])
    if (t === 'Updates')
      return table('Component|Version|Channel', [
        row(
          ['Keelstead', 'v0.3.5-dev.1', 'Preview'],
          act('Upgrade plan', () =>
            info(
              'Upgrade path',
              [
                ['Inventory', '25'],
                ['Queue', '4']
              ],
              'Verify both recovery sets, pause dispatch and check the package digest before an upgrade.'
            )
          )
        )
      ])
    return conf('Server settings', s.settings, [
      'Hostname',
      ['Time zone', ['UTC', 'Africa/Accra', 'Europe/London', 'America/New_York']],
      'Panel domain',
      'Server region'
    ])
  }
  if (!a) return null
  if (p === 'Settings') {
    const fields = [
      ...(a.php
        ? [
            ['Engine', ['FrankenPHP', 'PHP-FPM']],
            ['PHP version', versions.PHP],
            ['Build preset', presets],
            'Memory limit',
            'PHP threads',
            'Max execution time',
            'Max input time',
            'Max input vars',
            'Upload limit',
            'POST limit',
            'PHP directives',
            ['Page optimization', enabled]
          ]
        : a.type === 4
          ? ['Pinned address', 'Health path']
          : a.type === 2
            ? ['Index file', ['SPA fallback', enabled]]
            : ['Memory limit', 'Grace period']),
      ...(a.php ? ['HTTP port'] : []),
      ...(a.container ? ['Health path', 'Source'] : [])
    ]
    const current = { ...a.settings, Engine: a.runtime, 'PHP version': a.version, ...a.pending }
    const keys = fields.map((f) => (Array.isArray(f) ? f[0] : f))
    const values = Object.fromEntries(keys.map((k) => [k, current[k]]))
    const spec = conf('Runtime settings', values, fields, 'Test runtime changes in staging before promoting them.')
    spec.edit = () =>
      form(
        'Runtime settings',
        fields,
        values,
        (v) => {
          a.pending = { ...a.pending, ...v }
          record('Candidate settings saved', a.name)
        },
        'Save candidate',
        'Production stays unchanged until a tested release is promoted.'
      )
    return spec
  }
  if (p === 'Environment')
    return collection(
      'variable',
      a.vars,
      ['Name', 'Value', ['Type', ['Setting', 'Secret']]],
      { Type: 'Setting' },
      'No runtime variables.'
    )
  if (p === 'Routing' && t === 'Caddy configuration')
    return table(
      'Rule|Value',
      [
        row(['Hostname', a.name]),
        row(['HTTPS', 'Automatic']),
        row([
          'Handler',
          a.type === 2 ? 'Static file server' : a.type === 4 ? 'Pinned upstream' : 'Private HTTP service'
        ]),
        row(
          ['Redirects', a.redirects.length],
          act('Manage', () => tab('Redirects'))
        ),
        row(['Health endpoint', a.type === 2 ? 'Index file' : a.settings['Health path']])
      ],
      act(
        'Preview rules',
        () =>
          info(
            'Generated Caddy rules',
            a.redirects.map((d) => [d.Source, d.Code + ' → ' + d.Destination]),
            'Keelstead generates the site configuration. Arbitrary server configuration stays outside the browser.'
          ),
        'code-xml'
      )
    )
  if (p === 'Routing')
    return collection('redirect', a.redirects, ['Source', 'Destination', ['Code', ['301', '302', '307', '308']]], {
      Code: '308'
    })
  if (p === 'Cache')
    return conf(
      'Cache policy',
      a.cache,
      [
        ['Engine', ['Disabled', 'Application', 'Varnish']],
        'Lifetime',
        'Excluded paths',
        'Excluded parameters',
        'Tag prefix'
      ],
      'Varnish is an optional design concept. Production and staging use separate cache namespaces.'
    )
  if (p === 'Security' && t === 'Access rules')
    return conf('Traffic restrictions', a.security, [
      ['Basic authentication', enabled],
      ['Cloudflare only', enabled],
      ['Bot filtering', enabled],
      'IP exceptions'
    ])
  if (p === 'Security')
    return collection(
      'rule',
      a.blocks,
      [['Type', ['IP address', 'Bot', 'Network']], 'Match', ['Action', ['Deny', 'Allow']]],
      { Type: 'IP address', Action: 'Deny' }
    )
  if (p === 'SSH & SFTP')
    return collection('account', a.users, ['Username', ['Protocol', ['SFTP', 'SSH']], 'Home', 'Public key label'], {
      Home: '/uploads',
      Protocol: 'SFTP'
    })
  if (p === 'Domains & SSL')
    return t === 'Domains'
      ? table(
          'Domain|Type|Certificate',
          a.domains.map((d) =>
            row(
              [d.Domain, d.Domain === a.name ? 'Primary' : 'Alias', d.Certificate],
              act('Certificate', () => tab('Certificates')),
              d.Domain !== a.name && act('Edit', () => editDomains(a, d)),
              d.Domain !== a.name && del('domain', a.domains, d)
            )
          ),
          add('Add domain', () => editDomains(a))
        )
      : table(
          'Domain|Issuer|Expiry|Status',
          a.domains.map((d) =>
            row(
              [d.Domain, d.Certificate === 'Automatic' ? "Let's Encrypt" : 'Manual', d.Expiry, pill(d.Status)],
              act('Renew', () => {
                d.Expiry = '90 days'
                record('Certificate renewed', d.Domain)
              })
            )
          ),
          act(
            'Install certificate',
            () =>
              form(
                'Install certificate',
                [
                  ['Domain', ['All domains', ...a.domains.map((d) => d.Domain)]],
                  ['Certificate', ['Automatic', 'Manual']]
                ],
                { Domain: a.name, Certificate: 'Automatic' },
                (v) => {
                  a.domains
                    .filter((d) => v.Domain === 'All domains' || v.Domain === d.Domain)
                    .forEach((d) =>
                      Object.assign(d, { Certificate: v.Certificate, Expiry: '90 days', Status: 'Issued' })
                    )
                  record('Certificate installed')
                },
                'Simulate install',
                'No certificates or private keys are read by this demo.'
              ),
            'lock'
          )
        )
  if (p === 'Files')
    return table(
      'Name|Type|Size|Mode|Owner|Modified',
      a.files
        .filter((f) => f.Path === s.folder)
        .map((f) =>
          row(
            [f.Name, f.Type, f.Size, f.Permissions, a.user, a.created],
            act('Open', () =>
              f.Type === 'Folder' || (f.Type === 'Release' && f.Path === '/')
                ? (s.folder = (f.Path === '/' ? '' : f.Path) + '/' + f.Name)
                : info(f.Name, [
                    ['Type', f.Type],
                    ['Size', f.Size],
                    ['Mode', f.Permissions]
                  ])
            ),
            s.folder !== '/public' && f.Type === 'File' && del('file', a.files, f)
          )
        ),
      s.folder !== '/public' ? act('Upload', () => fileAdd(a, false), 'upload') : null
    )
  if (p === 'Workers' && t === 'Scheduler')
    return table('Process|Ownership|Status', [
      row(
        ['Scheduler', 'Single instance', pill(a.scheduler ? 'Running' : 'Stopped')],
        act(a.scheduler ? 'Disable' : 'Enable', () => {
          a.scheduler = !a.scheduler
          record('Scheduler changed')
        })
      )
    ])
  if (p === 'Workers')
    return table(
      'Group|Replicas|Drain limit|State',
      a.workers.map((w) =>
        row(
          [
            label(w.Group, w.Command),
            w.Running + ' / ' + w.Replicas,
            w.Timeout + ' s',
            pill(w.Running < Number(w.Replicas) ? 'Attention' : 'Running')
          ],
          act('Scale', () => editWorker(a, w)),
          act('Disable', () => remove('worker group', a.workers, w)),
          act('Force', () => cli('Force worker removal', a.name, 'keelstead site worker --help'))
        )
      ),
      add('New group', () => editWorker(a))
    )
  if (p === 'Cron jobs')
    return collection('task', a.tasks, ['Task', ['Schedule', schedule], 'Command', ['Status', enabled]], {
      Schedule: 'Daily',
      Command: './bin/task',
      Status: 'Enabled'
    })
  return null
}
const panels = computed(() => {
  const a = curr.value
  const lists = a
    ? {
        Deployments: [
          ['Release history', 'Deployments', 'Releases'],
          ['Build settings', 'Deployments', 'Build settings'],
          ['Migrations', 'Deployments', 'Migrations']
        ],
        'Domains & SSL': [
          ['Domains', 'Domains & SSL', 'Domains'],
          ['Certificates', 'Domains & SSL', 'Certificates']
        ],
        Database: [
          ['Databases', 'Databases', 'Databases'],
          ['Database users', 'Databases', 'Users']
        ],
        'Workers & Cron': [
          ['Worker groups', 'Workers', 'Worker groups'],
          ['Scheduler', 'Workers', 'Scheduler'],
          ['Cron jobs', 'Cron jobs']
        ],
        'Files & SSH': [['SSH & SFTP', 'SSH & SFTP']],
        Backups: [
          ['Recovery points', 'Backups', 'Recovery points'],
          ['Schedules', 'Backups', 'Schedules'],
          ['Restore', 'Backups', 'Restore']
        ],
        Settings: [
          ['Runtime', 'Settings'],
          ...(a.container ? [['Environment', 'Environment']] : []),
          ['Cache', 'Cache'],
          ['Security', 'Security', 'Access rules'],
          ['IP and bot rules', 'Security', 'IP & bot rules']
        ]
      }
    : {
        Overview: [['Alerts', 'Monitoring', 'Alerts']],
        Services: [
          ['System services', 'Services'],
          ['Runtimes', 'Runtimes', '']
        ],
        'Storage & backups': [
          ['Disk usage', 'Storage', 'Disk usage'],
          ['Server recovery points', 'Backups', 'Recovery points'],
          ['Schedules', 'Backups', 'Schedules'],
          ['Destinations', 'Backups', 'Destinations'],
          ['Restore', 'Backups', 'Restore'],
          ['Retired sites', 'Storage', 'Retired sites']
        ],
        Security: [
          ['Firewall', 'Security', 'Firewall'],
          ['Panel access', 'Security', 'Panel access']
        ],
        Users: [['Users & roles', 'Users & roles', '']],
        Activity: [
          ['Jobs', 'Jobs', 'All jobs'],
          ['Audit trail', 'Activity log', ''],
          ['Deployments', 'Deployments', '']
        ],
        Settings: [
          ['General', 'Settings', 'General'],
          ['Notifications', 'Settings', 'Notifications'],
          ['Recovery', 'Settings', 'Recovery'],
          ['Updates', 'Settings', 'Updates'],
          ['Database servers', 'Databases', 'Servers'],
          ['Integrations', 'Integrations', 'Connections'],
          ['Snapshots', 'Integrations', 'Snapshots'],
          ['CI access', 'Integrations', 'CI access']
        ]
      }
  return (lists[s.page] || []).map(([title, p, t = '']) => ({ title, p, t, recs: recordsFor(p, t) }))
})
const serverTabs = computed(() => {
  if (s.area !== 'server') return []
  const names = panels.value.map((panel) => panel.title)
  if (s.page === 'Overview') names.unshift('Summary')
  return names
})
const shownPanels = computed(() =>
  s.area === 'server' ? panels.value.filter((panel) => panel.title === s.tab && panel.p !== 'Jobs') : panels.value
)
function selectServerTab(title) {
  if (title !== s.tab) go(s.page, null, title === serverTabs.value[0] ? '' : title)
}
function runChecks(a) {
  a.workers.forEach((w) => (w.Running = Number(w.Replicas)))
  job('Reconciled worker slots', a.name)
}
function dropStage(a) {
  confirm(
    'Remove private copy',
    'Production stays online. The sample staging data will be discarded.',
    'Remove staging',
    () => {
      a.stage = null
      record('Staging removed', a.name)
    },
    { danger: true }
  )
}
function purge(a) {
  form(
    'Purge cache',
    [['Scope', ['All entries', 'URL', 'Tag']], 'Target'],
    { Scope: 'All entries', Target: '*' },
    () => record('Cache purged', a.name),
    'Purge cache'
  )
}
function drafts(a) {
  clone(a, a.pending)
  modal.value.values['Runtime version'] = a.pending['PHP version'] || a.version
}
function accountEdit() {
  edit('Operator profile', s.settings, [
    'Display name',
    ['Time zone', ['Africa/Accra', 'UTC', 'Europe/London']],
    ['Two-factor login', enabled]
  ])
}
function serverReload() {
  s.updated = true
  note('Sample metrics refreshed')
  setTimeout(() => (s.updated = false), 2000)
}
function fileSet(a) {
  const items = []
  function add(id, parent, name, kind = 'folder', size = 0, age = 1, body = '') {
    items.push({
      id,
      parent,
      name,
      kind,
      size,
      age,
      body,
      mode: kind === 'folder' ? '0750' : '0640',
      star: false,
      versions: []
    })
  }
  add(1, 0, 'Uploads')
  add(2, 0, 'Release')
  add(3, 1, 'documents', 'folder', 0, 2)
  add(4, 1, 'media', 'folder', 0, 0)
  add(5, 1, 'reports', 'folder', 0, 4)
  add(6, 4, 'products')
  add(7, 2, 'public')
  add(8, 2, 'assets')
  add(9, 1, 'brand-cover.svg', 'image', 82, 1)
  add(10, 1, 'inventory.csv', 'text', 4, 0, 'sku,product,stock\nNL001,Notebook,151\nNL002,Desk lamp,73\n')
  add(11, 1, 'release-notes.md', 'text', 1, 3, '# Release notes\n\nCheck media uploads after each deployment.\n')
  add(12, 3, 'returns-policy.txt', 'text', 3, 1, 'Returns are accepted within 30 days.\n')
  add(13, 4, 'launch.svg', 'image', 413, 2)
  add(14, 6, 'notebook.svg', 'image', 125, 5)
  add(15, 5, 'orders.csv', 'text', 5, 7, 'month,orders\nOctober,256\nNovember,384\n')
  add(16, 7, 'index.html', 'text', 2, 8, '<!doctype html>\n<title>' + a.name + '</title>\n<h1>Welcome</h1>\n')
  if (a.php) add(22, 7, 'index.php', 'text', 1, 2, '<?php echo "Welcome";')
  if (a.type === 2) {
    add(23, 2, 'dist')
    add(24, 23, 'index.html', 'text', 2, 2, '<h1>Production build</h1>')
  }
  add(17, 8, 'screen.css', 'text', 8, 8, 'body { color: #182538; }\n')
  if (a.container) {
    add(19, 2, 'web')
    add(20, 19, 'public')
    add(
      21,
      20,
      a.php ? 'index.php' : 'index.html',
      'text',
      1,
      2,
      a.php ? '<?php echo "Welcome";' : '<h1>Welcome</h1>'
    )
  }
  add(
    18,
    2,
    'README.md',
    'text',
    1,
    8,
    '# ' + a.name + '\n\nBuilt in CI. Change source files in your repository.\n'
  )
  items.find((x) => x.id === 11).star = true
  return items
}
const fsUI = reactive({
  picking: false,
  dir: 1,
  query: '',
  checked: [],
  sort: 'name',
  desc: false,
  expanded: [1],
  tree: false
})
const fm = reactive({
  get items() {
    return curr.value.disk
  },
  by(id) {
    return this.items.find((x) => x.id === id)
  },
  children(id) {
    return this.items.filter((x) => x.parent === id)
  },
  path(id) {
    const arr = []
    let f = this.by(id)
    while (f) {
      arr.unshift(f)
      f = this.by(f.parent)
    }
    return arr
  },
  hidden(f) {
    return this.path(f.id).some((x) => x.trash)
  },
  locked(f) {
    return this.path(f.id)[0].id === 2
  },
  get dir() {
    return this.by(fsUI.dir)
  },
  get write() {
    return !!this.dir && !this.locked(this.dir)
  },
  get folders() {
    return this.items.filter((x) => x.kind === 'folder' && !this.hidden(x))
  },
  get roots() {
    return this.folders.filter((x) => !x.parent && (!fsUI.picking || x.id === 2))
  },
  get tree() {
    const lines = []
    const walk = (f, depth) => {
      const sub = this.folders.filter((x) => x.parent === f.id)
      lines.push({ f, depth, branch: sub.length > 0 })
      if (fsUI.expanded.includes(f.id)) sub.forEach((x) => walk(x, depth + 1))
    }
    this.roots.forEach((f) => walk(f, 0))
    return lines
  },
  get list() {
    const q = fsUI.query.trim().toLowerCase()
    const data = this.items.filter((f) => {
      if (!f.parent) return false
      if (fsUI.dir === 'trash') return f.trash && f.name.toLowerCase().includes(q)
      if (this.hidden(f)) return false
      if (fsUI.dir === 'star' && !f.star) return false
      if (this.dir && (q ? !this.path(f.parent).some((x) => x.id === fsUI.dir) : f.parent !== fsUI.dir))
        return false
      return f.name.toLowerCase().includes(q)
    })
    const k = fsUI.sort
    return data.sort(
      (a, b) =>
        Number(b.kind === 'folder') - Number(a.kind === 'folder') ||
        (fsUI.desc ? -1 : 1) * (k === 'name' ? a.name.localeCompare(b.name) : a[k] - b[k])
    )
  },
  get picked() {
    return this.list.filter((f) => fsUI.checked.includes(f.id))
  },
  get modifiable() {
    return fsUI.dir !== 'trash' && this.picked.every((f) => !this.locked(f))
  },
  get selectedRoots() {
    return this.picked.filter((x) => !this.path(x.parent).some((y) => fsUI.checked.includes(y.id)))
  },
  get places() {
    return this.folders
      .filter((x) => !this.locked(x) && !this.path(x.id).some((y) => fsUI.checked.includes(y.id)))
      .map((x) => this.full(x))
  },
  full(x) {
    return (
      '/' +
      this.path(x.id)
        .map((y) => y.name)
        .join('/')
    )
  },
  icon(x) {
    return {
      folder: 'folder',
      image: 'image',
      text: x.name.endsWith('.csv') ? 'sheet' : 'file-text',
      archive: 'file-archive'
    }[x.kind]
  },
  size(x) {
    return x.kind === 'folder'
      ? this.children(x.id).filter((y) => !y.trash).length +
          ' item' +
          (this.children(x.id).filter((y) => !y.trash).length === 1 ? '' : 's')
      : x.size + ' KB'
  },
  age(x) {
    return x.age === 0 ? 'Today' : x.age === 1 ? 'Yesterday' : x.age + ' days ago'
  },
  sort(k) {
    if (fsUI.sort === k) fsUI.desc = !fsUI.desc
    else {
      fsUI.sort = k
      fsUI.desc = false
    }
  },
  all() {
    fsUI.checked = this.picked.length === this.list.length ? [] : this.list.map((x) => x.id)
  },
  visit(id) {
    if (editing.value?.key.startsWith('rename')) editing.value = null
    fsUI.dir = id
    fsUI.checked = []
    fsUI.query = ''
    fsUI.tree = false
    for (const x of this.path(id)) if (!fsUI.expanded.includes(x.id)) fsUI.expanded.push(x.id)
  },
  toggle(id) {
    fsUI.expanded = fsUI.expanded.includes(id) ? fsUI.expanded.filter((n) => n !== id) : [...fsUI.expanded, id]
  },
  invalid(name, parent, except) {
    if (
      !name?.trim() ||
      name.trim() !== name ||
      name === '.' ||
      name === '..' ||
      name.includes('/') ||
      name.includes('\\') ||
      name.length > 120
    )
      return 'Use a single file name with up to 120 characters.'
    if (
      this.children(parent).some((x) => x.id !== except && !x.trash && x.name.toLowerCase() === name.toLowerCase())
    )
      return 'That name is already in use here.'
  },
  unique(name, parent) {
    let alt = name,
      n = 1
    while (this.children(parent).some((x) => x.name.toLowerCase() === alt.toLowerCase() && !x.trash))
      alt = name + ' (' + n++ + ')'
    return alt
  },
  done(text) {
    fsUI.checked = []
    fsUI.query = ''
    record(text)
  },
  create(kind) {
    if (!this.write) return
    const folder = kind === 'folder',
      target = fsUI.dir
    form(
      folder ? 'New folder' : 'New file',
      ['Name'],
      { Name: folder ? 'untitled' : 'notes.txt' },
      (v) => {
        const x = {
          id: newID(),
          name: v.Name,
          parent: target,
          kind,
          mode: folder ? '0750' : '0640',
          size: 0,
          age: 0,
          versions: [],
          body: ''
        }
        this.items.push(x)
        this.done('Created ' + v.Name)
        if (!folder) this.inspect(this.by(x.id), true)
      },
      'Create',
      this.full(this.dir)
    )
    modal.value.validate = (v) => this.invalid(v.Name, target)
  },
  rename(f) {
    form(
      'Rename',
      ['Name'],
      { Name: f.name },
      (v) => {
        f.name = v.Name
        this.done('Item renamed')
      },
      'Rename'
    )
    modal.value.validate = (v) => this.invalid(v.Name, f.parent, f.id)
  },
  changeMode() {
    const files = this.picked
    form(
      'Change permissions',
      ['Mode'],
      { Mode: files[0].mode },
      (v) => {
        for (const x of files) x.mode = v.Mode
        this.done('Permissions updated')
      },
      'Apply permissions',
      'Enter four octal digits, for example 0640 for a file or 0750 for a folder. Changes apply to ' +
        files.length +
        ' selected items only.'
    )
    modal.value.validate = (v) => (/^0[0-7]{3}$/.test(v.Mode) ? '' : 'Use a value between 0000 and 0777.')
  },
  pack(f) {
    const x = snapshot(f)
    x.sub = this.children(f.id)
      .filter((y) => !y.trash)
      .map((y) => this.pack(y))
    return x
  },
  unpack(x, id) {
    const item = { ...snapshot(x), id: newID(), parent: id, name: this.unique(x.name, id), age: 0, star: false }
    delete item.sub
    this.items.push(item)
    x.sub?.forEach((y) => this.unpack(y, item.id))
  },
  transfer(copy) {
    const batch = this.selectedRoots,
      paths = this.places
    form(
      copy ? 'Copy to folder' : 'Move to folder',
      [['Destination', paths]],
      { Destination: paths[0] },
      (v) => {
        const dest = this.folders.find((x) => this.full(x) === v.Destination)
        for (const x of batch) {
          if (copy) this.unpack(this.pack(x), dest.id)
          else if (x.parent !== dest.id) {
            x.name = this.unique(x.name, dest.id)
            x.parent = dest.id
          }
        }
        this.visit(dest.id)
        this.done(copy ? 'Copied to ' + dest.name : 'Moved to ' + dest.name)
      },
      copy ? 'Copy here' : 'Move here',
      'Existing names are kept. Conflicting copies receive a number.'
    )
  },
  compress() {
    const dest = this.write ? fsUI.dir : 1,
      batch = this.selectedRoots
    form(
      'Compress selection',
      ['Archive name'],
      { 'Archive name': 'archive.zip' },
      (v) => {
        const payload = batch.map((x) => this.pack(x))
        this.items.push({
          id: newID(),
          parent: dest,
          name: v['Archive name'],
          mode: '0640',
          kind: 'archive',
          payload,
          age: 0,
          size: Math.max(1, Math.round(JSON.stringify(payload).length / 1000))
        })
        this.visit(dest)
        this.done('Archive created')
      },
      'Compress',
      'Creates a simulated ZIP in ' + this.full(this.by(dest)) + '.'
    )
    modal.value.validate = (v) =>
      this.invalid(v['Archive name'], dest) ||
      (!v['Archive name'].endsWith('.zip') ? 'Use the .zip extension.' : '')
  },
  extract(x) {
    confirm(
      'Extract archive?',
      x.payload.map((f) => f.name).join(', ') + ' · Existing files will be kept.',
      'Extract',
      () => {
        x.payload.forEach((y) => this.unpack(y, x.parent))
        this.visit(x.parent)
        this.done('Archive extracted')
      }
    )
  },
  trash() {
    const batch = this.selectedRoots
    confirm(
      'Move to trash?',
      batch.map((x) => x.name).join(', ') + '. You can restore these items from Trash.',
      'Move to trash',
      () => {
        for (const x of batch) x.trash = true
        this.done('Moved to trash')
      },
      { danger: true }
    )
  },
  restore() {
    const batch = this.picked
    for (const x of batch) {
      if (this.hidden(this.by(x.parent))) x.parent = 1
      x.name = this.unique(x.name, x.parent)
      x.trash = false
    }
    this.done('Restored ' + batch.length + ' items')
  },
  upload() {
    if (!this.write) return
    const samples = [
      ['campaign.svg', 'image', 214],
      ['catalog.csv', 'text', 14],
      ['announcement.txt', 'text', 1]
    ]
    open({
      kind: 'upload',
      title: 'Upload files',
      samples,
      values: { selection: ['campaign.svg'] },
      run: (v) => {
        for (const [name, kind, size] of samples.filter((x) => v.selection.includes(x[0]))) {
          this.items.push({
            id: newID(),
            name: this.unique(name, fsUI.dir),
            parent: fsUI.dir,
            kind,
            size,
            mode: '0640',
            age: 0,
            versions: [],
            body: name.endsWith('.csv') ? 'id,name\n01,Notebook' : 'Welcome to our new site.'
          })
        }
        this.done('Uploaded ' + v.selection.length + ' sample files')
      }
    })
  },
  view(f) {
    if (fsUI.dir === 'trash') return this.options(f)
    if (f.kind === 'folder') this.visit(f.id)
    else if (f.kind === 'archive') this.extract(f)
    else this.inspect(f)
  },
  inspect(f, editing = false) {
    open({
      kind: 'inspect',
      title: f.name,
      file: f,
      locked: this.locked(f),
      editing,
      values: { content: f.body },
      run: (v) => {
        if (v.content !== f.body) {
          f.versions.unshift(f.body)
          f.body = v.content
          f.age = 0
          f.size = Math.ceil(f.body.length / 1024)
          this.done('Saved ' + f.name)
        }
      }
    })
  },
  options(f) {
    fsUI.checked = [f.id]
    open({ kind: 'filemenu', title: f.name, file: f })
  },
  act(name, f) {
    dismiss()
    if (name === 'Open') this.view(f)
    if (name === 'Rename') inlineAt('rename' + f.id, () => this.rename(f))
    if (name === 'Edit') this.inspect(f, true)
    if (name === 'Star' || name === 'Unstar') {
      f.star = !f.star
      this.done(f.star ? 'Added to starred' : 'Removed from starred')
    }
    if (name === 'Move') this.transfer(false)
    if (name === 'Copy') this.transfer(true)
    if (name === 'Compress') this.compress()
    if (name === 'Permissions') this.changeMode()
    if (name === 'Trash') this.trash()
    if (name === 'Restore') this.restore()
    if (name === 'Download') download(f.name, f.kind === 'image' ? this.art(f) : f.body)
  },
  art(f) {
    const x = 80 + ((f.id * 73) % 350)
    return (
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 300"><rect width="600" height="300" fill="#d9e4ff"/><circle cx="' +
      x +
      '" cy="95" r="49" fill="#ffa25e"/><path d="M0 220L130 94L300 241L470 109L600 210V300H0" fill="#7193f4"/><path d="M0 170L180 244L345 136L600 258V300H0" fill="#2949ad"/></svg>'
    )
  },
  picture(f) {
    return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(this.art(f))
  },
  actions(f) {
    if (fsUI.dir === 'trash') return [['Restore', 'undo-2']]
    const writable = !this.locked(f)
    return [
      ['Open', 'eye'],
      ...(writable && f.kind === 'text' ? [['Edit', 'pencil']] : []),
      [f.star ? 'Unstar' : 'Star', 'star'],
      ...(['text', 'image'].includes(f.kind) ? [['Download', 'download']] : []),
      ['Copy', 'copy'],
      ['Compress', 'archive'],
      ...(writable
        ? [
            ['Rename', 'pencil-line'],
            ['Move', 'folder-input'],
            ['Permissions', 'lock'],
            ['Trash', 'trash-2']
          ]
        : [])
    ]
  }
})

// Only folders from the selected site's immutable release can be chosen.
const rootPath = (folder) =>
  fm
    .path(folder.id)
    .slice(1)
    .map((x) => x.name)
    .join('/') || '.'
const directory = reactive({
  get proxy() {
    return curr.value.type === 4
  },
  get service() {
    return serviceSite(curr.value)
  },
  get label() {
    return targetLabel(curr.value)
  },
  get key() {
    return this.proxy ? 'Upstream' : 'Root directory'
  },
  get saved() {
    return curr.value.pending?.[this.key] ?? curr.value.settings[this.key]
  },
  get draft() {
    return curr.value.rootDraft ?? this.saved
  },
  set draft(value) {
    curr.value.rootDraft = value
  },
  get savedPort() {
    return curr.value.pending?.['HTTP port'] ?? curr.value.settings['HTTP port']
  },
  get port() {
    return curr.value.portDraft ?? this.savedPort
  },
  set port(value) {
    curr.value.portDraft = String(value)
  },
  get changed() {
    return this.draft !== this.saved || (this.service && this.port !== this.savedPort)
  },
  get pending() {
    const p = curr.value.pending
    return !!(p?.[this.key] || (this.service && p?.['HTTP port']))
  },
  get folder() {
    return fm.folders.find((f) => fm.locked(f) && rootPath(f) === this.draft)
  },
  get error() {
    if (this.proxy) return upstreamError(this.draft)
    return this.folder ? '' : 'Choose an existing folder in Release. Use . for the top folder.'
  },
  get portError() {
    return this.service && (!/^[1-9]\d{0,4}$/.test(this.port) || Number(this.port) > 65535)
      ? 'Enter a port from 1 to 65535.'
      : ''
  },
  get resolved() {
    return resolvedPath(curr.value, this.draft)
  },
  get selected() {
    return resolvedPath(curr.value, rootPath(fm.dir))
  },
  reset() {
    delete curr.value.rootDraft
    delete curr.value.portDraft
  },
  browse() {
    const a = curr.value
    const id = this.folder?.id ?? 2
    go('Files & SSH', a)
    fsUI.picking = true
    fm.visit(id)
  },
  finish(select) {
    if (select && fm.dir && fm.locked(fm.dir)) this.draft = rootPath(fm.dir)
    go('Settings', curr.value)
    nextTick(() => document.getElementById('siteRoot')?.focus())
  },
  save() {
    const a = curr.value
    if (!this.changed || this.error || this.portError || editing.value) return
    const changes = { ...a.pending }
    const set = (key, value) => {
      if (value === a.settings[key]) delete changes[key]
      else changes[key] = value
    }
    set(this.key, this.proxy ? new URL(this.draft).origin : this.draft)
    if (this.service) set('HTTP port', this.port)
    if (Object.keys(changes).length) a.pending = changes
    else delete a.pending
    this.reset()
    record(this.pending ? 'Domain settings saved for staging' : 'Domain settings reset', a.name)
  }
})
const editing = ref(null)
watch(
  () => fsUI.query,
  () => {
    if (editing.value?.key.startsWith('rename')) editing.value = null
  }
)
function inlineAt(key, fn) {
  if (editing.value) {
    note('Finish the open edit or cancel it first.')
    return
  }
  fn()
  const draft = modal.value
  if (!draft || draft.kind !== 'form') return
  modal.value = null
  editing.value = { key, ...draft, original: JSON.stringify(draft.values) }
  nextTick(() => {
    const input = document.querySelector('.editArea input,.editArea [role="combobox"],.renamer input')
    input?.focus()
    if (key.startsWith('rename')) input?.select()
  })
}
const hasChanges = computed(() => editing.value && editing.value.original !== JSON.stringify(editing.value.values))
function saveEdit() {
  const e = editing.value
  const err = e.validate?.(e.values)
  if (err) {
    e.error = err
    return
  }
  editing.value = null
  e.run(e.values)
}
const checkmark = () => h(Icon, { name: 'check', size: 15 })
async function copyDomain(a) {
  try {
    await navigator.clipboard.writeText(a.name)
    note('Domain copied · ' + a.name)
  } catch {
    info(
      'Copy domain',
      [['Domain', a.name]],
      'Clipboard access is unavailable. Select the domain below to copy it manually.'
    )
  }
}
function siteActions(a) {
  const item = (label, name, onSelect, props = {}) => ({
    label,
    icon: () => h(Icon, { name, size: 16 }),
    onSelect,
    ...props
  })
  const access = [
    item(
      'Open site',
      'external-link',
      () => info('Open site', [['Address', 'https://' + a.name]], 'Sample domains stay inside this review.'),
      { disabled: a.stopped }
    ),
    item('Copy domain', 'copy', () => copyDomain(a))
  ]
  const pending = a.capture && !a.capture.done
  const changes = [
    item('Deploy', 'rocket', () => deploy(a)),
    pending || s.error?.site === a.id
      ? item(pending ? 'View backup progress' : 'Review backup', 'history', () => go('Backups', a))
      : item('Create backup', 'cloud-upload', () => backup(a))
  ]

  const pages = [
    ...(a.type === 4 ? [] : [item('File manager', 'folder-open', () => go('Files & SSH', a))]),
    item('View logs', 'scroll-text', () => go('Logs', a)),
    item('Settings', 'settings', () => go('Settings', a))
  ]
  const power = a.stopped
    ? item('Start site', 'play', () => stopSite(a))
    : item('Stop site', 'square', () => stopSite(a), { color: 'error', class: 'stopAction' })
  return [access, changes, pages, [power]]
}
function fileActions(f) {
  return fm.actions(f).map(([name, icon]) => ({
    label: name,
    icon: () => h(Icon, { name: icon, size: 16 }),
    color: name === 'Trash' ? 'error' : 'neutral',
    onSelect: () => {
      fsUI.checked = [f.id]
      setTimeout(() => fm.act(name, f), 10)
    }
  }))
}
watch(
  () => s.mode,
  (v) => document.documentElement.classList.toggle('night', v)
)
// Retain in-progress forms within this page without blocking edits in a sibling tab.
const tabDrafts = new Map()
watch([() => s.area, () => s.sid, () => s.page, () => s.login, () => s.tab], (now, previous) => {
  if (now.slice(0, 4).some((value, i) => value !== previous[i])) {
    tabDrafts.clear()
    editing.value = null
  } else {
    if (editing.value) tabDrafts.set(previous[4], editing.value)
    else tabDrafts.delete(previous[4])
    editing.value = tabDrafts.get(s.tab) || null
  }
})

function loadPage() {
  if (!location.hash) history.replaceState(null, '', '#/sites')
  route()
  return {
    ...workspace({
      s,
      active,
      curr,
      tabs,
      serverNav,
      serverTabs,
      selectServerTab,
      centerActiveTab,
      markStatus,
      go,
      open,
      modal,
      dismiss,
      create,
      accountEdit
    }),
    serverTabs,
    selectServerTab,
    shownPanels,
    editing,
    hasChanges,
    inlineAt,
    saveEdit,
    checkmark,
    fileActions,
    siteActions,
    directory,
    destination,
    s,
    fsUI,
    fm,
    sl,
    stamp,
    uuid,
    serverNav,
    login,
    logout,
    switchAuth,
    simulate,
    resolveError,
    go,
    dialog,
    modal,
    open,
    dismiss,
    closePanel,
    submit,
    note,
    active,
    curr,
    stages,
    tabs,
    metrics,
    ranges,
    metricData,
    metricVal,
    showMetric,
    types,
    versions,
    presets,
    filtered,
    markStatus,
    health,
    confirm,
    info,
    edit,
    create,
    setType,
    advance,
    backup,
    deploy,
    clone,
    promote,
    rollback,
    retire,
    stopSite,
    testStage,
    changeStage,
    taskDetails,
    pause,
    logs,
    download,
    statuses,
    when,
    clock,
    host,
    about,
    runChecks,
    dropStage,
    purge,
    accountEdit,
    drafts,
    fileAdd,
    manualSnapshot,
    record
  }
}
export { Icon, Mark }
export default loadPage
