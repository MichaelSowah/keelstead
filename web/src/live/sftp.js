// SFTP accounts of a site. A new key and an account that is turned on have a
// review with the password. Everything else happens at once.
import { reactive } from 'vue'
import { Failure } from '../api'
import { rootCommand } from '../files'
import { sftpMessages, upgradeNote } from '../siteMessages'
import { makeKey } from '../sshKey'
import { refusal } from './refusals.js'

const needs = 35, needsStatic = 37 // A static site opens its working copy.
const text = (x) => typeof x === 'string'
const names = (x) => Array.isArray(x) && x.every(text)
const print = (x) => text(x) && /^SHA256:[A-Za-z0-9+/]{43}$/.test(x)
const problem = (code) => code ? sftpMessages[code] || sftpMessages.sftp_failed : ''

export function sftpView(x, still) {
  if (x?.upgradeCommand) return { locked: upgradeNote(x.upgradeCommand, still ? needsStatic : needs), lockCommand: rootCommand(x.upgradeCommand) ? x.upgradeCommand : '', rows: [], homes: [], leftOut: [] }
  if (!text(x?.host) || !Number.isSafeInteger(x.port) || x.fingerprint && !print(x.fingerprint) || !names(x.homes) || !Array.isArray(x.rows) ||
    !x.rows.every((r) => text(r?.username) && text(r.label) && print(r.fingerprint) && text(r.home) && text(r.lastUsed) && typeof r.on === 'boolean')) throw new Failure()
  return {
    locked: '', lockCommand: '', host: x.host, port: x.port, fingerprint: x.fingerprint || '', suggested: x.suggested || '', first: !!x.first, homes: x.homes,
    problem: problem(x.problem), leftOut: names(x.leftOut) ? x.leftOut : [],
    rows: x.rows.map((r) => ({ username: r.username, label: r.label, fingerprint: r.fingerprint, home: r.home, lastUsed: r.lastUsed, on: r.on, problem: problem(r.problem) }))
  }
}

export function siteSftp({ s, c, change, use, read }) {
  function create(site) {
    // Nothing to log in to. A staging copy of a static site gets its files from production.
    if (site.type === 4 || site.type === 2 && site.staging) return
    const still = site.type === 2
    const m = reactive({
      loading: true, readError: '', locked: '', lockCommand: '', host: '', port: 2222, fingerprint: '', suggested: '', first: false, homes: [], rows: [], leftOut: [], problem: '',
      busy: false, error: '', nameError: '', done: '',
      generate: () => makeKey(),
      reset() { if (!m.busy) use(m); m.error = m.nameError = m.done = '' },
      async save({ action, username, home, label, password, publicKey }) {
        if (m.busy) return
        m.nameError = ''
        const failed = (code, text, e) => {
          if (code !== 'username_taken' && e?.field !== 'username') return text
          m.nameError = text
          return ''
        }
        const done = username + ({ 'Add account': ' added.', Edit: ' changed.', Remove: ' removed.', 'Turn on': ' is on.', 'Turn off': ' is off.' }[action] || '')
        const queued = action === 'Add account' ? 'sftp-add' : action === 'Turn on' ? 'sftp-on' : action === 'Edit' && publicKey ? 'sftp-key' : ''
        if (queued) {
          const ok = await change({ id: site.id, ...m.site }, m, {
            action: queued, password, done, failed, selection: { sftp: queued === 'sftp-on' ? { username } : { username, label, home, publicKey } }
          })
          if (ok !== undefined) await load(site, m)
          return
        }
        const mine = use(m)
        Object.assign(m, { busy: true, error: '', done: '' })
        try {
          const x = sftpView(await c.applicationRequest({ Edit: 'sftp/edit', 'Turn off': 'sftp/off', Remove: 'sftp/remove' }[action], site.id, new AbortController().signal,
            action === 'Edit' ? { username, label, home } : { username }), still)
          if (s.login) return
          Object.assign(m, x)
          if (mine()) m.done = done
        } catch (e) {
          if (s.login || !mine()) return
          m.error = failed(e.code, e.status ? refusal(e, 'sftp') : 'The answer did not arrive. The list shows how it is now.', e)
          await load(site, m)
        } finally { if (mine()) m.busy = false }
      }
    })
    return m
  }
  async function load(site, m) {
    try {
      const x = await read(site, 'sftp', 'sftp')
      if (x) Object.assign(m, sftpView(x, site.type === 2), { loading: false, readError: '' })
    } catch { Object.assign(m, { loading: false, readError: 'Could not read the SFTP accounts. Refresh to try again.' }) }
  }
  return { create, load, follow(site, m) { m.site = { name: site.name, rev: site.rev } }, on: (area, page) => area === 'site' && page === 'Files & SSH' }
}
