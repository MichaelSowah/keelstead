import { reactive } from 'vue'
import { phpValues } from '../dashboard/php.js'
import { pending } from './pending.js'
import { current } from './runtime.js'

function number(active, min, max, unit = '') {
  return { kind: 'number', active, min, max, unit, editable: true }
}
const allowed = [
  ...[
    'display_errors',
    'log_errors',
    'short_open_tag',
    'opcache.validate_timestamps',
    'session.cookie_secure',
    'session.cookie_httponly'
  ].map((name) => ({ name, kind: 'switch' })),
  { name: 'default_charset', kind: 'choice', options: ['UTF-8', 'ISO-8859-1', 'Windows-1252'] },
  {
    name: 'date.timezone',
    kind: 'choice',
    options: [...new Set(['UTC', ...Intl.supportedValuesOf('timeZone')])]
  },
  { name: 'session.name', kind: 'text' },
  { name: 'session.cookie_samesite', kind: 'choice', options: ['Lax', 'Strict', 'None'] },
  ...[
    ['error_reporting', 0, 32767],
    ['max_file_uploads', 1, 100],
    ['output_buffering', 0, 65536],
    ['precision', -1, 17],
    ['serialize_precision', -1, 17],
    ['realpath_cache_size', 16, 16384, 'KiB'],
    ['realpath_cache_ttl', 0, 86400, 's'],
    ['session.gc_maxlifetime', 0, 31536000, 's'],
    ['session.cookie_lifetime', 0, 31536000, 's'],
    ['opcache.memory_consumption', 16, 512, 'MiB'],
    ['opcache.max_accelerated_files', 1000, 100000],
    ['opcache.interned_strings_buffer', 4, 64, 'MiB']
  ].map(([name, min, max, unit]) => ({ name, kind: 'number', min, max, unit }))
].sort((a, b) => a.name.localeCompare(b.name))

export function setupPhp(a, activate) {
  if ((!a.project && a.sourceKind !== 'wordpress') || a.ops.php) return
  const m = reactive({
    rows: {
      threads: number(2, 1, 32),
      scriptMemory: number(a.wp ? 128 : 64, 32, 2048, 'MiB'),
      executionTime: number(30, 1, 900, 's'),
      inputTime: number(60, 1, 900, 's'),
      inputVars: number(1000, 100, 100000),
      uploadLimit: number(2, 1, 1024, 'MiB'),
      postLimit: number(8, 2, undefined, 'MiB'),
      opcache: { active: true, kind: 'switch', editable: true },
      directives: { active: [], kind: 'list', editable: true }
    },
    serverMemory: 60,
    opcacheMemory: 128,
    tmpMemory: 32,
    allowed,
    get siteMemory() {
      return current(a).memory
    },
    routePath: '/',
    get routeLimitBytes() {
      const limit = a.ops.routing.history[0].data.limit
      return limit == null ? null : limit * 1000000
    },
    edit() {
      m.error = m.done = ''
    },
    save(v) {
      pending(m, () => {
        if (a.failNextRestart) {
          a.failNextRestart = false
          m.error = 'The new version failed its health check. Your site is unchanged.'
          return
        }
        applyPhp(a, v)
        activate(a, 'PHP settings changed')
        m.done = 'PHP settings applied to r' + a.rev + '.'
      })
    }
  })
  a.ops.php = m
  for (const [i, r] of a.releases.entries()) r.phpSettings = { ...phpValues(m.rows), threads: i ? 1 : 2 }
  if (a.stage) a.stage.phpSettings = { ...phpValues(m.rows), scriptMemory: 96 }
}
export function applyPhp(a, values) {
  if (!a.ops?.php || !values) return
  for (const [k, v] of Object.entries(values)) a.ops.php.rows[k].active = v
}
