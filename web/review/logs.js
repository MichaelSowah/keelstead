export function siteLogs(a) {
  return {
    get sources() {
      const c = a.ops.routing.history[0].data
      if(a.type===2)return {Access:c.access?c.keep:0}
      return {
        Application: 7,
        Access: c.access ? c.keep : 0,
        Caddy: 7,
        Worker: 7,
        'Cron jobs': 7,
        'Error logs': c.errors ? c.errorKeep : 0
      }
    },
    get rows() {
      return [
        ...a.logs,
        ['Worker', 'INFO', 'default · Job completed'],
        ['Cron jobs', 'INFO', 'Daily summary finished'],
        ['Error logs', '502', 'GET /store · Upstream unavailable']
      ]
    },
    read({ source, day, search, limit }) {
      const date = new Date(Date.now() - 86400000 * day).toISOString().slice(0, 10)
      return this.rows
        .filter(([src]) => (source === 'All' || source === src) && this.sources[src] > day)
        .map(([src, status, message], i) => [
          date + ' 08:' + String(59 - i).padStart(2, '0'),
          src,
          status,
          src === 'Access' ? '192.0.2.4 ' + message + ' · 360 B · 8 ms' : message
        ])
        .filter((x) => x.join(' ').toLowerCase().includes(search.toLowerCase()))
        .slice(0, limit)
    },
    reset() {
      this.done = ''
      this.error = ''
    },
    start(query) {
      const rows = this.read(query)
      const json = query.format === 'JSON'
      const result = json
        ? JSON.stringify(
            rows.map(([time, source, status, message]) => ({ time: time + ' UTC', source, status, message }))
          )
        : rows.map(([time, ...row]) => [time, 'UTC', ...row].join(' ')).join('\n')
      const bytes = new Blob([result])
      const total = a.id === 102 && query.source === 'All' && !query.search ? 115 : 40
      if (total > 100) {
        this.error = 'Choose one day or a search.'
        return
      }
      this.error = ''
      this.busy = true
      this.progress = 0
      this.total = total
      const timer = setInterval(() => {
        if (!this.busy) {
          clearInterval(timer)
          return
        }
        this.progress += 4
        if (this.progress !== total) return
        clearInterval(timer)
        this.busy = false
        if (a.id === 104) {
          this.error = 'Not complete. No file was saved.'
          return
        }
        const link = document.createElement('a')
        link.href = URL.createObjectURL(bytes)
        link.download = a.name + (json ? '.json' : '.log')
        link.click()
        setTimeout(() => URL.revokeObjectURL(link.href), 1000)
        this.done = 'Logs exported.'
      }, 150)
      this.cancel = () => {
        clearInterval(timer)
        this.busy = false
        this.error = 'Not complete. No file was saved.'
      }
    }
  }
}
