// What the server says about the WordPress of a site, and what wordpress.org has
// for it. Names come from plugins and themes of others and are only text.
import { Failure } from './api.ts'
import { asText } from './files.ts'

interface Item { id: string; name: string; version: string; next?: string; active: boolean; directory: boolean; own?: boolean }
const text = (x: unknown): x is string => typeof x === 'string'
const maybe = (x: unknown) => x === undefined || text(x)
const validItem = (x: Item) => !!x && [x.id, x.name, x.version].every(text) && !!x.id && maybe(x.next) && typeof x.active === 'boolean' && typeof x.directory === 'boolean' && (x.own === undefined || typeof x.own === 'boolean')
// The id goes back to the server, so it stays as it is.
const itemRow = (x: Item) => ({ id: x.id, name: asText(x.name, 200) || asText(x.id, 200), version: asText(x.version, 64), next: asText(x.next, 64), active: x.active, source: x.directory, own: !!x.own })

export const modeNames: Record<string, string> = { standard: 'Standard', managed: 'Managed', project: '' }
export const firstInfo = (mode: string) => ({ name: 'WordPress', project: mode === 'project', mode: modeNames[mode], automatic: false, unknown: false, version: '', next: '', checked: '',
  changed: [] as string[], Title: '', Administrator: '', Administrators: [] as string[], Email: '', Multisite: '', Plugins: [] as ReturnType<typeof itemRow>[], Themes: [] as ReturnType<typeof itemRow>[] })
export function wordpressInfo(x: any) {
  if (!x || !Object.hasOwn(modeNames, x.mode) || [x.network, x.updates, x.known, x.checking].some((v) => typeof v !== 'boolean') ||
    [x.version, x.phpVersion, x.title, x.administrator, x.email].some((v) => !text(v)) || !maybe(x.next) || !maybe(x.checkedAt) || !maybe(x.checkError) ||
    ![x.plugins, x.themes].every((list) => Array.isArray(list) && list.every(validItem)) || ![x.changed, x.administrators].every((list) => Array.isArray(list) && list.every(text))) throw new Failure()
  const more = Number.isSafeInteger(x.moreChanged) && x.moreChanged > 0 ? ['and ' + x.moreChanged + ' more'] : []
  return { ...firstInfo(x.mode), automatic: x.updates as boolean,
    // Without its database nobody knows what is active.
    unknown: !x.known, version: asText(x.version, 64), next: asText(x.next, 64), checked: Number.isNaN(Date.parse(x.checkedAt)) ? '' : x.checkedAt as string,
    changed: [...x.changed.map((path: string) => asText(path)), ...more],
    Title: asText(x.title, 200), Administrator: asText(x.administrator, 200),
    // These go back to the server, so they stay as they are.
    Administrators: x.administrators as string[], Email: asText(x.email, 255), Multisite: x.network ? 'Enabled' : 'Disabled',
    Plugins: x.plugins.map(itemRow), Themes: x.themes.map(itemRow) }
}

// Who logs in without a question: the only administrator, or the one that this
// browser remembers, as long as that person is one.
export const loginAs = (names: string[], saved: string) => names.length === 1 ? names[0] : names.includes(saved) ? saved : ''

export function packageRows(x: any) {
  if (!Array.isArray(x?.items) || !x.items.every((p: any) => [p?.id, p?.name, p?.version, p?.author].every(text) && !!p.id && [p.installed, p.tested].every((v) => typeof v === 'boolean') &&
    maybe(p.needsPhp) && maybe(p.needsWordPress) && (p.also === undefined || Array.isArray(p.also) && p.also.every(text)))) throw new Failure()
  return x.items.filter((p: any) => !p.installed).map((p: any) => ({
    id: p.id as string, name: asText(p.name, 200) || p.id, version: asText(p.version, 64), author: asText(p.author, 200), testedHere: p.tested as boolean, source: true,
    php: asText(p.needsPhp, 16), wordpress: asText(p.needsWordPress, 16), requires: (p.also || []) as string[], dependency: (p.also || []).map((id: string) => asText(id, 200)) as string[]
  }))
}
