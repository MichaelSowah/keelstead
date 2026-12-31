// The start command of a Node.js, Python or Go site from files. Another one is a new version
// of the same files, so the server first looks for what it starts.
import { reactive, watch } from 'vue'
import { fileRefusal } from '../../dashboard/project.js'
import { preparation } from './files.js'
import { startsItself } from './languages.js'
import { deployAgain } from './sameFiles.js'

export function siteStart({ s, c, change, use }) {
  const open = new Set()
  watch(() => s.login, (login) => {
    if (!login) return
    for (const check of open) check.close()
    open.clear()
  }, { flush: 'sync' })
  function create(site) {
    if (!startsItself(site.type)) return
    // The check of a request whose answer was lost. The same request takes it again.
    let unsure
    const m = reactive({
      busy: false, error: '', done: '',
      reset() { if (!m.busy) use(m); m.error = m.done = '' },
      async save({ startCommand, password }) {
        if (m.busy) return
        Object.assign(m, { busy: true, error: '', done: '' })
        let result = unsure?.command === startCommand && unsure.result
        unsure = undefined
        if (!result) {
          const check = preparation(c, reactive({ source: 'online', type: site.type }), { id: site.id, input: () => ({ source: 'online', startCommand }) })
          open.add(check)
          await check.check()
          open.delete(check)
          if (s.login) return
          if (!check.result) return Object.assign(m, { busy: false, error: fileRefusal(check.error || {}, site.type) })
          result = check.result
        }
        await deployAgain({ c, change }, { id: site.id, ...m.site }, m, {
          prepared: result.id, label: 'Changed start command', password, done: 'The new version is online.', again: 'This site or its files changed. Nothing was done. Try again.',
          unsure() { unsure = { command: startCommand, result } },
          accept: (plan) => !plan.startChange || plan.startChange.next === result.startCommand
        })
      }
    })
    return m
  }
  return { create, follow(site, m) { m.site = { name: site.name, rev: site.rev } } }
}
