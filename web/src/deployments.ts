// Site-scoped deployment reads. Only the artifact digest and version cross
// this boundary, even when Details is opened from server-wide Activity.
import { Failure, request, validID, validRelease, validServing, type Release, type Serving } from './api.ts'
import { validPhpSettings, type PhpSettings } from './phpSettings.ts'
import { validFolder, validServed, type ServedFiles } from './folders.ts'

interface Artifact {
  kind: 'image' | 'static' | 'proxy'
  runtime: string
  digest: string
  folder: string
  files: ServedFiles | null
  // Missing when the site type has none, or when nobody wrote it down.
  port?: number
  healthPath?: string
  ranWith?: Pick<Serving, 'memory' | 'grace'>
  phpSettings?: PhpSettings
  // Only a version of a Docker site has them.
  keptFolders?: string[]
  startCommand?: string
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
  // CI left out the saved commands that can change data.
  code?: 'ci_skipped_commands'
}
interface CIHistory { environmentId: string; items: CIRequest[] }

function fields(x: object, allowed: string[], optional: string[] = []) {
  return x !== null && typeof x === 'object' && allowed.every(key => Object.hasOwn(x, key)) &&
    Object.keys(x).every(key => allowed.includes(key) || optional.includes(key))
}
const digest = (x: string) => typeof x === 'string' && /^sha256:[a-f0-9]{64}$/.test(x)
const timestamp = (x: string) => typeof x === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(x) &&
  Number.isFinite(Date.parse(x)) && new Date(x).toISOString() === x.replace('Z', '.000Z')
const version = /^(PHP 8\.\d+\.\d+|Go \d+\.\d+(\.\d+)?(rc\d+)?|Node\.js v\d+\.\d+\.\d+|Python 3\.\d+\.\d+)$/
const artifactFields = ['kind', 'digest', 'runtime', 'folder', 'files']
const servingFields = ['port', 'healthPath', 'ranWith', 'phpSettings', 'keptFolders', 'startCommand']
const artifact = (x: Artifact) => validServing({ port: x.port ?? 0, healthPath: x.healthPath ?? '' }) &&
  (x.ranWith === undefined || fields(x.ranWith, [], ['memory', 'grace']) && validServing(x.ranWith)) &&
  (x.phpSettings === undefined || validPhpSettings(x.phpSettings)) &&
  (x.keptFolders === undefined || Array.isArray(x.keptFolders) && x.keptFolders.every(s => typeof s === 'string')) && ['undefined', 'string'].includes(typeof x.startCommand) &&
  ['image', 'static', 'proxy'].includes(x.kind) && digest(x.digest) && validFolder(x.folder) && validServed(x.files) &&
  (x.runtime === '' || (x.kind === 'image' && typeof x.runtime === 'string' && x.runtime.length <= 64 && version.test(x.runtime)))

export function validDetail(x: ReleaseDetail, id: string, revision: number) {
  return fields(x, ['environmentId', 'revision', 'action', 'visibility', 'publishedAt', 'live', 'source', 'label', ...artifactFields], servingFields) &&
    validID(id) && x.environmentId === id && x.revision === revision && validRelease(x) && timestamp(x.publishedAt) && artifact(x)
}
export function validCandidate(x: CandidateStatus, id: string) {
  if (!fields(x, ['environmentId', 'candidate']) || !validID(id) || x.environmentId !== id) return false
  const c = x.candidate
  return c === null || (fields(c, ['id', 'step', ...artifactFields], servingFields) && validID(c.id) && steps.includes(c.step) && artifact(c))
}
export function validCI(x: CIHistory, id: string) {
  return fields(x, ['environmentId', 'items']) && validID(id) && x.environmentId === id &&
    Array.isArray(x.items) && x.items.length <= 25 && x.items.every(r =>
      fields(r, ['startedAt', 'visibility', 'expectedRevision', 'committedRevision', 'candidateStep', 'routeStep', 'digest'], ['code']) &&
      (r.code === undefined || r.code === 'ci_skipped_commands') &&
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

interface Sources {
  active?: { url: string; address: string }
  environmentId: string
  repository: string
  origins: { url: string; address: string }[]
  truncated: boolean
}
// Display only. The agent validates and pins the destination. Never request
// the returned URLs or use this list as an authorization for a deployment.
export function validSources(x: Sources, id: string): boolean {
  if (!fields(x, ['environmentId', 'repository', 'origins', 'truncated', ...(x?.active ? ['active'] : [])]) ||
    (x.active && (x.repository !== '' || !validSources({environmentId:id, repository:'', origins:[x.active], truncated:false}, id))) ||
    !validID(id) || x.environmentId !== id || typeof x.repository !== 'string' ||
    !Array.isArray(x.origins) || x.origins.length > 25 || typeof x.truncated !== 'boolean' ||
    (x.truncated && x.origins.length !== 25)) return false
  if (x.repository) return !x.origins.length && x.repository.length <= 258 &&
    /^(?:[a-z0-9.-]+|\[[a-f0-9:]+\])(?::[0-9]{1,5})?\/[a-z0-9._/-]+$/.test(x.repository)
  return x.origins.every((o, i) => fields(o, ['url', 'address']) &&
    typeof o.url === 'string' && typeof o.address === 'string' && o.url.length <= 261 &&
    (!i || x.origins[i - 1].url < o.url) &&
    ((/^http:\/\/127\.0\.0\.1:1\d{4}$/.test(o.url) && o.url === 'http://' + o.address) ||
     (/^https:\/\/[a-z0-9.-]+$/.test(o.url) && /^(?:\d{1,3}\.){3}\d{1,3}:443$/.test(o.address))))
}
export const readSources = (id: string, signal: AbortSignal) => read(id, 'sources', signal, validSources)
