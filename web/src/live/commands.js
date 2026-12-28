// The saved migration and deploy commands of a site. Saving runs nothing.
import { reactive } from 'vue'
import { Failure } from '../api'
import { upgradeNote } from '../siteMessages'

export const plain = ({ text, limit }) => ({ text, limit })
const unread = 'Could not read the commands. Refresh to try again.'

export function siteCommands({ change, use, read, programs }) {
  function create(site) {
    if (!site.container) return
    const m = reactive({
      // Only a site from files has fileCommands, even if the list is empty.
      loading: true, set: undefined, approved: true, fileCommands: undefined, migration: null, commands: [], locked: '', busy: false, error: '', done: '',
      inspect: (program) => !m.locked && programs.of(site.id).inspect(program),
      edit() { if (!m.busy) use(m); m.error = m.done = '' },
      async save({ set, fileCommands, migration, commands, password }) {
        if (m.locked) return
        const ok = await change({ id: site.id, ...m.site }, m, {
          action: 'commands-save', password, done: 'Commands saved. Nothing ran.',
          selection: { commandSet: { ...(fileCommands && { fileCommands: fileCommands.map(plain) }), migration: migration && plain(migration), commands: commands.map(plain) } },
          accept: (plan) => (plan.set || 0) === set
        })
        if (ok !== undefined) await load(site, m)
      }
    })
    return m
  }
  async function load(site, m) {
    if (site.privateRecovery) return Object.assign(m, { loading: false, set: 0, locked: 'Not available for this copy.' })
    try {
      const x = await read(site, 'commands', 'commands')
      if (!x) return
      if (!Array.isArray(x.commands) || x.fileCommands && !Array.isArray(x.fileCommands)) throw new Failure()
      programs.of(site.id).learn([...(x.fileCommands || []), x.migration, ...x.commands])
      Object.assign(m, { loading: false, locked: upgradeNote(x.upgrade), approved: x.upgrade || !x.set || x.approved, fileCommands: x.fileCommands, migration: x.migration, commands: x.commands, set: x.set })
    } catch {
      if (m.loading) Object.assign(m, { loading: false, set: 0, locked: unread })
      else m.error ||= unread
    }
  }
  return {
    create, load,
    follow(site, m) {
      if (m.site && m.site.rev !== site.rev) programs.of(site.id).forget()
      m.site = { name: site.name, rev: site.rev }
    },
    on: (area, page) => area === 'site' && page === 'Deployments'
  }
}
