// A rollback stops if the earlier version cannot make its files again. This
// window says why and can start that version with empty folders.
import { watch } from 'vue'
import { request } from '../api'
import { commandResult } from '../commandResults'

const again = 'The site changed. Review rollback again.'
const stopped = (job) => job.operation === 'rollback' && job.resultCode === 'file_command_failed'

export function rollbackRecovery({ s, c, change }) {
  const p = s.projects
  watch(() => [s.login, s.sid, s.area, s.page], () => { p.recovery = null }, { flush: 'sync' })
  // The review of a rollback names its revisions in its own way.
  const send = async (...args) => {
    const x = await c.applicationRequest(...args)
    return x.planDigest ? { ...x, action: 'rollback', revision: x.currentRevision, publish: !!x.publish } : x
  }

  p.recover = (site, job) => {
    if (!site || !stopped(job)) return false
    const failed = commandResult(job)?.commands.findLast((x) => x.fileCommand && !['waiting', 'skipped', 'done'].includes(x.state))
    p.recovery = { site: { id: site.id, name: site.name, rev: site.rev }, output: failed ? [failed.text, failed.output].filter(Boolean).join('\n') : '', busy: false, error: '', done: '' }
    return true
  }
  // The same window for a job in the list, as long as the site is unchanged. The
  // list only says that a job failed. The job itself says why.
  p.reopen = async (site, row) => {
    if (!site || row.operation !== 'rollback' || row.state !== 'failed' || row.revision !== site.rev) return false
    try {
      const job = await request('jobs/' + row.id, new AbortController().signal)
      return job.id === row.id && s.sid === site.id && p.recover(site, job)
    } catch { return false }
  }
  p.empty = async () => {
    const m = p.recovery
    if (!m || m.busy || m.done || m.locked) return
    await change(m.site, m, {
      action: 'rollback', send, selection: { emptyFolders: true }, accept: (plan) => plan.eligible && plan.emptyFolders,
      done: 'Rollback complete. The version started without its cache.', failed: (code, text) => code === 'stale_plan' ? again : text
    })
  }
}
