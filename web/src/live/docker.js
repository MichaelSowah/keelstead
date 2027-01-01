// The runtime settings of a Docker site: its own start command, the folders
// that are kept, and whether its version stops before the next one starts.
import { reactive } from 'vue'
import { folderList } from '../files'
import { upgradeNote } from '../siteMessages'
import { imageMessages } from '../appMessages'

export const kept = (paths) => paths.map((path) => ({ path, kind: 'kept', leaveOut: [] }))
export const samePaths = (a, b) => JSON.stringify([...a].sort()) === JSON.stringify([...b].sort())

export function siteDocker({ s, change, use, read }) {
  function create(site) {
    if (site.type !== 3) return
    const about = () => ({ id: site.id, ...m.site })
    const m = reactive({
      loading: true, locked: '', paths: [], unused: [], startCommand: '', stopFirst: false,
      // What an image keeps is known once it is looked up, in Deploy update.
      image: { folders: [] }, busy: false, error: '', done: '',
      reset() { if (!m.busy) use(m); m.error = m.done = '' },
      async save({ paths, startCommand, stopFirst, remove, password }) {
        if (m.locked || m.loading) return
        const ok = await change(about(), m, paths ? { action: 'folders-save', selection: { folders: kept(paths) }, done: 'Saved. Used with the next deployment.' }
          : remove ? { action: 'folder-delete', selection: { path: remove }, password, done: 'Folder data deleted.' }
            : stopFirst !== undefined ? { action: 'overlap-save', selection: { overlap: !stopFirst }, password, done: 'Saved.' }
              // Another command is a new version of the same image.
              : { action: m.staging ? 'stage-runtime' : 'runtime', selection: { startCommand, restart: true }, password, done: 'The new version is online.',
                accept: (plan) => !plan.startChange || plan.startChange.next === startCommand })
        if (ok !== undefined && !s.login) await load(site, m)
        return ok
      }
    })
    return m
  }
  async function load(site, m) {
    try {
      const x = await read(site, 'folders', 'folders')
      if (!x) return
      const { rows, unused } = folderList(x)
      Object.assign(m, { loading: false, unread: false, paths: rows.map((r) => r.path), unused, reason: x.reason ? upgradeNote(x.upgrade, 39) || imageMessages[x.reason] || 'Not available for this site.' : '' })
      lock(m)
    } catch {
      // What is known about the site stays.
      Object.assign(m, { unread: m.loading, loading: false })
      lock(m)
    }
  }
  const lock = (m) => { m.locked = m.copy || m.reason || (m.unread ? 'Could not read these settings. Refresh to try again.' : '') }
  function follow(site, m) {
    const x = site.stored?.runtime?.image
    Object.assign(m, { site: { name: site.name, rev: site.rev }, staging: !!site.staging, copy: site.privateRecovery ? 'Not available for this copy.' : '' })
    lock(m)
    if (!x) return
    Object.assign(m, { startCommand: x.startCommand, stopFirst: x.stopsFirst })
  }
  return { create, load, follow, on: (area, page) => area === 'update' || area === 'site' && ['Settings', 'Files & SSH', 'Staging'].includes(page) }
}
