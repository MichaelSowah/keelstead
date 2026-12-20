// Site-scoped deployment reads. Only the artifact digest and version cross
// this boundary, even when Details is opened from server-wide Activity.
import { Failure, request, validID, validRelease, type Release } from './api.ts'

interface Artifact {
  kind: 'image' | 'static' | 'proxy'
  runtime: string
  digest: string
}
interface ReleaseDetail extends Release, Artifact { environmentId: string }
const steps = ['pulling', 'creating', 'starting', 'probing', 'ready', 'removing'] as const
interface CandidateStatus {
  environmentId: string
  candidate: (Artifact & { id: string; step: typeof steps[number] }) | null
}
interface CIRequest {
  startedAt: string
  visibility: 'public' | 'local'
  expectedRevision: number
  committedRevision: number
  candidateStep: typeof steps[number] | 'failed' | 'discarded' | 'other'
  routeStep: 'none' | 'switching' | 'draining' | 'complete' | 'failed' | 'other'
  digest: string
}
interface CIHistory { environmentId: string; items: CIRequest[] }

function fields(x: object, allowed: string[]) {
  return x !== null && typeof x === 'object' && Object.keys(x).length === allowed.length &&
    allowed.every(key => Object.hasOwn(x, key))
}
const digest = (x: string) => typeof x === 'string' && /^sha256:[a-f0-9]{64}$/.test(x)
const timestamp = (x: string) => typeof x === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(x) &&
  Number.isFinite(Date.parse(x)) && new Date(x).toISOString() === x.replace('Z', '.000Z')
const version = /^(PHP 8\.[45]\.\d+|Go \d+\.\d+(\.\d+)?(rc\d+)?|Node\.js v(24|26)\.\d+\.\d+)$/
const artifactFields = ['kind', 'digest', 'runtime']
const artifact = (x: Artifact) => ['image', 'static', 'proxy'].includes(x.kind) && digest(x.digest) &&
  (x.runtime === '' || (x.kind === 'image' && typeof x.runtime === 'string' && x.runtime.length <= 64 && version.test(x.runtime)))

export function validDetail(x: ReleaseDetail, id: string, revision: number) {
  return fields(x, ['environmentId', 'revision', 'action', 'visibility', 'publishedAt', 'live', 'source', ...artifactFields]) &&
    validID(id) && x.environmentId === id && x.revision === revision && validRelease(x) && timestamp(x.publishedAt) && artifact(x)
}
export function validCandidate(x: CandidateStatus, id: string) {
  if (!fields(x, ['environmentId', 'candidate']) || !validID(id) || x.environmentId !== id) return false
  const c = x.candidate
  return c === null || (fields(c, ['id', 'step', ...artifactFields]) && validID(c.id) && steps.includes(c.step) && artifact(c))
}
export function validCI(x: CIHistory, id: string) {
  return fields(x, ['environmentId', 'items']) && validID(id) && x.environmentId === id &&
    Array.isArray(x.items) && x.items.length <= 25 && x.items.every(r =>
      fields(r, ['startedAt', 'visibility', 'expectedRevision', 'committedRevision', 'candidateStep', 'routeStep', 'digest']) &&
      timestamp(r.startedAt) && digest(r.digest) && ['local', 'public'].includes(r.visibility) &&
      Number.isSafeInteger(r.expectedRevision) && r.expectedRevision >= 0 &&
      Number.isSafeInteger(r.committedRevision) && r.committedRevision >= 0 &&
      [...steps, 'failed', 'discarded', 'other'].includes(r.candidateStep) &&
      ['none', 'switching', 'draining', 'complete', 'failed', 'other'].includes(r.routeStep))
}

async function read<T>(id: string, endpoint: string, signal: AbortSignal, valid: (body: T, id: string) => boolean) {
  if (!validID(id)) throw new Failure(404)
  const body = await request<T>('environments/' + id + '/' + endpoint, signal)
  signal.throwIfAborted()
  if (!valid(body, id)) throw new Failure()
  return body
}
export function readRelease(id: string, revision: number, signal: AbortSignal) {
  if (!Number.isSafeInteger(revision) || revision < 1) throw new Failure(400)
  return read<ReleaseDetail>(id, 'releases/' + revision, signal, body => validDetail(body, id, revision))
}
export const readCandidate = (id: string, signal: AbortSignal) => read(id, 'candidate', signal, validCandidate)
export const readCI = (id: string, signal: AbortSignal) => read(id, 'ci', signal, validCI)
