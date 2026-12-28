// Set up CI: the keys of a site, the values for GitHub and the switch for
// commands. Taking a right away is one request. Giving one is reviewed, asks for
// the password and is a job. The private half of a key never comes here.
import { reactive, watch } from 'vue'
import { Failure, request } from '../api'
import { validCiAccess, validCiKeys } from '../ci'
import { ciAnswers, ciPageMessages } from '../ciMessages'
import { pushView } from '../commandResults'
import { asText } from '../files'
import { makeKey } from '../sshKey'
import { ciDialog, githubPages } from '../../dashboard/ci.js'
import { repositoryName } from '../../dashboard/project.js'
import { upgradeStep } from './inventory.js'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const unread = 'Could not read the CI settings. Refresh to try again.'
const unreadKeys = 'Could not read the keys. Refresh to try again.'
const unknown = {
  add: 'Could not confirm the new key. Check the list before you make another one.',
  address: 'Could not confirm the address. Refresh to see which one is saved.'
}
const lostAnswer = 'Could not confirm this change. Refresh to see what is saved.'
// A key from before the list has no name.
const rows = (keys, site, manual) => keys.map((k) => ({ ...k, siteId: site.id, siteName: site.name, name: k.name || 'Key ' + k.fingerprint.slice(7, 15), manual: !!manual?.has(k.id) }))
const lockOf = async (needs, signal) => {
  if (!needs) return { locked: '', lockCommand: '' }
  // An inventory is upgraded one step at a time.
  const { upgrade } = await upgradeStep({ upgrade: 'unknown' }, signal)
  return { locked: ciPageMessages.upgrade_needed, lockCommand: upgrade === 'unknown' ? '' : upgrade }
}

export function siteCi({ s, c, curr, change, read }) {
  // The parts of the sites that were opened, for a dialog that ends later.
  const models = new Map()
  const all = s.ci = reactive({
    page: false, focus: false, beforeLeave: null, dialog: null,
    keys: [], loading: true, busy: false, error: '', locked: '', lockCommand: '',
    generate: () => makeKey(), create: add, setAddress, discard, confirm
  })
  const wipe = () => {
    models.clear()
    Object.assign(all, { dialog: null, beforeLeave: null, keys: [], loading: true, busy: false, error: '', locked: '', lockCommand: '' })
  }

  function create(site) {
    if (!site.container) return reactive({ loading: false, keys: [], reason: site.type === 4 ? 'proxy' : 'static' })
    const manual = new Set()
    const m = reactive({
      loading: true, unread: false, keys: [], values: [], workflow: '', workflowPath: '', branch: '', host: '', port: 0, runCommands: false, noBackup: '', reason: '', ssh: '',
      locked: '', lockCommand: '', busy: false, error: '', addressError: '', done: '', created: '',
      localCommand: 'ssh-keygen -t ed25519 -f ~/.ssh/keelstead-ci && cat ~/.ssh/keelstead-ci.pub',
      // Only the check of the files says what is wrong with them.
      get check() {
        const { last } = m
        return last?.state === 'failed' && !last.jobId && last.revision && curr.value?.id === site.id && curr.value.ops?.source?.pushed.find((v) => v.commit === last.revision) || null
      },
      get settings() { return githubPages(repositoryName(curr.value?.id === site.id && curr.value.project?.repository || '')) }
    })
    models.set(site.id, { m, manual, site })
    return m
  }
  // The answer is always the complete page.
  async function show(id, x, signal, more = {}) {
    const open = models.get(id)
    if (!validCiAccess(x)) throw new Failure()
    const lock = await lockOf(x.reason === 'upgrade_needed', signal)
    if (!open || models.get(id) !== open) return
    const { m, manual, site } = open
    Object.assign(m, {
      kind: x.kind, host: x.host, port: x.port, values: x.values, workflow: x.workflow, workflowPath: x.workflowPath, workflowReason: x.workflowReason || '',
      environment: x.environment || '', repository: x.repository, branch: asText(x.branch), files: x.files || [], runCommands: x.runCommands, noBackup: x.noBackup || '',
      last: x.last ? pushView(x.last) : null, lastUse: x.lastUse || '', reason: x.reason || '', ssh: x.ssh || '',
      keys: rows(x.keys, site, manual), loading: false, unread: false, ...lock, ...more
    })
  }

  // The same request again after a lost answer changes nothing twice.
  async function direct(id, action, body) {
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    try {
      for (let tries = 0; ; tries++) try {
        return { x: await c.ciRequest(action, id, flight.signal, body), signal: flight.signal }
      } catch (e) {
        if (flight.signal.aborted) return
        if (e.status && e.status < 500 || tries === 2) throw e
        await sleep(300, flight.signal)
        if (flight.signal.aborted) return
      }
    } finally { stop() }
  }
  const problem = (e, action) => !e.status || e.status >= 500 && !ciAnswers[e.code] ? unknown[action] || lostAnswer : refusal(e, 'ci-' + action)

  async function add(site, { name, publicKey }, manual) {
    const { m, manual: marked } = models.get(site.id) || {}
    if (!m || m.busy) return false
    Object.assign(m, { busy: true, error: '', done: '' })
    const command = "--key='" + publicKey + "'"
    try {
      const answer = await direct(site.id, 'add', { name, publicKey })
      if (!answer) return false
      const row = Array.isArray(answer.x?.keys) && answer.x.keys.find((k) => k.state === 'waiting' && k.install?.endsWith(command))
      if (!row) throw new Failure()
      if (manual) marked.add(row.id)
      await show(site.id, answer.x, answer.signal, { created: row.id })
      again(site.id)
      return m.created === row.id
    } catch (e) {
      m.error = problem(e, 'add')
      return false
    } finally { m.busy = false }
  }
  async function setAddress(site, { host, port }) {
    const { m } = models.get(site.id) || {}
    if (!m) return
    m.addressError = ''
    try {
      const answer = await direct(site.id, 'address', { host, port })
      if (answer) await show(site.id, answer.x, answer.signal)
    } catch (e) { m.addressError = problem(e, 'address') }
  }
  // Where a change is shown: on the page of its site, or in the list of all.
  const place = (site) => s.area === 'site' && models.get(site.id)?.m || all
  async function discard(site, k) {
    const at = place(site)
    if (at.busy) return
    Object.assign(at, { busy: true, error: '', done: '' })
    try {
      const answer = await direct(site.id, 'discard', { keyId: k.id })
      if (!answer) return
      await show(site.id, answer.x, answer.signal)
      at.done = 'Waiting key discarded.'
      if (at === all) await loadKeys()
    } catch (e) { at.error = problem(e, 'discard') } finally { at.busy = false }
  }

  function confirm(site, action, k) {
    const { m } = models.get(site.id) || {}
    const noBackup = m?.noBackup || ''
    const d = all.dialog = reactive({
      ...ciDialog(action, k, noBackup), site: site.name, busy: false, error: '', done: '', locked: place(site).locked, lockCommand: place(site).lockCommand,
      async send({ password = '' } = {}) {
        if (d.busy || d.locked) return
        const ok = action === 'stop' ? await now('stop', { keyId: k.id }, k.name + ' stopped.')
          : action === 'disable' ? await now('commands-off', {}, 'CI will skip saved data commands.')
            : action === 'allow' ? await queued('ci-allow', { keyId: k.id }, password, (plan) => plan.ciKey?.id === k.id && (plan.ciKey.reason || '') === (k.reason || ''), k.name + ' allowed again.')
              : await queued('ci-commands-on', {}, password, (plan) => (plan.noBackup || '') === noBackup, 'CI can run saved commands.')
        // The list says what is true now, also after a refusal.
        if (ok === undefined || s.login) return
        if (action === 'allow' || action === 'enable') await Promise.all([m && load(site, m, true)])
        if (s.area === 'server') await loadKeys()
      }
    })
    async function now(what, body, done) {
      Object.assign(d, { busy: true, error: '' })
      try {
        const answer = await direct(site.id, what, body)
        if (!answer) return
        await show(site.id, answer.x, answer.signal)
        d.done = done
        return true
      } catch (e) {
        d.error = problem(e, what)
        return false
      } finally { d.busy = false }
    }
    // The list of all keys names a site without its revision.
    const target = s.area === 'site' ? site : { id: site.id, name: site.name }
    const queued = (what, selection, password, accept, done) => change(target, d, { action: what, selection, password, accept, done })
  }

  // The read that was due while nobody was there.
  let timer, missed
  const visible = (id) => !s.login && all.page && s.sid === id && s.area === 'site'
  // A key gets installed and a push goes on without anybody asking. The rules are
  // those of the cron jobs: no read in a hidden tab, or in one that nobody used.
  function again(id) {
    clearTimeout(timer)
    missed = undefined
    const { m, site } = models.get(id) || {}
    if (!m || !visible(id) || m.locked) return
    timer = setTimeout(() => {
      if (!visible(id)) return
      if (!c.idle?.()) return void load(site, m, true)
      again(id)
      missed = () => visible(id) && load(site, m, true)
    }, m.keys.some((k) => k.state === 'waiting') || m.last?.state === 'running' ? 3000 : 15000)
  }
  watch(() => c.used?.value, () => missed?.())
  watch(() => all.page, (open) => { if (open) again(s.sid) })

  async function load(site, m, quiet) {
    if (!m || !site.container) return
    clearTimeout(timer)
    const flight = new AbortController()
    try {
      const x = await read(site, 'ci', 'ci/access')
      if (x) await show(site.id, x, flight.signal)
    } catch {
      if (m.loading) Object.assign(m, { loading: false, unread: true, locked: unread })
      else if (!quiet && all.page) m.error ||= unread
    }
    again(site.id)
  }
  let reading
  async function loadKeys() {
    reading?.abort()
    const { signal } = reading = new AbortController()
    try {
      const x = await request('server/ci', signal)
      if (signal.aborted) return
      if (!validCiKeys(x)) throw new Failure()
      const lock = await lockOf(x.upgradeCommand, signal)
      if (signal.aborted) return
      Object.assign(all, { keys: x.items.flatMap(({ environmentId, domain, ...k }) => rows([k], { id: environmentId, name: domain })), loading: false, error: '', ...lock })
    } catch (e) {
      if (signal.aborted) return
      Object.assign(all, { loading: false, error: unreadKeys })
      c.lookupFailure(e)
    }
  }
  watch(() => !s.login && s.area === 'server' && s.page === 'Settings' && s.tab === 'CI access', (open) => {
    if (open) void loadKeys()
    else reading?.abort()
  }, { immediate: true })
  watch(() => s.login, (login) => {
    if (!login) return
    reading?.abort()
    clearTimeout(timer)
    wipe()
  }, { flush: 'sync' })

  return { create, load, on: (area, page) => area === 'site' && page === 'Deployments' }
}

// Its address, and the question before a private key is lost.
export function ciPage({ s, router }) {
  s.ci.open = (site, commands = false) => router.push({ name: 'site', params: { id: site.id }, hash: '#deployments/ci' + (commands ? '/commands' : '') })
  router.beforeEach((to, from) => {
    if (to.fullPath === from.fullPath || s.login || !s.ci.page) return
    if (s.ci.beforeLeave?.(() => router.push(to.fullPath))) return false
  })
}
