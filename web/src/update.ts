// The words and choices of Deploy update. The server decides what a review
// asks for, which stages ran and whether a private release can still go
// online. Nothing here guesses a result.
import { jobResult, waitReasons } from './presentation.ts'
import { Failure, validID, type Job } from './api.ts'
import { privateName } from './preview.ts'
import { pushView } from './commandResults.ts'

// Only a form with a field for the code may accept a plan that needs one.
export function needs(requires: unknown, code = false) {
  if (!Array.isArray(requires) || !['', 'domain', 'password', 'domain,password', ...(code ? ['password,code'] : [])].includes(requires.join())) return null
  return { domain: requires.includes('domain'), password: requires.includes('password'), ...(code ? { code: requires.includes('code') } : {}) }
}

const hash = /^sha256:[a-f0-9]{64}$/
// The digest to deploy, or an image whose digest the registry must give first.
export function releaseDigest(image: string, repository: string): { digest?: string; image?: string; error?: string } {
  const text = image.trim()
  if (!repository) return { error: 'Approve an image repository for this site first.' }
  if (!text) return { error: 'Enter the release image.' }
  const [name, digest] = text.includes('@') ? text.split('@') : hash.test(text) ? ['', text] : [text, '']
  const tagged = name.startsWith(repository + ':') && /^[\w][\w.-]{0,127}$/.test(name.slice(repository.length + 1))
  if (name && name !== repository && !tagged && !text.startsWith('sha256:'))
    return { error: 'This site only runs images from ' + repository + '.' }
  if (tagged && !text.includes('@')) return { image: text }
  if (!hash.test(digest)) return { error: 'Add the image’s tag or digest, such as ' + repository + ':1.0.' }
  return { digest }
}

// Printable text of at most 128 characters, as the server takes a label.
export const releaseLabel = (text: string) => [...text.replace(/[^\p{L}\p{M}\p{N}\p{P}\p{S} ]/gu, ' ').trim()].slice(0, 128).join('').trim()

const labels = {
  backup: 'Backing up the site', download: 'Getting the new version',
  test: 'Testing the update privately', migrate: 'Running database migrations', switch: 'Switching visitors to the update'
}
export const notes: Record<string, string> = { pending: '', running: 'Working…', done: 'Done', failed: 'Failed', skipped: 'Not run', unknown: 'Unknown' }
export interface Stage { id: keyof typeof labels; state: string; code?: string }
// Nobody makes a backup of a staging copy before a push of CI.
export const validStages = (x: unknown, copy = false): x is Stage[] => Array.isArray(x) &&
  Object.keys(labels).filter(id => (id !== 'migrate' && (id !== 'backup' || !copy)) || x.some(s => s?.id === id)).join() === x.map(s => s?.id).join() && x.every(s => typeof s.state === 'string' && Object.hasOwn(notes, s.state))

export type UpdateJob = Job & { stages?: Stage[]; next?: string; candidateId?: string; committedRevision?: number; safetyBackup?: string }
// Stops is there for a site that is off for a moment, and says so.
export function updateView(job: UpdateJob, name: string, stops = '') {
  const view = jobView(job, name, stops)
  const push = pushView(job.push)
  if (!push) return view
  // The dashboard has nothing to send again. CI does it, or Deploy update.
  const actions = view.actions.filter(action => action !== 'again')
  if (job.state !== 'failed' || !push.message) return { ...view, actions }
  return { ...view, actions, text: push.message + (actions.includes('continue') ? ' The new version passed its private check and waits. Continue with it or keep the current version.' : '') }
}
function jobView(job: UpdateJob, name: string, stops: string) {
  const own = privateName(name)
  const all = validStages(job.stages, !!job.push) ? job.stages : []
  const steps = all.filter(s => s.id !== 'backup' || s.state !== 'skipped')
    .map(s => ({ id: s.id, state: s.state, label: own && s.id === 'switch' ? 'Updating the preview' : labels[s.id], note: notes[s.state] }))
  const view = (kind: string, title: string, text: string, actions: string[] = []) =>
    ({ kind, title, text, actions, steps, done: steps.filter(s => s.state === 'done').length })
  const op = job.operation
  // Before it ends, a reload knows only the private address.
  const putting = op === 'publish'
  const site = own ? 'The site' : name
  const failed = own ? 'The update didn’t finish' : 'The update didn’t go online'
  const online = (op === 'restart' ? 'Restarted. ' : '') + 'Revision r' + job.committedRevision + (own ? ' is ready in your private preview.' : ' is online.')
  const safety = validID(job.safetyBackup!) ? 'The backup made before them is ' + job.safetyBackup + '. ' : ''
  // Tables are not part of a release, so they stay changed.
  const migrated = all.some(s => s.id === 'migrate' && s.state === 'done')
    ? 'The database migrations finished and stay in place. ' + safety : ''
  if (['queued', 'waiting', 'running', 'background'].includes(job.state)) {
    const wait = job.state !== 'running' && job.waitCode && job.waitCode !== 'none' ? waitReasons[job.waitCode] : ''
    if (op === 'runtime') return view('working', 'Applying the runtime settings', wait || stops || 'The current version stays in place until the new one is healthy.')
    const doing = { restart: 'Restarting ', start: 'Starting ' }[op] || 'Updating '
    if (putting) return view('working', 'Putting ' + (own ? 'the site' : name) + ' online', wait || 'It stays private until HTTPS works.')
    return view('working', op === 'discard' ? 'Keeping the current version' : doing + name,
      wait || (op === 'start' ? own ? 'The preview opens again after its health check.' : 'Traffic resumes after its health check.' : stops || 'The current version stays in place until all checks pass.'))
  }
  if (op === 'runtime' && job.state === 'succeeded')
    return view('done', 'Ready ' + name, job.committedRevision ? 'Runtime settings applied. ' + online : job.revision === 0 ? 'Runtime settings saved. The first version uses them.' : 'Runtime settings saved. They apply at the next restart.')
  if (job.state === 'succeeded')
    return view('done', 'Ready ' + name, putting ? site + ' is online over HTTPS.' : op === 'discard' ? 'Update cancelled. Revision r' + job.revision + ' is unchanged.'
      : op === 'start' ? own ? 'Your private preview is running again.' : name + ' is online again.' : online)
  if (job.state === 'switched')
    return view('review', 'The new version needs a check', (putting ? site + ' is online over HTTPS.' : online) + ' Check workers, the scheduler and cleanup before acknowledging this job.', ['job'])
  if (!['failed', 'cancelled'].includes(job.state))
    return view('review', 'Keelstead could not confirm the result', 'Do not try again. Check the job and the site first.', ['job'])
  if (putting) return view('stopped', 'The site didn’t go online', 'The site is still private. ' +
    (job.state === 'cancelled' ? 'Nothing was changed.' : jobResult(job.state, job.resultCode)), ['overview'])
  if (op === 'runtime') return view('stopped', 'The runtime settings were not applied', job.state === 'cancelled' ? 'Cancelled. Nothing was changed.' : jobResult(job.state, job.resultCode, op, job), ['overview'])
  if (op === 'start') return view('stopped', name + ' didn’t start', jobResult(job.state, job.resultCode), ['overview'])
  // Failure pages can be reopened after another deployment. Describe this
  // attempt without treating its starting revision as the current one.
  if (op === 'restart' && job.state === 'cancelled') return view('stopped', 'Restart cancelled', 'The restart was cancelled.', ['overview'])
  if (op === 'restart') return view('stopped', 'The restart didn’t finish', 'Restart failed. ' + jobResult(job.state, job.resultCode) +
    (job.resultCode?.endsWith('drain_pending') ? ' Activate or discard the waiting copy on Deployments before you try again.' : ''), ['overview'])
  if (job.state === 'cancelled' && !all.some(s => s.state === 'done')) return view('stopped', 'Update cancelled', 'Nothing was changed.', ['overview'])
  if (job.resultCode === 'stale_plan')
    return view('stopped', 'The site changed during the update', 'No version was switched. Check the site before trying again.', ['overview'])
  if (job.next === 'continue' && validID(job.candidateId!))
    return view('stopped', 'The update stopped before the switch', migrated + 'The new version passed its private check. ' +
      (job.resultCode === 'ready_to_continue' ? 'Continue with it or keep the current version.' : jobResult(job.state, job.resultCode)), ['continue', 'keep'])
  if (job.resultCode === 'ready_to_continue')
    return view('stopped', 'The update stopped before the switch', migrated + 'The release this update prepared is no longer waiting. Check the site for the current version.', ['overview'])
  const again = job.next === 'deploy' ? ['again', 'overview'] : ['overview']
  if (job.resultCode === 'migration_failed') return view('stopped', 'The database update failed',
    'The migrations did not finish, so some tables may have changed. ' + safety + 'Check the site.', again)
  if (job.resultCode === 'readiness_failed') return view('stopped', 'The private health check failed', migrated + (job.failure?.healthPath ? jobResult(job.state, job.resultCode, op, job) + ' ' : '') + (stops ? '' : own ? 'The preview was not changed.' : 'No traffic was switched.'), again)
  return view('stopped', failed, migrated + jobResult(job.state, job.resultCode, op, job), again)
}

// Why the active release cannot run Laravel migrations, or ''.
export const migrationNote = (state: string) => state === 'own_connection'
  ? 'This site uses its own database settings, so Keelstead cannot run its migrations. Run them with your own tools.'
  : state === 'ready' ? '' : 'Keelstead could not check the active image. Refresh to try again.'

export type Send = (action: string, id: string, signal: AbortSignal, body: object, key?: string) => Promise<any>
// The server asks for something only the operator can give.
export class ReviewRequired extends Failure {
  readonly plan: any
  constructor(plan: any) { super(409, 'review_required'); this.plan = plan }
}
interface Ask {
  id: string
  action: string
  selection: object
  operation?: string
  password?: string
  code?: string
  // What a password confirmation names when the plan is not for a site.
  target?(plan: any): string
  accept(plan: any): boolean
  elsewhere?: boolean
  body(plan: any): object
}
// Review, check the plan, then submit once. After an uncertain reply run sends
// the same request again, never a new one. The password travels on its own.
export function reviewed(send: Send, ask: Ask) {
  let saved: { key: string; body: object } | undefined
  return {
    get uncertain() { return !!saved },
    async run(signal: AbortSignal): Promise<any> {
      if (!saved) {
        const plan = await send(ask.action, ask.id, signal, ask.selection)
        signal.throwIfAborted()
        const asks = needs(plan?.requires, true)
        if (!plan || !ask.accept(plan) || !/^[a-f0-9]{64}$/.test(plan.planDigest)) throw new Failure(409, 'stale_plan')
        // Only a plan for a domain says where it points.
        if (plan.dns === 'missing') throw new Failure(409, 'dns_missing')
        if (plan.dns === 'elsewhere' && !ask.elsewhere) throw new Failure(409, 'dns_elsewhere')
        if (!asks || asks.domain || asks.password && !ask.password || asks.code && !ask.code || plan.publish !== false || plan.missing?.length || plan.missingKey || plan.missingAdminPassword)
          throw new ReviewRequired(plan)
        const next = { key: crypto.randomUUID(), body: ask.body(plan) }
        const target = ask.target?.(plan) ?? ask.id
        if (asks.password)
          await send('reauth', target, signal, { environmentId: target, operation: ask.operation || ask.action, planDigest: plan.planDigest, password: ask.password, ...(asks.code ? { code: ask.code } : {}) }, next.key)
        signal.throwIfAborted()
        saved = next
      }
      try {
        const result = await send(ask.action, ask.id, signal, saved.body, saved.key)
        if (!validID(result?.jobId)) throw new Failure()
        saved = undefined
        return result
      } catch (e: any) {
        if (!signal.aborted && e.status >= 400 && e.status < 500) saved = undefined
        throw e
      }
    }
  }
}

// One click on a site that is online. Anything the server still wants to ask
// is refused here.
export function oneRequest(send: Send, site: { id: string; name: string; rev: number }, action: string, selection: { candidateId?: string; domain?: string }, password = '', more: { elsewhere?: boolean; check?(plan: any): boolean } = {}) {
  const ask = reviewed(send, {
    id: site.id, action, selection, password, elsewhere: more.elsewhere,
    accept: plan => plan.action === action && (plan.newDomain || '') === (selection.domain || '') &&
      (!selection.domain || ['here', 'elsewhere', 'missing'].includes(plan.dns)) && (plan.candidateId || '') === (selection.candidateId || '') && plan.domain === site.name && plan.revision === site.rev && (!more.check || more.check(plan)),
    body: plan => ({ ...selection, expectedRevision: plan.revision, planDigest: plan.planDigest })
  })
  return {
    get uncertain() { return ask.uncertain },
    async run(signal: AbortSignal): Promise<string> { return (await ask.run(signal)).jobId }
  }
}

// Requests with no answer yet, one per site and action. Only an explicit retry
// repeats one. Any other click is a new request, reviewed on its own.
export function openRequests(send: Send) {
  const open: Record<string, ReturnType<typeof oneRequest>> = {}
  const name = (site: { id: string }, action: string) => site.id + '/' + action
  return {
    unanswered: (site: { id: string }, action: string) => Object.hasOwn(open, name(site, action)),
    clear() { for (const key of Object.keys(open)) delete open[key] },
    async send(site: { id: string; name: string; rev: number }, action: string, selection: object, signal: AbortSignal, retry = false, password = '', more = {}) {
      const key = name(site, action)
      const ask = retry && open[key] || oneRequest(send, site, action, selection, password, more)
      open[key] = ask
      try {
        return await ask.run(signal)
      } finally {
        if (!ask.uncertain && open[key] === ask) delete open[key]
      }
    }
  }
}
