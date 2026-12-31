import { pending } from './pending.js'
export function sftp(site, s) {
  const name = site.name
    .split('.')[0]
    .replace(/[^a-z0-9_-]/g, '')
    .slice(0, 24)
  return {
    generate: () => s.ci.generate(),
    host: 'files.example.test',
    port: 2222,
    fingerprint: 'SHA256:reviewServerFingerprint',
    suggested: name + '-files',
    first: site.id === 101,
    rows:
      site.id !== 102
        ? []
        : [
            {
              username: 'media',
              label: 'Laptop',
              fingerprint: 'SHA256:reviewClientFingerprint',
              home: '/uploads',
              lastUsed: '2026-12-29 08:52',
              on: true
            }
          ],
    get homes() {
      if (site.type === 2) return ['/site']
      return (site.disk || [])
        .filter((x) => !x.parent && x.id !== 2 && !x.locked)
        .map((x) => (x.id === 1 ? '/uploads' : '/' + x.name.replace(/^\//, '')))
    },
    save({ action, username, home, label, password, publicKey }) {
      const wrong = password === 'wrong',
        changed = !!publicKey
      pending(this, () => {
        if (wrong) {
          this.error = 'Check your operator password and try again.'
          return
        }
        const row = this.rows.find((r) => r.username === username)
        if (
          action === 'Add account' &&
          (s.sites.some((a) => a.ops?.sftp?.rows.some((r) => r.username === username)) ||
            ['root', 'ubuntu', 'taken'].includes(username))
        ) {
          this.nameError = 'This username already exists on the server.'
          return
        }
        if (action === 'Remove') this.rows.splice(this.rows.indexOf(row), 1)
        else if (action.startsWith('Turn')) row.on = action === 'Turn on'
        else {
          const entry = row || { username, on: true }
          Object.assign(entry, { home, label })
          if (changed) entry.fingerprint = 'SHA256:review' + crypto.randomUUID()
          if (!row) this.rows.push(entry)
        }
        this.first = false
        this.done = username + (action === 'Remove' ? ' removed.' : ' updated.')
      })
    },
    reset() {
      this.done = ''
      this.nameError = ''
      this.error = ''
    }
  }
}
