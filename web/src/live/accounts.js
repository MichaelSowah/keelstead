// Who is signed in, the own account, the team and the filters of the audit trail.
// A password or code lives only as long as the request that needs it.
import { nextTick, reactive, ref, watch } from 'vue'
import { Failure, request } from '../api'
import { accountProblem, personLabel, personName, roleNames, roleOf, unanswered, validKeptAccess, validOwnAccount, validTeam } from '../accounts'
import { dashboardRights } from '../rights'
import { auditActors } from './auditActors.js'
import { validCode } from '../../dashboard/access.js'

const all = 'All sites'
const steps = { 'Add user': 'add', Edit: 'change', 'Set a new password': 'password', Disable: 'disable', Enable: 'enable', 'Turn off two-factor login': 'two-factor-off', Remove: 'remove' }

// What can be wrong on the page for the first account, and when the name and email
// of the older account are added.
export function entryProblem(code, field) {
  if (['setup_invalid', 'setup_expired'].includes(code)) return code
  return ['invalid', 'email_taken', 'conflict'].includes(code) ? accountProblem(new Failure(code === 'invalid' ? 400 : 409, code, 0, '', field)) : ''
}

export function siteAccounts({ s, c, auditFilter, logout }) {
  const own = ref(null), team = ref(null), kept = ref([])
  // The request that completes the older account is under way.
  const completing = ref(false)
  let flight = new AbortController(), reading = new AbortController()

  // Names in the forms, IDs in the requests. A site that is gone keeps its ID.
  const production = () => s.sites.filter((a) => !a.staging)
  const nameOf = (id) => s.sites.find((a) => a.id === id)?.name || 'Site ' + id.slice(0, 8)
  const sitesOf = (x) => x.allSites || x.role === 'administrator' ? all : x.sites.map(nameOf)
  function idsOf(names) {
    const known = new Map([...(team.value || []).flatMap((m) => m.sites).map((id) => [nameOf(id), id]), ...production().map((a) => [a.name, a.id])])
    return names.map((name) => known.get(name)).filter(Boolean)
  }
  // Somebody without an own time zone sees the one of the server.
  const zone = () => c.serverSettings.value?.timeZone || 'UTC'
  const row = (x, more) => ({ id: x.id, Name: x.name || personName(x), Email: x.email, Zone: x.timezone || zone(), Role: roleNames[x.role], ...more })

  const m = reactive({
    busy: '', done: '', error: '', section: '', readError: '',
    get me() {
      const a = c.account.value
      return a && row(a, { Sites: sitesOf({ ...a, sites: own.value?.sites || [] }), notify: own.value?.notify, otp: c.twoFactor.value, Status: 'Active' })
    },
    // Two pages use this model, one at a time.
    get loading() { return !m.readError && !(s.accountOpen ? own.value : team.value) },
    get sessions() { return own.value?.sessions.map((x) => ({ id: x.id, browser: x.browser + (x.current ? ' · This browser' : ''), address: x.address || '—', lastUsed: x.lastUsedAt, current: x.current })) || [] },
    get emailReady() { return !!own.value?.emailReady },
    get canNotify() { return !!s.rights?.audit },
    // What stays after somebody is removed. A copy belongs to its site.
    get keys() { return kept.value.flatMap((k) => k.ciKeys.map((name) => ({ siteId: k.environmentId, name }))) },
    get sites() {
      const rest = kept.value.filter((k) => !production().some((a) => a.id === k.environmentId))
      return [...production(), ...rest.map((k) => ({ id: k.environmentId, name: nameOf(k.environmentId), staging: true, stagingOf: { name: nameOf(k.siteId) } }))].map((a) => {
        const k = kept.value.find((x) => x.environmentId === a.id)
        return { id: a.id, name: a.name, staging: !!a.staging, stagingOf: a.stagingOf, ops: { sftp: { rows: (k?.sftpAccounts || []).map((username) => ({ username })) } },
          db: [{ users: (k?.databaseUsers || []).map((name) => ({ name })) }] }
      })
    },
    reset() { m.error = m.done = m.section = '' },
    save
  })
  s.accounts = m

  function plan(action, d) {
    const proof = { password: d.password, ...(d.code && { code: d.code.replaceAll(' ', '') }) }
    if (proof.code !== undefined && !validCode(proof.code)) throw new Error('Enter the six digits from your authenticator.')
    const person = { name: d.Name, email: d.Email }
    const access = () => ({ role: roleOf(d.Role), allSites: d.Sites === all, sites: d.Sites === all ? [] : idsOf(d.Sites) })
    switch (action) {
      case 'Profile': return ['account/profile', { ...person, timezone: d.Zone, ...(d.password && { password: d.password }) }]
      case 'Password': return ['account/password', { password: d.password, newPassword: d.newPassword }]
      case 'Notifications': return ['account/notifications', { notify: d.notify }]
      case 'End': return ['account/sessions/end', { id: d.id }]
      case 'End all others': return ['account/sessions/end-others', {}]
      case 'Add user': return ['team/add', { ...person, timezone: zone(), newPassword: d.newPassword, ...access(), ...proof }]
      case 'Edit': return ['team/change', { id: d.id, ...person, ...access(), ...proof }]
      case 'Set a new password': return ['team/password', { id: d.id, newPassword: d.newPassword, ...proof }]
      default: return ['team/' + steps[action], { id: d.id, ...proof }]
    }
  }
  async function save(action, data) {
    if (m.busy || s.login) return false
    m.reset()
    // The own session ends like with Sign out, in every tab.
    if (action === 'End' && own.value?.sessions.find((x) => x.id === data.id)?.current) { logout(); return true }
    m.section = m.busy = action
    const { signal } = flight
    const again = action in steps ? readTeam : readOwn
    try {
      const [path, body] = plan(action, data)
      await c.accountRequest(path, signal, body)
      signal.throwIfAborted()
      await again(true)
      if (signal.aborted) return false
      m.done = 'Saved.'
      return true
    } catch (e) {
      if (signal.aborted) return false
      m.error = e.code === 'reauth_denied' && !(action in steps) ? 'Your present password is not correct.' : accountProblem(e)
      if (unanswered(e) || ['not_found', 'last_administrator', 'conflict'].includes(e.code)) await again(true)
      return false
    } finally {
      data = null
      if (!signal.aborted) m.busy = ''
    }
  }

  // A read that fails after a change keeps what is on screen.
  async function read(work, quiet) {
    reading.abort()
    const { signal } = reading = new AbortController()
    if (!quiet) m.readError = ''
    try { await work(signal) } catch (e) {
      if (signal.aborted) return
      if (!quiet) m.readError = 'Could not read this page. ' + (e.message || '')
      c.lookupFailure(e)
    }
  }
  async function take(path, valid, signal) {
    const x = await request(path, signal)
    signal.throwIfAborted()
    if (!valid(x)) throw new Failure()
    return x
  }
  const readOwn = (quiet) => read(async (signal) => { own.value = await take('account', validOwnAccount, signal) }, quiet)
  const readTeam = (quiet) => read(async (signal) => {
    const [people, access] = await Promise.all([take('team', validTeam, signal), take('team/resources', validKeptAccess, signal)])
    kept.value = access.items
    team.value = people.items
  }, quiet)

  watch(() => !s.login && s.accountOpen, (open) => { if (open) { m.reset(); void readOwn() } }, { immediate: true })
  watch(() => !s.login && s.area === 'server' && s.page === 'Users', (open) => { if (open) { m.reset(); void readTeam() } }, { immediate: true })
  watch([team, c.account, () => s.sites], () => {
    s.roles = team.value ? team.value.map((x) => row(x, { Sites: sitesOf(x), Status: x.enabled ? 'Active' : 'Disabled', otp: x.twoFactor })) : m.me ? [m.me] : []
  }, { immediate: true })
  // After the first account comes the optional panel domain.
  let first = false
  watch(() => s.login, (login) => {
    s.panelStep = !login && first
    first = false
    if (!login) return
    flight.abort()
    reading.abort()
    flight = new AbortController()
    own.value = team.value = null
    kept.value = []
    Object.assign(m, { busy: '', done: '', error: '', section: '', readError: '' })
    s.accountOpen = false
    auditFilter.person = auditFilter.site = ''
  }, { flush: 'sync' })

  watch([c.account, c.accessChanged, c.expires], ([a, changed, expires]) => {
    s.rights = a ? dashboardRights(a.rights) : undefined
    s.role = a ? roleNames[a.role] : ''
    s.accessChanged = changed
    s.expiresAt = expires
  }, { immediate: true, flush: 'sync' })

  // The audit trail: everybody in it, not only those on screen.
  const people = ref([])
  watch(c.audit, (list) => { people.value = list ? auditPeople(list.people) : [] }, { immediate: true })
  watch(people, (list) => { s.auditPeople = [...list.map((p) => p.label), ...Object.values(auditActors)] }, { immediate: true })
  watch(() => [auditFilter.person, auditFilter.site], ([person, site]) => {
    const who = people.value.find((p) => p.label === person)?.id || Object.keys(auditActors).find((id) => auditActors[id] === person)
    const at = s.sites.find((a) => a.name === site)?.id
    c.chooseAudit([who && 'person=' + who, at && 'site=' + at].filter(Boolean).join('&'))
  })

  return {
    completing,
    // The one account from before v0.8.1, until it has a name and an email.
    unnamed: () => !!c.account.value && !c.account.value.email,
    // The first account, or the name and the email of the one from before v0.8.1.
    enter({ name, email, setupCode, password }) { first = true; c.claim({ setupCode, name, email, password }) },
    async complete({ name, email }) {
      if (completing.value) return
      completing.value = true
      const { signal } = flight
      try {
        await c.accountRequest('account/complete', signal, { name, email })
        s.authFailure = ''
        await c.refresh()
      } catch (e) {
        if (!signal.aborted) s.authFailure = accountProblem(e)
      } finally { completing.value = false }
    },
    async open(go) {
      await go()
      await nextTick()
      if (!s.login && s.area === 'sites') s.accountOpen = true
    }
  }
}

// Two people with one name get the start of their ID, so that each can be chosen.
export function auditPeople(people) {
  const label = (p) => personLabel(p)
  return people.map((p) => {
    const twice = people.some((x) => x.id !== p.id && label(x) === label(p)) || Object.values(auditActors).includes(label(p))
    return { id: p.id, label: twice ? personLabel({ ...p, name: personName(p) + ' · ' + p.id.slice(0, 4) }) : label(p) }
  })
}
