import {actorLabel,zone,localTime,denied} from './team.js'
import {ciLabel} from './ci.js'
import { filesGone } from './project.js'
import { databaseRecords, databaseBlock, disableAction, guardDatabaseAction } from './database.js'
import { serviceSite, targetLabel, resolvedPath, destination, upstreamError } from './serving.js'
import { workspace } from './workspace.js'
import { siteTabs } from './sitePages.js'
import { staticClosed, staticShort } from './staticSite.js'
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
  privateOps
} from './data.js'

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
          : m < 2880
            ? '1 day ago'
            : Math.floor(m / 1440) + ' days ago'
const snapshot = (x) => JSON.parse(JSON.stringify(x))
const enabled = ['Enabled', 'Disabled'],
  yes = ['Yes', 'No']
const sl = (x) => x.toLowerCase().replaceAll(' & ', '-').replaceAll(' ', '-')
// A UTC calendar day such as "Nov 11, 2027".
const calendarDay = (at) =>
  new Date(at).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' })
const stamp = (m) =>
  m === null
    ? 'Never'
    : m === undefined
      ? 'Unknown'
      : localTime(Date.now() - m * 60000)

export { Icon, Mark, Lucide, editorFields, calendarDay, clock, when, snapshot, enabled, yes, sl, stamp }

// One dashboard UI over two data sources. A source supplies the state `s`, the
// host name and its actions. The review source simulates every action with
// sample data. The live source connects actions to the management API; an
// action it does not provide reports that it is not connected yet.
export function createModel(source) {
  const { s, host } = source
  const tabs = computed(() => siteTabs(curr.value))
  const serverNav = [
    ['Overview', 'layout-dashboard'],
    ['Services', 'boxes'],
    ['Storage & backups', 'hard-drive'],
    ['Security', 'shield-check'],
    ['Users', 'users'],
    ['Activity', 'activity'],
    ['Settings', 'settings-2']
  ]
  watch(()=>s.accounts?.me?.Zone,value=>zone.value=value||'UTC',{immediate:true})
  const active = computed(() => s.sites.filter(a=>!a.retired && (!Array.isArray(s.rights?.sites)||s.rights.sites.includes(a.stagingOf?.name||a.name))))
  const auditFilter=reactive({person:'',site:''})
  const auditRows=computed(()=>s.activity.filter(entry=>!s.rights || s.rights.server || s.rights.audit&&active.value.some(site=>site.name===entry.target||site.stage?.name===entry.target)))
  const who=entry=>actorLabel(entry,s.roles)
  const auditPeople=computed(()=>[...new Set(auditRows.value.map(who))])
  const auditSites=computed(()=>[...new Set(active.value.flatMap(a=>[a.name,...(a.stage?[a.stage.name]:[])]))])
  const filteredAudit=computed(()=>auditRows.value.filter(x=>(!auditFilter.person||who(x)===auditFilter.person)&&(!auditFilter.site||x.target===auditFilter.site)))
  const curr = computed(() => active.value.find((a) => a.id === s.sid))
  // The list of sites knows only a summary. Its empty fields say nothing about
  // the site, so its page waits for the details.
  const unread = computed(() => !!s.live && !curr.value?.detailLoaded)
  const stages = computed(() => active.value.filter((a) => a.stage))
  const focused = computed(() => (curr.value ? [curr.value] : active.value))
  function centerActiveTab() {
    document
      .querySelector('.section-tabs [role="tab"][data-state="active"]')
      ?.scrollIntoView({ inline: 'nearest', block: 'nearest' })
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
  // A link can name a section of a page. It is shown once everything above it
  // has been read, or it would move away again.
  watch(
    [() => s.part, unread, () => curr.value?.ops?.domains?.loading, () => curr.value?.ops?.routing?.loading],
    ([part, ...waits]) => {
      if (!part || !curr.value || waits.some(Boolean)) return
      s.part = ''
      nextTick(() => jump(part))
    }
  )
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') s.account = false
  })
  const dialog = ref(null),
    modal = ref(null)
  let timer
  function note(message) {
    clearTimeout(timer)
    s.notice = message
    timer = setTimeout(() => (s.notice = ''), 3600)
  }
  // A text of a site that is not saved. It outlives a change of the page.
  const openFile = ref(null)
  const unsaved = () => {
    const m = openFile.value
    return !!m?.editing && (!!m.sending || m.file.body !== m.values.content || m.draft != null)
  }
  window.addEventListener('beforeunload', (e) => { if (unsaved()) e.preventDefault() })
  // Closes the open file and then goes on, or asks first.
  function leaveFile(then = () => {}) {
    const m = openFile.value
    if (unsaved()) return void (m.exit = then)
    openFile.value = null
    then()
  }
  function closePanel() {
    const m = modal.value
    if (['application', 'deployment'].includes(m?.kind) && m.sending) return
    if (m?.kind==='conflict') return m.choose('Skip',false)
    dismiss()
  }
  // Leaving the page answers the question about a file that exists as well, or
  // the files after it would never be sent.
  function dismiss() {
    const m = modal.value
    modal.value = null
    if (m?.kind === 'conflict') m.left?.()
  }
  function open(m) {
    if (m.kind === 'text') return void (openFile.value = { values: {}, exit: null, ...m })
    modal.value = { values: {}, ...m }
  }
  function confirm(title, text, label, run, opts = {}) {
    open({ title, text, label, run, kind: 'confirm', ...opts })
  }
  function form(title, fields, values, run, label = 'Save changes', text = '') {
    open({ title, fields: editorFields(...fields), values: snapshot(values), kind: 'form', run, label, text })
  }
  async function saveFile(m, asCopy) {
    if (m.sending || !m.editing || m.locked) return
    const content = m.values.content
    m.sending = true
    m.copying = !!asCopy
    m.error = ''
    m.exit = null
    try {
      const result = await m.save({content, original:m.original, asCopy})
      if (result?.error) {
        m.error=result.error
        m.conflict=!!result.conflict
        m.gone=!!result.gone
      } else if (result?.saved) {
        Object.assign(m, { original: content, conflict: false, gone: false, draft: null, saved: true })
        // Whoever wanted to leave meanwhile can go now, unless more was typed.
        const then = m.values.content === content && m.exit
        if ((asCopy || then) && openFile.value === m) openFile.value = null
        if (then) {
          m.exit = null
          then()
        }
      } else m.error='Could not confirm the save. Your edits are still here.'
    } catch {
      m.error='Could not save the file. Your edits are still here.'
    } finally {
      m.sending=false
    }
  }
  function submit(action) {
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
  function filtered(items) {
    return items.filter(
      (a) => (s.filter === 'All' || s.filter === a.kind) && a.name.toLowerCase().includes(s.search.toLowerCase())
    )
  }
  // Live sites carry the list API's worker health code until their workers load.
  function health(a) {
    if (a.workerHealth) return ['below-target', 'unknown'].includes(a.workerHealth)
    return a.workers.some((w) => w.Running < Number(w.Replicas))
  }
  function markStatus(a) {
    return a.registered ? 'Registered' : a.stopped ? 'Stopped' : health(a) ? 'Attention' : a.privatePreview ? 'Private preview' : 'Running'
  }
  const ranges = ['1h', '6h', '24h', '7d']
  // A source may supply the server's own facts and metric cards. Without
  // history (s.history === false) charts hide and the ranges stay dimmed.
  const serverCard = computed(
    () =>
      s.serverCard ?? {
        name: s.settings.Hostname,
        status: 'Online',
        facts: [
          ['System', 'Ubuntu 24.04 LTS'],
          ['Address', '192.0.2.10'],
          ['Region', s.settings['Server region']],
          ['Hardware', '4 vCPUs · 8 GB RAM']
        ]
      }
  )
  const metricRows = computed(() => s.metricRows ?? metrics)
  const history = computed(() => s.history !== false)
  const rangeAttrs = computed(() =>
    history.value ? {} : { disabled: true, 'aria-disabled': 'true', title: 'History is unavailable for this reading.' }
  )
  function pickRange(i) {
    if (history.value) s.range = i
  }
  // A source with gaps in its history supplies its own filled area.
  const metricArea = (i) => ('metricArea' in provided ? x.metricArea(i) : metricData(i) + ' L240 52 H0Z')
  function showMetric(i) {
    open({ title: metricRows.value[i][0], kind: 'metric', index: i })
  }

  function validDomain(d) {
    return /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/i.test(d) && d.length < 150
  }
  function exists(name) {
    return active.value.some((a) => a.domains.some((d) => d.Domain === name) || a.stage?.name === name)
  }
  function choose(title, fn, list = active.value) {
    open({ title, kind: 'choose', fn, list })
  }
  function cli(action, target, command, reason = '', databases) {
    open({ kind: 'cli', title: action, text: privateOps, command, target, reason, databases })
  }
  // Commands a source gives for finishing a restore, run on the server.
  function reviewRestore(a) {
    cli('Finish the restore', a.name, a.restoreSteps, 'Run them one at a time and check each result before the next.')
  }
  function download(name, content) {
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([content], { type: 'text/plain' }))
    a.download = name
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }

  // `need` names the source action behind the button: off when not provided.
  const act = (name, fn, icon = '', need = '') => {
    const attrs = need ? off(need) : {}
    return { name, fn: attrs.disabled ? notConnected : fn, icon, attrs }
  }
  function reviewRollback(site, release) {
    const action = act('Roll back', () => rollback(site, release), '', 'rollback')
    const reason = s.flow?.rollbackReason(site)||(release.kept===false?filesGone(release):'')
    if (reason) action.attrs = { disabled: true, title: reason, 'aria-description': reason }
    return action
  }
  const pill = (label) => ({ pill: label })
  const label = (name, sub, site) => ({ name, sub, site })
  const table = (headers, rows, add = null, empty = 'No entries yet.') => ({
    headers: headers.split('|'),
    rows,
    add,
    empty
  })
  const row = (cells, ...actions) => ({ cells, actions: actions.filter(Boolean) })
  const info = (title, facts, text = '', detail = {}) => open({ ...detail, kind: 'confirm', title, facts, text, label: 'Done' })
  const add = (name, fn) => act(name, fn, 'plus')
  const update = (...args) => act('Edit', () => edit(...args))
  const del = (n, l, r) => act('Remove', () => remove(n, l, r), '', 'remove')
  const conf = (title, obj, fields, tip = '') => ({
    config: title,
    fields: fields.map((f) => {
      const k = typeof f === 'string' ? f : f[0]
      return [k, obj[k] ?? '—']
    }),
    tip,
    edit: () => edit(title, obj, fields, undefined, tip),
    attrs: off('edit')
  })
  function collection(title, items, fields, defaults, sub = '') {
    const keys = fields.map((f) => (typeof f === 'string' ? f : f[0]))
    const action = (item) => editList(title, items, fields, defaults, item)
    return table(
      keys.join('|'),
      items.map((i) =>
        row(
          keys.map((k) => (['Status', 'Action'].includes(k) ? pill(i[k]) : i[k])),
          act('Edit', () => action(i), '', 'editList'),
          del(title, items, i)
        )
      ),
      act('Add ' + title, () => action(), 'plus', 'editList'),
      sub || 'No ' + title + ' entries yet.'
    )
  }
  function variableValue(v) {
    if (v.from) return 'From the site’s database'
    if (v.secret) return '••••••••'
    if (v.hidden) return 'Hidden · Save again to display'
    if (!v.value) return 'Empty value'
    if (v.value.length <= 80) return v.value
    return label(Array.from(v.value).slice(0, 72).join('') + '…', 'Edit to view the full value')
  }
  function recordsFor(p, t) {
    const a = curr.value,
      ls = focused.value,
      bs = s.backups.filter((x) => (a ? x.site === a.id : !x.site))
    if (p === 'Deployments' && t === 'Build settings')
      return s.live ? provided.sourceSettings(a) : conf(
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
    if (source.connected && p === 'Deployments' && t === 'Migrations')
      return table('Migration job|Result', (a.migrationFacts || []).map(x =>
        row([x.id, x.applied ? 'Applied' : 'Inspect ledger'])),
        act('Reconcile', () => cli('Reconcile migrations', a.name, 'keelstead site reconcile')),
        'No migration jobs recorded.')
    if (p === 'Deployments' && t === 'Migrations')
      return table(
        'Migration|Status|Runs',
        [
          ...(a.failedMigration ? [row([a.failedMigration, pill('Failed'), 1])] : []),
          ...(a.migrations || []).map((x) => row([x, pill('Completed'), 1]))
        ],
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
        'Release|Application|Actor|Deployed|Status',
        // A source may supply the server-wide history apart from the sites list.
        (!a && s.releaseSites ? s.releaseSites : ls)
          .flatMap((site) => site.releases.map((r, i) => ({ r, i, site })))
          .sort((x, y) => x.r.age - y.r.age)
          .map(({ r, i, site, live = r.live ?? !i }) =>
            row(
              [
                label(r.title, ('r' + r.rev + ' · ' + site.kind + ' ' + r.version + (r.ci?' · '+ciLabel(r.ci):r.edited?' · '+r.edited:r.file||r.commit?' · '+(r.file||r.commit.shortId):'')+(r.kept===false?(site.type===2?' · Files removed':' · Files no longer kept.'):'')).trim()),
                site.name,
                who(r),
                when(r.age),
                pill(live ? 'Live' : 'Previous')
              ],
              act('Details', () =>
                s.live ? provided.releaseDetails(site, r) : info(
                  'Release r' + r.rev,
                  r.facts || [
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
                    ...(r.port?[['HTTP port',r.port]]:[]),
                    ...(r.healthPath?[['Health path',r.healthPath]]:[]),
                    ['Actor', who(r)],
                    ['Revision', r.rev],
                    ['Version', r.version],
                    ['State', live ? 'Live' : 'Previous']
                  ],
                  r.note ?? r.title, {commandResult:r.ci,commandSite:site}
                )
              ),
              s.live && live && (staticClosed(site)
                ? {name:'Deploy' + staticShort(site),attrs:{disabled:true,title:staticClosed(site)},fn:notConnected}
                : act('Deploy', () => deploy(site), '', 'deploy')),
              s.live ? (live ? act('Roll back', () => rollback(site), '', 'rollback') : null)
                : live ? act('Deploy', () => deploy(site), '', 'deploy') : reviewRollback(site, r),
              r.kept===false && (r.file||r.commit) && act(r.file?'Send this ZIP again':'Deploy this commit again',()=>deploy(site,r),'','deploy')
            )
          ),
        a ? act('Deploy release', () => deploy(a), 'rocket', 'deploy') : null
      )
    if (p === 'Databases') {
      if (t === 'Servers')
        return table('Server|Engine|Connection|State', s.dbServers.map(server=>{
          const mysql=server.Engine.startsWith('MySQL')
          const missing=mysql && s.flow.mysqlMissing
          const service=s.services.find(item=>item.name===(mysql?'MySQL':'PostgreSQL'))
          return row([server.Name, server.Engine, missing?'—':'Private socket', pill(missing?'Not installed':service?.on?'Running':'Stopped')],
            missing?act('Install command',()=>cli('Install MySQL',host,s.flow.mysql.command,'Run once on the server.')):act('Services',()=>go('Services')))
        }))
      return databaseRecords(ls, a, t === 'Users', {
        table, row, label, pill, act, backup, newDB, dbUser, dbAction: provided.dbAction, blocked: provided.dbBlocked
      })
    }
    if (p === 'Backups') {
      // A source that cannot edit destinations here gives its own setup steps.
      if (t === 'Destinations' && 'setupDestination' in provided)
        return table(
          'Name|Provider|Region|Status',
          s.destinations.map((d) =>
            row([d.Name, d.Provider, d.Region, pill(d.Status)], act('Edit', () => x.setupDestination(d)))
          ),
          s.destinations.some((d) => d.Status !== 'Not configured')
            ? null
            : act('Add destination', () => x.setupDestination(), 'plus')
        )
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
      // BackupSchedules shows it. The number belongs to the panel.
      if (t === 'Schedules') {
        const m = a ? a.ops?.schedule : s.schedule
        return table('Scope', m?.saved ? [row([m.scope])] : [])
      }
      return table(
        'Recovery point|Created|Size|Status',
        bs.map((b) =>
          row(
            [
              { ...label(b.name, (b.schedule ? b.schedule+' · ' : '') + (b.remote ? 'Off-site' : 'Local') + ' · #' + (b.short ?? b.id)), kept: t === 'Restore' ? undefined : b.kept },
              when(b.age),
              b.size,
              pill(b.status ?? (b.verified ? 'Verified' : 'Pending'))
            ],
            act(t === 'Restore' ? 'Review restore' : 'Details', () => {
              if (t === 'Restore')
                return cli(
                  b.site ? 'Restore a private copy' : 'Whole-server recovery',
                  b.name,
                  'keelstead backup restore --help',
                  'Recovery point #' +
                    b.id +
                    (b.databases ? ' · Verify records and uploads before switching. Resume workers separately.' : !s.live && !b.site ? ' · A whole-server restore keeps database users and passwords.' : ' · Restore privately, verify records and uploads, then review cutover and resume workers separately.'),
                  b.databases
                )
              // A source may give its own facts; checksums stay on the server.
              info(
                'Backup #' + (b.short ?? b.id),
                b.facts ?? [
                  ['Scope', b.name],
                  ...(b.databases?.length ? [['Databases', b.databases.map(d=>d.name).join(', ')]] : []),
                  ['Revision', b.rev ? 'r' + b.rev : 'Multiple'],
                  ['Status', b.verified ? 'Verified' : 'Pending verification'],
                  ['Size', b.size],
                  ['Location', b.remote ? 'Local + S3' : 'Local']
                ],
                b.note ?? (b.databases?.length>1 ? 'Each database was copied separately. Snapshot times can differ.' : 'Encrypted sample archive. Verification checks the archive separately from job success.')
              )
            }),
            act(
              'Verify',
              () => {
                if (s.live) return x.archiveAction(a, a ? "site-verify" : "host-verify", b.id)
                b.verified = true
                job('Backup verified', b.name)
              },
              '',
              s.live ? 'archiveAction' : 'job'
            )
          )
        ),
        !a && t !== 'Restore'
          ? guardDatabaseAction(active.value.find(databaseBlock), act('Back up server', () => backup(a), 'cloud-upload'))
          : null
      )
    }
    if (p === 'Jobs') return null
    if (p === 'Services')
      return table(
        'Service|Version|Memory|State',
        s.services.filter(v=>!(v.name==='MySQL' && s.flow?.mysqlMissing)).map((v) =>
          row(
            [label(v.name, v.desc), v.version, v.on ? v.mem : '—', pill(v.state ?? (v.on ? 'Running' : 'Stopped'))],
            !['Redis','Varnish'].includes(v.name) && v.on && act('Restart', () => service(v, 'Restart'), '', 'service'),
            ['Redis','Varnish'].includes(v.name)?act('Not connected yet',null,'','externalCache'):act(v.on ? 'Stop' : 'Start', () => service(v, v.on ? 'Stop' : 'Start'), '', 'service')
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
              pill(v.state ?? (v.Available ? 'Installed' : 'Available'))
            ],
            act(v.Available ? 'Use version' : 'Install', () => {
              if (s.live) return notConnected()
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
              create({ runtime: v.Name, version: v.Version })
            }, '', s.live ? 'selectRuntime' : 'create')
          )
        )
      )
    if (p === 'Storage' && t === 'Disk usage')
      return table(
        'Category|Size|Share',
        (
          s.disk ?? [
            ['Release images', '19.2 GB', '39.5%'],
            ['Backups', '13.8 GB', '28.4%'],
            ['PostgreSQL', '8.1 GB', '16.7%'],
            ['Uploads', '5.4 GB', '11.1%'],
            ['System', '2.1 GB', '4.3%']
          ]
        ).map(([n, size, share]) =>
          row(
            [n, size, share],
            act('Inspect', () =>
              info(
                n,
                [
                  ['Stored', size],
                  ['Share of usage', share]
                ],
                s.diskNote ?? 'Sample accounting includes retained data. Shared images and current releases are protected.'
              )
            )
          )
        ),
        act('Disk limits', () => edit('Capacity', s.quotas, Object.keys(s.quotas)), 'settings-2', 'edit'),
        'Measuring disk usage…'
      )
    if (p === 'Storage' || (p === 'Applications' && t === 'Retired'))
      return table(
        'Retired site|Type|Revision|Lineage',
        (s.retired ?? s.sites.filter((x) => x.retired)).map((x) =>
            row(
              [x.name, x.kind, x.rev ? 'r' + x.rev : '—', pill(x.lineage ?? (x.stage ? 'Linked' : 'Pending check'))],
              act('Purge review', () =>
                cli(
                  'Retired site review',
                  x.name,
                  x.command ?? 'keelstead site retired',
                  x.reason ??
                    (x.stage
                      ? 'Blocked by staging lineage.'
                      : 'Future CLI preview only. Check dependencies, archive coverage, immutable identity and typed confirmation before any removal.')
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
          ['Session timeout', ['15 minutes', '30 minutes', '60 minutes']]
        ],
        'Private SSH tunnel only. No public listener is opened.'
      )
    if(p==='Users & roles')return {}
    if (p === 'Activity log' || (p === 'Security' && t === 'Audit'))
      return table(
        'Action|Target|Actor|Time',
        filteredAudit.value.map((x) =>
          row(
            [x.action, x.target, who(x), x.time ?? stamp(x.age)],
            act('Details', () =>
              info(
                'Activity details',
                x.facts ??
                  Object.entries(x)
                    .slice(0, 2)
                    .concat([
                      ['Actor', who(x)],
                      ['Time', stamp(x.age)]
                    ])
              )
            )
          )
        ),
        // A source that keeps the log elsewhere gives its own export.
        'exportAudit' in provided
          ? act('Export', () => x.exportAudit(), 'download')
          : act('Export sample', () => download('activity.json', JSON.stringify(filteredAudit.value, null, 2)), 'download')
      )
    if (p === 'Integrations') {
      if (t === 'CI access') return {}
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
        s.partners.filter(v=>v.Name!=='GitHub').map((v) =>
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
            ['Off-host key', pill(s.recovery?.state ?? 'Verified')],
            act('Recovery guide', () =>
              cli(
                'Recovery materials',
                host,
                s.recovery?.command ?? 'keelstead recovery --help',
                'Keep recovery keys off the managed host.'
              )
            )
          ),
          row(
            ['Full backup', when(s.backups.find((x) => !x.site)?.age ?? null)],
            act('Restore plan', () => go('Storage & backups', null, 'Restore'))
          )
        ])
      if (t === 'Updates')
        return table('Component|Version|Channel', [
          row(
            ['Keelstead', s.release?.version ?? (s.live ? '—' : 'Design preview'), s.release?.channel ?? 'Preview'],
            act('Upgrade plan', () =>
              info(
                'Upgrade path',
                [
                  ['Inventory', s.release?.inventory ?? '—'],
                  ['Queue', s.release?.queue ?? '—']
                ],
                s.release?.note ??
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
      // A source may list only the settings it stores.
      const fields = a.runtimeFields ?? [
        ...(a.php
          ? [
              'Engine',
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
      const current = { ...a.settings, Engine: a.php ? 'FrankenPHP' : a.runtime, 'PHP version': a.version || undefined, ...a.pending }
      const keys = fields.map((f) => (Array.isArray(f) ? f[0] : f))
      const values = Object.fromEntries(keys.map((k) => [k, current[k]]))
      const spec = conf('Runtime settings', values, fields, 'Test runtime changes in staging before promoting them.')
      if (source.connected) return provided.runtimeSettings(a, spec)
      return spec
    }
    if (p === 'Environment') {
      const change = (name, v = null, removing = false, icon = '') =>
        disableAction(guardDatabaseAction(a, act(name, () => provided.editVariable(a, v, removing), icon)),
          v?.managed ? 'Managed by Keelstead' : provided.variableBlocked?.(a))
      return table('Name|Value|Type|Status', a.vars.map(v => row([
        v.name, variableValue(v),
        v.managed ? 'Managed' : v.secret ? 'Secret' : 'Setting', pill(v.pending ? 'Pending' : a.stopped ? 'Site stopped' : 'In use')
      ], change('Edit', v), change('Remove', v, true))),
      change('Add variable', null, false, 'plus'), 'No runtime variables.')
    }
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
    // One read-only panel: certificates are issued and renewed automatically.
    if (p === 'Domains')
      return table(
        'Domain|Issuer|Expires|Status',
        a.domains.map((d) => row([d.Domain, d.Issuer, d.Expires, pill(d.Status)])),
        act('Add domain', () => editDomains(a), 'plus', 'editDomains')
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
          ['Scheduler', 'Single instance', pill(a.schedulerLabel || (a.scheduler ? 'Running' : 'Stopped'))],
          act(
            a.scheduler ? 'Disable' : 'Enable',
            () => {
              a.scheduler = !a.scheduler
              record('Scheduler changed')
            },
            '',
            'record'
          )
        )
      ])
    if (p === 'Workers')
      return table(
        'Group|Replicas|Drain limit|State',
        // Groups a restore kept off follow the running ones, with their own state.
        [...a.workers, ...(a.suspended ?? [])].map((w) =>
          row(
            [
              label(w.Group, w.hidden?'Hidden':w.Command),
              w.Running + ' / ' + w.Replicas,
              w.Timeout + ' s',
              pill(w.State ?? (Number(w.Replicas) === 0 ? 'Disabled' : w.Running < Number(w.Replicas) ? 'Attention' : 'Running'))
            ],
            ...(a.ops?.worker?[act('Edit',()=>a.ops.worker.open(w),'','editWorker')]:[]),
            act('Scale', () => editWorker(a, w), '', 'editWorker'),
            act('Disable', () => remove('worker group', a.workers, w), '', 'remove'),
            act('Force', () => cli('Force worker removal', a.name, 'keelstead site worker --help'))
          )
        ),
        act('New group', () => a.ops?.worker?a.ops.worker.open():editWorker(a), 'plus', 'editWorker')
      )
    if (p==='Commands')return {}
    if (p === 'Cron jobs')return {rows:a.ops?.cron?.rows}
    return null
  }
  const panels = computed(() => {
    const a = curr.value
    const lists = a
      ? {
          Deployments: [
            ['Release history', 'Deployments', 'Releases'],
            ...(a.type===6 ? [] : [['Build settings', 'Deployments', 'Build settings']]),
            ...(a.container?[['Commands','Commands']]:[]),
            ...(a.type===2?[]:[['Migrations', 'Deployments', 'Migrations']])
          ],
          Domains: [['Names and certificates', 'Domains']],
          Environment: [['Variables', 'Environment']],
          Database: [
            ['Databases', 'Databases', 'Databases'],
            ['Database users', 'Databases', 'Users']
          ],
          'Workers & Cron': [
            ['Worker groups', 'Workers', 'Worker groups'],
            ['Scheduler', 'Workers', 'Scheduler'],
            ...(a.container?[['Cron jobs', 'Cron jobs']]:[])
          ],
          // A staging copy gets its files from production.
          'Files & SSH': a.type===2 && a.staging ? [] : [['SSH & SFTP', 'SSH & SFTP']],
          Backups: [
            ['Recovery points', 'Backups', 'Recovery points'],
            ['Schedules', 'Backups', 'Schedules'],
            ['Restore', 'Backups', 'Restore']
          ],
          Settings: [
            ['Runtime', 'Settings'],
            ...(a.type===6 ? [['Build settings', 'Deployments', 'Build settings']] : []),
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
            ['Panel access', 'Security', 'Panel access'],
            ['Audit trail', 'Security', 'Audit']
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
    return (lists[s.page] || []).filter(([title])=>a || s.rights?.server!==false || (title==='Audit trail' && s.rights.audit)).map(([title, p, t = '']) => ({ title, p, t, recs: recordsFor(p, t) }))
  })
  const serverTabs = computed(() => {
    if (s.area !== 'server') return []
    const names = panels.value.map((panel) => panel.title)
    if (s.page === 'Overview') names.unshift('Summary')
    return names
  })
  // A source may list the pages, server tabs and panels it connects; the rest show
  // "Not connected yet". The review source lists nothing: it simulates them all.
  const plan = source.connected
  const ready = computed(() => {
    if (!plan || s.login) return true
    if (s.area === 'site') return plan.site.includes(s.page)
    if (s.area==='server' && ['Users & roles','Audit trail'].includes(s.tab))return true
    if (s.area === 'server') return (plan.server[s.page] || []).includes(s.tab)
    return true
  })
  const shownPanels = computed(() =>
    (!ready.value
      ? []
      : s.area === 'server'
        ? panels.value.filter((panel) => panel.title === s.tab && panel.p !== 'Jobs')
        : panels.value
    ).map((panel) => ({ ...panel, off: !!plan && panel.title!=='Audit trail' && !plan.panels.includes(panel.title) }))
  )
  function selectServerTab(title) {
    if (title !== s.tab) go(s.page, null, title === serverTabs.value[0] ? '' : title)
  }
  const fsUI = reactive({
    picking: false,
    limit: 200,
    dir: 1,
    query: '',
    checked: [],
    sort: 'name',
    desc: false,
    expanded: [1],
    tree: false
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
    // A menu item for an action the source does not provide is disabled.
    const missing = (name) => !(name in provided)
    const closed = s.live ? staticClosed(a) : ''
    const powered = (a.container || a.type===2 && !closed) && !a.staging && a.rev
    const access = [
      item(
        'Open site',
        'external-link',
        provided.openSite
          ? () => provided.openSite(a)
          : () => info('Open site', [['Address', 'https://' + a.name]], 'Sample domains stay inside this review.'),
        { disabled: a.stopped }
      ),
      item('Copy domain', 'copy', () => copyDomain(a))
    ]
    const pending = a.capture && !a.capture.done
    const changes = [
      item('Deploy' + (closed && staticShort(a)), 'rocket', () => deploy(a), { disabled: !!closed || missing('deploy') }),
      pending || s.error?.site === a.id
        ? item(pending ? 'View backup progress' : 'Review backup', 'history', () => go('Backups', a))
        : item('Create backup', 'cloud-upload', () => backup(a), { disabled: !!databaseBlock(a) })
    ]

    const pages = [
      ...(a.type === 4 ? [] : [item('File manager', 'folder-open', () => go('Files & SSH', a))]),
      item('View logs', 'scroll-text', () => go('Logs', a)),
      item('Settings', 'settings', () => go('Settings', a))
    ]
    const power = a.stopped
      ? item('Start site', 'play', () => stopSite(a), { disabled: missing('stopSite') || (s.live && !powered) })
      : item('Stop site', 'square', () => stopSite(a), { color: 'error', class: 'stopAction', disabled: missing('stopSite') || (s.live && !powered) })
    const controls = [power]
    if (s.live && a.type!==2)
      controls.unshift(item('Restart', 'refresh-cw', () => provided.restartSite(a), { disabled: !a.container || a.staging || !a.rev || a.stopped }))
    else if (s.flow && a.container && !a.stopped)
      controls.unshift(item('Restart', 'refresh-cw', () => s.flow.restart(a), { disabled: s.flow.deploying(a) }))
    if(s.rights?.readOnly)for(const entry of [...changes,...controls])Object.assign(entry,{disabled:true,title:denied})
    return [access, changes, pages, controls]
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


  function notConnected() {}
  const ctx = { act, active, add, centerActiveTab, checkmark, choose, cli, closePanel, collection, conf, confirm, copyDomain, curr, del, dialog, dismiss, download, editing, exists, filtered, focused, form, fsUI, hasChanges, health, host, info, inlineAt, jump, label, markStatus, modal, note, open, openFile, leaveFile, panels, pill, ranges, recordsFor, row, s, saveEdit, selectServerTab, serverNav, serverTabs, unsaved, showMetric, shownPanels, siteActions, stages, submit, tab, tabDrafts, table, tabs, timer, update, validDomain }
  const provided = source.actions(ctx)
  const x = new Proxy(provided, { get: (t, k) => (k in t ? t[k] : notConnected) })
  const { activate, backup, capture, changeStage, clone, cooldown, create, dbUser, deploy, directory, drafts, dropStage, edit, editDomains, editList, editWorker, expiry, fileActions, fileAdd, fileSet, fm, go, job, leaveAuth, login, logout, logs, exportLogs, olderLogs, makeBackup, manualSnapshot, metricData, metricVal, newDB, pause, problems, promote, purge, readAdminSetup, record, remove, resolveError, retire, rollback, rootPath, route, runCapture, runChecks, serverReload, service, setupKey, signInBack, simulate, startBackup, stopSite, switchAuth, syncAdminSetup, taskDetails, testStage, tick, uuid } = x
  function accountEdit(){
    if(provided.accountEdit)return provided.accountEdit()
    go()
    s.accountOpen=true
  }
  watch(()=>[s.area,s.sid,s.page,s.login],()=>{if(!provided.accountEdit)s.accountOpen=false},{flush:'sync'})
  watch(()=>s.accessChanged,changed=>{if(changed)setTimeout(()=>location.reload(),1200)})
  const off = (name) => {
    if(s.rights && ((!s.rights.server&&name==='retire')||(!s.rights.manage&&['promote','changeStage','dropStage'].includes(name))||s.rights.readOnly&&['deploy','stopSite'].includes(name)))return {disabled:true,title:denied}
    if(name==='deploy' && s.live && staticClosed(curr.value))
      return {disabled:true,title:staticClosed(curr.value)}
    if (['retire', 'drafts'].includes(name) && databaseBlock(curr.value)) return { disabled: true, title: databaseBlock(curr.value) }
    return name in provided ? {} : { disabled: true, 'aria-disabled': 'true', title: 'Not connected yet' }
  }
  provided.start?.()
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
    openFile,
    unsaved,
    leaveFile,
    saveFile,
    serverTabs,
    selectServerTab,
    shownPanels, auditFilter,auditPeople,auditSites,
    newDB,
    dbAction: provided.dbAction,
    dbBlocked: provided.dbBlocked,
    showDestination: provided.showDestination,
    openSite: provided.openSite,
    openAdmin: provided.openAdmin,
    openLogin: provided.openLogin,
    publishSite: provided.publishSite,
    restartSite: provided.restartSite,
    siteProgress: provided.siteProgress,
    checkCapture: provided.checkCapture,
    checkConnection: provided.checkConnection,
    ready,
    off,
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
    signInBack,
    simulate,
    resolveError,
    go,
    jump,
    dialog,
    modal,
    open,
    dismiss,
    closePanel,
    submit,
    note,
    active,
    curr,
    unread,
    stages,
    tabs,
    metrics: metricRows,
    serverCard,
    history,
    rangeAttrs,
    pickRange,
    ranges,
    metricData,
    metricArea,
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
    validDomain,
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
    exportLogs,
    olderLogs,
    loadMoreSites: x.loadMoreSites,
    pageMigrations: x.pageMigrations,
    reviewRestore,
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
