// The files of an update: a commit of the site's branch or a ZIP, checked on
// the server before anything is deployed.
import { reactive } from 'vue'
import { askedError, commitList } from '../files'
import { insideProject } from '../../dashboard/project.js'
import { preparation } from './files.js'

const input = (f, upload) => ({ ...(f.source === 'files' ? { source: 'files', uploadId: upload.id } : { source: 'git', commit: f.commit }), phpVersion: f.version })
// A commit of the history stands in the list like the others.
const fromHistory = ({ commit, title, rev, publishedAt }) => ({ id: commit.id, shortId: commit.shortId, message: title, author: 'r' + rev, at: publishedAt, online: false })

// release is a version whose files are gone and that is deployed again. left is
// the check that this tab left, and kept returns what the form remembers of it.
export function updateFiles(c, site, { release, left, kept, secret }) {
  const { source, repository, branch, projectFolder, version } = site.project
  const form = reactive({ source, repository, branch, projectFolder: insideProject(projectFolder), version: version || '8.5', file: '', commit: '' })
  let pinned = null, reading
  if (release?.file) form.source = 'files'
  else if (release?.commit) Object.assign(form, { source: 'git', commit: release.commit.id }) && (pinned = fromHistory(release))
  else if (left && ['git', 'files'].includes(left.form.source)) {
    pinned = left.form.commit || null
    Object.assign(form, { source: left.form.source, commit: pinned?.id || '', file: String(left.form.file || '') })
  }
  const m = preparation(c, form, { id: site.id, slot: site.id, input, secret,
    kept: () => ({ ...kept(), source: form.source, file: form.file, commit: m.commits.find((x) => x.id === form.commit) }) })
  const show = (list) => { m.commits = [...(pinned ? [pinned] : []), ...list.filter((x) => x.id !== pinned?.id)] }
  // Looks for new commits. now does not take the answer of a minute ago.
  async function commits(now) {
    reading?.abort()
    const mine = reading = new AbortController()
    m.refreshing = true
    try {
      const x = commitList(await c.filesRequest('commits', site.id, mine.signal, now ? { now: true } : {}))
      if (mine.signal.aborted) return
      // The newest one is only a suggestion. A commit that somebody chose stays.
      const chosen = form.commit !== m.commits[0]?.id && form.commit
      show(x.commits)
      m.checked = x.checked
      form.commit = m.commits.some((v) => v.id === chosen) ? chosen : m.commits[0]?.id || ''
    } catch (e) {
      if (!mine.signal.aborted && !m.busy) m.error = askedError(e, form)
    } finally {
      if (reading === mine) m.refreshing = false
    }
  }
  const { discard, close } = m
  Object.assign(m, {
    refreshing: false, refresh: () => commits(true),
    discard() { reading?.abort(); discard() },
    close() { reading?.abort(); close() }
  })
  show([])
  if (left) void m.resume(left)
  if (form.source === 'git') void commits(false)
  return m
}
