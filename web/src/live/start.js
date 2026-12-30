// The start command of a Node.js site from files. Another one is a new version
// of the same files, so the server first looks for what it starts.
import { reactive, watch } from 'vue'
import { fileRefusal } from '../../dashboard/project.js'
import { preparation } from './files.js'
import { deployAgain } from './sameFiles.js'

export function siteStart({ s, c, change, use }) {
  const open = new Set()
  watch(() => s.login, (login) => {
    if (!login) return
    for (const check of open) check.close()
    open.clear()
  }, { flush: 'sync' })
  function create(site) {
    if (site.type !== 5) return
    const m = reactive({
      busy: false, error: '', done: '',
      reset() { if (!m.busy) use(m); m.error = m.done = '' },
      async save({ startCommand, password }) {
        if (m.busy) return
        const check = preparation(c, reactive({ source: 'online' }), { id: site.id, input: () => ({ source: 'online', startCommand }) })
        open.add(check)
        Object.assign(m, { busy: true, error: '', done: '' })
        await check.check()
        const { result, error } = check
        open.delete(check)
        if (s.login) return
        if (!result) return Object.assign(m, { busy: false, error: fileRefusal(error || {}) })
        await deployAgain({ c, change }, { id: site.id, ...m.site }, m, {
          prepared: result.id, label: 'Changed start command', password, done: 'The new version is online.',
          accept: (plan) => !plan.startChange || plan.startChange.next === result.startCommand
        })
      }
    })
    return m
  }
  return { create, follow(site, m) { m.site = { name: site.name, rev: site.rev } } }
}
