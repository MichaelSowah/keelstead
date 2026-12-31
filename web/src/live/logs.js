// The logs of a site: every source, each day that is kept, a search on the
// server and an export in pieces. The text of a search is in no address.
import { reactive, watch } from 'vue'
import { Failure } from '../api'
import { refusal } from './refusals.js'
import { sleep } from './updates.js'

const names = { All: 'all', Application: 'application', Access: 'access', Caddy: 'caddy', Worker: 'worker', 'Cron jobs': 'cron', 'Error logs': 'errors' }
const labels = Object.fromEntries(Object.entries(names).map(([label, name]) => [name, label]))
const notes = {
  container_only: 'This source is available for container sites only.',
  not_deployed: 'This site has not been deployed yet.',
  missing: 'The site container is missing. Run keelstead site status on the server.',
  no_workers: 'This site has no workers.'
}
const notSaved = 'Not complete. No file was saved.'
const dayOf = (offset) => new Date(Date.now() - 86400000 * offset).toISOString().slice(0, 10)
const megabytes = (bytes) => (bytes / 1e6).toFixed(1)
const row = (r) => [r.time.slice(0, 19).replace('T', ' '), labels[r.source] || r.source, r.status, r.text]

export function siteLogs({ s, c, curr }) {
  let shown, reading, leave, typing
  // One read at a time on the server, so another window can be in the way.
  async function send(site, action, body, signal) {
    for (let tries = 0; ; tries++) {
      try { return await c.applicationRequest('logs/' + action, site.id, signal, body) } catch (e) {
        if (signal.aborted || tries === 3 || !(e.code === 'busy' || (!e.status || e.status >= 500) && action === 'export/page' && e.code !== 'insufficient_storage')) throw e
        await sleep(1000, signal)
      }
    }
  }
  const offset = () => {
    const today = Date.parse(dayOf(0))
    return s.day === 'Today' ? 0 : s.day === 'Yesterday' ? 1 : Math.max(0, Math.round((today - Date.parse(s.day)) / 86400000) || 0)
  }
  function create(site) {
    const m = reactive({
      loading: true, readError: '', sources: { All: 1 }, rows: [], off: '', busy: false, error: '', done: '', progress: '', total: '',
      read: () => m.rows,
      reset() { m.error = m.done = '' },
      async start({ source, day, search, format }) {
        if (m.busy) return
        const flight = new AbortController()
        Object.assign(m, { busy: true, error: '', done: '', progress: '0.0', total: '' })
        let id = ''
        const stop = () => id && c.applicationRequest('logs/export/stop', site.id, new AbortController().signal, { exportId: id }).catch(() => {})
        m.cancel = () => { flight.abort(); void stop(); Object.assign(m, { busy: false, error: notSaved }) }
        leave = m.cancel
        try {
          const begun = await send(site, 'export', { source: names[source], day: dayOf(day), search, format: format === 'JSON' ? 'json' : 'text' }, flight.signal)
          id = begun?.exportId || ''
          if (!id) throw new Failure()
          const parts = []
          let size = 0
          for (;;) {
            const x = await send(site, 'export/page', { exportId: id, offset: size }, flight.signal)
            if (x.exportId !== id) throw new Failure()
            if (x.state === 'preparing') { await sleep(1000, flight.signal); flight.signal.throwIfAborted(); continue }
            const piece = Uint8Array.from(atob(x.data || ''), (ch) => ch.charCodeAt(0))
            if (x.offset !== size || !piece.length && !x.end) throw new Failure()
            parts.push(piece)
            size += piece.length
            Object.assign(m, { progress: megabytes(size), total: megabytes(x.total) })
            if (!x.end) continue
            if (size !== x.total) throw new Failure()
            break
          }
          if (flight.signal.aborted) return
          const link = document.createElement('a')
          link.href = URL.createObjectURL(new Blob(parts, { type: 'application/octet-stream' }))
          link.download = [site.name, names[source], dayOf(day)].join('-') + (format === 'JSON' ? '.json' : '.log')
          link.click()
          setTimeout(() => URL.revokeObjectURL(link.href), 1000)
          m.done = 'Logs exported.'
        } catch (e) {
          if (flight.signal.aborted) return
          void stop()
          m.error = e.status >= 400 && e.code ? refusal(e, 'logs') : notSaved
        } finally { if (!flight.signal.aborted) { m.busy = false; leave = null } }
      }
    })
    return m
  }
  // Newer lines come first from the server. They are shown in the order of time.
  async function load(site, m, older = false) {
    // A static site has only its visits, whatever another site showed before.
    const source = site.type === 2 ? 'Access' : s.log
    const query = { source: names[source] || 'all', day: dayOf(offset()), search: (s.search || '').trim().slice(0, 200), lines: +s.limit }
    if (older && (!shown?.cursor || shown.site !== site.id)) return
    reading?.abort()
    const flight = reading = new AbortController()
    if (!older) {
      shown = { site: site.id, query, cursor: '' }
      Object.assign(m, { loading: true, readError: '', off: '', rows: [] })
    }
    s.logOlder = false
    s.logNote = 'Reading logs…'
    const view = shown
    let got = 0, note = ''
    try {
      // The server stops a slow search after a while. It goes on from there.
      do {
        const x = await send(site, 'search', { ...view.query, cursor: view.cursor }, flight.signal)
        if (flight.signal.aborted) return
        if (!Array.isArray(x?.rows)) throw new Failure()
        if (x.sources) m.sources = { ...sourcesOf(x.sources), All: Math.max(1, ...Object.values(x.sources)) }
        m.off = x.status === 'off' ? source : ''
        note = notes[x.status] || ''
        m.rows = [...x.rows.map(row), ...m.rows]
        got += x.rows.length
        view.cursor = x.nextCursor || ''
        if (m.rows.length) m.loading = false
      } while (view.cursor && got < view.query.lines)
      s.logNote = note
    } catch (e) {
      if (flight.signal.aborted) return
      m.readError = refusal(e, 'logs')
      s.logNote = ''
    }
    m.loading = false
    s.logOlder = !!view.cursor
  }
  // A source that is not there says so itself. Only these two can be switched on.
  const sourcesOf = (x) => Object.fromEntries(Object.entries(names).filter(([, name]) => name !== 'all')
    .map(([label, name]) => [label, ['access', 'errors'].includes(name) ? x[name] || 0 : Math.max(1, x[name] || 0)]))
  const open = () => !s.login && s.area === 'site' && s.page === 'Logs' && curr.value?.detailLoaded && curr.value.ops?.logs
  const again = () => { if (open()) void load(curr.value, curr.value.ops.logs) }
  watch(() => [s.login, s.area, s.page, s.sid], () => { reading?.abort(); leave?.(); leave = null; clearTimeout(typing); s.logOlder = false; s.logNote = '' }, { flush: 'sync' })
  watch(() => [s.day, s.limit, s.log], again)
  watch(() => s.search, () => { clearTimeout(typing); typing = setTimeout(again, 400) })
  return {
    create,
    load: (site, m) => load(site, m),
    on: (area, page) => area === 'site' && page === 'Logs',
    older: () => { if (open()) void load(curr.value, curr.value.ops.logs, true) }
  }
}
