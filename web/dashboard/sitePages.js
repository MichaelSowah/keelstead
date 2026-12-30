// The pages of a site. The tab row shows the names first and then the icons.
// Staging has no tab: the switch beside the site's name opens it.
export const iconTabs = { Logs: 'scroll-text', Backups: 'rotate-ccw-clock', Settings: 'settings' }

export const addressPart = (name) => name.toLowerCase().replaceAll(' & ', '-').replaceAll(' ', '-')

export function siteTabs(site) {
  return [
    'Overview',
    'Deployments',
    'Domains',
    ...(site?.container ? ['Database', 'Environment', 'Workers & Cron'] : []),
    ...(site?.type === 4 ? [] : [site?.type===2?'Files':'Files & SSH']),
    ...Object.keys(iconTabs)
  ]
}
export const sitePages = (site) => [...siteTabs(site), 'Staging']

// Pages that have moved. Their old names and links still work.
const moved = new Map([
  ['Domains & SSL', { page: 'Domains', part: '' }],
  ['Routing', { page: 'Domains', part: 'Routing' }]
])
export const pageNamed = (name) => moved.get(name) || { page: name, part: '' }
export const addressOf = (name) => addressPart(pageNamed(name).part || pageNamed(name).page)
export function pageOf(address, site) {
  // The existing file reader uses the same internal page and URL for both tabs.
  if (site?.type===2 && ['files','files-ssh'].includes(address)) return {page:'Files & SSH',part:''}
  const old = [...moved.keys()].find((name) => addressPart(name) === address)
  if (old) return moved.get(old)
  return { page: sitePages(site).find((name) => addressPart(name) === address) || 'Overview', part: '' }
}

// Where the two sides of the switch lead, each as a page and its site. The
// staging page of the production site compares both and promotes.
export function siteSwitch(site, page) {
  const production = site.staging ? site.stagingOf || null : site
  return {
    staging: !!site.staging || page === 'Staging',
    production: production && [page === 'Staging' ? 'Overview' : page, production],
    copy: ['Staging', production || site]
  }
}
// The staging page belongs to the production site, but its switch says Staging.
export const tabTarget = (site, page) => (page === 'Staging' && site.stage?.id ? { id: site.stage.id } : site)

// Never saved, or the newest backup failed. Undefined is not read yet.
export const backupsNeedAttention = (site) => site.age === null || site.backupFailed === true
