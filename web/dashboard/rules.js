export const copy = (data) => JSON.parse(JSON.stringify(data))
export const areas = [
  ['General', 'sliders-horizontal'],
  ['Routing rules', 'route'],
  ['Proxy settings', 'network'],
  ['Headers', 'list-filter'],
  ['Performance', 'gauge'],
  ['Logging', 'scroll-text'],
  ['Advanced', 'code-xml']
]
export const codes = ['301', '302', '307', '308']
export const choices = ['Redirect', 'Rewrite']
export const headerTypes = ['Request', 'Response']
export const date = () => new Date().toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
function headerAllowed(name, type) {
  return (
    (/^X-[a-z0-9-]+$/i.test(name) &&
      !/^X-(Real-IP|Forwarded|Keelstead|Accel|Original|Rewrite|HTTP-Method-Override)/i.test(name)) ||
    (type === 'Response' && /^(Referrer-Policy|Permissions-Policy|Content-Language)$/i.test(name))
  )
}
export function rowError(c, kind, i, r, health) {
  if (Object.values(r).some((x) => /[{}]/.test(x))) return 'Remove the braces from this field.'
  if (i < 0 && c[kind].length >= (kind === 'rules' ? 100 : 50)) return 'This list is full.'
  const others = c[kind].filter((_, j) => j !== i)
  if (kind === 'headers') {
    if (!headerAllowed(r.name, r.type))
      return 'Choose a custom X- header or a supported policy header. Forwarding and platform headers are managed.'
    if (!/^[\w .,:;()=\/-]+$/.test(r.value) || !r.value.trim())
      return 'Enter a plain text value without quotes or line breaks.'
    if (others.some((x) => x.type === r.type && x.name.toLowerCase() === r.name.toLowerCase()))
      return 'This header is already configured.'
  } else {
    const pathOK = (p) =>
      /^\/[a-zA-Z0-9_./-]*$/.test(p) &&
      !p.includes('..') &&
      !p.includes('//') &&
      !p.startsWith('/.well-known')
    if (
      !pathOK(r.path.replace(/\*$/, '')) ||
      r.path === '/*' ||
      r.path === '/' ||
      (r.path.match(/\*$/) && !r.path.endsWith('/*'))
    )
      return 'Use a specific source such as /old or /blog/*. The root and certificate paths are managed.'
    const matches = (rule, p) => (rule.endsWith('*') ? p.startsWith(rule.slice(0, -1)) : rule === p)
    if (health && matches(r.path, health)) return 'This rule covers the health path ' + health + '.'
    if (others.some((x) => matches(x.path, r.path) || matches(r.path, x.path)))
      return 'Choose a path that does not overlap an existing rule.'

    if (!pathOK(r.dest)) return 'Use a local destination path, such as /articles.'
    let target = r.dest,
      seen = new Set()
    while (target) {
      if (matches(r.path, target) || seen.has(target)) return 'This path would create a loop.'
      seen.add(target)
      target = others.find((x) => matches(x.path, target))?.dest
    }
  }
  return ''
}
export function changes(prev, next) {
  const lengths = Array.from({ length: prev.length + 1 }, () => new Uint16Array(next.length + 1))
  for (let i = prev.length - 1; i >= 0; i--)
    for (let j = next.length - 1; j >= 0; j--)
      lengths[i][j] =
        prev[i] === next[j] ? 1 + lengths[i + 1][j + 1] : Math.max(lengths[i + 1][j], lengths[i][j + 1])
  const result = []
  for (let i = 0, j = 0; i < prev.length || j < next.length;) {
    if (i < prev.length && j < next.length && prev[i] === next[j]) {
      i++
      j++
    } else if (j >= next.length || (i < prev.length && lengths[i + 1][j] >= lengths[i][j + 1]))
      result.push('- ' + prev[i++])
    else result.push('+ ' + next[j++])
  }
  return result
}
export function problem(c, health) {
  if (new TextEncoder().encode(JSON.stringify(c)).length > 65536)
    return 'The routing draft must fit in 64 KiB.'
  if (c.limit !== null && (!Number.isInteger(c.limit) || c.limit < 1 || c.limit > 4096))
    return 'Maximum request body must be 1 to 4,096 MB.'
  if (c.access && (!Number.isInteger(c.keep) || c.keep < 1 || c.keep > 365))
    return 'Keep access logs for 1 to 365 days.'
  for (const key of ['rules', 'headers']) {
    if (c[key].length > (key === 'rules' ? 100 : 50)) return 'Too many ' + key + '.'
    for (const [i, r] of c[key].entries()) {
      const e = rowError(c, key, i, r, health)
      if (e) return key + ' · ' + (i + 1) + ' · ' + e
    }
  }
  return ''
}
export function routeMessage(e, health) {
  if (!e) return ''
  return (
    {
      draft_changed: 'Someone changed this draft in another window.',
      rule_health: 'This rule covers the health path ' + health + '.',
      rule_overlap: 'Choose a path that does not overlap an existing rule.',
      rule_loop: 'This path would create a loop.',
      route_failed:
        'Caddy did not accept the change. The previous configuration is online, and your draft is kept.'
    }[e.code] ||
    e.message ||
    String(e)
  )
}
