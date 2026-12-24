// The words and choices of Deploy update. The server decides what a review
// asks for, which stages ran and whether a private release can still go
// online. Nothing here guesses a result.
import { jobResult, waitReasons } from './presentation.ts'
import { Failure, validID, type Job } from './api.ts'

export function needs(requires: unknown) {
  if (!Array.isArray(requires) || !['', 'domain', 'password', 'domain,password'].includes(requires.join())) return null
  return { domain: requires.includes('domain'), password: requires.includes('password') }
}

const hash = /^sha256:[a-f0-9]{64}$/
export function releaseDigest(image: string, repository: string): { digest?: string; error?: string } {
  const text = image.trim()
  if (!repository) return { error: 'Approve an image repository for this site first.' }
  if (!text) return { error: 'Enter the release image.' }
  const [name, digest] = text.includes('@') ? text.split('@') : ['', text]
  if (name && name !== repository && !(name.startsWith(repository + ':') && !name.slice(repository.length + 1).includes('/')))
    return { error: 'This site only runs images from ' + repository + '.' }
  if (!hash.test(digest)) return { error: 'Enter the image’s digest, such as ' + repository + '@sha256:… Tags are not connected yet.' }
  return { digest }
}

const labels = {
  backup: 'Backing up the site', download: 'Getting the new version',
  test: 'Testing the update privately', switch: 'Switching visitors to the update'
}
const notes: Record<string, string> = { pending: '', running: 'Working…', done: 'Done', failed: 'Failed', skipped: 'Not run', unknown: 'Unknown' }
export interface Stage { id: keyof typeof labels; state: string; code?: string }
export const validStages = (x: unknown): x is Stage[] => Array.isArray(x) &&
  x.map(s => s?.id).join() === Object.keys(labels).join() && x.every(s => typeof s.state === 'string' && Object.hasOwn(notes, s.state))

export type UpdateJob = Job & { stages?: Stage[]; next?: string; candidateId?: string; committedRevision?: number }
export function updateView(job: UpdateJob, name: string) {
  const all = validStages(job.stages) ? job.stages : []
  const steps = all.filter(s => s.id !== 'backup' || s.state !== 'skipped')
    .map(s => ({ id: s.id, state: s.state, label: labels[s.id], note: notes[s.state] }))
  const view = (kind: string, title: string, text: string, actions: string[] = []) =>
    ({ kind, title, text, actions, steps, done: steps.filter(s => s.state === 'done').length })
  const op = job.operation
  const online = (op === 'restart' ? 'Restarted. ' : '') + 'Revision r' + job.committedRevision + ' is online.'
  const kept = name + ' is still on revision r' + job.revision + '. '
  if (['queued', 'waiting', 'running', 'background'].includes(job.state)) {
    const wait = job.state !== 'running' && job.waitCode && job.waitCode !== 'none' ? waitReasons[job.waitCode] : ''
    const doing = { restart: 'Restarting ', start: 'Starting ' }[op] || 'Updating '
    return view('working', op === 'discard' ? 'Keeping the current version' : doing + name,
      wait || (op === 'start' ? 'Traffic resumes after its health check.' : 'The current version stays in place until all checks pass.'))
  }
  if (job.state === 'succeeded')
    return view('done', 'Ready ' + name, op === 'discard' ? 'Update cancelled. Revision r' + job.revision + ' is unchanged.'
      : op === 'start' ? name + ' is online again.' : online)
  if (job.state === 'switched')
    return view('review', 'The new version needs a check', online + ' Check workers, the scheduler and cleanup before acknowledging this job.', ['job'])
  if (!['failed', 'cancelled'].includes(job.state))
    return view('review', 'Keelstead could not confirm the result', 'Do not try again. Check the job and the site first.', ['job'])
  if (op === 'start') return view('stopped', name + ' didn’t start', jobResult(job.state, job.resultCode), ['overview'])
  if (op === 'restart') return view('stopped', 'The restart didn’t finish', kept + jobResult(job.state, job.resultCode) +
    (job.resultCode?.endsWith('drain_pending') ? ' Activate or discard the waiting copy on Deployments before you try again.' : ''), ['overview'])
  if (job.state === 'cancelled' && !all.some(s => s.state === 'done')) return view('stopped', 'Update cancelled', kept + 'Nothing was changed.', ['overview'])
  if (job.resultCode === 'stale_plan')
    return view('stopped', 'The site changed during the update', 'No version was switched. Check the site before trying again.', ['overview'])
  if (job.next === 'continue' && validID(job.candidateId!))
    return view('stopped', 'The update stopped before the switch', kept + 'The new version passed its private check and is ready. ' +
      (job.resultCode === 'ready_to_continue' ? 'Continue with it or keep the current version.' : jobResult(job.state, job.resultCode)), ['continue', 'keep'])
  if (job.resultCode === 'ready_to_continue')
    return view('stopped', 'The update didn’t go online', kept + 'The release this update prepared is no longer waiting.', ['overview'])
  const again = job.next === 'deploy' ? ['again', 'overview'] : ['overview']
  if (job.resultCode === 'readiness_failed') return view('stopped', 'The private health check failed', kept + 'No traffic was switched.', again)
  return view('stopped', 'The update didn’t go online', kept + jobResult(job.state, job.resultCode), again)
}

type Send = (action: string, id: string, signal: AbortSignal, body: object, key?: string) => Promise<any>
// One click: review, check that nothing more is asked, then submit. After an
// uncertain reply run sends the same request again, never a new one.
export function oneRequest(send: Send, site: { id: string; name: string; rev: number }, action: string, selection: { candidateId?: string }) {
  let saved: { key: string; body: object } | undefined
  return {
    get uncertain() { return !!saved },
    async run(signal: AbortSignal): Promise<string> {
      if (!saved) {
        const plan = await send(action, site.id, signal, selection)
        signal.throwIfAborted()
        const asks = needs(plan?.requires)
        if (plan?.action !== action || (plan.candidateId || '') !== (selection.candidateId || '') || plan.domain !== site.name || plan.revision !== site.rev || !/^[a-f0-9]{64}$/.test(plan.planDigest))
          throw new Failure(409, 'stale_plan')
        if (!asks || asks.domain || asks.password || plan.publish !== false) throw new Failure(409, 'review_required')
        saved = { key: crypto.randomUUID(), body: { ...selection, expectedRevision: plan.revision, planDigest: plan.planDigest } }
      }
      try {
        const result = await send(action, site.id, signal, saved.body, saved.key)
        if (!validID(result?.jobId)) throw new Failure()
        saved = undefined
        return result.jobId
      } catch (e: any) {
        if (!signal.aborted && e.status >= 400 && e.status < 500) saved = undefined
        throw e
      }
    }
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
    async send(site: { id: string; name: string; rev: number }, action: string, selection: object, signal: AbortSignal, retry = false) {
      const key = name(site, action)
      const ask = retry && open[key] || oneRequest(send, site, action, selection)
      open[key] = ask
      try {
        return await ask.run(signal)
      } finally {
        if (!ask.uncertain && open[key] === ask) delete open[key]
      }
    }
  }
}
