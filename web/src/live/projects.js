// What the sites from files share: access secrets for GitHub and for Composer
// packages. A token lives only as long as the request that saves it.
import { reactive, watch } from 'vue'
import { request } from '../api'
import { accessRows } from '../files'
import { filesStep, upgradeNote } from '../siteMessages'
import { secretDialog } from './secrets.js'

const same = (a, b) => a.toLowerCase() === b.toLowerCase()

export function siteProjects({ s, c, go }) {
  let reading, work, shown = 0
  const p = reactive({
    github: [], composer: [], loading: false, error: '', locked: '', lockCommand: '', dialog: null,
    // Without two-factor login the server does not use a saved token.
    secret: (owner) => !!s.access?.enabled && p.github.some((r) => same(r.owner, owner)),
    load, open, submit,
    source: (site, fields) => site.ops.source.save(fields),
    async addVariables(site, names) {
      await go('Settings', site, 'Environment')
      s.flow.editVariable(site, undefined, false, names)
    }
  })
  s.projects = p

  const names = {
    get name() { return p.dialog?.kind === 'github' ? 'Check the owner. It is the first part of owner/name.' : 'Enter the host without https:// or a path.' },
    username: 'Check the user name. It can have up to 255 characters and no colon.',
    token: 'Check the token. It must be one line of up to 4 KiB.',
    invalid: 'Check these fields and try again.',
    access_exists: 'name_taken',
    not_found: 'This entry no longer exists. Close this window and refresh.',
    two_factor_required: 'Turn on two-factor login first.'
  }
  const secrets = secretDialog({ c, s, dialog: () => p.dialog, texts: names, errors: ['pending_approval', 'token_refused'] })

  function forget() {
    work?.abort()
    secrets.forget()
    shown++
  }
  watch(() => s.login, (login) => {
    if (!login) return
    reading?.abort()
    forget()
    Object.assign(p, { github: [], composer: [], loading: false, error: '', locked: '', lockCommand: '', dialog: null })
  }, { flush: 'sync' })
  // The page closes the dialog by itself.
  watch(() => p.dialog, (d) => { if (!d) forget() }, { flush: 'sync' })
  watch(() => !s.login && s.area === 'server' && s.page === 'Settings' && s.tab === 'Integrations', (on) => { if (on) void load() }, { immediate: true })

  async function load() {
    reading?.abort()
    const flight = reading = new AbortController()
    p.loading = !p.github.length && !p.composer.length
    try {
      const { command, ...rows } = accessRows(await request('server/access', flight.signal))
      if (flight.signal.aborted) return
      Object.assign(p, rows, { error: '', locked: upgradeNote(command, filesStep), lockCommand: command })
    } catch (e) {
      if (flight.signal.aborted) return
      p.error = 'Could not read the access secrets. ' + (e.message || '')
      c.lookupFailure(e)
    } finally {
      if (reading === flight) p.loading = false
    }
  }

  // A check names the owner or the host that needs a secret. It may have one.
  async function open(kind, name = '', only = false, action = 'add', row) {
    forget()
    const turn = shown
    if (name && !row) {
      await load()
      if (turn !== shown || s.login) return
      row = p[kind].find((r) => same(r.owner || r.host, name))
    }
    p.dialog = { kind, name, onlyHost: row ? row.onlyHost : only, action: row && action === 'add' ? 'replace' : action, row,
      locked: p.locked, lockCommand: p.lockCommand, busy: false, error: '', done: '', seconds: 0, serverTime: '' }
  }

  async function submit(kind, action, { id, owner, host, username, token, password, code, onlyHost }) {
    const d = p.dialog
    if (!d || d.busy) return
    const flight = work = new AbortController()
    Object.assign(d, { busy: true, error: '' })
    const kept = { ...(action === 'add' ? { kind, name: owner || host } : { credentialId: id }), ...(action !== 'remove' && !onlyHost && username && { username }) }
    try {
      const saved = await secrets.change(d, { action: 'access-' + action, kept, token: action === 'remove' || onlyHost ? undefined : token, password, code }, flight.signal)
      if (!saved) return
      d.done = action === 'remove' ? 'Access removed.' : 'Access saved.'
      void load()
    } catch (e) {
      if (!flight.signal.aborted && p.dialog === d) secrets.explain(d, e)
    } finally {
      d.busy = false
    }
  }
}
