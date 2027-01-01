// What the signed-in person may do. The server decides this for every request, in
// internal/agent/rights.go. The page uses the same names, so that it does not ask
// for what will be refused.
export const allRights = ['sites.see', 'logs.read', 'sites.operate', 'files.change', 'staging.look', 'staging.change', 'sites.publish',
  'sites.configure', 'wordpress.manage', 'audit.read', 'sites.add', 'sites.source', 'server.manage'] as const
export type Right = typeof allRights[number]

// Reads of a site, by what follows its ID. Without an entry, everybody who sees
// the site can read it.
const siteReads: [RegExp, Right][] = [
  [/^(logs|cron\/[^/]+\/runs)$/, 'logs.read'],
  [/^(sources|files|commands|folders|cron|cache|rollback\/preview)$/, 'sites.operate'],
  [/^(backups|catalogue)$/, 'files.change'],
  [/^staging$/, 'staging.look'],
  [/^(domains|protection|routing(\/versions\/\d+)?)$/, 'sites.publish'],
  [/^(settings|databases|processes|ci\/access|sftp)$/, 'sites.configure'],
  [/^wordpress$/, 'wordpress.manage']
]
const otherReads: Record<string, Right> = { 'server/audit': 'audit.read', 'server/ci': 'sites.configure', 'server/settings': 'sites.operate' }

// The right that a read needs, or '' for none.
export function readRight(path: string): Right | '' {
  const [name] = path.split('?')
  if (Object.hasOwn(otherReads, name)) return otherReads[name]
  if (/^(server|team)(\/|$)/.test(name)) return 'server.manage'
  const part = name.match(/^environments\/[^/]+\/(.+)$/)?.[1]
  return part && siteReads.find(([shape]) => shape.test(part))?.[1] || ''
}

// Unknown before the session is read. Then the server alone decides.
let own: readonly string[] | null = null
export function setRights(rights: readonly string[] | null) { own = rights }
export const may = (right: Right | '') => !right || !own || own.includes(right)

// The same in the words of the dashboard.
const manage = ['Names and certificates', 'SSH & SFTP', 'Schedules', 'Restore', 'Commands', 'Build settings', 'Worker groups', 'Scheduler', 'Security', 'IP and bot rules',
  // Needs the saved settings of the site, which only those who change them can read.
  'Runtime']
export function dashboardRights(rights: readonly string[]) {
  const has = (right: Right) => rights.includes(right)
  const hidden: [string, Right][] = [['Logs', 'logs.read'], ['Files & SSH', 'files.change'], ['Backups', 'files.change'], ['Workers & Cron', 'sites.operate'],
    ['Staging', 'staging.look'], ['Environment', 'sites.configure'], ['Database', 'sites.configure']]
  return {
    server: has('server.manage'), manage: has('sites.configure'), deploy: has('sites.operate'), add: has('sites.add'), audit: has('audit.read'),
    readOnly: !has('sites.operate'),
    // The server sends only the own sites, so there is nothing left to leave out.
    sites: 'All sites',
    hiddenTabs: hidden.filter(([, right]) => !has(right)).map(([tab]) => tab),
    blockedPanels: has('sites.configure') ? [] : manage
  }
}
