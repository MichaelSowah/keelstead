import { computed, ref, shallowRef, type Ref } from 'vue'
import { Failure, request, validID, validRecovery, validWorker, type Environment, type Job } from './api'
import {
  clearIntents, finished, forgetIntent, loadIntent, matches, revisionOK,
  saveIntent, submitBackup, type Intent
} from './backups'

export async function environment(id: string, signal: AbortSignal) {
  const result = await request<Environment>('environments/' + id, signal)
  signal.throwIfAborted()
  if (result.id !== id || !Array.isArray(result.workers) || !result.workers.every(validWorker) || !validRecovery(result.recovery) || !revisionOK(result.revision)) throw new Failure()
  return result
}

export function useBackup(now: Ref<number>) {
  const intent = shallowRef<Intent>()
  const issue = ref('')
  const blocked = ref(false)
  const sending = ref(false)
  const refreshed = shallowRef<Environment>()
  const delays = ref(new Map<string, number>())
  // If the initial write succeeded but adding the job ID failed, keep the
  // acknowledgement in memory until a matching job completes or we sign out.
  const unsaved = new Map<string, Intent>()
  const current = ref('')
  const wait = computed(() => Math.max(0, Math.ceil(((delays.value.get(current.value) ?? 0) - now.value) / 1000)))
  const history = 'Check keelstead job list and keelstead backup history before starting another backup.'

  function reset() {
    current.value = issue.value = ''
    intent.value = refreshed.value = undefined
    blocked.value = sending.value = false
  }

  function endSession() {
    reset()
    clearIntents()
    delays.value.clear()
    unsaved.clear()
  }

  function stop(message: string) {
    blocked.value = true
    issue.value = message + ' ' + history
  }

  function discard(id: string) {
    try {
      forgetIntent(id)
      unsaved.delete(id)
      blocked.value = false
      intent.value = undefined
      issue.value = ''
    } catch {
      stop('Tab storage is unavailable.')
    }
  }

  async function recover(id: string, signal: AbortSignal) {
    reset()
    current.value = id
    let saved: Intent | undefined
    try {
      saved = loadIntent(id)
    } catch {
      stop('The saved request is missing or unreadable.')
      return
    }
    const accepted = unsaved.get(id)
    if (accepted && (!saved || saved.key === accepted.key)) saved = accepted
    if (!saved) return
    if (saved.jobId) {
      // A tab record alone never grants access to a job.
      try {
        const result = await request<Job>('jobs/' + saved.jobId, signal)
        signal.throwIfAborted()
        if (!matches(saved, result)) return stop('The saved job does not match this request.')
        if (finished(result)) return discard(id)
      } catch (err) {
        signal.throwIfAborted()
        if (err instanceof Failure && err.status === 404) return stop('The saved job is unavailable.')
        throw err
      }
    }
    intent.value = saved
  }

  async function observe(job: Job, signal: AbortSignal) {
    const accepted = unsaved.get(job.environmentId)
    const volatile = accepted && matches(accepted, job)
    if (volatile) issue.value = 'Job accepted. Keep this job link because tab storage could not be updated.'
    if (!finished(job)) return
    try {
      const saved = loadIntent(job.environmentId)
      if (saved && (matches(saved, job) || (volatile && saved.key === accepted.key))) discard(job.environmentId)
      else if (volatile) unsaved.delete(job.environmentId)
    } catch {
      stop('Unable to update tab storage.')
    }
    if (job.state === 'succeeded') refreshed.value = await environment(job.environmentId, signal)
  }

  async function send(id: string, revision: number, retry: Intent | undefined, proof: string, signal: AbortSignal) {
    if (blocked.value || wait.value || id !== current.value || !validID(id) || !revisionOK(revision)) return
    let item: Intent
    try {
      const saved = loadIntent(id)
      if (retry) {
        if (!saved || saved.key !== retry.key || saved.jobId || saved.revision !== revision) {
          stop('The original request identity changed.')
          return
        }
        item = saved
      } else {
        if (saved || intent.value) return stop('A request already exists in this tab.')
        item = { key: crypto.randomUUID(), environmentId: id, revision }
        // Persist before dispatch so even a reload during the POST is recoverable.
        saveIntent(item)
      }
    } catch {
      stop('No request was sent. This tab could not save its request ID.')
      return
    }
    issue.value = ''
    sending.value = true
    try {
      const jobId = await submitBackup(item, proof, signal)
      signal.throwIfAborted()
      try {
        saveIntent({ ...item, jobId })
      } catch {
        unsaved.set(id, { ...item, jobId })
      }
      return jobId
    } catch (err) {
      signal.throwIfAborted()
      const failure = err instanceof Failure ? err : new Failure()
      if (failure.status === 401 || failure.status === 403) {
        if (failure.status === 403) intent.value = item
        throw failure
      }
      if (failure.status === 409 && failure.code !== 'stale_revision') {
        stop('The request ID conflicts with a different backup.')
        return
      }
      if ([400, 404, 409, 429, 507].includes(failure.status)) {
        discard(id)
        if (failure.status === 429 && failure.delay) {
          delays.value.set(id, Date.now() + failure.delay * 1000)
          issue.value = failure.code === 'backup_limit' ? 'Site backup cooldown.' : 'The service is busy.'
        } else {
          issue.value = failure.message
        }
        if (failure.status === 404 || failure.status === 409) throw failure
        return
      }
      // A proxy, transport or malformed success response cannot establish refusal.
      intent.value = item
      issue.value = failure.message + ' Acceptance is unconfirmed.'
    } finally {
      if (!signal.aborted) sending.value = false
    }
  }

  return { intent, issue, blocked, sending, refreshed, wait, reset, recover, discard, endSession, observe, send }
}
