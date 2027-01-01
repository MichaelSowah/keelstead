// The files that are online once more, as a new version: on another image of
// their language, or with another start command.
import { request } from '../api'

const checkAgain = 'The site or prepared files changed. Check the files again.'

export async function deployAgain({ c, change }, site, state, { prepared, label, password, more = {}, waits, accept = () => true, done, expired = () => {}, unsure = () => {}, again = checkAgain }) {
  Object.assign(state, { busy: true, error: '' })
  let omit
  try {
    // The files are the same, so their migration and data commands have run.
    // This window does not show them, and nothing runs that it does not show.
    const saved = await request('environments/' + site.id + '/commands', new AbortController().signal)
    omit = saved.upgrade ? [] : [...(saved.migration ? [0] : []), ...saved.commands.map((_, i) => i + 1)]
  } catch (e) {
    Object.assign(state, { busy: false, error: 'Could not read the saved commands. Try again.' })
    return c.lookupFailure(e)
  }
  state.busy = false
  return change(site, state, {
    action: 'update', selection: { preparedId: prepared, label, ...(omit.length && { omit }), ...more }, ...(password && { password }), done, ...(waits && { waits }),
    accept: (plan) => plan.project?.id === prepared && accept(plan),
    failed(code, text) {
      if (code === 'lost') unsure()
      if (!['stale_plan', 'prepared_changed', 'files_missing', 'writable_missing'].includes(code)) return text
      expired()
      return again
    }
  })
}
