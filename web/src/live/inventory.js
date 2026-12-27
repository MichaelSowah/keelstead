// An inventory is upgraded one step at a time. A read of a screen that waits
// for inventory 32 always names that last step, which an older server refuses.
import { request, validServerSettings } from '../api'
import { nextStep } from '../siteMessages'

// The same read, with the command that works now. Without the number of the
// inventory it names no command.
export async function upgradeStep(x, signal) {
  if (!x?.upgrade) return x
  let step = 'unknown'
  try {
    const settings = await request('server/settings', signal)
    if (validServerSettings(settings)) step = nextStep(settings.inventorySchema)
  } catch { signal.throwIfAborted() }
  return { ...x, upgrade: step }
}
