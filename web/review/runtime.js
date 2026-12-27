import { runtimeLabels } from '../dashboard/runtime.js'
export function current(a) {
  const read = (k) => parseInt(a.settings[runtimeLabels[k]])
  return {
    port: a.container ? read('port') : undefined,
    healthPath: a.type === 2 ? undefined : a.settings['Health path'],
    memory: read('memory'),
    grace: read('grace') || 15
  }
}
export function stampRelease(a) {
  const { port, healthPath, memory, grace } = current(a)
  Object.assign(a.releases[0], { port, healthPath, ranWith: { memory, grace } })
}
export function applyRuntime(a, values = {}) {
  for (const [k, value] of Object.entries(values)) {
    if (value != null && runtimeLabels[k])
      a.settings[runtimeLabels[k]] =
        String(value) + (k === 'memory' ? ' MB' : k === 'grace' ? ' seconds' : '')
  }
}
export function pendingLimits(a) {
  applyRuntime(a, a.savedLimits)
  delete a.savedLimits
  if (a.runtimeState) a.runtimeState = {}
}
export function runtimeRows(a) {
  return Object.fromEntries(
    Object.entries(current(a)).map(([k, v]) => {
      const editable = a.container || (a.type === 4 && k === 'healthPath')
      return [
        k,
        {
          active: editable ? v : null,
          saved: a.savedLimits?.[k],
          editable,
          reason: editable ? '' : 'fixed',
          hint: a.type === 2 ? 'Static files have no port' : 'Set by the upstream'
        }
      ]
    })
  )
}
export function reviewRuntime(s, activate) {
  for (const a of s.sites) {
    const { port, healthPath } = current(a)
    for (const r of a.releases) Object.assign(r, { port, healthPath })
    stampRelease(a)
    if (a.container && a.releases[1])
      Object.assign(a.releases[1], { port: 3000, healthPath: '/up', ranWith: { memory: 512, grace: 15 } })
  }
  return {
    current,
    rows: runtimeRows,
    free: 3072,
    save(a, { restart, ...changes }) {
      a.runtimeState = { busy: true }
      const v = { ...current(a), ...a.savedLimits, ...changes }
      const needed =
        v.memory * (1 + Number(!!a.scheduler) + a.workers.reduce((n, w) => n + Number(w.Replicas), 0))
      setTimeout(() => {
        if (restart && (a.failNextRestart || v.healthPath === '/missing')) {
          a.failNextRestart = false
          a.runtimeState = { error: { ...v, code: 'checks_failed' } }
          return
        }
        if (restart && needed > 3072) {
          a.runtimeState = { error: { code: 'capacity', needed, free: 3072 } }
          return
        }
        if (restart) {
          pendingLimits(a)
          applyRuntime(a, changes)
          activate(a, 'Runtime settings updated')
        } else a.savedLimits = { ...a.savedLimits, ...changes }
        a.runtimeState = {
          done: restart ? 'Runtime settings applied.' : 'Saved · applies at the next restart'
        }
      }, 520)
    }
  }
}
