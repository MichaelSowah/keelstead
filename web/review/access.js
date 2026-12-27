import { reactive } from 'vue'
const now = () => new Date().toISOString().slice(11, 19)
export function sampleAccess(s) {
  const a = reactive({
    enabled: false,
    since: null,
    rows: [],
    dialog: null,
    warning: false,
    retryAfter: 0,
    open(kind, row) {
      a.dialog = { kind, row, error: '', busy: false, done: '' }
      if (['replace', 'add'].includes(kind) && !a.enabled) a.dialog.error = 'two_factor_required'
      if (a.upgrade)
        Object.assign(a.dialog, {
          error: 'upgrade_required',
          command: 'keelstead inventory upgrade --to=31 --backup=FULL_BACKUP_ID'
        })
    },
    close() {
      a.dialog = null
    },
    submit(kind, { id, registry, owner, username, token, password, code }) {
      const d = a.dialog
      if (d.busy) return
      const refused = token === 'refused' || username === 'refused'
      const wrong = password === 'wrong'
      d.busy = true
      d.error = ''
      setTimeout(() => {
        if (a.dialog !== d) return
        d.busy = false
        if (wrong || (code && code !== '123456')) {
          d.seconds = 18
          d.serverTime = now()
          d.error = wrong
            ? 'login'
            : code === '111111'
              ? 'code_used'
              : code === '222222'
                ? 'clock_wrong'
                : 'login'
          return
        }
        const date = new Date().toISOString()
        if (kind === 'enable') {
          a.dialog = { kind: 'verify', key: 'SAMPLE KEY FOR REVIEW', otpauth: '', serverTime: now() }
          return
        }
        if (kind === 'verify') {
          a.enabled = true
          a.since = date
          delete d.key
          delete d.otpauth
          d.done = 'Two-factor login is on. Other sessions were signed out.'
        } else if (kind === 'disable') {
          if (a.rows.length) {
            d.error = 'credentials_stored'
            d.names = a.rows.map((r) => [r.registry, r.owner].filter(Boolean).join('/'))
            return
          }
          a.enabled = false
          a.since = null
          d.done = 'Two-factor login is off.'
        } else if (kind === 'password') {
          d.done = 'Password changed.'
          a.warning = false
        } else if (kind === 'remove') {
          a.rows = a.rows.filter((r) => r.id !== id)
          d.done = 'Credential removed.'
        } else {
          if (refused) {
            d.error = registry + ' did not accept this user name and token. Nothing was saved.'
            return
          }
          if (a.rows.some((r) => r.id !== id && r.registry === registry && r.owner === owner)) {
            d.error = 'This path already has a credential. Choose Replace.'
            return
          }
          const row = {
            id: id || crypto.randomUUID(),
            registry,
            owner,
            username,
            createdAt: date,
            lastCheck: 'ok',
            sites: d.row?.sites || []
          }
          a.rows = [row, ...a.rows.filter((r) => r.id !== id)]
          d.done = 'Credential saved.'
        }
      }, 420)
    },
    image(value) {
      const [registry, ...path] = String(value || '').split('/')
      const row = a.rows
        .filter((r) => r.registry === registry && (!r.owner || path.join('/').startsWith(r.owner + '/')))
        .sort((x, y) => y.owner.length - x.owner.length)[0]
      if (!row && (registry !== 'ghcr.io' || path[0] === 'demo') && !value?.includes('/private/')) return null
      const status = !a.enabled
        ? 'two_factor_required'
        : !row
          ? 'image_private'
          : row.lastCheck === 'refused'
            ? 'credential_refused'
            : 'ok'
      return {
        status,
        registry,
        owner: row?.owner,
        row: row || { registry, owner: path.length > 1 ? path[0] : '' }
      }
    },
    allowed(value) {
      return ['ok', undefined].includes(a.image(value)?.status)
    },
    use(value, site) {
      const r = a.image(value)?.row
      if (r?.sites && !r.sites.includes(site.name)) r.sites.push(site.name)
    },
    login(code) {
      if (!a.enabled) return true
      if (code === '123456') {
        s.authFailure = ''
        return true
      }
      if (code === '000000' || code === '111111') {
        a.retryAfter = code === '000000' ? 900 : 18
        s.authFailure = code === '111111' ? 'code_used' : ''
        const t = setInterval(() => {
          if (--a.retryAfter <= 0) {
            clearInterval(t)
            s.authFailure = ''
          }
        }, 1000)
      } else s.authFailure = 'login'
      a.warning = true
      return false
    }
  })
  return a
}
