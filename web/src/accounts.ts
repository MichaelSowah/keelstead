// Accounts, own sessions and the team, as the API describes them.
import { codeWarning, Failure, validID } from './api.ts'
// @ts-ignore The dashboard's own words, in plain JavaScript.
import { codeMessage, waitMessage } from '../dashboard/access.js'
// @ts-ignore
import { lastAdmin } from '../dashboard/team.js'

export const roleNames = { administrator: 'Administrator', manager: 'Site manager', user: 'User', viewer: 'Viewer' } as const
export type Role = keyof typeof roleNames
export const roleOf = (label: string) => (Object.keys(roleNames) as Role[]).find((role) => roleNames[role] === label)

// Who did something. Someone who was removed keeps the name there.
export interface PersonRef { id: string; name: string; removed?: boolean }
export const validPerson = (p: unknown): p is PersonRef => !!p && typeof p === 'object' && validID((p as PersonRef).id) && text((p as PersonRef).name, 254)
// Someone from before a restored backup has no name.
export const personName = (p: PersonRef) => p.name || 'Operator'
export const personLabel = (p: PersonRef) => personName(p) + (p.removed ? ' (removed)' : '')

const text = (x: unknown, most: number) => typeof x === 'string' && x.length <= most
const list = (x: unknown, each: (item: any) => boolean) => Array.isArray(x) && x.length <= 10000 && x.every(each)
const name = (x: unknown) => text(x, 254)

// The person of a session. Access is another number after every change of the role,
// the sites or the password.
export interface Account { id: string; access: number; name: string; email: string; timezone: string; role: Role; allSites: boolean; rights: string[] }
export const validAccount = (a: Account) => !!a && validID(a.id) && Number.isSafeInteger(a.access) && text(a.name, 160) && text(a.email, 254) &&
  text(a.timezone, 64) && Object.hasOwn(roleNames, a.role) && typeof a.allSites === 'boolean' && list(a.rights, name)

export interface OwnSession { id: string; browser: string; address: string; lastUsedAt: string; current: boolean }
export interface OwnAccount { notify: boolean; emailReady: boolean; sites: string[]; sessions: OwnSession[] }
export const validOwnAccount = (a: OwnAccount) => !!a && typeof a.notify === 'boolean' && typeof a.emailReady === 'boolean' && list(a.sites, validID) &&
  list(a.sessions, (s) => !!s && typeof s.id === 'string' && text(s.browser, 254) && text(s.address, 254) && !Number.isNaN(Date.parse(s.lastUsedAt)) && typeof s.current === 'boolean')

export interface Member { id: string; name: string; email: string; timezone: string; role: Role; allSites: boolean; sites: string[]; enabled: boolean; twoFactor: boolean }
export const validTeam = (t: { items: Member[] }) => !!t && list(t.items, (m) => !!m && validID(m.id) && text(m.name, 160) && text(m.email, 254) && text(m.timezone, 64) &&
  Object.hasOwn(roleNames, m.role) && typeof m.allSites === 'boolean' && list(m.sites, validID) && typeof m.enabled === 'boolean' && typeof m.twoFactor === 'boolean')

// What stays after somebody is removed, for each site and each copy of one.
export interface KeptAccess { environmentId: string; siteId: string; ciKeys: string[]; sftpAccounts: string[]; databaseUsers: string[] }
export const validKeptAccess = (k: { items: KeptAccess[] }) => !!k && list(k.items, (x) => !!x && validID(x.environmentId) && name(x.siteId) &&
  list(x.ciKeys, name) && list(x.sftpAccounts, name) && list(x.databaseUsers, name))

const refusedFields: Record<string, string> = {
  name: 'Enter a name of up to 80 characters.',
  email: 'Enter an email address such as name@example.com.',
  timezone: 'Choose a time zone from the list.',
  role: 'Choose a role.',
  sites: 'Choose at least one site. One of them may be gone.',
  newPassword: 'The new password needs at least 15 characters.',
  password: 'The password needs at least 15 characters.'
}
const refusals: Record<string, string> = {
  email_taken: 'This name is already in use.',
  last_administrator: lastAdmin,
  account_incomplete: 'Enter your own name and email first. Sign out and sign in again.',
  two_factor_off: 'Two-factor login is already off.',
  not_found: 'This account no longer exists. Reload this page.',
  reauth_denied: 'The password or code is not correct.',
  reauth_required: 'The password or code is not correct.',
  forbidden: 'Your role cannot do this.'
}
// The answer never arrived, so the change may have been made.
export const unanswered = (e: unknown) => e instanceof Failure && (!e.status || e.status >= 500)
export function accountProblem(e: unknown): string {
  if (!(e instanceof Failure)) return (e as Error)?.message || ''
  if (unanswered(e)) return 'The answer was lost. Check whether the change is there before you try again.'
  if (e.code === 'code_used') return codeMessage(e.code, e.delay)
  if (e.code === 'code_throttled') return codeWarning + (e.delay ? ' ' + waitMessage(e.delay) : '')
  if (e.code === 'invalid') return refusedFields[e.field] || 'Check your entries.'
  if (e.status === 429 && e.delay) return waitMessage(e.delay)
  return refusals[e.code] || e.message
}
