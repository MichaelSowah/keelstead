import { pending } from './pending.js'
export function schedules(s, site) {
  const sizeMB = site?.id === 101 ? 1200 : site ? 456 : 6200
  return {
    locked:
      site?.id === 105
        ? 'Upgrade the inventory to use hourly or weekly backups and automatic retention.'
        : '',
    get scope() {
      return site?.name || 'Full server'
    },
    get destinations() {
      return [
        'Local',
        ...s.destinations.filter((d) => d.Status === 'Connected').map((d) => 'Local + ' + d.Provider)
      ]
    },
    get stats() {
      const rows = s.backups.filter((b) => b.site === site?.id)
      return {
        lastBytes: rows.length ? sizeMB * 1000000 : null,
        freeBytes: site ? 80000000000 : 400000000000,
        count: site?.id === 104 ? 4088 : s.backups.length,
        scheduled: rows.filter((b) => b.schedule).length,
        capacity: 4096
      }
    },
    get saved() {
      const v = s.schedules.find((x) => x.Scope === this.scope)
      if (!v) return null
      return {
        frequency: v.Frequency,
        time: v.Time,
        minute: v.Minute ?? 0,
        weekday: v.Day || 'Monday',
        retention: parseInt(v.Retention) || 0,
        destination: v.Destination,
        status: v.Status
      }
    },
    reset() {
      this.done = this.error = ''
    },
    save({ password, ...data }) {
      const wrong = password === 'wrong'
      pending(this, () => {
        if (wrong) {
          this.error = 'Check your operator password.'
          return
        }
        s.schedules = s.schedules.filter((x) => x.Scope !== this.scope)
        if (!data.remove)
          s.schedules.push({
            Scope: this.scope,
            Frequency: data.frequency,
            Time: data.time,
            Minute: data.minute,
            Day: data.weekday,
            Retention: data.retention ? data.retention + ' days' : 'Manual',
            Destination: data.destination,
            Status: data.status
          })
        this.done = data.remove ? 'Schedule removed.' : 'Schedule saved.'
      })
    }
  }
}
