import { reactive } from 'vue'
import { pending } from './pending.js'
export function trafficRules(site) {
  const m = reactive({
    rows: [],
    get staging() {
      return !!site.staging
    },
    get private() {
      return !!site.privatePreview
    },
    save: (data) => update(data, false),
    remove: (data) => update(data, true)
  })
  function update({ id, action, match, type, password }, remove) {
    const bad = password === 'wrong'
    pending(m, () => {
      if (bad) {
        m.error = 'The operator password is not correct.'
        return
      }
      m.rows = m.rows.filter((r) => r.id !== id)
      if (!remove) m.rows.push({ id: id || crypto.randomUUID(), action, match, type })
      m.done = remove ? 'Rule removed.' : 'Rule saved.'
    })
  }
  return m
}
