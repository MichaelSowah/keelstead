import { forgetSetting } from './live/runtime'
import { forgetChecks } from './live/leftChecks'
import { actionPath, filePath } from './api'
import { ciPath } from './ci'
import { diskPath } from './disk'
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Failure, request, validID, validBackupList, validDatabase, validSettings, validStaging, validServer, validServices, validServerBackups, validDiskUsage, validAudit, validServerSettings, validHistory, validDomain, validRelease, validSiteItem, validSiteRelease, validSummary, validCredential, validWarning, registryUse, type CodeWarning, type Credential, type Session, type Page, type Job, type JobPage, type JobView, type Environment, type Release, type SiteRelease, type Domain, type Database, type BackupList, type SiteSettings, type Staging, type ServerFacts, type MetricHistory, type HistoryRange, type ServiceList, type ServerBackups, type DiskUsage, type AuditList, type ServerSettings } from './api'
import { pending } from './presentation'
import { validAccount, type Account } from './accounts'
import { may, setRights, type Right } from './rights'
import { setPublicPreviews } from './preview'

import { environment, useBackup } from './useBackup'
import type { Intent } from './backups'

export async function listSites(cursor: string | undefined, signal: AbortSignal) {
  const result = await request<Page>('environments' + (cursor ? '?cursor=' + encodeURIComponent(cursor) : ''), signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || !result.items.every(validSiteItem) || typeof result.nextCursor !== 'string') throw new Failure()
  return result
}

// The newest published revisions of one site, newest first.
export async function listReleases(id: string, signal: AbortSignal) {
  const result = await request<{ items: Release[] }>('environments/' + id + '/releases', signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || result.items.length > 25 || !result.items.every(validRelease)) throw new Failure()
  return result.items
}

// A site's addresses and the certificate each presents.
export async function listDomains(id: string, signal: AbortSignal) {
  const result = await request<{ items: Domain[] }>('environments/' + id + '/domains', signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || !result.items.length || result.items.length > 100 || !result.items.every(validDomain)) throw new Failure()
  return result.items
}

// A site's managed databases; empty when it has none.
export async function listDatabases(id: string, signal: AbortSignal) {
  const result = await request<{ items: Database[] }>('environments/' + id + '/databases', signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || result.items.length > 10 || !result.items.every(validDatabase)) throw new Failure()
  return result.items
}

// A site's newest local backups and its daily schedule.
export async function listBackups(id: string, signal: AbortSignal) {
  const result = await request<BackupList>('environments/' + id + '/backups', signal)
  signal.throwIfAborted()
  if (!result || !validBackupList(result)) throw new Failure()
  return result
}

// A site's stored settings; application setting values stay on the server.
export async function readSettings(id: string, signal: AbortSignal) {
  const page = async (number: number) => {
    const result = await request<SiteSettings>('environments/' + id + '/settings?page=' + number + '&size=100', signal)
    signal.throwIfAborted()
    if (!result || !validSettings(result)) throw new Failure()
    return result
  }
  // A change between two pages starts the reading again, once.
  for (let attempt = 0; attempt < 2; attempt++) {
    const all = await page(1)
    let same = true
    for (let number = 2; same && all.variables.length < all.total; number++) {
      const next = await page(number)
      same = next.savedConfig === all.savedConfig && next.variables.length > 0
      all.variables.push(...next.variables)
    }
    if (same) return all
  }
  throw new Failure()
}

// The host's facts and readings, taken for this request.
export async function readServer(signal: AbortSignal) {
  const result = await request<ServerFacts>('server', signal)
  signal.throwIfAborted()
  if (!validServer(result)) throw new Failure()
  return result
}

// The services Keelstead installs, read now, and the sites' runtimes.
export async function readServices(signal: AbortSignal) {
  const result = await request<ServiceList>('server/services', signal)
  signal.throwIfAborted()
  if (!validServices(result)) throw new Failure()
  return result
}

// Whole-server recovery points and schedule, off-site state, retired sites.
export async function readServerBackups(signal: AbortSignal) {
  const result = await request<ServerBackups>('server/backups', signal)
  signal.throwIfAborted()
  if (!validServerBackups(result)) throw new Failure()
  return result
}

// The data disk by category. Measuring can take a few seconds.
export async function readStorage(signal: AbortSignal) {
  const result = await request<DiskUsage>('server/storage', signal)
  signal.throwIfAborted()
  if (!validDiskUsage(result)) throw new Failure()
  return result
}

// The running release and the recovery state.
export async function readServerSettings(signal: AbortSignal) {
  const result = await request<ServerSettings>('server/settings', signal)
  signal.throwIfAborted()
  if (!validServerSettings(result)) throw new Failure()
  return result
}

// The saved registry logins. Their tokens never leave the server.
export async function listCredentials(signal: AbortSignal) {
  const result = await request<{ items: Credential[] }>('server/credentials', signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || result.items.length > 1000 || !result.items.every(validCredential)) throw new Failure()
  return result.items.map(row => ({ ...row, ...registryUse(row)! }))
}

// The newest audit events, newest first. The query asks for one person or site.
export async function readAudit(signal: AbortSignal, query = '') {
  const result = await request<AuditList>('server/audit' + (query && '?' + query), signal)
  signal.throwIfAborted()
  if (!validAudit(result)) throw new Failure()
  return result
}

// One chart range of the server's minute-by-minute history.
export async function readHistory(range: HistoryRange, signal: AbortSignal) {
  const result = await request<MetricHistory>('server/history?range=' + range, signal)
  signal.throwIfAborted()
  if (!validHistory(result, range)) throw new Failure()
  return result
}

// A site's staging copy, or for a staging copy its production source.
export async function readStaging(id: string, signal: AbortSignal, page=1, size=25) {
  const result = await request<Staging>('environments/' + id + '/staging' + (page===1 && size===25 ? '' : '?page='+page+'&size='+size), signal)
  signal.throwIfAborted()
  if (!validStaging(result) || (result.history?.length || 0) !==
      Math.max(0,Math.min(size,(result.historyTotal || 0) - (page-1)*size))) throw new Failure()
  return result
}

// The newest published revisions of all active sites, newest first.
export async function listRecentReleases(signal: AbortSignal) {
  const result = await request<{ items: SiteRelease[] }>('releases', signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || result.items.length > 25 || !result.items.every(validSiteRelease)) throw new Failure()
  return result.items
}

export async function listJobs(view: JobView, size: number, cursor: string | undefined, signal: AbortSignal) {
  const result = await request<JobPage>('jobs?view=' + view + '&size=' + size + (cursor ? '&cursor=' + encodeURIComponent(cursor) : ''), signal)
  signal.throwIfAborted()
  if (!Array.isArray(result.items) || !result.items.every(validSummary) || typeof result.nextCursor !== 'string' ||
      !Number.isSafeInteger(result.total) || result.total < result.items.length || result.items.length > size ||
      (result.nextCursor && result.items.length !== size)) throw new Failure()
  return result
}

// Bound automatic site inspection per visit or explicit load.
const sitePages = 40

// Read a page again after a dropped connection or a short outage, for a few
// seconds. An answer such as "not found" is never asked for twice.
export async function reread<T>(read: () => Promise<T>, signal: AbortSignal,
  wait = (ms: number) => new Promise<void>(done => setTimeout(done, ms)), clock = () => Date.now()) {
  const end = clock() + 4000
  for (;;) {
    try {
      return await read()
    } catch (err) {
      signal.throwIfAborted()
      const { status, delay } = err instanceof Failure ? err : new Failure()
      const pause = Math.max(1000, delay * 1000)
      if (![0, 429, 502, 503].includes(status) || clock() + pause > end) throw err
      await wait(pause)
      signal.throwIfAborted()
    }
  }
}

export function useConsole(options: { allSites?: boolean; accepted?: (id: string, jobId: string, revision: number) => void } = {}) {
  const router = useRouter()
  const route = useRoute()
  const now = ref(Date.now())
  const backup = useBackup(now)
  const session = ref(false)
  const expires = ref('')
  const page = shallowRef<Page>()
  const site = shallowRef<Environment>()
  const releases = shallowRef<Release[]>()
  const recent = shallowRef<SiteRelease[]>()
  const domains = shallowRef<Domain[]>()
  const databases = shallowRef<Database[]>()
  const backupList = shallowRef<BackupList>()
  const settings = shallowRef<SiteSettings>()
  const staging = shallowRef<Staging>()
  const server = shallowRef<ServerFacts>()
  const metricHistory = shallowRef<MetricHistory>()
  const services = shallowRef<ServiceList>()
  const serverBackups = shallowRef<ServerBackups>()
  const storage = shallowRef<DiskUsage>()
  const audit = shallowRef<AuditList>()
  const serverSettings = shallowRef<ServerSettings>()
  const range = ref<HistoryRange>('6h')
  const job = shallowRef<Job>()
  const jobs = shallowRef<JobPage>()
  const view = ref<JobView>('all')
  const busy = ref(false)
  const notice = ref('')
  const paused = ref(false)
  const canLogin = ref(false)
  const menu = ref(false)
  const password = ref('')
  // The six digits, for the one request they are sent with.
  const code = ref('')
  const twoFactor = ref(false)
  // Who is signed in, and whether the role or the sites changed meanwhile.
  const account = shallowRef<Account>()
  const accessChanged = ref(false)
  // Before the sign-in: there is no account yet, or an email is needed.
  const firstAccount = ref(false)
  const emailLogin = ref(false)
  const email = ref('')
  const auditQuery = ref('')
  const warning = shallowRef<CodeWarning>()
  // Why the last sign-in failed, or ''.
  const refused = ref('')
  const refusedField = ref('')
  const serverTime = ref('')
  const retryAt = ref(0)
  const cooldown = computed(() => Math.max(0, Math.ceil((retryAt.value - now.value) / 1000)))
  const cursors = ref([''])
  // Cursors of the job pages visited, newest last, as for sites.
  const jobCursors = ref([''])
  const jobSize = ref(25)
  let proof = ''
  let flight: AbortController | undefined
  let interval: number
  let timer: number
  let backoff = 2000
  // A page opened while the server asked for a pause. It loads after the pause.
  let late = false
  let lastActivity = Date.now()
  // Also a press of a button or a return to the tab. Each one counts.
  let lastUse = Date.now()
  const used = ref(0)
  function use() { lastUse = Date.now(); used.value++ }
  const channel = new BroadcastChannel('keelstead-operator')

  // A quiet look at the session beside what the page does.
  let look: AbortController | undefined
  let looked = 0
  function cancel() {
    clearTimeout(timer)
    look?.abort()
    flight?.abort()
    flight = undefined
    busy.value = false
  }
  function clearData() {
    backup.reset()
    menu.value = paused.value = false
    site.value = releases.value = recent.value = domains.value = databases.value = backupList.value = settings.value = staging.value = job.value = page.value = jobs.value = undefined
    cursors.value = ['']
    jobCursors.value = ['']
  }
  function lock(message: string, end = true) {
    if (end) {
      backup.endSession()
      forgetSetting()
      forgetChecks()
    }
    cancel()
    late = false
    clearData()
    server.value = metricHistory.value = services.value = serverBackups.value = storage.value = audit.value = serverSettings.value = undefined
    proof = expires.value = email.value = password.value = code.value = refused.value = serverTime.value = auditQuery.value = ''
    warning.value = account.value = undefined
    setRights(null)
    session.value = canLogin.value = false
    notice.value = message
  }
  function fail(err: unknown) {
    const failure = err instanceof Failure ? err : new Failure()
    notice.value = failure.message
    if (failure.delay) retryAt.value = Math.max(retryAt.value, Date.now() + failure.delay * 1000)
    return failure.status
  }
  // A role that cannot do something says nothing about the session.
  const roleAnswer = (e: unknown) => e instanceof Failure && ['forbidden', 'role'].includes(e.code)
  // Lookups in the site switcher or a popover must not cancel a job poll or a backup.
  function lookupFailure(error: unknown) {
    // The page offered what the server refuses, or a site is gone: the role or the
    // sites may have changed since the page was opened.
    if (error instanceof Failure && (error.code === 'forbidden' || error.status === 404)) void lookAgain()
    if (roleAnswer(error)) return
    if (error instanceof Failure && (error.status === 401 || error.status === 403)) {
      lock(error.message, error.status === 401)
    } else if (error instanceof Failure && error.delay) {
      fail(error)
    }
  }
  // A late response cannot populate another route, a revoked tab or a restored page.
  async function run(operation: (signal: AbortSignal) => Promise<void>) {
    cancel()
    const controller = new AbortController()
    flight = controller
    busy.value = true
    notice.value = ''
    try {
      await operation(controller.signal)
    } catch (err) {
      if (controller.signal.aborted) return
      const status = fail(err)
      if (roleAnswer(err)) return
      if (status === 401 || status === 403) lock(notice.value, status === 401)
    } finally {
      if (flight === controller) {
        busy.value = false
        flight = undefined
      }
    }
  }
  function accept(data: Session, authenticated: boolean) {
    if (typeof data.csrfToken !== 'string' || !data.csrfToken.trim() ||
        typeof data.expiresAt !== 'string' || !(Date.parse(data.expiresAt) > Date.now())) throw new Failure()
    proof = data.csrfToken
    expires.value = data.expiresAt
    session.value = authenticated
    canLogin.value = !authenticated
    // The answer to a sign-in leaves this out.
    if (typeof data.twoFactor === 'boolean') twoFactor.value = data.twoFactor
    firstAccount.value = !authenticated && data.setup === true
    emailLogin.value = !authenticated && data.emailLogin === true
    const who = authenticated && data.account && validAccount(data.account) ? data.account : undefined
    const before = account.value
    if (before && who && !adopting && (before.id !== who.id || before.access !== who.access)) accessChanged.value = true
    adopting &&= !who
    account.value = who
    setRights(who?.rights ?? null)
    setPublicPreviews(data.previews)
    if (authenticated) warning.value = validWarning(data.warning) ? data.warning : undefined
    if (!authenticated) {
      backup.endSession()
      clearData()
    }
  }
  // This page changed the own password, which also gives the access a new number.
  let adopting = false
  async function lookAgain() {
    if (!session.value || busy.value || look && !look.signal.aborted) return
    const { signal } = look = new AbortController()
    looked = Date.now()
    try {
      await check(signal)
    } catch {
      // The next request says what is wrong.
    } finally {
      if (look?.signal === signal) look = undefined
    }
  }
  async function check(signal: AbortSignal) {
    const data = await request<Session>('session', signal)
    signal.throwIfAborted()
    if (typeof data.authenticated !== 'boolean') throw new Failure()
    const lost = session.value && !data.authenticated
    accept(data, data.authenticated === true)
    if (lost) notice.value = 'Your session ended. Sign in again.'
    return session.value
  }
  function schedule() {
    if (!job.value || !pending(job.value.state)) return
    if (paused.value || document.hidden || Date.now() - lastActivity >= 60000) {
      paused.value = true
      return
    }
    timer = window.setTimeout(() => {
      if (paused.value || document.hidden || Date.now() - lastActivity >= 60000) {
        paused.value = true
        return
      }
      backoff = Math.min(15000, backoff * 2)
      void run(signal => read(signal, cursors.value))
    }, backoff)
  }
  async function siteBatch(cursor: string | undefined, signal: AbortSignal) {
    const result = await listSites(cursor, signal)
    for (let n = 1; options.allSites && result.nextCursor && n < sitePages; n++) {
      const next = await listSites(result.nextCursor, signal)
      result.items.push(...next.items)
      result.nextCursor = next.nextCursor
    }
    signal.throwIfAborted()
    return result
  }
  function moreSites() {
    const current = page.value
    if (route.name !== 'sites' || !current?.nextCursor || busy.value || cooldown.value) return
    void run(async signal => {
      const next = await siteBatch(current.nextCursor, signal)
      signal.throwIfAborted()
      if (page.value === current) page.value = { items: [...current.items, ...next.items], nextCursor: next.nextCursor }
    })
  }
  // What the role cannot read stays empty.
  const allowed = <T>(right: Right, read: () => Promise<T>) => may(right) ? read() : undefined
  async function read(signal: AbortSignal, history: string[]) {
    if (route.path === '/' || route.path === '/login') {
      await router.replace('/environments')
      return
    }
    const id = String(route.params.id || '')
    if (route.name === 'sites') {
      const result = await siteBatch(history.at(-1), signal)
      signal.throwIfAborted()
      page.value = result
      cursors.value = history
    } else if (route.name === 'activity') {
      // The audit trail names sites by domain, and its filter has all of them.
      if (!may('audit.read')) return void await router.replace('/environments')
      const [result, history, events, names] = await Promise.all([listJobs(view.value, jobSize.value, jobCursors.value.at(-1), signal),
        listRecentReleases(signal), readAudit(signal, auditQuery.value), siteBatch(undefined, signal)])
      signal.throwIfAborted()
      recent.value = history
      audit.value = events
      page.value = names
      jobs.value = result
    } else if (route.name === 'server') {
      if (!may('server.manage')) return void await router.replace('/environments')
      // The overview's facts, the sites behind Needs attention, and Services.
      const [facts, result, chart, running, kept, release] = await Promise.all([readServer(signal), siteBatch(undefined, signal),
        readHistory(range.value, signal), readServices(signal), readServerBackups(signal), readServerSettings(signal)])
      signal.throwIfAborted()
      server.value = facts
      metricHistory.value = chart
      services.value = running
      serverBackups.value = kept
      serverSettings.value = release
      // The audit trail is also on Security. It arrives on its own, and so does
      // disk usage: a slow measurement never holds the page.
      void readAudit(signal, auditQuery.value).then((events) => { if (!signal.aborted) audit.value = events }, () => {})
      void readStorage(signal).then((usage) => { if (!signal.aborted) storage.value = usage }, () => {})
      page.value = result
    } else if (!validID(id)) {
      throw new Failure(404)
    } else if (route.name === 'site') {
      const [result, history, names, data, kept, stored, copy] = await Promise.all([
        environment(id, signal), listReleases(id, signal), allowed('sites.publish', () => listDomains(id, signal)), allowed('sites.configure', () => listDatabases(id, signal)),
        allowed('files.change', () => listBackups(id, signal)), allowed('sites.configure', () => readSettings(id, signal)), allowed('staging.look', () => readStaging(id, signal))])
      await backup.recover(id, signal)
      signal.throwIfAborted()
      releases.value = history
      domains.value = names
      databases.value = data
      backupList.value = kept
      settings.value = stored
      staging.value = copy
      site.value = result
    } else if (route.name === 'job') {
      const result = await request<Job>('jobs/' + id, signal)
      signal.throwIfAborted()
      if (result.id !== id || !validSummary(result)) throw new Failure()
      job.value = result
      // Only a dashboard backup of a current site can match a saved request.
      if (result.operation === 'backup' && result.siteActive) await backup.observe(result, signal)
      signal.throwIfAborted()
      schedule()
    }
  }
  function confirmBackup(id: string, revision: number, retry?: Intent) {
    const displayed = site.value
    if (!session.value || !displayed || busy.value || cooldown.value || route.params.id !== id ||
        id !== displayed.id || retry !== backup.intent.value || revision !== (retry?.revision ?? displayed.revision)) return
    void run(async signal => {
      if (!await check(signal)) return
      signal.throwIfAborted()
      try {
        const jobId = await backup.send(id, revision, retry, proof, signal)
        signal.throwIfAborted()
        if (jobId && options.accepted) options.accepted(id, jobId, revision)
        else if (jobId) await router.push('/jobs/' + jobId)
      } catch (err) {
        signal.throwIfAborted()
        if (!(err instanceof Failure)) throw err
        if (err.status === 403) {
          if (await check(signal)) backup.issue.value = 'Request denied. Session checked. Review before retrying.'
          return
        }
        if (err.status === 404) site.value = undefined
        if (err.status !== 409 || err.code !== 'stale_revision') throw err
        site.value = undefined
        // A new revision was published: its release history changed too.
        const [updated, history] = await Promise.all([environment(id, signal), listReleases(id, signal)])
        releases.value = history
        site.value = updated
        backup.issue.value = 'Revision r' + revision + ' was refused. Current revision is r' +
          updated.revision + '. Review the change and confirm a new backup.'
      }
    })
  }
  function refresh(history = cursors.value) {
    if (cooldown.value) return
    paused.value = false
    lastActivity = Date.now()
    backoff = 2000
    late = false
    return run(signal => reread(async () => {
      if (await check(signal)) await read(signal, history)
    }, signal))
  }
  // The list stays on screen until the new view arrives.
  function chooseRange(choice: HistoryRange) {
    if (cooldown.value || busy.value || choice === range.value) return
    range.value = choice
    void refresh()
  }
  function chooseView(choice: JobView) {
    if (cooldown.value || busy.value || choice === view.value) return
    view.value = choice
    jobCursors.value = ['']
    void refresh()
  }
  // Page n of the jobs visited so far, or the next one. Jobs that arrive
  // meanwhile appear on page 1.
  function pageMigrations(id:string, n:number, size:number, display:(x:Staging)=>void) {
    if (!validID(id) || busy.value || cooldown.value || !Number.isSafeInteger(n) || n<1 || ![25,50,100].includes(size)) return
    void run(async signal => display(await readStaging(id, signal, n, size)))
  }
  function pageJobs(n: number, size = jobSize.value) {
    if (![25, 50, 100].includes(size) || n < 1 || (size !== jobSize.value && n !== 1)) return
    const current = jobs.value
    const history = n <= jobCursors.value.length ? jobCursors.value.slice(0, n)
      : n === jobCursors.value.length + 1 && current?.nextCursor ? [...jobCursors.value, current.nextCursor] : undefined
    if (!history || busy.value || cooldown.value) return
    const chosen = view.value
    void run(async signal => {
      let result = await listJobs(chosen, size, history.at(-1), signal)
      // New arrivals belong to the next first-page read. Preserve this
      // traversal's total while the cursor still agrees with its boundaries.
      if (n > 1 && current) {
        const end = (n - 1) * size + result.items.length
        if (result.nextCursor ? end < current.total : end === current.total) {
          result = { ...result, total: current.total }
        } else {
          // A changed filter membership invalidated the last page.
          result = await listJobs(chosen, size, undefined, signal)
          history.splice(1)
        }
      }
      signal.throwIfAborted()
      if (jobs.value !== current || view.value !== chosen) return
      jobs.value = result
      jobSize.value = size
      jobCursors.value = history
    })
  }
  function login() {
    if (busy.value || cooldown.value || !canLogin.value || !password.value) return
    enter('login', { proof, password: password.value, ...(emailLogin.value ? { email: email.value } : {}), ...(code.value ? { code: code.value } : {}) })
  }
  // The first account, with the code from the terminal. It signs in at once.
  function claim(body: { setupCode: string; name: string; email: string; password: string }) {
    if (busy.value || cooldown.value || !canLogin.value || !firstAccount.value) return
    enter('setup', { proof, action: { body } })
  }
  function enter(path: 'login' | 'setup', auth: { proof: string } & ({ password: string; email?: string; code?: string } | { action: { body: object } })) {
    email.value = password.value = code.value = proof = refused.value = serverTime.value = ''
    canLogin.value = false
    void run(async signal => {
      let data: Session
      try {
        if (Date.now() >= Date.parse(expires.value)) {
          if (await check(signal)) return await read(signal, [''])
          auth.proof = proof
          proof = ''
          canLogin.value = false
        }
        data = await request<Session>(path, signal, auth)
      } catch (err) {
        signal.throwIfAborted()
        fail(err)
        const reason = err instanceof Failure ? err : new Failure()
        // Challenges are single-use. A lost response requires explicit reconnection.
        if (err instanceof Failure && [400, 401, 403, 409, 429].includes(err.status)) {
          if (await check(signal)) return await read(signal, [''])
          refused.value = reason.code
          refusedField.value = reason.field
          serverTime.value = reason.details.serverTime || ''
        }
        return
      }
      signal.throwIfAborted()
      if (typeof data.csrfToken !== 'string') throw new Failure()
      // The session says who this is and what the role may do.
      if (!await check(signal)) return
      lastActivity = Date.now()
      await read(signal, [''])
    })
  }
  function logout() {
    const auth = { proof }
    lock('')
    channel.postMessage('lock')
    void run(async signal => {
      try {
        await request<void>('logout', signal, auth)
      } catch {
        if (signal.aborted) return
        notice.value = 'Sign-out unconfirmed. This view is locked. Reconnect to check the session and sign out again.'
        channel.postMessage('uncertain')
        return
      }
      if (signal.aborted) return
      channel.postMessage('logout')
      if (route.path === '/login') await check(signal)
      else await router.replace('/login')
    })
  }
  // Nobody has used this page for a minute, or nobody sees it.
  const idle = () => document.hidden || Date.now() - Math.max(lastActivity, lastUse) >= 60000
  function activity(event: Event) {
    if (!event.isTrusted || document.hidden || !session.value) return
    use()
    // Pressing a button or link runs its own action. Other keys, such as Tab
    // inside a dialog, still count as activity.
    const presses = !(event instanceof KeyboardEvent) || event.key === 'Enter' || event.key === ' '
    if (presses && event.target instanceof Element && event.target.closest('button,a')) return
    if (paused.value && !busy.value && !notice.value && !menu.value && pending(job.value?.state || '')) {
      void refresh()
    }
    lastActivity = Date.now()
  }
  function visibility() {
    tick()
    if (!document.hidden && session.value) use()
    if (document.hidden && pending(job.value?.state || '')) {
      clearTimeout(timer)
      paused.value = true
    }
  }
  function tick() {
    now.value = Date.now()
    if (late && !cooldown.value) void refresh()
    if (pending(job.value?.state || '') && now.value - lastActivity >= 60000) {
      clearTimeout(timer)
      paused.value = true
    }
    // Someone who still works here keeps the session. Other requests extend it on
    // the server, and only this one tells the page.
    const left = Date.parse(expires.value) - now.value
    if (session.value && left > 0 && left < 60000 && now.value - looked > 20000 && !idle()) void lookAgain()
    if (session.value && now.value >= Date.parse(expires.value)) lock('Your session expired. Check the session to sign in again.')
  }
  const hide = () => lock('', false)
  function show(event: PageTransitionEvent) {
    if (event.persisted) { lock('', false); void refresh() }
  }
  watch(() => route.path, () => {
    cancel()
    clearData()
    view.value = 'all'
    password.value = code.value = refused.value = ''
    late = cooldown.value > 0
    if (!late) void refresh()
    else notice.value = 'This page loads in a moment.'
    window.scrollTo(0, 0)
    document.querySelector('main')?.focus()
  }, { immediate: true })
  onMounted(() => {
    channel.onmessage = e => lock(e.data === 'logout' ? 'Signed out in another tab.' :
      e.data === 'lock' ? 'Signing out in another tab.' : 'Sign-out unconfirmed. Check your session.')
    interval = window.setInterval(tick, 1000)
    window.addEventListener('pagehide', hide)
    window.addEventListener('pageshow', show)
    document.addEventListener('visibilitychange', visibility)
    document.addEventListener('keydown', activity)
    document.addEventListener('pointerdown', activity)
  })
  onUnmounted(() => {
    cancel()
    channel.close()
    clearInterval(interval)
    window.removeEventListener('pagehide', hide)
    window.removeEventListener('pageshow', show)
    document.removeEventListener('visibilitychange', visibility)
    document.removeEventListener('keydown', activity)
    document.removeEventListener('pointerdown', activity)
  })
  // These answers belong to the form that asked. They say nothing about the
  // session, and a pause after a wrong code stops only that form.
  const formAnswers = ['reauth_denied', 'reauth_required', 'code_required', 'code_used', 'code_wrong', 'code_throttled', 'clock_wrong']
  const formAnswer = (e: unknown, path: string) => e instanceof Failure && (formAnswers.includes(e.code) ||
    e.status === 429 && (['images/lookup', 'upstream/check', 'reauth'].includes(path) || path.startsWith('two-factor/') || path.startsWith('server/messages/')))
  // Keep the CSRF proof inside the console. No general-purpose POST handler.
  async function applicationRequest(action: string, id: string, signal: AbortSignal, body: object, key?: string) {
    const path = actionPath(action, id, key)
    if (!session.value || !proof || !path) throw new Failure(401)
    try {
      const result = await request(path, signal,
        action === 'rollback' && !key ? undefined : { proof, action: { body, key } })
      signal.throwIfAborted()
      return result
    } catch (error) {
      // A wrong password, or a registry asked too often, says nothing about the session.
      if (!signal.aborted && !formAnswer(error, path)) lookupFailure(error)
      throw error
    }
  }
  // Uploads, checks and what GitHub has. The form that asked says what is wrong.
  // Only the end of the session closes the page.
  async function filesRequest(action: string, id: string, signal: AbortSignal, body: object | Blob, piece?: number) {
    const path = filePath(action, id, piece)
    if (!session.value || !proof || !path) throw new Failure(401)
    try {
      const result = await request<any>(path, signal, body instanceof Blob ? { proof, piece: body } : { proof, action: { body } })
      signal.throwIfAborted()
      return result
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && [401, 403].includes(error.status)) lookupFailure(error)
      throw error
    }
  }
  // The files of a site. The page that asked says what is wrong.
  async function diskRequest(verb: string, id: string, signal: AbortSignal, body: object | Blob, piece?: { task: string; number: number }) {
    const path = diskPath(verb, id, piece)
    if (!session.value || !proof || !path) throw new Failure(401)
    try {
      const result = await request<any>(path, signal, body instanceof Blob ? { proof, piece: body } : { proof, action: { body }, ...(verb === 'read' && { bytes: true as const }) })
      signal.throwIfAborted()
      return result
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && [401, 403].includes(error.status)) lookupFailure(error)
      throw error
    }
  }
  // The keys for CI. Only the end of the session closes the page here, too.
  async function ciRequest(action: string, id: string, signal: AbortSignal, body: object) {
    const path = ciPath(action, id)
    if (!session.value || !proof || !path) throw new Failure(401)
    try {
      const result = await request<any>(path, signal, { proof, action: { body } })
      signal.throwIfAborted()
      return result
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && [401, 403].includes(error.status)) lookupFailure(error)
      throw error
    }
  }
  // The firewall, the services of the server and its public address. The page that asked says what is
  // wrong, also when only an administrator may do it.
  async function toolRequest(path: 'firewall' | 'firewall/settle' | 'services/restart' | 'panel' | 'panel/on' | 'panel/off' | 'panel/save', signal: AbortSignal, body?: object) {
    if (!session.value || !proof) throw new Failure(401)
    try {
      const result = await request<any>('server/' + path, signal, body && { proof, action: { body } })
      signal.throwIfAborted()
      return result
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && (error.status === 401 || ['origin', 'csrf'].includes(error.code))) lookupFailure(error)
      throw error
    }
  }
  // Destinations, limits and the details of the server. The form that asked says
  // what is wrong. Only the end of the session closes the page.
  async function storageRequest(path: string, signal: AbortSignal, body?: object) {
    if (!session.value || !proof) throw new Failure(401)
    try {
      const result = await request<any>('server/' + path, signal, body && { proof, action: { body } })
      signal.throwIfAborted()
      return result
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && [401, 403].includes(error.status) && !formAnswer(error, path)) lookupFailure(error)
      throw error
    }
  }
  async function twoFactorRequest(step: 'enroll'|'confirm'|'off', signal: AbortSignal, body: object) {
    if (!session.value || !proof) throw new Failure(401)
    const path = 'two-factor/' + step
    try {
      const result = await request<any>(path, signal, { proof, action: { body } })
      signal.throwIfAborted()
      if (step !== 'enroll') twoFactor.value = step === 'confirm'
      return result
    } catch (error) {
      if (!signal.aborted && !formAnswer(error, path)) lookupFailure(error)
      throw error
    }
  }
  // After a lost answer only the server knows whether the change was made.
  async function readTwoFactor(signal: AbortSignal) {
    const data = await request<Session>('session', signal)
    signal.throwIfAborted()
    if (!data.authenticated || typeof data.twoFactor !== 'boolean') throw new Failure()
    return twoFactor.value = data.twoFactor
  }
  // Changes of the own account and of the team. The form says what is wrong with
  // its entries. Only the end of the session closes the page.
  async function accountRequest(path: string, signal: AbortSignal, body: object) {
    if (!session.value || !proof || !/^(account|team)\/[a-z/-]+$/.test(path)) throw new Failure(401)
    try {
      await request<void>(path, signal, { proof, action: { body } })
      signal.throwIfAborted()
    } catch (error) {
      if (!signal.aborted && error instanceof Failure && error.status === 401) lookupFailure(error)
      throw error
    }
    adopting = path === 'account/password'
    await lookAgain()
  }
  // The person and the site of the audit list.
  function chooseAudit(query: string) {
    if (query === auditQuery.value) return
    auditQuery.value = query
    if (!['activity', 'server'].includes(String(route.name)) || cooldown.value) return
    if (busy.value) return void refresh()
    void run(async signal => {
      const events = await readAudit(signal, query)
      if (auditQuery.value === query) audit.value = events
    })
  }
  async function auditRequest(step: ''|'page'|'preview', signal: AbortSignal, body: object, key?: string) {
    if (!session.value || !proof) throw new Failure(401)
    try {
      return await request('audit/export'+(step?'/'+step:''),signal,{proof,action:{body,key}})
    }catch(e){if(!signal.aborted)lookupFailure(e);throw e}
  }
  return { account, accessChanged, firstAccount, emailLogin, email, claim, accountRequest, chooseAudit, refusedField, code, twoFactor, warning, refused, serverTime, twoFactorRequest, readTwoFactor, auditRequest, applicationRequest, filesRequest, diskRequest, ciRequest, toolRequest, storageRequest, backup, confirmBackup, lookupFailure, session, canLogin, password, expires, login, logout, menu, refresh, notice, busy,
    page, pageMigrations, moreSites, site, releases, recent, domains, databases, backupList, settings, staging, server, metricHistory, services, serverBackups, storage, audit, serverSettings, range, chooseRange, job, jobs, view, chooseView, pageJobs, jobCursors, jobSize, cursors, cooldown, now, paused, idle, used }
}
