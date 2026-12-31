// What a site from files has: the source of its next versions and the folders
// in which it can write. The server decides which sites these are.
import { reactive } from 'vue'
import { folderList, siteFiles } from '../files'
import { fileMessages } from '../fileMessages'
import { staticStep, upgradeNote } from '../siteMessages'
import { selectedProgram } from '../../dashboard/programs.js'
import { insideProject, repositoryName, writableRows } from '../../dashboard/project.js'

// All that are neither a finished image nor a proxy. Static ones write in no folder.
const takesFiles = (site) => [0, 1, 2, 5, 6].includes(site.type)
const here = (area) => ['site', 'update'].includes(area)

// Its project is what the screens ask to tell a site from files from one that
// runs a finished image.
export function siteSource({ change, use, read }) {
  function create(site) {
    if (!takesFiles(site)) return
    const m = reactive({
      loading: true, unread: false, note: '', project: undefined, newerImage: null, versions: [], pushed: [], locked: '', busy: false, error: '', done: '',
      edit() { if (!m.busy) use(m); m.error = m.done = '' },
      async save({ source, repository, branch, projectFolder, password }) {
        // Without a repository the site takes files.
        const git = source === 'git'
        const ok = await change({ id: site.id, ...m.site }, m, {
          action: 'source-save', password, done: 'Source saved. Your online version is unchanged.',
          selection: { source: git ? { repository: repositoryName(repository), branch: branch.trim(), projectFolder: insideProject(projectFolder) } : { repository: '', branch: '', projectFolder: '' } }
        })
        if (ok !== undefined) await load(site, m)
      }
    })
    return m
  }
  async function load(site, m) {
    try {
      const x = await read(site, 'source', 'files')
      if (!x) return
      const { reason, upgrade, version, versions, newerImage, source, pushed, programs, groups } = siteFiles(x)
      Object.assign(m, { loading: false, unread: false, note: upgrade ? upgradeNote(upgrade, staticStep) : fileMessages[reason] || '', versions, newerImage, pushed, project: reason ? undefined : { ...source, ...(site.type === 6 && { groups }), ...(programs && { programs }), version: programs ? selectedProgram(source.startCommand, { programs })?.version || '' : version } })
    } catch {
      // What is known about the site stays.
      Object.assign(m, { loading: false, unread: !m.project })
    }
  }
  return { create, load, follow, on: here }
}
const follow = (site, m) => { m.site = { name: site.name, rev: site.rev } }

export function siteFolders({ change, use, read }) {
  function create(site) {
    if (!takesFiles(site) || site.type === 2) return
    const send = async (what) => {
      if (m.locked) return
      const ok = await change({ id: site.id, ...m.site }, m, what)
      if (ok !== undefined) await load(site, m)
    }
    const m = reactive({
      loading: true, root: '', rows: [], unused: [], locked: '', busy: false, error: '', done: '', load: () => load(site, m),
      close() { if (!m.busy) use(m); m.error = m.done = '' },
      save: (rows) => send({ action: 'folders-save', selection: { folders: writableRows(rows) }, done: 'Saved. Used with the next deployment.' }),
      deleteData: ({ path, password }) => send({ action: 'folder-delete', selection: { path }, password, done: 'Folder data deleted.' })
    })
    return m
  }
  // Tells whether it was read. A read that another one replaced says neither.
  async function load(site, m) {
    try {
      const x = await read(site, 'folders', 'folders')
      if (!x) return
      Object.assign(m, folderList(x), { loading: false, locked: '' })
      return true
    } catch {
      if (m.loading) Object.assign(m, { loading: false, locked: 'Could not read the writable folders. Refresh to try again.' })
      return false
    }
  }
  return { create, load, follow, on: (area, page) => area === 'update' || area === 'site' && ['Settings', 'Staging'].includes(page) }
}
