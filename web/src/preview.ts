// A private site opens only in this browser. Its own page there makes a secret,
// keeps it in a cookie no script can read, and shows only a digest. This page
// approves that digest with its session. Neither side sees the other's secret.
import { Failure } from './api.ts'
import type { Send } from './update.ts'

const name = /^site-[a-f0-9]{8}\.localhost$/
export const privateName = (x: unknown) => typeof x === 'string' && name.test(x)

export async function reserveAddress(send: Send, signal: AbortSignal) {
  const { address } = await send('address', '', signal, {}) || {}
  signal.throwIfAborted()
  if (!privateName(address)) throw new Failure()
  return address + ':9443'
}

const refusals: Record<string, string> = {
  site_stopped: 'This site is stopped. Start it before you open its preview.',
  deployment_required: 'The private preview is not ready yet. Finish its setup or deploy it first.'
}
const failed = 'Could not open the private preview. Try again.'

type Tab = Pick<Window, 'closed' | 'postMessage'>
type Page = Pick<Window, 'addEventListener' | 'removeEventListener'> & { open: (url: string, target: string) => Tab | null }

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

// The tab opens during the click, or the browser would block it. It lets go of
// this page before the site itself loads. Returns what went wrong.
export async function openPreview(send: Send, site: { id: string; name: string }, page: Page = window, every = 500) {
  if (!privateName(site.name)) return failed
  const origin = 'https://' + site.name + ':9443'
  const tab = page.open(origin + '/.well-known/keelstead-preview', '_blank')
  if (!tab) return 'Your browser blocked the new tab. Allow pop-ups for this page, then try again.'
  const answer: any = await heard(page, tab, origin, every)
  if (!answer) return ''
  try {
    const challenge = answer.said?.challenge
    if (typeof challenge !== 'string' || !/^[\w-]{43}$/.test(challenge)) throw new Failure()
    const { address } = await send('open', site.id, AbortSignal.timeout(15000), { challenge }) || {}
    if (address !== site.name) throw new Failure()
    tab.postMessage('open', origin)
    return ''
  } catch (e: any) {
    // The tab closes itself: not every browser lets this page do it any more.
    tab.postMessage('close', origin)
    return Object.hasOwn(refusals, e.code || '') ? refusals[e.code] : failed
  }
}
