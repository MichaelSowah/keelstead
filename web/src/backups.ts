import { request, validID, type Job } from './api.ts'

// One outstanding intent per environment in this tab. Never persist a domain,
// password, session proof, job result or API response.
export interface Intent {
  key: string
  environmentId: string
  revision: number
  jobId?: string
}
const prefix = 'keelstead.backup.'
export const revisionOK = (n: number) => Number.isSafeInteger(n) && n >= 0

export function parseIntent(raw: string, id: string): Intent {
  const value = JSON.parse(raw)
  if (!value || !validID(id) || value.environmentId !== id ||
      typeof value.key !== 'string' || !validID(value.key) || !revisionOK(value.revision) ||
      ('jobId' in value && (typeof value.jobId !== 'string' || !validID(value.jobId))) ||
      Object.keys(value).some(k => !['key','environmentId','revision','jobId'].includes(k))) {
    throw new Error('Invalid backup record')
  }
  return value
}

export function loadIntent(id: string) {
  const raw = sessionStorage.getItem(prefix + id)
  return raw === null ? undefined : parseIntent(raw, id)
}

export function saveIntent(intent: Intent) {
  const name = prefix + intent.environmentId
  const raw = JSON.stringify(intent)
  parseIntent(raw, intent.environmentId)
  sessionStorage.setItem(name, raw)
  if (sessionStorage.getItem(name) !== raw) throw new Error('Backup record unavailable')
}

export function forgetIntent(id: string) {
  sessionStorage.removeItem(prefix + id)
}

export function clearIntents() {
  try {
    for (let i = sessionStorage.length - 1; i >= 0; i--) {
      const name = sessionStorage.key(i)
      if (name?.startsWith(prefix)) sessionStorage.removeItem(name)
    }
  } catch {
    // Logout must still run when storage is blocked.
  }
}

export function matches(intent: Intent, job: Job) {
  return job.id === intent.jobId && job.environmentId === intent.environmentId && job.revision === intent.revision
}

export function finished(job: Job) {
  return ['succeeded', 'failed', 'cancelled', 'review', 'switched'].includes(job.state)
}

export async function submitBackup(intent: Intent, proof: string, signal: AbortSignal) {
  if (!proof || intent.jobId || !validID(intent.key) || !validID(intent.environmentId) || !revisionOK(intent.revision)) {
    throw new Error('Invalid backup request')
  }
  const path = 'environments/' + intent.environmentId + '/backups'
  const data = await request<{ jobId: string }>(path, signal, { proof, backup: intent })
  if (typeof data.jobId !== 'string' || !validID(data.jobId)) throw new Error('Missing job ID')
  return data.jobId
}
