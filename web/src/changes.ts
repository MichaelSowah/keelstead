// The words for a saved variable and for a database change. A page that was
// reloaded knows only the job, so a name is optional.
import { jobResult, waitReasons } from './presentation.ts'
import type { Job } from './api.ts'

const variable = (operation: string) => operation === 'env-set' || operation === 'env-unset'
export const isVariable = variable
export const isDatabase = (operation: string) => operation.startsWith('database-')

const running: Record<string, string> = {
  'env-set': 'Saving…', 'env-unset': 'Removing…', 'database-create': 'Creating the database…',
  'database-user-add': 'Adding the user…', 'database-user-password': 'Changing the password…', 'database-user-remove': 'Removing the user…',
  'database-app-password': 'Changing the password. The site restarts twice and stays online…',
  'database-export': 'Preparing a private copy…'
}
const ended: Record<string, string> = {
  'env-set': 'Variable saved.', 'env-unset': 'Variable removed.', 'database-create': 'Database created. Restart the site to use it.',
  'database-user-add': 'User added.', 'database-user-password': 'Password changed.', 'database-user-remove': 'User removed.',
  'database-app-password': 'Application password changed. The site is using it.',
  'database-export': 'Export prepared.'
}

type Step = { id: string; state: string }
export interface ChangeView { kind: 'working' | 'done' | 'stopped' | 'review'; text: string; waiting: boolean }
export function changeView(job: Job & { stages?: unknown }, name = ''): ChangeView {
  const op = job.operation
  const steps: Step[] = Array.isArray(job.stages) ? job.stages : []
  const restart = steps.find(s => s?.id === 'restart')
  const view = (kind: ChangeView['kind'], text: string, waiting = false) => ({ kind, text, waiting })
  if (['queued', 'waiting', 'running', 'background'].includes(job.state)) {
    if (job.state !== 'running' && job.waitCode && job.waitCode !== 'none')
      return view('working', waitReasons[job.waitCode] || running[op], job.waitCode === 'deployment')
    return view('working', restart?.state === 'running' ? 'Saved. Restarting…' : running[op])
  }
  if (job.state === 'succeeded') {
    if (restart) return view('done', 'Restart complete. All saved variables are in use.')
    return view('done', name && variable(op) ? (op === 'env-set' ? 'Saved ' : 'Removed ') + name + '.' : ended[op])
  }
  if (job.state === 'switched')
    return view('review', 'The new settings are online. Check workers, the scheduler and cleanup before acknowledging this job.')
  if (job.state === 'cancelled' && op === 'database-export') return view('stopped', 'The export stopped before it finished. No file was saved.')
  if (job.state === 'cancelled') return view('stopped', 'Cancelled. Nothing was changed.')
  if (job.state === 'failed') return view('stopped', jobResult(job.state, job.resultCode, op, job.resultDetail))
  return view('review', 'Keelstead could not confirm the result. Check the job before trying again.')
}
