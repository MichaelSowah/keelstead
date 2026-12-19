import { destination, targetLabel } from './serving.js'
export const copy = (data) => JSON.parse(JSON.stringify(data))
export const origins = {
  'Catalog service': '127.0.0.1:8040',
  'Media service': '127.0.0.1:8060',
  'Search service': '127.0.0.1:8070'
}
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
export const choices = ['Redirect', 'Rewrite', 'Reverse proxy']
export const headerTypes = ['Request', 'Response']
export const date = () => new Date().toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
export function initialise(a) {
  const config = {
    primary: a.name,
    https: true,
    ...Object.fromEntries(
      a.domains.map(({ Domain: d }) => ['alias:' + d, d.startsWith('www1.') ? 'Serve site' : 'Redirect'])
    ),
    redirect: '301',
    index: 'index.html',
    rules: [
      { type: 'Redirect', path: '/home', dest: '/', code: '308' },
      { type: 'Rewrite', path: '/help', dest: '/support' },
      { type: 'Reverse proxy', path: '/catalog/*', dest: 'Catalog service' }
    ],
    version: 'Automatic',
    connect: 3,
    read: 0,
    write: 0,
    wait: 0,
    stream: 'Automatic',
    buffer: 'Automatic',
    preserve: a.type !== 4,
    ip: true,
    forward: false,
    headers: [
      { type: 'Response', name: 'X-Content-Type-Options', value: 'nosniff' },
      { type: 'Request', name: 'X-Region', value: 'eu-central' }
    ],
    compression: 'Zstandard + gzip',
    limit: 64,
    cache: 'Application default',
    access: true,
    format: 'JSON',
    keep: 14,
    errors: true,
    errorKeep: 14,
    extra: '# Custom response policy\nheader Referrer-Policy "strict-origin-when-cross-origin"'
  }
  const previous = copy(config)
  previous.limit = 32
  previous.rules.pop()
  return {
    draft: config,
    history: [
      {
        id: 2,
        when: 'Today · 09:12 UTC',
        label: 'Added catalog route and raised upload limit',
        data: copy(config)
      },
      { id: 1, when: 'Yesterday · 16:30 UTC', label: 'Initial configuration', data: previous }
    ]
  }
}
export function problem(c) {
  const fields = [
    ['connect', 1, 3600, 'Connection timeout'],
    ['read', 0, 86400, 'Read timeout'],
    ['write', 0, 86400, 'Write timeout'],
    ['wait', 0, 86400, 'Response header timeout'],
    ['limit', 1, 4096, 'Request body limit'],
    ...(c.access ? [['keep', 1, 365, 'Access log retention']] : []),
    ...(c.errors ? [['errorKeep', 1, 365, 'Error log retention']] : [])
  ]
  for (const [k, min, max, label] of fields)
    if (!Number.isInteger(c[k]) || c[k] < min || c[k] > max)
      return label + ' must be a whole number from ' + min + ' to ' + max + '.'
  if (!/^[\w-][\w.-]*$/.test(c.index)) return 'Enter an index filename without a directory.'
  const seen = new Set(c.headers.map((h) => h.type.toLowerCase() + h.name.toLowerCase()))
  for (const [i, raw] of c.extra.split('\n').entries()) {
    const l = raw.trim(),
      prefix = 'Line ' + (i + 1) + ' · '
    if (!l || l.startsWith('#')) continue
    const m = l.match(/^(header|request_header)\s+([A-Za-z0-9-]+)\s+("[\w .,:;()=\/-]+"|[\w.,:;=\/-]+)$/)
    if (!m)
      return prefix + 'Use header or request_header with one name and one plain value. Quote values with spaces.'
    const type = m[1] === 'header' ? 'Response' : 'Request',
      key = type.toLowerCase() + m[2].toLowerCase()
    if (!headerAllowed(m[2], type)) return prefix + 'This header is reserved or unsupported.'
    if (seen.has(key)) return prefix + 'That header is already set. Remove the duplicate.'
    seen.add(key)
  }
  return ''
}
function headerAllowed(name, type) {
  return (
    (/^X-[a-z0-9-]+$/i.test(name) &&
      !/^X-(Real-IP|Forwarded|Keelstead|Accel|Original|Rewrite|HTTP-Method-Override)/i.test(name)) ||
    (type === 'Response' && /^(Referrer-Policy|Permissions-Policy|Content-Language)$/i.test(name))
  )
}
export function rowError(c, kind, i, r) {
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
      /^\/[a-zA-Z0-9_./-]*$/.test(p) && !p.includes('..') && !p.includes('//') && !p.startsWith('/.well-known')
    if (
      !pathOK(r.path.replace(/\*$/, '')) ||
      r.path === '/*' ||
      r.path === '/' ||
      (r.path.match(/\*$/) && !r.path.endsWith('/*'))
    )
      return 'Use a specific source such as /old or /blog/*. The root and certificate paths are managed.'
    const matches = (rule, p) => (rule.endsWith('*') ? p.startsWith(rule.slice(0, -1)) : rule === p)
    if (others.some((x) => matches(x.path, r.path) || matches(r.path, x.path)))
      return 'Choose a path that does not overlap an existing rule.'
    if (r.type === 'Reverse proxy') return origins[r.dest] ? '' : 'Select an approved service.'
    if (!pathOK(r.dest)) return 'Use a local destination path, such as /articles.'
    let target = r.dest,
      seen = new Set()
    while (target) {
      if (matches(r.path, target) || seen.has(target)) return 'This path would create a loop.'
      seen.add(target)
      target = others.find((x) => matches(x.path, target) && x.type !== 'Reverse proxy')?.dest
    }
  }
  return ''
}
export function render(a, c) {
  const aliases = a.domains.map((x) => x.Domain).filter((x) => x !== c.primary),
    names = [c.primary, ...aliases]
  const redirects = aliases.filter((d) => c['alias:' + d] !== 'Serve site')
  const lines = [
    '# Keelstead · site preview · ' + a.name,
    '# Managed listeners and certificate issuance',
    '{',
    '    auto_https disable_redirects',
    '}',
    ''
  ]
  const redir = (hosts, dest, status) =>
    lines.push(hosts.join(', ') + ' {', '    redir ' + dest + '{uri} ' + status, '}', '')
  if (c.https)
    for (const domain of names)
      redir(['http://' + domain], 'https://' + (redirects.includes(domain) ? c.primary : domain), '308')
  const hosts = (domain) => [...(c.https ? [] : ['http://' + domain]), 'https://' + domain]
  if (redirects.length) redir(redirects.flatMap(hosts), 'https://' + c.primary, c.redirect)
  lines.push(
    names
      .filter((d) => !redirects.includes(d))
      .flatMap(hosts)
      .join(', ') + ' {'
  )
  const line = (...vals) => lines.push(...vals.map((t) => '    ' + t))
  line('# Logs and request handling')
  if (c.access)
    line(
      'log {',
      '    output file /var/log/keelstead/site-' + a.id + '.log {',
      '        roll_keep_for ' + c.keep * 24 + 'h',
      '    }',
      '    format ' + c.format.toLowerCase(),
      '}'
    )
  line(
    '# Error events · ' + (c.errors ? 'Keelstead journal filter, ' + c.errorKeep + ' days' : 'site view disabled')
  )
  if (c.compression !== 'Off') line('encode ' + (c.compression === 'gzip' ? 'gzip' : 'zstd gzip'))
  line('request_body {', '    max_size ' + c.limit + 'MB', '}')
  if (c.cache !== 'Application default')
    line(
      'header Cache-Control "' +
        { 'No storage': 'no-store', Revalidate: 'no-cache', 'Private · 5 minutes': 'private, max-age=300' }[
          c.cache
        ] +
        '"'
    )
  for (const h of c.headers)
    line((h.type === 'Request' ? 'request_header ' : 'header ') + h.name + ' "' + h.value + '"')
  line('# Custom directives · editable')
  if (c.extra.trim()) line(...c.extra.split('\n').map((x) => x.trim()))
  line('# End custom directives', '', '# Site rules')
  for (const r of c.rules) {
    if (r.type === 'Redirect') line('redir ' + r.path + ' ' + r.dest + ' ' + r.code)
    if (r.type === 'Rewrite') line('rewrite ' + r.path + ' ' + r.dest)
  }
  const proxy = (target, indent, remote = null) => {
    const p = (...v) => line(...v.map((x) => indent + '    ' + x))
    line(indent + 'reverse_proxy ' + target + ' {')
    if (c.ip) p('header_up X-Real-IP {client_ip}')
    if (c.forward) p('header_up X-Forwarded-Server {host}')
    if (remote) p('header_up Host ' + remote.host)
    else if (!c.preserve) p('header_up Host {upstream_hostport}')
    if (c.stream === 'Immediate') p('flush_interval -1')
    if (c.buffer !== 'Automatic') p('response_buffers ' + c.buffer)
    p('transport http {', '    dial_timeout ' + c.connect + 's')
    for (const [k, n] of [
      ['read', 'read_timeout'],
      ['write', 'write_timeout'],
      ['wait', 'response_header_timeout']
    ])
      if (c[k]) p('    ' + n + ' ' + c[k] + 's')
    if (c.version !== 'Automatic') p('    versions ' + (c.version === 'HTTP/1.1' ? '1.1' : '1.1 2'))
    if (remote?.protocol === 'https:') p('    tls', '    tls_server_name ' + remote.hostname, '    keepalive off')
    p('}')
    line(indent + '}')
  }
  for (const r of c.rules.filter((x) => x.type === 'Reverse proxy')) {
    line('handle ' + r.path + ' {')
    proxy(origins[r.dest], '    ')
    line('}')
  }
  line(
    '',
    '# Managed release selection',
    'handle {',
    '    @live file {',
    '        root /etc/caddy/keelstead/' + a.name,
    '        try_files *.live',
    '    }',
    '    handle @live {'
  )
  if (a.type === 2)
    line('        root * ' + destination(a), '        file_server {', '            index ' + c.index, '        }')
  else if (a.type === 4) {
    const origin = new URL(a.settings.Upstream)
    const port = origin.port || (origin.protocol === 'https:' ? '443' : '80')
    line('        # Pinned origin ' + origin.origin)
    proxy(a.settings['Pinned address'] + ':' + port, '        ', origin)
  } else {
    line('        # ' + targetLabel(a) + ' ' + destination(a))
    line(
      '        map {file_match.relative} {backend} {revision} {',
      '            ~^/?([0-9]+)-([0-9]+)[.]live$ ${1} ${2}',
      '        }'
    )
    proxy('127.0.0.1:{backend}', '        ')
    lines.splice(
      lines.lastIndexOf('            transport http {'),
      0,
      '            header_down X-Keelstead-Revision {revision}'
    )
  }
  line('    }', '    respond 503', '}')
  lines.push('}')
  return lines.map((l) => l.trimEnd().replace(/^(?:    )+/, (x) => '\t'.repeat(x.length / 4)))
}
export function changes(a, old, c) {
  const prev = render(a, old),
    next = render(a, c)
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
