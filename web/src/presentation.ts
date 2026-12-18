import { siteIcons, stateIcons } from './icons.ts'

export const types = { go: 'Go', php: 'PHP', docker: 'Docker', static: 'Static', proxy: 'Reverse proxy' }
export const typeName = (type: string) => Object.hasOwn(types, type) ? types[type as keyof typeof types] : 'Unknown'
export const typeIcon = (type: string) => Object.hasOwn(siteIcons, type) ? siteIcons[type as keyof typeof siteIcons] : stateIcons.unknown

export function statusKind(state: string): keyof typeof stateIcons {
  switch (state) {
    case 'public-active': case 'local-active': case 'succeeded': case 'private-ready': return 'active'
    case 'running': return 'running'
    case 'queued': case 'waiting': case 'registered': case 'private-starting':
    case 'private-pulling': case 'private-probing': case 'private-creating': case 'private-removing': return 'waiting'
    case 'stopped': return 'stopped'
    case 'failed': return 'failed'
    case 'review': case 'switched': case 'incompatible': return 'attention'
    case 'cancelled': return 'cancelled'
    default: return 'unknown'
  }
}
export const pending = (state: string) => ['queued', 'waiting', 'running'].includes(state)
export const human = (s: string) => s ? s[0].toUpperCase() + s.slice(1).replace(/[-_]/g, ' ') : 'Unknown'
export function utc(value: string) {
  const t = Date.parse(value)
  return Number.isFinite(t) ? new Date(t).toISOString().slice(0, 19).replace('T', ' ') + ' UTC' : 'Unknown'
}
export function age(value: string | null, now: number) {
  if (value === null) return 'No retained site backup'
  const minutes = Math.floor((now - Date.parse(value)) / 60000)
  if (!Number.isFinite(minutes) || minutes < 0) return 'Unknown'
  if (!minutes) return 'Just now'
  const [number, unit] = minutes < 60 ? [minutes, 'minute'] : minutes < 1440 ? [Math.floor(minutes / 60), 'hour'] : [Math.floor(minutes / 1440), 'day']
  return number + ' ' + unit + (number === 1 ? '' : 's') + ' ago'
}
export const waitReasons: Record<string, string> = {
  none: 'None', paused: 'The queue is paused.', dispatch_blocked: 'Dispatch is blocked. Check keelstead agent status.',
  older_job: 'An earlier job must finish.', writer: 'Another change is in progress.',
  backup_slot: 'Another backup is running.', site_reserved: 'This site is reserved by a backup.',
  review_hold: 'Operator review required. Check keelstead agent status.'
}
