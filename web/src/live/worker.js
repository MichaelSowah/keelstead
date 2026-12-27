// The form of a worker group. The server saves the whole group in one change.
import { reactive } from 'vue'
import { Failure } from '../api'

export function siteWorker({ change, use, programs }) {
  function create(site) {
    if (!site.container) return
    const m = reactive({
      visible: false, row: undefined, ownNote: '', busy: false, error: '', done: '',
      inspect: (program) => !m.ownNote && programs.of(site.id).inspect(program),
      // Before inventory 32 only an own command is closed.
      open(row, note = '') { if (!m.busy) use(m); Object.assign(m, { row, ownNote: note, error: '', done: '', visible: true }) },
      async save({ group, replicas, drainSeconds, definitionId, queues, command, password = '' }) {
        const { row } = m
        await change({ id: site.id, ...m.site }, m, {
          action: 'worker-save', password, done: 'Worker group saved.',
          selection: { group, replicas, drainSeconds, definitionId, ...(definitionId === 'own' ? { command: command.text } : definitionId === 'laravel-queue-v1' && queues ? { queues } : {}) },
          accept(plan) {
            // This saves a group whatever it was. A new one must be new.
            if (!row && plan.currentReplicas) throw new Failure(409, 'group_taken')
            return true
          }
        })
      }
    })
    return m
  }
  return { create, load() {}, follow(site, m) { m.site = { name: site.name, rev: site.rev } } }
}
