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
