// The files of an update: a commit of the site's branch or a ZIP, checked on
// the server before anything is deployed.
import { reactive } from 'vue'
import { askedError, commitList } from '../files'
import { insideProject } from '../../dashboard/project.js'
import { preparation } from './files.js'
import { chosenVersion, goodStart, startsItself } from './languages.js'

const from = (f, upload) => f.source === 'working' ? { source: 'working' } : f.source === 'files' ? { source: 'files', uploadId: upload.id } : { source: 'git', commit: f.commit }
const input = (f, upload) => ({ ...from(f, upload), phpVersion: f.version })
const startOf = (f) => f.startCommand.trim()
// A commit of the history stands in the list like the others.
const fromHistory = ({ commit, title, rev, publishedAt }) => ({ id: commit.id, shortId: commit.shortId, message: title, author: 'r' + rev, at: publishedAt, online: false })

// release is a version whose files are gone and that is deployed again. left is
// the check that this tab left, and kept returns what the form remembers of it.
// working checks the files that somebody changed on the page Files & SSH.
// current is the start command that the site has now.
export function updateFiles(c, site, { release, working, left, kept, secret, current = () => site.project.startCommand }) {
  const { source, repository, branch, projectFolder, groups, startCommand = '' } = site.project
  // own is a site with a start command. The version of a Go program is not chosen.
  const own = startsItself(site.type), version = site.type === 1 ? '' : site.project.version, still = site.type === 2
  const form = reactive({ source, repository, branch, projectFolder: insideProject(projectFolder), version: version || (own || still ? '' : '8.5'), file: '', commit: '', ...(own && { type: site.type, startCommand }), ...(site.type === 6 && { packageGroups: (groups || []).join(', ') }),
    // The folder and the choice of the version online, if these files fit them.
    ...(still && { type: 2, root: site.staticConfig?.root || '', customRoot: true, spa: !!site.stored?.runtime?.static?.spa, customSpa: !!site.stored?.runtime?.static }) })
  // named is the command that the last check was asked for. Without one the
  // files start with the command that the site has when they are deployed.
  let pinned = null, reading, named = ''
  const build = (f, upload) => ({ ...from(f, upload), ...chosenVersion(site.type, f.version), ...(named && { startCommand: named }) })
  if (working) form.source = 'working'
  else if (release?.file) form.source = 'files'
  else if (release?.commit) Object.assign(form, { source: 'git', commit: release.commit.id }) && (pinned = fromHistory(release))
  else if (left && ['git', 'files', 'working'].includes(left.form.source)) {
    pinned = left.form.commit || null
    Object.assign(form, { source: left.form.source, commit: pinned?.id || '', file: String(left.form.file || '') })
    if (own && [left.form.version, left.form.startCommand, left.form.named].every((x) => typeof x === 'string')) {
      Object.assign(form, { version: left.form.version, startCommand: left.form.startCommand })
      named = left.form.named
    }
    if (still && typeof left.form.root === 'string') Object.assign(form, { root: left.form.root, spa: left.form.spa === true })
  }
  const m = preparation(c, form, { id: site.id, slot: site.id, input: own ? build : still ? from : input, secret,
    kept: () => ({ ...kept(), source: form.source, file: form.file, ...(own && { version: form.version, startCommand: form.startCommand, named }), ...(still && { root: form.root, spa: form.spa }), commit: m.commits.find((x) => x.id === form.commit) }) })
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
  const { discard, close, check } = m
  Object.assign(m, {
    // The version that was chosen since the check.
    wanted: '',
    // Whether the form has another version or command than the files were checked with.
    stale() { return own && !!m.result && (!!m.wanted && m.wanted !== form.version || startOf(form) !== (named || current())) },
    // Trying again finds the check, but its ZIP is gone. It cannot be checked anew.
    gone() { return form.source === 'files' && !m.upload?.id },
    // Whether a review starts what the form shows. The server writes a command
    // in one way, so the one of the check is compared.
    starts(change) {
      const next = named ? m.result.startCommand : current()
      return !own || next === (change ? change.next : current())
    },
    check() {
      if (own && m.gone()) return
      // Only the connection was lost. The same check goes on.
      if (own && !m.busy && !(m.id && m.error?.code === 'connection')) {
        if (m.wanted) form.version = m.wanted
        named = startOf(form) !== current() && goodStart(site.type, startOf(form)) ? startOf(form) : ''
      }
      return check()
    },
    refreshing: false, refresh: () => commits(true),
    discard() { reading?.abort(); discard() },
    close() { reading?.abort(); close() }
  })
  show([])
  if (left) void m.resume(left)
  else if (working) void m.check()
  if (form.source === 'git') void commits(false)
  return m
}
