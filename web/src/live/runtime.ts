// A tab may have several unresolved submissions, even on the same site.
// Keep only opaque IDs. Neither a value nor a draft survives the form.
import { shallowRef } from 'vue'
import { validID } from '../api'

const slot = 'keelstead.setting-request'
type Pending = { id: string, key: string }
function read(): Pending[] {
  try {
    const data = JSON.parse(sessionStorage.getItem(slot) || '[]')
    if (Array.isArray(data)) return data.filter(p => validID(p?.id) && validID(p?.key)).map(({id,key}) => ({id,key}))
  } catch {}
  return []
}
const requests = shallowRef(read())
function save(entries: Pending[]) {
  requests.value = entries
  try {
    if (entries.length) sessionStorage.setItem(slot, JSON.stringify(entries))
    else sessionStorage.removeItem(slot)
  } catch {}
}
export function rememberSetting(id: string, key: string) {
  if (!requests.value.some(p => p.key === key)) save([...requests.value, {id, key}])
}
export function pendingSettings(id: string) {
  return requests.value.filter(p => p.id === id)
}
export function forgetSetting(id?: string, key?: string) {
  save(id ? requests.value.filter(p => p.id !== id || p.key !== key) : [])
}
