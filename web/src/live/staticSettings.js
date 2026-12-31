// The start page of a static site, its SPA fallback and its page for missing
// addresses. Saving always starts a new version of the same files.
import { reactive } from 'vue'
import { staticClosed } from '../../dashboard/staticSite.js'
import { removedVersions } from '../files'

const keys = ['indexFile', 'spa', 'notFound']
export function siteStatic({ s, curr, change, use }) {
  function create(site) {
    if (site.type !== 2) return
    // Versions whose files go with this change, once the page has named them.
    let named = ''
    const m = reactive({
      loading: true, busy: false, error: '', done: '',
      // What the site has now comes with every read of it.
      get current() { return curr.value?.id === site.id ? curr.value.stored?.runtime?.static : undefined },
      get readError() {
        const now = curr.value
        if (m.loading || m.current || now?.id !== site.id) return ''
        return staticClosed(now) || (now.ops?.source?.loading || !now.rev ? '' : 'Could not read these settings. Refresh to try again.')
      },
      reset() { if (!m.busy) use(m); m.error = m.done = named = '' },
      async save(values) {
        const now = curr.value
        if (now?.id !== site.id || !m.current) return
        const next = Object.fromEntries(keys.map((k) => [k, values[k]]))
        let removes = ''
        await change(now, m, {
          action: now.staging ? 'stage-runtime' : 'runtime', selection: { static: next }, done: 'The new version is online.',
          accept(plan) {
            if (!keys.every((k) => plan.static?.[k] === next[k])) return false
            removes = removedVersions(plan).map((r) => 'r' + r.rev).join(', ')
            return removes === named
          },
          failed: (code, text) => code !== 'stale_plan' ? text : removes !== named && (named = removes)
            ? 'This also removes the files of ' + removes + '. You can no longer roll back to them. Save again to go on.'
            : 'This site changed. Nothing was done. Check these settings and try again.'
        })
      }
    })
    return m
  }
  return { create, follow(site, m) { m.loading = false } }
}
