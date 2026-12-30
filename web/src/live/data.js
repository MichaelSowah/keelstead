// Variables and databases of a live site. Every change is reviewed by the
// server, confirmed with the password where it asks for one, and sent once.
// A value, a password or a generated password is never kept here.
import { reactive, watch } from 'vue'
import { validID } from '../api'
import { changeView, isVariable } from '../changes'
import { listDatabases, readServices } from '../console'
import { pending } from '../presentation'
import { reviewed } from '../update'
import { connectionFor } from '../../dashboard/database.js'
import { databaseFrom } from './records.js'
import { errors } from './refusals.js'
import { forgetSetting, rememberSetting } from './runtime'
import { followJob, lost } from './updates.js'

const deployments = ['setup', 'setup-continue', 'deploy', 'update', 'launch', 'activate', 'discard', 'rollback', 'stage-promote', 'stage-launch', 'stage-activate', 'stage-root', 'stage-discard', 'runtime', 'stage-runtime']
const confirmed = ['database-user-add', 'database-user-password']
const messages = {
  'database-create': 'Database created', 'database-user-add': 'User added', 'database-user-remove': 'User removed',
  'database-user-password': 'Password changed', 'database-app-password': 'Application password changed'
}
const unread = 'Could not read this change. It may still be running. Check Recent activity.'

export function siteData({ s, c, curr, act }) {
  // The last request, kept only while its answer is missing.
  let open
  const followed = new Set()
  const flow = reactive({
    variable: null, database: null, password: '', retry: false, changes: {}, engines: null,
    get mysql() {
      const engine = flow.engines?.find((e) => e.name === 'mysql')
      return !engine ? null : engine.available ? { available: true }
        : { available: false, reason: engine.reason === 'not_installed' ? 'Not installed' : 'Stopped', command: engine.command }
    },
    get mysqlMissing() { return flow.mysql?.reason === 'Not installed' },
    deploying, changeWaiting: (site) => !!flow.changes[site.id]?.waiting, saveVariable, saveVariables, findSetting, restart, closeVariable, closeDatabase, result() {}
  })
  s.flow = flow

  watch(() => s.login, (login) => {
    if (!login) return
    open = undefined
    Object.assign(flow, { variable: null, database: null, password: '', retry: false, changes: {}, engines: null })
  }, { flush: 'sync' })

  const reason = (e) => e.code === 'review_required' ? 'Enter your operator password.'
    : errors[e.code] || (e.status === 429 && e.delay ? 'Please wait ' + e.delay + (e.delay === 1 ? ' second' : ' seconds') + ' before trying again.' : e.message)
  function untilSignOut() {
    const flight = new AbortController()
    const stop = watch(() => s.login, () => flight.abort(), { flush: 'sync' })
    return { signal: flight.signal, stop }
  }

  // Review and send one change. The same input again repeats a request whose
  // answer was lost. Anything else is a new request with its own review.
  async function send(site, action, selection, signal) {
    // The form can be older than the site, which a deployment changed meanwhile.
    const now = curr.value?.id === site.id ? curr.value : site
    const input = JSON.stringify([site.id, action, selection])
    if (!open?.ask.uncertain || open.input !== input) {
      open = { input, draft: '', key: '' }
      open.ask = request(now, action, selection, open)
    }
    const mine = open
    flow.password = ''
    try {
      const answer = await mine.ask.run(signal)
      if (action === 'env-set') forgetSetting(site.id, mine.key)
      if (open === mine) open = undefined
      return answer
    } catch (e) {
      if (signal.aborted) throw e
      if (mine.ask.uncertain) throw { ...e, message: lost, uncertain: true }
      if (mine.key) forgetSetting(site.id, mine.key)
      if (mine.draft) c.applicationRequest('env-set/cancel', site.id, new AbortController().signal, { draftId: mine.draft }).catch(() => {})
      if (open === mine) open = undefined
      throw e
    } finally {
      flow.retry = !!open?.ask.uncertain
    }
  }
  // mine is the record of this request. The form may be closed before it ends.
  function request(site, action, selection, mine) {
    const { value, variables, ...kept } = selection
    // The review holds the variables. The request that follows only counts them.
    if (variables) kept.count = variables.length
    return reviewed((verb, id, signal, body, key) => {
      if (verb === 'env-set' && key) rememberSetting(id, mine.key = key)
      return c.applicationRequest(verb, id, signal, body, key)
    }, {
      id: site.id, action, selection, password: flow.password,
      accept(plan) {
        if (action === 'env-set') mine.draft = plan.draftId
        return plan.action === action && plan.domain === site.name && plan.revision === site.rev &&
          (action !== 'env-set' || validID(plan.draftId)) &&
          (action !== 'database-create' || plan.database === kept.name && (plan.databaseOwner || kept.owner) === kept.owner) &&
          (!kept.database || plan.database === kept.database && (!kept.name || plan.databaseUser === kept.name))
      },
      body: (plan) => ({ ...kept, ...(plan.draftId && { draftId: plan.draftId }), expectedRevision: plan.revision, planDigest: plan.planDigest })
    })
  }
  const follow = (site, id, name, signal, show) =>
    followJob(id, signal, (job) => job.environmentId === site.id && (isVariable(job.operation) || job.operation in messages), (job) => changeView(job, name), show)

  // A deployment of this site is running, so a variable waits for it.
  function deploying(site) {
    const { recent, results } = s.update
    return recent.site === site.id && recent.items.some((j) => pending(j.state) && deployments.includes(j.operation)) ||
      results[site.id]?.kind === 'working' && deployments.includes(results[site.id].operation)
  }

  const variableBlocked = (site) => !site.container || site.privateRecovery ? 'Not available for this site.' : ''
  function editVariable(site, item, removing = false, names) {
    if (variableBlocked(site)) return
    Object.assign(flow, { password: '', retry: false, variable: { site, item, removing, names } })
  }
  function closeVariable() {
    open = undefined
    Object.assign(flow, { password: '', retry: false, variable: null })
  }
  // Returns the problem to show in the form, or nothing once it is accepted.
  async function saveVariable(site, item, selection) {
    const { signal, stop } = untilSignOut()
    try {
      const { jobId } = await send(site, selection.kind ? 'env-set' : 'env-unset', selection, signal)
      void watchChange(site, jobId, selection.name)
    } catch (e) {
      if (!signal.aborted) return { error: e.uncertain ? lost : reason(e) }
    } finally { stop() }
  }
  // Several variables at once, from a .env file.
  async function saveVariables(site, variables, restart) {
    const { signal, stop } = untilSignOut()
    try {
      const { jobId } = await send(site, 'env-set', { variables, ...(restart && { restart }) }, signal)
      void watchChange(site, jobId, variables.length === 1 ? variables[0].name : variables.length + ' variables')
    } catch (e) {
      if (!signal.aborted) return { error: e.uncertain ? lost : (e.variable ? e.variable + ': ' : '') + reason(e) }
    } finally { stop() }
  }
  async function watchChange(site, id, name = '') {
    if (followed.has(id)) return
    followed.add(id)
    const { signal, stop } = untilSignOut()
    try {
      flow.changes[site.id] = { kind: 'working', text: 'Saving…', job: id, waiting: false }
      const end = await follow(site, id, name, signal, (view) => { flow.changes[site.id] = { ...view, job: id } })
      if (end && s.sid === site.id) await c.refresh()
    } catch (e) {
      if (signal.aborted) return
      flow.changes[site.id] = { kind: 'review', text: unread, job: id, waiting: false }
      c.lookupFailure(e)
    } finally {
      stop()
      followed.delete(id)
    }
  }
  // A reload finds a variable change that is still running.
  watch(() => s.update.recent, ({ site, items }) => {
    const job = site && curr.value?.id === site && items.find((j) => pending(j.state) && isVariable(j.operation))
    if (job) void watchChange(curr.value, job.id)
  }, { immediate: true })
  // Did the server accept the request whose answer was lost?
  async function findSetting(site, key) {
    const { signal, stop } = untilSignOut()
    try {
      const { jobId } = await c.applicationRequest('env-set/lookup', site.id, signal, {}, key)
      if (!validID(jobId)) return null
      forgetSetting(site.id, key)
      void watchChange(site, jobId)
      return true
    } catch (e) {
      return e.status === 404 ? false : null
    } finally { stop() }
  }
  function restart(site) {
    delete flow.changes[site.id]
    return act(site, 'restart')
  }

  // The engines a new database can use, read whenever a form offers them.
  watch(c.services, (x) => { if (x) flow.engines = x.databaseEngines })
  async function readEngines() {
    const { signal, stop } = untilSignOut()
    try {
      flow.engines = (await readServices(signal)).databaseEngines
    } catch (e) {
      if (!signal.aborted) c.lookupFailure(e)
    } finally { stop() }
  }
  watch(() => !s.login && s.area === 'add-site', (form) => { if (form) void readEngines() }, { immediate: true })

  // Why the server would refuse this action on this site, or ''.
  function dbBlocked(site, action) {
    if (!action.startsWith('database-')) return ''
    if (site.staging) return 'Change databases on the production site.'
    if (!site.container || site.privateRecovery) return 'Not available for this site.'
    if (action !== 'database-app-password') return ''
    return !site.rev ? 'Deploy the site first.' : site.stopped ? 'Start the site first.' : deploying(site) ? 'Wait for the deployment to finish.' : ''
  }
  function closeDatabase() {
    open = undefined
    Object.assign(flow, { password: '', retry: false, database: null })
  }
  function dbAction(action, site, database, user) {
    if (dbBlocked(site, action)) return
    if (action === 'database-create') void readEngines()
    Object.assign(flow, { password: '', retry: false })
    flow.database = {
      action, site, database, user, connection: action === 'details' ? connectionFor(database) : null,
      continuing: action === 'database-create' ? database?.status === 'incomplete' && !database.removing : user?.status === 'incomplete',
      requires: confirmed.includes(action) ? ['password'] : [],
      get mysql() { return flow.mysql },
      submit: (input, progress) => changeDatabase(site, action, input, progress)
    }
  }
  async function changeDatabase(site, action, input, progress) {
    const { signal, stop } = untilSignOut()
    let answer, end
    try {
      try {
        answer = await send(site, action, input, signal)
      } catch (e) {
        return { error: e.uncertain ? lost : reason(e), field: e.field }
      }
      try {
        end = await follow(site, answer.jobId, '', signal, (view) => { if (view.kind === 'working') progress(view.text) })
      } catch (e) {
        c.lookupFailure(e)
      }
      if (signal.aborted) return {}
      const created = action === 'database-create' && end?.kind === 'done' &&
        (await listDatabases(site.id, signal).catch(() => [])).map(databaseFrom).find((d) => d.name === input.name)
      void c.refresh()
      if (end?.kind === 'stopped') return { error: end.text }
      if (end?.kind !== 'done')
        return { message: 'Result not confirmed', detail: 'Check this change in Activity before trying again.' +
          (answer.password ? ' The password below works only if the change finished.' : ''), password: answer.password }
      return {
        message: messages[action], password: answer.password, ...(created && { created }),
        detail: action === 'database-user-remove' ? 'The database connections for ' + input.name + ' are closed.'
          : action === 'database-app-password' ? 'Both restarts finished. The site is using the new password.' : ''
      }
    } finally { stop() }
  }

  return {
    editVariable, variableBlocked, dbAction, dbBlocked,
    newDB: (site) => dbAction('database-create', site),
    dbUser: (site) => dbAction('database-user-add', site)
  }
}
