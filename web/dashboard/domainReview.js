export { domainMessages as domainErrors } from '../src/siteMessages.ts'
export function domainNames(value, www) {
  const names = value
    .trim()
    .toLowerCase()
    .split(/[\s,]+/)
    .filter(Boolean)
  return [...new Set(names.flatMap((n) => (www && !n.startsWith('www.') ? [n, 'www.' + n] : [n])))]
}
const day = (time) => new Date(time).toLocaleDateString('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'long' })
// Nothing renews an imported certificate, so its end is the reason.
const ended = (row) => row.status === 'invalid' && row.source === 'imported' && Date.parse(row.expiresAt) < Date.now()
// What Needs attention says about the certificate of a name.
export const certificateIssue = (row) =>
  row.status === 'renew_by_hand' || ended(row)
    ? (ended(row) ? 'Certificate expired' : 'Replace certificate') + ' · ' + row.name + ' · ' + row.expiresAt
    : ''
// The end of the site's first own certificate, as the list of sites gives it.
// Nothing else about the list depends on it, so a wrong value counts as none.
export const certificateEnd = (value) =>
  typeof value === 'string' && /^\d{4}-\d\d-\d\dT/.test(value) && Number.isFinite(Date.parse(value)) ? new Date(value).toISOString() : ''
// The opened page knows the names. The list knows only the first end, but also
// for a site that nobody opened, and it counts if it was read later and differs.
export function certificateIssues(a, now = Date.now()) {
  const page = a.ops?.domains
  const end = a.certificateExpiresAt || ''
  const known = page && !page.loading
  const own = known ? page.rows.filter((r) => r.source === 'imported') : []
  const changed = a.listedAt > page?.readAt && (own.map((r) => r.expiresAt).sort()[0] || '') !== end.slice(0, 10)
  if (known && !changed) {
    const seen = new Set()
    return page.rows
      .filter((r) => certificateIssue(r) && !(r.fingerprint && seen.has(r.fingerprint)) && seen.add(r.fingerprint))
      .map(certificateIssue)
  }
  const left = Date.parse(end) - now
  if (!(left <= 30 * 86400000)) return []
  return [(left < 0 ? 'Certificate expired' : 'Replace certificate') + ' · ' + end.slice(0, 10)]
}
export function certificateStatus(row) {
  if (row.status === 'renew_by_hand') return 'Replace before ' + day(row.expiresAt)
  if (ended(row)) return 'Expired ' + day(row.expiresAt)
  return (
    {
      issued: 'Issued',
      expiring: 'Expiring soon',
      invalid: 'Invalid',
      none: 'Not issued',
      unknown: 'Unknown',
      waiting: 'Waiting for certificate'
    }[row.status] || 'Unknown'
  )
}
export const validName = (name) =>
  name.length <= 253 &&
  /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(name) &&
  !name.endsWith('.localhost')
