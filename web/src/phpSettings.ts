// The settings of PHP that a version starts with. All sizes are in MiB.
export interface PhpDirective { name: string; value: boolean | number | string }
export interface PhpSettings {
  threads: number; scriptMemory: number; executionTime: number; inputTime: number; inputVars: number
  uploadLimit: number; postLimit: number; opcache: boolean; directives: PhpDirective[]
}
export interface PhpField { name?: string; kind: 'number' | 'switch' | 'choice' | 'text' | 'list'; unit?: string; min?: number; max?: number; options?: string[] }
export interface PhpRow extends PhpField { active: unknown; editable: boolean; reason?: string }
export interface PhpModel {
  rows?: Record<keyof PhpSettings, PhpRow>; allowed?: PhpField[]
  serverMemory: number; opcacheMemory: number; tmpMemory: number; siteMemory: number
  routePath: string; routeLimitBytes: number | null; reason?: 'image' | 'upgrade_required' | 'deployment_required'; upgradeCommand?: string
}
const numbers = ['threads', 'scriptMemory', 'executionTime', 'inputTime', 'inputVars', 'uploadLimit', 'postLimit'] as const
export const phpFields = [...numbers, 'opcache', 'directives'] as const
const count = (n: unknown): n is number => Number.isSafeInteger(n) && (n as number) >= 0
const name = (s: unknown) => typeof s === 'string' && /^[a-z0-9_.]{1,64}$/.test(s)
const directives = (x: unknown) => Array.isArray(x) && x.length <= 64 && x.every((d) => !!d && name(d.name) &&
  (['boolean', 'string'].includes(typeof d.value) || Number.isSafeInteger(d.value)))

export const validPhpSettings = (v: unknown): v is PhpSettings => !!v && typeof v === 'object' &&
  numbers.every((k) => count((v as PhpSettings)[k])) && typeof (v as PhpSettings).opcache === 'boolean' && directives((v as PhpSettings).directives)
const field = (f: PhpField) => !!f && ['number', 'switch', 'choice', 'text', 'list'].includes(f.kind) &&
  [f.min, f.max].every((n) => n === undefined || Number.isSafeInteger(n)) && (f.options === undefined ? f.kind !== 'choice' : Array.isArray(f.options) && f.options.every((o) => typeof o === 'string'))
export const validPhp = (m: PhpModel) => !!m && [m.serverMemory, m.opcacheMemory, m.tmpMemory, m.siteMemory].every(count) &&
  typeof m.routePath === 'string' && (m.routeLimitBytes === null || count(m.routeLimitBytes)) &&
  (m.reason === undefined || ['image', 'upgrade_required', 'deployment_required'].includes(m.reason)) &&
  (m.rows === undefined ? !!m.reason : phpFields.every((k) => field(m.rows![k]) && typeof m.rows![k].editable === 'boolean') &&
    validPhpSettings(Object.fromEntries(phpFields.map((k) => [k, m.rows![k].active]))) &&
    Array.isArray(m.allowed) && m.allowed.every((f) => field(f) && name(f.name)))
// What a review compares: the version that is online with the one that comes.
export interface PhpReview { current: PhpSettings; next: PhpSettings; memoryMiB: number; limitMiB: number }
export const validPhpReview = (x: unknown): x is PhpReview => !!x && validPhpSettings((x as PhpReview).current) && validPhpSettings((x as PhpReview).next) &&
  count((x as PhpReview).memoryMiB) && count((x as PhpReview).limitMiB)
