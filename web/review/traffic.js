import { reactive } from 'vue'
import { pending } from './pending.js'
export function traffic(site) {
  const m = reactive({
    saved: { basic: false, names: [], cloudflare: false, filter: false, paths: [], exceptions: [] },
    get domains() {
      return site.ops.domains.rows.map((d, i) => ({ name: d.name, proxied: i === 0 && site.id === 101 }))
    },
    get https() {
      return site.ops.routing.history[0].data.https
    },
    get private() {
      return !!site.privatePreview
    },
    staging: !!site.staging,
    bots: ['GPTBot', 'ClaudeBot', 'CCBot', 'Bytespider', 'Scrapy'],
    save({ password, passwords, replace, ...settings }) {
      const refused = password === 'wrong' || passwords.some((p) => !p.password)
      pending(m, () => {
        if (refused) m.error = 'Check the operator password and enter any new visitor passwords again.'
        else {
          m.saved = settings
          m.done = 'Traffic restrictions saved.'
        }
      })
    }
  })
  return m
}
export function networks() {
  const m = reactive({
    changed: true,
    added: ['192.0.2.0/24'],
    removed: ['2001:db8::/32'],
    apply({ password }) {
      const bad = password === 'wrong'
      pending(m, () => {
        if (bad) m.error = 'Check the operator password.'
        else {
          m.changed = false
          m.done = 'Cloudflare networks updated.'
        }
      })
    }
  })
  return m
}
