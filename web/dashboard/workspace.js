import {localTime} from './team.js'
import {newAddress} from './proxy.js'
import { computed, reactive, nextTick, watch } from 'vue'
import { failingJobs } from './cron.js'
import { certificateIssues } from './domainReview.js'

const siteIcons = {
  Overview: 'layout-dashboard',
  Staging: 'git-branch',
  Deployments: 'rocket',
  Domains: 'globe',
  Environment: 'braces',
  Routing: 'waypoints',
  Database: 'database',
  'Workers & Cron': 'cpu',
  'Files & SSH': 'folder-closed',
  Backups: 'history',
  Logs: 'scroll-text',
  Settings: 'settings'
}
const sectionInfo = {
  Services: 'Manage system services and installed runtimes.',
  'Storage & backups': 'Check disk usage, recovery points and backup schedules.',
  Security: 'Manage firewall rules and access to the control panel.',
  Users: 'Manage users, roles and site access.',
  Activity: 'Review jobs, deployments and changes to this server.',
  Settings: 'Configure this server, its integrations and recovery options.',
  'Workers & Cron': 'Manage worker groups, the scheduler and recurring tasks.',
  Domains: 'Manage domain names, HTTPS certificates and routing rules.',
  Environment: 'Manage the variables your application reads when it starts.',
  Database: 'Manage databases and database users.',
  Deployments: 'Review releases, build settings and migrations.',
  'Files & SSH': 'Browse site files and manage remote access.',
  Staging: 'Test changes in a private copy of your site.',
  Logs: 'Inspect recent requests and application output.',
  Backups: 'Review captures, schedules and recovery options.'
}
const fieldHelp = {
  Engine: 'The process that serves PHP requests.',
  'PHP version': 'Test runtime changes in staging before promotion.',
  'Memory limit': 'Memory for the whole site container.',
  'PHP threads': 'Number of threads available to handle requests.',
  'Max execution time': 'Time limit for a script to run, in seconds.',
  'Max input time': 'Time limit for parsing request data, in seconds.',
  'Max input vars': 'Maximum number of input variables in a request.',
  'Upload limit': 'Maximum size of an individual uploaded file.',
  'POST limit': 'Maximum total size of the request body.',
  Hostname: 'Identifies this server throughout the workspace.',
  'Time zone': 'Time zone used for the server.',
  'Server region': 'Location of the host.',
  'Panel domain': 'Address used to access this control panel.',
  'Session timeout': 'Time before an inactive session expires.'
}
const system = matchMedia('(prefers-color-scheme: dark)')
const prefs = reactive({ theme: 'System', grid: true, collapsed: false, sort: 'Default' })
const key = 'keelstead-refined-display'
try {
  const saved = JSON.parse(localStorage.getItem(key))
  if (['Light', 'Dark', 'System'].includes(saved?.theme)) prefs.theme = saved.theme
  if (typeof saved?.grid === 'boolean') prefs.grid = saved.grid
  prefs.collapsed = saved?.collapsed === true
} catch {}
export function workspace({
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
}) {
  const drawerWidth = matchMedia('(max-width: 1020px)')
  const ui = reactive({ narrow: drawerWidth.matches, query: '', filter: 'All sites', type: 'All types' })
  const compactRail = computed(() => !ui.narrow && prefs.collapsed)
  watch(compactRail, () => nextTick(centerActiveTab))
  const railTip = {
    content: { side: 'right', sideOffset: 12 },
    delayDuration: 150,
    disableHoverableContent: true,
    ui: { content: 'railTooltip' }
  }
  const resetSites = () => Object.assign(ui, { query: '', filter: 'All sites', type: 'All types' })
  function applyTheme() {
    s.mode = prefs.theme === 'Dark' || (prefs.theme === 'System' && system.matches)
  }
  watch(() => prefs.theme, applyTheme, { immediate: true })
  system.addEventListener('change', applyTheme)
  watch(prefs, () => {
    try {
      localStorage.setItem(
        key,
        JSON.stringify({ theme: prefs.theme, grid: prefs.grid, collapsed: prefs.collapsed })
      )
    } catch {}
  })
  const initials = computed(() =>
    (s.accounts?.me?.Name || s.settings['Display name'])
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((x) => x[0])
      .join('')
      .toUpperCase()
  )
  const siteTypes = computed(() => ['All types', ...new Set(active.value.map((a) => a.kind).sort())])
  function match(a, f) {
    if (f === 'Running' && markStatus(a) === 'Private preview') return true
    if (f === 'No backup') return a.age === null
    if (f === 'Needs attention') return !!a.proxy?.next || !!a.expiryAlert || a.age === null || markStatus(a) === 'Attention'
    return f === 'All sites' || markStatus(a) === f
  }
  const category = computed(() =>
    active.value.filter(
      (a) =>
        (ui.type === 'All types' || a.kind === ui.type) &&
        [a.name, a.kind, a.version, ...a.domains.map((d) => d.Domain)]
          .join(' ')
          .toLowerCase()
          .includes(ui.query.trim().toLowerCase())
    )
  )
  const counts = computed(() =>
    ['All sites', 'Running', 'Needs attention', 'Stopped', 'No backup'].map((f) => [
      f,
      category.value.filter((a) => match(a, f)).length
    ])
  )
  const shown = computed(() => {
    const list = category.value.filter((a) => match(a, ui.filter))
    if (prefs.sort === 'Domain') list.sort((a, b) => a.name.localeCompare(b.name))
    if (prefs.sort === 'Oldest backup') list.sort((a, b) => (b.age ?? Infinity) - (a.age ?? Infinity))
    return list
  })
  watch(siteTypes, (v) => {
    if (!v.includes(ui.type)) ui.type = 'All types'
  })
  function statusText(a) {
    if (markStatus(a) !== 'Attention') return markStatus(a)
    if (a.workerHealth) return a.workerHealth === 'unknown' ? 'Workers unknown' : 'Workers below target'
    const total = a.workers.reduce((n, g) => n + Number(g.Replicas), 0)
    const running = a.workers.reduce((n, g) => n + Number(g.Running), 0)
    return running + ' of ' + total + ' workers'
  }
  const issues = computed(() =>
    (s.rights?.server!==false && s.notifications?.failure?[{
      a:{name:'Alerts are not arriving'},message:s.notifications.failure.reason+' · '+localTime(s.notifications.failure.time),
      page:'Settings',tab:'Notifications',icon:'bell'
    }]:[]).concat(active.value.flatMap((a) => [
      ...(a.proxy?.next?[{a,message:newAddress(a.proxy)+' · '+a.proxy.address+' → '+a.proxy.next,page:'Settings',icon:'network'}]:[]),
      ...certificateIssues(a).map(message=>({a,message,page:'Domains',icon:'shield-check'})),
      ...failingJobs(a).map(name=>({a,message:name+' · Three consecutive failures',page:'Workers & Cron',icon:'clock'})),
      ...(a.expiryAlert ? [{a,message:a.expiryAlert==='renew'?'Staging expiry · Needs renewing':'Staging expiry · Review required',page:'Staging',icon:'clock'}] : []),
      ...(markStatus(a) === 'Attention'
        ? [{ a, message: statusText(a) + (a.workerHealth ? '' : ' running'), page: 'Workers & Cron', icon: 'cpu' }]
        : []),
      ...(a.age === null ? [{ a, message: 'No backup recorded', page: 'Backups', icon: 'cloud-off' }] : [])
    ]))
  )
  const groupedServer = computed(() => [
    ['Server', serverNav.slice(0, 3)],
    ['Admin area', serverNav.slice(3)]
  ])
  const description = computed(() =>
    curr.value && s.page === 'Settings'
      ? 'Manage the runtime, cache and access rules for this site.'
      : sectionInfo[s.page]
  )
  const results = computed(() => {
    const group = modal.value?.kind
    const entries = active.value.map((a) => [a.name, a.kind, 'layers', () => go('Overview', a)])
    if (group !== 'switch') {
      entries.unshift(['Sites', s.settings.Hostname, 'layers', () => go()])
      if (curr.value)
        entries.push(...[...tabs.value, 'Staging', 'Routing'].map((t) => [t, curr.value.name, siteIcons[t], () => go(t, curr.value)]))
      if (serverTabs.value.length > 1)
        entries.push(...serverTabs.value.map((t) => [t, s.page, 'panel-top', () => selectServerTab(t)]))
      entries.push(
        ...(s.rights?.server===false?[]:serverNav).map(([n, i], index) => [
          n === 'Overview' ? 'Server overview' : n,
          index < 3 ? 'Server' : 'Admin area',
          i,
          () => go(n)
        ]),
        ...(s.rights?.add===false?[]:[['Add site', 'New application', 'plus', create]]),
        ['Account settings', 'Preferences', 'user', accountEdit]
      )
    }
    return [
      {
        id: 'destinations',
        items: entries.map(([label, suffix, icon, run]) => ({
          label,
          suffix,
          icon: 'i-lucide-' + icon,
          onSelect: () => {
            dismiss()
            run()
          }
        }))
      }
    ]
  })
  function utility(kind) {
    s.account = false
    s.mobile = false
    open({
      kind,
      title: {
        palette: 'Search Keelstead',
        switch: 'Switch site',
        guide: 'Quick guide',
        alerts: 'Needs attention',
        hosts: 'Current server'
      }[kind]
    })
  }
  function showServer() {
    if (s.area !== 'server' || !ui.narrow) go('Overview')
    if (ui.narrow) s.mobile = true
  }
  function closeServer() {
    s.mobile = false
    nextTick(() => document.querySelector('.serverLink')?.focus())
  }
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && s.mobile) closeServer()
    // In a text on a Mac, Ctrl+K is a key of the editor.
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k' && !s.login && !e.defaultPrevented) {
      e.preventDefault()
      if (!modal.value && !document.querySelector('[role=dialog]')) utility('palette')
    }
  })
  watch(
    () => s.mobile,
    (v) => {
      if (v) nextTick(() => document.querySelector('.railClose')?.focus())
    }
  )
  drawerWidth.addEventListener('change', (e) => {
    ui.narrow = e.matches
    s.mobile = false
  })
  return {
    fieldHelp,
    ui,
    showServer,
    closeServer,
    prefs,
    compactRail,
    railTip,
    initials,
    shown,
    siteTypes,
    counts,
    statusText,
    issues,
    description,
    groupedServer,
    utility,
    results,
    resetSites
  }
}
