// The check of a form that was left, so that this tab finds it again. Only its
// ID and harmless values are kept: never a password, a key or the value of a
// variable. The end of the session removes them.
import { validID } from '../api'

const prefix = 'keelstead.files.'
export interface Left { check: string; form: Record<string, any>; upload?: { id: string; size: number } }
export function leftCheck(slot: string): Left | null {
  try {
    const x = JSON.parse(sessionStorage.getItem(prefix + slot) || 'null')
    if (validID(x?.check) && x.form && typeof x.form === 'object' && (!x.upload || validID(x.upload.id) && Number.isSafeInteger(x.upload.size))) return x
  } catch {}
  return null
}
export function keepCheck(slot: string, x: Left | null) {
  try {
    if (x) sessionStorage.setItem(prefix + slot, JSON.stringify(x))
    else sessionStorage.removeItem(prefix + slot)
  } catch {} // The form then only begins again.
}
export function forgetChecks() {
  try {
    for (const name of Object.keys(sessionStorage)) if (name.startsWith(prefix)) sessionStorage.removeItem(name)
  } catch {}
}
