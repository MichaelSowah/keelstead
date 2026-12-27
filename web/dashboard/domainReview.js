export function domainNames(value, www) {
  const names = value
    .trim()
    .toLowerCase()
    .split(/[\s,]+/)
    .filter(Boolean)
  return [...new Set(names.flatMap((n) => (www && !n.startsWith('www.') ? [n, 'www.' + n] : [n])))]
}
export const domainErrors = {
  domain_taken: 'Another site already uses this domain.',
  dns_missing: 'No DNS record. Add a record before continuing.',
  certificate_waiting: 'Wait for its certificate.',
  key_mismatch: 'This key does not belong to this certificate.',
  expired: 'The certificate is not valid today.',
  chain_broken: 'The chain is incomplete or in the wrong order.',
  key_protected: 'Remove the password from the key first.',
  covers_other_site: 'It also covers names of another site on this server.'
}
export function certificateStatus(row) {
  if (row.status === 'renew_by_hand')
    return (
      'Replace before ' +
      new Date(row.expiresAt).toLocaleDateString('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'long' })
    )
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
