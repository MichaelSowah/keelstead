// The installed console's data source: the management API through the console's
// session, CSRF, throttling and cross-tab sign-out. It supplies only facts the API
// returns. Actions it does not provide report that they are not connected yet.
import { reactive, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useConsole } from '../console'
import { types } from '../../dashboard/data.js'
import { sl } from '../../dashboard/model.js'

const host = location.hostname
const typeIndex = { php: 0, go: 1, static: 2, docker: 3, proxy: 4, node: 5 }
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
const minutesSince = (stamp) => (stamp ? Math.max(0, Math.floor((Date.now() - Date.parse(stamp)) / 60000)) : null)

// The approved screens read the review's site shape. Every field the API does not
// supply stays empty: no sample values.
function siteFrom(x) {
  const type = typeIndex[x.type] ?? -1
  const [kind, icon] = types[type] || [x.type, 'box']
  return {
    id: x.id,
    name: x.domain,
    user: '',
    type,
    kind,
    icon,
    version: '',
    hue: Math.max(0, type),
    rev: x.revision,
    age: minutesSince(x.lastBackupAt),
    php: false,
    container: !['static', 'proxy'].includes(x.type),
    state: stateLabel(x.state),
    created: '',
    runtime: kind,
    stage: null,
    stopped: x.state === 'stopped',
    retired: false,
    env: 'Production',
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
    scheduler: false,
    releases: [],
    repo: {},
    logs: []
  }
}

const s = reactive({
  live: true,
  authFailure: '',
  authBusy: false,
  loading: false,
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
  search: '',
  tab: '',
  filter: 'All',
  log: 'All',
  limit: '100',
  day: 'Today',
  role: 'Operator',
  alerts: true,
  page: 'Sites',
  sid: 0,
  server: host,
  services: [],
  engines: [],
  firewall: [],
  roles: [],
  schedules: [],
  destinations: [],
  snapshots: [],
  captures: [],
  partners: [],
  activity: [],
  dbServers: [],
  settings: { Hostname: host, 'Display name': 'Operator' },
  quotas: {},
  tokens: [],
  alertsConfig: [],
  account: false,
  area: 'sites',
  scenario: '',
  error: null,
  remaining: 0,
  expiry: ''
})

const aliases = {
  Applications: 'Sites',
  Jobs: 'Activity',
  'Activity log': 'Activity',
  Monitoring: 'Overview',
  Workers: 'Workers & Cron',
  Databases: 'Database'
}

function liveActions({ s, active, tabs, serverNav, serverTabs, dismiss, note, jump, centerActiveTab }) {
  const router = useRouter()
  const route = useRoute()
  const c = useConsole({ allSites: true })

  watch(
    () => [c.session.value, c.busy.value, c.cooldown.value, c.notice.value, c.page.value],
    () => {
      s.login = !c.session.value
      s.authBusy = c.busy.value || c.cooldown.value > 0
      s.loading = c.busy.value && !c.page.value
      s.authFailure = s.login ? c.notice.value : ''
      if (!s.login && c.notice.value) note(c.notice.value)
      if (s.login) s.sites = []
    },
    { immediate: true }
  )
  watch(c.expires, (v) => (s.expiry = v ? new Date(v).toISOString().slice(11, 16) + ' UTC' : ''))
  watch(c.page, (page) => {
    if (page) s.sites = page.items.map(siteFrom)
  })
  // A site's detail read replaces the list's summary of its workers.
  watch(c.site, (detail) => {
    if (!detail) return
    const site = siteFrom({ ...detail, workers: 'none' })
    site.workers = detail.workers.map((w) => ({ Group: w.group, Replicas: w.desired, Running: w.running }))
    delete site.workerHealth
    const at = s.sites.findIndex((a) => a.id === detail.id)
    if (at < 0) s.sites.push(site)
    else s.sites[at] = site
  })

  function sync() {
    const hash = decodeURIComponent(route.hash.slice(1))
    s.sid = route.name === 'site' ? String(route.params.id) : 0
    s.area = route.name === 'site' ? 'site' : ['server', 'activity', 'job'].includes(route.name) ? 'server' : 'sites'
    if (s.area === 'site') s.page = tabs.value.find((p) => sl(p) === hash) || 'Overview'
    else if (s.area === 'server') {
      const [page, tab] = route.name === 'server' ? hash.split('/') : ['activity', hash]
      s.page = serverNav.find(([p]) => sl(p) === page)?.[0] || 'Overview'
      s.tab = serverTabs.value.find((t) => sl(t) === tab) || serverTabs.value[0] || ''
    } else s.page = 'Sites'
    s.mobile = false
    s.account = false
    s.folder = '/'
    s.log = 'All'
    s.search = ''
    const site = active.value.find((a) => a.id === s.sid)
    document.title = (site ? site.name + ' · ' + s.page : s.page) + ' · Keelstead'
    dismiss()
    nextTick(centerActiveTab)
  }
  watch(() => route.fullPath, sync, { immediate: true })
  watch(tabs, () => s.area === 'site' && sync())

  function go(page = 'Sites', a = null, tab = '') {
    page = aliases[page] || (page === 'Backups' && !a ? 'Storage & backups' : page)
    if (a)
      void router
        .push({ name: 'site', params: { id: a.id }, hash: page === 'Overview' ? '' : '#' + sl(page) })
        .then(() => tab && nextTick(() => jump(tab)))
    else if (page === 'Sites') void router.push('/environments')
    else if (page === 'Activity') void router.push({ path: '/server/activity', hash: tab ? '#' + sl(tab) : '' })
    else void router.push({ path: '/server', hash: '#' + sl(page) + (tab ? '/' + sl(tab) : '') })
  }
  function login({ password }) {
    c.password.value = password || ''
    c.login()
  }
  return { go, login, logout: () => c.logout(), switchAuth() {} }
}

export default { s, host, actions: liveActions }
