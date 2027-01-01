// A private site opens only in this browser. Its own page there makes a secret,
// keeps it in a cookie no script can read, and shows only a digest. This page
// approves that digest with its session. Neither side sees the other's secret.
// @ts-ignore The dashboard's own words, in plain JavaScript.
import { siteURL } from '../dashboard/project.js'
import { Failure } from './api.ts'
import type { Send } from './update.ts'

const name = /^site-[a-f0-9]{8}\.localhost$/
export const privateName = (x: unknown) => typeof x === 'string' && name.test(x)

// Undefined in the tunnel. At the public address of the dashboard the same sites
// open below its own name, if that also leads to this server.
let open: boolean | undefined
export function setPublicPreviews(x: unknown) { open = typeof x === 'boolean' ? x : undefined }
const shown = (name: string) => open === undefined ? name : name.replace(/localhost$/, location.hostname)
const originOf = (name: string) => 'https://' + shown(name) + (open === undefined ? ':9443' : '')

const id = /^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/
// Where only this browser opens a site: a private one at its own name, and a
// staging copy or a restored one at the name that its ID gives. Others: nowhere.
type Site = { id: string; name: string; privatePreview?: boolean; staging?: boolean; privateRecovery?: boolean }
export const previewName = (site: Site) => site.privatePreview ? site.name
  : (site.staging || site.privateRecovery) && id.test(site.id) ? 'copy-' + site.id + '.localhost' : ''

export async function reserveAddress(send: Send, signal: AbortSignal) {
  const { address } = await send('address', '', signal, {}) || {}
  signal.throwIfAborted()
  if (!privateName(address)) throw new Failure()
  return address + ':9443'
}

const refusals: Record<string, string> = {
  site_stopped: 'This site is stopped. Start it before you open its preview.',
  deployment_required: 'The private preview is not ready yet. Finish its setup or deploy it first.',
  setup_pending: 'Finish the setup of this site first.',
  preview_tunnel_wordpress: 'The WordPress files of this private site are from before v0.8.1. It opens here after the next change of WordPress, a plugin or a theme. Until then, use the tunnel.'
}
const tunnelOnly = () => 'This private site opens only through the tunnel until *.' + location.hostname + ' points to this server too.'
const noLogin = 'Could not log in to WordPress. Try again, or open wp-admin.'
const failed = 'Could not open the private preview. Try again.'

type Tab = Pick<Window, 'closed' | 'postMessage'>
type Page = Pick<Window, 'addEventListener' | 'removeEventListener'> & { open: (url: string, target: string, features?: string) => Tab | null }

// The one message from the tab this page opened, at the site's own address.
// undefined if the operator closes the tab, or leaves it for five minutes.
function heard(page: Page, tab: Tab, origin: string, every: number) {
  return new Promise<unknown>((resolve) => {
    const end = (x?: unknown) => {
      clearInterval(timer)
      page.removeEventListener('message', listen)
      resolve(x)
    }
    const listen = (e: MessageEvent) => e.source === tab && e.origin === origin && end({ said: e.data })
    const until = Date.now() + 300000
    const timer = setInterval(() => (tab.closed || Date.now() > until) && end(), every)
    page.addEventListener('message', listen)
  })
}

// The site itself, outside the console, without the console's address. A local
// name answers on this port of the server and on no other.
export async function openSite(send: Send, site: Site, page: Page = window, admin = false) {
  const name = previewName(site)
  if (name) return openPreview(send, { id: site.id, name }, page, 500, admin)
  page.open(siteURL(site.name) + (admin ? '/wp-admin/' : ''), '_blank', 'noopener,noreferrer')
  return ''
}

// A pass for one login, for the browser that this digest names.
async function wordpressPass(send: Send, id: string, more: { challenge?: string; user?: string }) {
  const { pass } = await send('wordpress/login', id, AbortSignal.timeout(15000), more) || {}
  if (typeof pass !== 'string' || !/^[\w-]{43}$/.test(pass)) throw new Failure()
  return pass
}

// Logs in to wp-admin without a password. The page there belongs to Keelstead and
// comes before any plugin. It makes a secret for this browser, shows its digest
// and lets go of this page. A private address knows this browser already.
export async function openLogin(send: Send, site: Site, administrator = '', page: Page = window, every = 500) {
  const name = previewName(site), user = administrator ? { user: administrator } : {}
  if (name) return openPreview(send, { id: site.id, name }, page, every, async () => 'login ' + await wordpressPass(send, site.id, user))
  const origin = siteURL(site.name)
  return handOver(page, origin, '/wp-login.php?keelstead=login', every, noLogin, (challenge) => wordpressPass(send, site.id, { challenge, ...user }))
}

// The tab opens during the click, or the browser would block it. It lets go of
// this page before the site itself loads. Returns what went wrong.
export async function openPreview(send: Send, site: { id: string; name: string }, page: Page = window, every = 500, admin: boolean | (() => Promise<string>) = false) {
  if (!privateName(site.name) && site.name !== previewName({ ...site, privatePreview: false, staging: true })) return failed
  if (open === false) return tunnelOnly()
  return handOver(page, originOf(site.name), '/.well-known/keelstead-preview', every, typeof admin === 'function' ? noLogin : failed, async (challenge) => {
    const { address } = await send('open', site.id, AbortSignal.timeout(15000), { challenge }) || {}
    if (address !== shown(site.name)) throw new Failure()
    return typeof admin === 'function' ? admin() : admin ? 'open wp-admin' : 'open'
  })
}

// Opens a page of Keelstead there, hears its digest and answers it.
async function handOver(page: Page, origin: string, path: string, every: number, failed: string, answerTo: (challenge: string) => Promise<string>) {
  const tab = page.open(origin + path, '_blank')
  if (!tab) return 'Your browser blocked the new tab. Allow pop-ups for this page, then try again.'
  const answer: any = await heard(page, tab, origin, every)
  if (!answer) return ''
  try {
    const challenge = answer.said?.challenge
    if (typeof challenge !== 'string' || !/^[\w-]{43}$/.test(challenge)) throw new Failure()
    tab.postMessage(await answerTo(challenge), origin)
    return ''
  } catch (e: any) {
    // The tab closes itself: not every browser lets this page do it any more.
    tab.postMessage('close', origin)
    return e.code === 'preview_tunnel' ? tunnelOnly() : Object.hasOwn(refusals, e.code || '') ? refusals[e.code] : failed
  }
}
