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
// An exception for every address switches the restrictions off for it.
export const everyone = (list) => list.some((x) => network(x) && x.endsWith('/0'))
export const pathProblem = (paths) =>
  paths.find(
    (p) =>
      p === '/' ||
      /[*{}"'\x60\p{C}]/u.test(p) ||
      !p.startsWith('/') ||
      /[\s%\\?#]|\/\/|(?:^|\/)\.{1,2}(?:\/|$)/.test(p)
  )
// A saved name that was removed and added again gets a new password too.
export const replacedNames = (people, saved) =>
  people.filter((p) => p.replace || (!p.saved && saved.includes(p.name))).map((p) => p.name)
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
  for (const name of after.names) if (name && !before.names.includes(name)) looser.push('Add ' + name)
  for (const name of after.replace) looser.push('Replace password for ' + name)
  return { tighter, looser }
}
// The number behind an address, so that two spellings of one network match.
function number(address) {
  const v6 = ipBits(address) === 128
  let parts = address.split('.')
  if (v6) {
    const [head, tail] = new URL('http://[' + address + ']/').hostname.slice(1, -1).split('::')
    const left = head ? head.split(':') : [],
      right = tail ? tail.split(':') : []
    parts = [...left, ...Array(8 - left.length - right.length).fill('0'), ...right].map((x) => '0x' + x)
  }
  return parts.reduce((n, x) => (n << (v6 ? 16n : 8n)) + BigInt(x), 0n)
}
function canonical(rule) {
  const [address, prefix] = rule.match.split('/')
  const bits = rule.type === 'Bot' ? 0 : ipBits(address)
  if (!bits || (prefix !== undefined && !network(rule.match))) return rule.match.toLowerCase()
  const host = BigInt(bits - (prefix ?? bits))
  return bits + ':' + (number(address) >> host) + '/' + (prefix ?? bits)
}
export function ruleIssue(r, rows) {
  if (!r.match) return 'Enter a match.'
  if (r.type === 'IP address' && !ipBits(r.match)) return 'Enter a valid IPv4 or IPv6 address.'
  if (r.type === 'Network' && !network(r.match)) return 'Enter an address and a valid prefix length.'
  if (rows.some((x) => x.id !== r.id && x.type === r.type && canonical(x) === canonical(r)))
    return 'Edit the existing rule instead.'
  return ''
}
export function denyEveryone(rows) {
  const blocked = [32, 128].filter((bits) => {
    const rules = rows.filter((r) => r.type !== 'Bot' && ipBits(r.match.split('/')[0]) === bits)
    return (
      rules.some(
        (r) => r.action === 'Deny' && r.type === 'Network' && network(r.match) && r.match.endsWith('/0')
      ) && !rules.some((r) => r.action === 'Allow')
    )
  })
  if (blocked.length === 2) return 'Nobody could open the site.'
  return blocked.length
    ? 'Nobody using ' + (blocked[0] === 32 ? 'IPv4' : 'IPv6') + ' could open the site.'
    : ''
}
