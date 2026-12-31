// CI of a site: its keys, the values and the workflow for GitHub, and what CI
// sent last. The server decides. What it says is checked here once, and every
// text of it stays text.
import { validID } from './api.ts'
import { asText } from './files.ts'

export interface CiKey {
  id: string; name: string; fingerprint: string; state: 'waiting' | 'active' | 'stopped' | 'old'
  reason?: string; endsAt?: string; lastUse?: string; install?: string; remove?: string
}
export interface CiValue { name: string; kind: 'variable' | 'secret'; value: string }
export interface CiForm { values: CiValue[]; workflow: string; workflowPath: string }
export interface CiPush {
  jobId?: string; environmentId: string; domain: string; keyName?: string; commit?: string; image?: string; state: 'running' | 'done' | 'failed'
  reason?: string; message?: string; code?: string; command?: string; noBackup?: string; sentAt: string
}
export interface CiAccess extends CiForm {
  kind: 'image' | 'files'; host: string; port: number; keys: CiKey[]; workflowReason?: string; environment?: string; repository?: CiForm
  branch: string; pack?: string[]; outputFolder?: string; mainPackage?: string; files?: { path: string; text: string }[]; runCommands: boolean; noBackup?: string; last?: CiPush; lastUse?: string
  reason?: string; upgradeCommand?: string; ssh?: string
}
export interface CiKeyList { items: (CiKey & { environmentId: string; domain: string })[]; upgradeCommand?: string; ssh?: string }

// The direct requests. They take a right away, or prepare something that works
// only after root's command, so they need no password and no review.
const direct = ['add', 'discard', 'stop', 'address', 'commands-off']
export const ciPath = (action: string, id: string) => direct.includes(action) && validID(id) ? 'environments/' + id + '/ci/' + action : ''

const text = (s: unknown, max = 1024): s is string => typeof s === 'string' && s.length <= max && asText(s, max) === s
const maybe = (s: unknown, max?: number) => s === undefined || text(s, max)
// The form of every code of the server. One that is not known here has no
// sentence, but it must not close the page, because then no key can be stopped.
const code = (s: unknown) => s === undefined || typeof s === 'string' && /^[a-z0-9_]{0,48}$/.test(s)
const time = (s: unknown) => s === undefined || s === '' || typeof s === 'string' && !Number.isNaN(Date.parse(s))
const list = (x: unknown, max: number, valid: (v: any) => boolean) => Array.isArray(x) && x.length <= max && x.every((v) => !!v && valid(v))
const domain = '[a-z0-9.-]{1,253}'
const fingerprint = /^SHA256:[A-Za-z0-9+/]{43}$/
// Root runs these, so nothing else may stand in them.
const install = new RegExp("^keelstead ci install " + domain + " --key='ssh-ed25519 [A-Za-z0-9+/]{60,80}={0,2}'$")
const remove = new RegExp("^keelstead ci remove " + domain + " --key='SHA256:[A-Za-z0-9+/]{43}'$")
const upgrade = /^keelstead inventory upgrade --to=\d{1,3}$/
const command = (s: unknown, form: RegExp) => s === undefined || typeof s === 'string' && form.test(s)

const validKey = (k: CiKey) => typeof k.id === 'string' && /^[0-9a-f]{64}$/.test(k.id) && text(k.name, 256) && fingerprint.test(k.fingerprint) &&
  ['waiting', 'active', 'stopped', 'old'].includes(k.state) && code(k.reason) && time(k.endsAt) && time(k.lastUse) &&
  command(k.install, install) && command(k.remove, remove)
const validValue = (v: CiValue) => /^[A-Z0-9_]{1,512}$/.test(v.name) && ['variable', 'secret'].includes(v.kind) && text(v.value, 4096)
// A file is copied as it is, so it can hold nothing that a person would not see.
const file = (s: unknown) => typeof s === 'string' && s.length <= 1 << 20 && s.split('\n').every((line) => text(line.replaceAll('\t', ' '), 1 << 20))
const workflowPath = (s: unknown) => s === '' || typeof s === 'string' && /^\.github\/workflows\/[A-Za-z0-9._-]{1,255}$/.test(s)
// A path that can stand in the workflow, by the rule of the server. A slash at
// its end means what is in the folder. Files with secrets are never sent.
const packPart = /^[A-Za-z0-9._@#[\]()+~=][A-Za-z0-9._@#[\]()+~=, :-]*$/
export const packPath = (name: unknown) => typeof name === 'string' && name.replace(/\/$/, '').split('/').every((part) =>
  packPart.test(part) && !part.endsWith(' ') && !['.', '..', '.git', '.env', '.npmrc'].includes(part))
const validForm = (f: CiForm) => list(f.values, 10, validValue) && file(f.workflow) && workflowPath(f.workflowPath)
export const validPush = (p: unknown): p is CiPush => {
  const x = p as CiPush
  return !!x && typeof x === 'object' && (x.jobId === undefined || validID(x.jobId)) && validID(x.environmentId) && text(x.domain, 253) && maybe(x.keyName, 256) &&
    ['running', 'done', 'failed'].includes(x.state) && code(x.reason) && code(x.code) &&
    [x.commit, x.image, x.message, x.noBackup, x.command].every((s) => s === undefined || typeof s === 'string') && time(x.sentAt)
}
export const validCiAccess = (x: CiAccess) => !!x && ['image', 'files'].includes(x.kind) && text(x.host, 253) &&
  Number.isSafeInteger(x.port) && x.port >= 0 && x.port <= 65535 && list(x.keys, 1000, validKey) &&
  validForm(x) && code(x.workflowReason) && maybe(x.environment, 253) &&
  (x.repository === undefined || !!x.repository && validForm(x.repository)) && typeof x.branch === 'string' &&
  (x.pack === undefined || list(x.pack, 200, (name) => text(name))) &&
  maybe(x.outputFolder, 255) && maybe(x.mainPackage, 255) &&
  (x.files === undefined || list(x.files, 20, (f) => text(f.path, 255) && file(f.text))) && typeof x.runCommands === 'boolean' &&
  maybe(x.noBackup) && (x.last === undefined || validPush(x.last)) && time(x.lastUse) && code(x.reason) && code(x.ssh) && command(x.upgradeCommand, upgrade)
export const validCiKeys = (x: CiKeyList) => !!x && command(x.upgradeCommand, upgrade) && code(x.ssh) &&
  list(x.items, 10000, (k) => validKey(k) && validID(k.environmentId) && text(k.domain, 253))
