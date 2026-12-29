export const lines = (text) => [
  ...new Set(
    text
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean)
  )
]
export function ipBits(value) {
  if (/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(value))
    return value.split('.').every((x) => +x <= 255) ? 32 : 0
  if (value.includes(':') && /^[\da-fA-F:.]+$/.test(value)) {
    try {
      return new URL('http://[' + value + ']/').hostname ? 128 : 0
    } catch {}
  }
  return 0
}
export function network(value) {
  const [ip, prefix, ...extra] = value.split('/')
  return !extra.length && ipBits(ip) > 0 && /^(0|[1-9]\d{0,2})$/.test(prefix) && +prefix <= ipBits(ip)
}
export const pathProblem = (paths) =>
  paths.find((p) => !p.startsWith('/') || /[\s%\\?#]|\/\/|(?:^|\/)\.{1,2}(?:\/|$)/.test(p))
export function protectionChanges(before, after) {
  const tighter = [],
    looser = []
  for (const [field, title] of [
    ['basic', 'Basic authentication'],
    ['cloudflare', 'Cloudflare only'],
    ['filter', 'Bot filtering']
  ]) {
    if (before[field] !== after[field])
      (after[field] ? tighter : looser).push(title + (after[field] ? ' on' : ' off'))
  }
  for (const [field, label] of [
    ['paths', 'Password exception'],
    ['exceptions', 'IP exception']
  ]) {
    for (const x of after[field]) if (!before[field].includes(x)) looser.push(label + ' added · ' + x)
    for (const x of before[field]) if (!after[field].includes(x)) tighter.push(label + ' removed · ' + x)
  }
  for (const name of before.names) if (!after.names.includes(name)) tighter.push('Remove ' + name)
  for (const name of after.names) if (!before.names.includes(name)) looser.push('Add ' + name)
  for (const name of after.replace) looser.push('Replace password for ' + name)
  return { tighter, looser }
}
export function ruleIssue(r, rows) {
  if (!r.match) return 'Enter a match.'
  if (r.type === 'IP address' && !ipBits(r.match)) return 'Enter a valid IPv4 or IPv6 address.'
  if (r.type === 'Network' && !network(r.match)) return 'Enter an address and a valid prefix length.'
  if (rows.some((x) => x.id !== r.id && x.type === r.type && x.match.toLowerCase() === r.match.toLowerCase()))
    return 'Edit the existing rule instead.'
  return ''
}
export function denyEveryone(rows) {
  return (
    rows.some(
      (r) => r.type === 'Network' && r.action === 'Deny' && network(r.match) && r.match.endsWith('/0')
    ) && !rows.some((r) => r.type !== 'Bot' && r.action === 'Allow')
  )
}
