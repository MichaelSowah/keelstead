export const sections = [
  [
    'Workspace',
    [
      ['Overview', 'layout-dashboard'],
      ['Applications', 'layers'],
      ['Staging', 'git-branch'],
      ['Deployments', 'rocket'],
      ['Databases', 'database'],
      ['Backups', 'cloud-upload'],
      ['Jobs', 'list-checks']
    ]
  ],
  [
    'Server',
    [
      ['Monitoring', 'activity'],
      ['Services', 'boxes'],
      ['Runtimes', 'braces'],
      ['Storage', 'hard-drive'],
      ['Security', 'shield-check']
    ]
  ],
  [
    'Administration',
    [
      ['Users & roles', 'users'],
      ['Activity log', 'history'],
      ['Integrations', 'blocks'],
      ['Settings', 'settings-2']
    ]
  ]
]
export const siteSections = [
  [
    'Application',
    [
      ['Overview', 'layout-dashboard'],
      ['Deployments', 'rocket'],
      ['Staging', 'git-branch'],
      ['Domains & SSL', 'globe'],
      ['Logs', 'scroll-text']
    ]
  ],
  [
    'Configuration',
    [
      ['Settings', 'settings-2'],
      ['Environment', 'braces'],
      ['Routing', 'route'],
      ['Cache', 'zap'],
      ['Security', 'shield-check'],
      ['SSH & SFTP', 'terminal']
    ]
  ],
  [
    'Data & processes',
    [
      ['Databases', 'database'],
      ['Files', 'folder'],
      ['Workers', 'cpu'],
      ['Cron jobs', 'clock'],
      ['Backups', 'cloud-upload']
    ]
  ]
]
export const typeIndex = { php: 0, go: 1, static: 2, docker: 3, proxy: 4, node: 5 }
export const types = [
  ['PHP', 'code-xml', 'FrankenPHP · PHP-FPM', '8.4'],
  ['Go', 'braces', 'Compiled HTTP service', '1.26'],
  ['Static', 'file-code-2', 'HTML or SPA bundle', 'Caddy'],
  ['Docker', 'container', 'Digest-pinned image', 'OCI'],
  ['Reverse proxy', 'network', 'Approved HTTP upstream', 'Caddy'],
  ['Node.js', 'hexagon', 'Server-rendered app', '24'],
  ['Python', 'binary', 'ASGI or WSGI', '3.14'],
  ['WordPress', 'panels-top-left', 'Managed PHP preset', '8.4']
]
export const marks = ['layers', 'braces', 'triangle', 'box', 'feather', 'orbit', 'hexagon', 'binary']
export const versions = {
  PHP: ['8.5', '8.4', '8.3', '8.2'],
  WordPress: ['8.5', '8.4', '8.3'],
  Go: ['1.26', '1.25'],
  'Node.js': ['24', '22'],
  Python: ['3.14', '3.13']
}
export const rows = [
  ['northline.app', 0, 36, 14, 4, 'Checkout improvements'],
  ['api.northline.app', 1, 18, 28, 2, 'Update API handlers'],
  ['foundry.studio', 2, 24, 76, 0, 'Publish new portfolio'],
  ['dispatch.io', 3, 8, 180, 4, 'Update image digest'],
  ['journal.studio', 7, 42, 390, 2, 'WordPress update'],
  ['proxy.foundry.studio', 4, 4, 2900, 0, 'Change upstream']
]
export const servers = [
  ['Caddy', 'Web server', '2.11.9', '96 MB'],
  ['PostgreSQL', 'Database', '16.11', '622 MB'],
  ['Docker Engine', 'Containers', '29.10.2', '282 MB'],
  ['Keelstead agent', 'Job processing', '0.3.5', '41 MB'],
  ['Keelstead API', 'Management', '0.3.5', '27 MB'],
  ['Redis', 'Cache', '8.2', '105 MB'],
  ['Varnish', 'HTTP cache', '7.7', '—']
]
export const metrics = [
  ['CPU usage', 'cpu', '23.8', '%', '4 vCPUs', 0],
  ['Memory', 'memory-stick', '3.42', 'GB', '8 GB', 1],
  ['Disk usage', 'hard-drive', '48.6', 'GB', '160 GB', 2],
  ['Load average', 'activity', '0.82', '', '1 minute', 3]
]
export const presets = ['Generic PHP', 'Laravel', 'Symfony', 'WordPress', 'WooCommerce', 'Drupal']
export const schedule = [
  'Every minute',
  'Every 5 minutes',
  'Every 15 minutes',
  'Hourly',
  'Every 6 hours',
  'Daily',
  'Weekly',
  'Monthly',
  'Custom'
]
export const statuses = [
  'Running',
  'Healthy',
  'Verified',
  'Active',
  'Succeeded',
  'Installed',
  'Ready',
  'Enabled',
  'Issued',
  'Completed',
  'Private',
  // The live off-host recovery states.
  'Download confirmed',
  'On mounted storage'
]
export const about = {
  Applications: 'Manage production sites and their private environments.',
  Staging: 'Test a release in isolation before moving production traffic.',
  Deployments: 'Review versions, deploy a release or roll back application code.',
  Databases: 'Manage databases, roles and connections.',
  Backups: 'Recovery points, automated schedules and off-site destinations.',
  Jobs: 'Follow operations across the server and review interrupted work.',
  Monitoring: 'Resource usage on prod-01, sampled every minute.',
  Services: 'Manage the services running on this server.',
  Runtimes: 'Choose the versions available for new builds and staging tests.',
  Storage: 'Disk usage, persistent files and retained site data.',
  Security: 'Manage network policies and operator access.',
  'Users & roles': 'Grant access to specific sites and review operator permissions.',
  'Activity log': 'Changes, approvals and sign-ins in UTC.',
  Integrations: 'Manage connections to external services.',
  Settings: 'Server identity, panel preferences and recovery settings.',
  'Domains & SSL': 'Hostnames and HTTPS certificates.',
  Logs: 'Inspect application, access and worker output.',
  Environment: 'Runtime configuration is separate from release images.',
  Routing: 'Manage Caddy rules for this environment.',
  Cache: 'Control response caching and invalidation.',
  'SSH & SFTP': 'Manage application access and public key references.',
  Files: 'Browse persistent uploads and read-only release files.',
  Workers: 'Scale background processes and inspect the single scheduler.',
  'Cron jobs': 'Run recurring tasks in the active release.'
}
export const units = ['PHP', 'Go', 'Node.js', 'Python', 'WordPress']
export const privateOps =
  'In Keelstead this operation requires the local administrator CLI. Run it on the server.'
export const badges = {
  Applications: 'v0.3.8',
  Deployments: 'v0.3.8',
  Jobs: 'v0.3.8',
  'Activity log': 'v0.4',
  'Users & roles': 'v0.4',
  Monitoring: 'v0.3.8',
  Runtimes: 'v0.4',
  Files: 'Concept',
  'SSH & SFTP': 'Concept',
  Cache: 'Concept',
  Integrations: 'Concept',
  Services: 'Concept',
  Storage: 'Concept'
}
