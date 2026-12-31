import { copy, date, problem } from '../dashboard/rules.js'
export function initialise(a) {
  const config = {
    https: true,
    redirect: '301',
    index: 'index.html',
    rules: [
      { type: 'Redirect', path: '/home', dest: '/', code: '308' },
      { type: 'Rewrite', path: '/help', dest: '/support' }
    ],
    version: 'Automatic',
    connect: 3,
    read: 0,
    write: 0,
    wait: 0,
    stream: 'Automatic',
    buffer: 'Automatic',
    preserve: a.type !== 4 || !!a.preserve,
    ip: true,
    forward: false,
    headers: [
      { type: 'Response', name: 'X-Content-Type-Options', value: 'nosniff' },
      { type: 'Request', name: 'X-Region', value: 'eu-central' }
    ],
    compression: 'Zstandard + gzip',
    limit: null,
    cache: 'Application default',
    access: true,
    format: 'JSON',
    keep: 14,
    errors: a.id!==102,errorKeep:7
  }
  const previous = copy(config)
  previous.limit = 32
  previous.rules.pop()
  return {
    number: 1,
    draft: config,
    history: [
      {
        id: 2,
        when: 'Today · 09:12 UTC',
        label: 'Added a rewrite and removed the request limit',
        data: copy(config)
      },
      { id: 1, when: 'Yesterday · 16:30 UTC', label: 'Initial configuration', data: previous }
    ]
  }
}
import { reactive } from 'vue'
export function routes(site) {
  const r = reactive({
    ...initialise(site),proxyHost:true,errorLogs:true,cachePolicy:true,
    save(doc, number) {
      if (r.error?.code === 'draft_changed') return
      if (number !== r.number || r.conflict) {
        r.error = { code: 'draft_changed' }
        r.conflict = false
        return
      }
      r.draft = doc
      r.saving = true
      clearTimeout(timer)
      r.error = null
      r.done = ''
      timer = setTimeout(() => {
        r.number++
        r.saving = false
      }, 320)
    },
    load() {
      r.error = null
      r.refresh = (r.refresh || 0) + 1
    },
    apply(number) {
      r.busy = true
      r.error = null
      setTimeout(() => {
        r.busy = false
        if (number !== r.number) {
          r.error = { code: 'draft_changed' }
          return
        }
        if (r.fail) {
          r.error = { code: 'route_failed' }
          r.fail = false
          return
        }
        const message = problem(r.draft, site.settings['Health path'])
        if (message) {
          r.error = { message }
          return
        }
        r.history.unshift({
          id: r.history[0].id + 1,
          when: date(),
          data: copy(r.draft),
          label: 'Applied routing changes'
        })
        r.history.length = Math.min(50, r.history.length)
        r.done = 'Routing changes applied.'
      }, 460)
    },
    lines(c) {
      const out = ['# Managed routes for ' + site.name]
      for (const row of site.ops.domains.rows)
        if (!row.main && row.mode === 'redirect')
          out.push(row.name + ' { redir https://' + site.name + '{uri} ' + c.redirect + ' }')
      out.push(
        site.ops.domains.rows
          .filter((d) => d.main || d.mode === 'serve')
          .map((d) => d.name)
          .join(', ') + ' {',
        c.https ? '  # Force HTTPS' : '  # HTTP and HTTPS'
      )
      if (c.limit) out.push('  request_body { max_size ' + c.limit + 'MB }')
      if (c.compression !== 'Off') out.push('  encode ' + (c.compression === 'gzip' ? 'gzip' : 'zstd gzip'))
      if(c.cache!=='Application default')out.push('  # Cache policy · '+c.cache)
      if(c.errors)out.push('  # Error logs · '+c.errorKeep+' days')
      if (c.access)
        out.push(
          '  log {',
          '    output file (site log) { roll_keep_for ' + c.keep * 24 + 'h }',
          '    format ' + c.format.toLowerCase(),
          '  }'
        )
      for (const h of c.headers)
        out.push(
          '  ' + (h.type === 'Request' ? 'request_header' : 'header') + ' ' + h.name + ' "' + h.value + '"'
        )
      out.push('  route {')
      for (const type of ['Redirect', 'Rewrite'])
        for (const x of c.rules.filter((x) => x.type === type))
          out.push(
            '    ' +
              (type === 'Redirect' ? 'redir' : 'rewrite') +
              ' ' +
              x.path +
              ' ' +
              x.dest +
              (x.code ? ' ' + x.code : '')
          )
      if (c.ip) out.push('    request_header X-Real-IP {client_ip}')
      if (c.forward) out.push('    request_header X-Forwarded-Server {host}')
      out.push(
        site.type === 2 ? '    file_server (release folder)' : '    reverse_proxy (active release)',
        '  }',
        '}'
      )
      return out
    }
  })
  let timer
  return r
}
