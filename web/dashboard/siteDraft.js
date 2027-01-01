import { programFor, reserved, packageGroups } from './programs.js'
import { list } from './commands.js'
import {english} from './wordpress.js'
import { writableRows, wordpressFolders } from './project.js'
// Pure form state and validation, shared by the console and the design review.
import { types } from './data.js'
import { nameProblem } from './database.js'
import { upstreamError } from './serving.js'

export const choices = [
  ['PHP', 0, 'Generic PHP, Laravel or WordPress'],
  ['Node.js', 5, 'JavaScript or TypeScript'],
  ['Go', 1, 'Compiled HTTP service'],
  ['Static', 2, 'HTML, CSS or a single-page app'],
  ['Docker', 3, 'A ready-to-run image'],
  ['Reverse proxy', 4, 'Forward to an existing service'],
  ['Python', 6, 'ASGI or WSGI application']
]
const readiness = { 1: 'go', 2: 'static', 3: 'docker', 4: 'proxy', 5: 'node', 6: 'python' }
export function unavailableNote(flow, type) {
  const key = readiness[type]
  return key && !flow[key + 'Ready'] ? flow[key + 'Note'] || 'Not connected yet' : ''
}
export function typeIntroduction(flow) {
  const all = choices.every(([, type]) => !unavailableNote(flow, type))
  if (all) return 'What would you like to host?'
  const names = choices.filter(([, type]) => type === 0 || (readiness[type] && !unavailableNote(flow, type)))
    .map(([name]) => name)
  const ready = names.length === 1 ? 'PHP to deploy from GitHub, a ZIP or a Docker image'
    : new Intl.ListFormat('en-GB', { type: 'disjunction' }).format(names)
  return 'Choose ' + ready + '. Unconnected site types are marked below.'
}
export const sources = { wordpress: 'New WordPress', git: 'Repository', files: 'Upload files', image: 'Docker image', proxy: 'Upstream' }
export const databaseNames = [
  'DATABASE_URL',
  'DB_URL',
  'DB_CONNECTION',
  'DB_HOST',
  'DB_PORT',
  'DB_DATABASE',
  'DB_USERNAME',
  'DB_PASSWORD'
]
export const laravelNames = ['APP_KEY', 'APP_ENV', 'APP_URL', 'LOG_CHANNEL', 'VIEW_COMPILED_PATH']
const bytes = (text) => new TextEncoder().encode(text).length
export const isLaravel = (f) => f.type === 0 && f.preset === 'Laravel'
export const isWordPress = (f) => f.type === 0 && ['WordPress', 'WooCommerce'].includes(f.preset)
export const previewAddress = () => 'site-' + crypto.randomUUID().slice(0, 8) + '.localhost:9443'

// The engine and name belong to sites whose database Keelstead creates.
export const namedDatabase = f => [0,3,5,6].includes(f.type) || (f.type===1 && f.source==='files')
const choosesDatabase = (f) => namedDatabase(f) && f.database && !isWordPress(f)
export function databaseNameProblem(f) {
  const name = choosesDatabase(f) ? f.databaseName.trim() : ''
  const problem = name && nameProblem(name, true)
  return problem ? 'Database name: ' + problem : ''
}

// What Keelstead gives the program itself. The review names only what is saved.
export const programNames = ['NODE_ENV', 'PORT', 'HOST', 'HOSTNAME']
// Sample the names expected from the setup review. Never put values in the summary.
export function suppliedNames(f) {
  if ([2, 4].includes(f.type)) return []
  const names = new Set(f.vars.map((v) => v.name))
  const result = isLaravel(f)
    ? laravelNames.filter((name) => name !== 'APP_KEY' || f.keyMode === 'generate')
    : []
  if (f.type === 5 && f.source === 'files') result.push(...programNames)
  if (f.type === 1 && fromFiles(f)) result.push('PORT','HOST','GOMEMLIMIT')
  if (f.source === 'wordpress') result.push('WORDPRESS_KEY', 'APP_URL')
  if (f.type === 6 && fromFiles(f)) result.push(...programFor(f.type).managed, 'PYTHONUNBUFFERED', 'PYTHONDONTWRITEBYTECODE')
  const keys = namedDatabase(f) && (isWordPress(f) || f.databaseEngine==='mysql') ? [...databaseNames,'DB_SOCKET'] : databaseNames
  if (f.database && !keys.some((name) => names.has(name)))
    result.push(...(namedDatabase(f) ? keys : ['DATABASE_URL']))
  return result.filter((name) => !names.has(name))
}

export function keyError(value) {
  if (/^base64:(?:[A-Za-z0-9+/]{22}==|[A-Za-z0-9+/]{43}=)$/.test(value)) {
    const encoded = value.slice(7)
    const decoded = atob(encoded)
    if ([16, 32].includes(decoded.length) && btoa(decoded) === encoded) return ''
  }
  return 'Enter the original Laravel key, starting with base64: and encoding 32 bytes (16 for AES-128).'
}

export function valueError(name, value) {
  if (/[\r\n]/.test(value)) return name + ' must be on one line.'
  if (value.includes('\0')) return name + ' cannot contain a null character.'
  if (bytes(value) > 16 * 1024) return name + ' exceeds 16 KiB. Use the CLI for longer values.'
  return ''
}

// A site whose files Keelstead checks and runs on its own image.
export const fromFiles = (f) => ([0, 2, 6].includes(f.type) && ['git', 'files'].includes(f.source)) || ([1,5].includes(f.type) && f.source === 'files')

// Keep the draft intact when switching back to a project. New WordPress
// doesn't run the project's commands or accept its variable values.
export function submissionDraft(form) {
  return form.source==='wordpress' ? {...form,vars:[],commandSet:undefined} : form
}

// The creation request. The server accepts exactly these fields. Given is the
// digest of the image, or the check of the files.
export function setupRequest(f, given) {
  f=submissionDraft(f)
  if(f.type===2) return {
    type:'static', preparedId:given, folder:f.root, spa:f.spa,
    ...(f.private?{access:'private',address:f.previewAddress.split(':')[0]}:{access:'public',domain:f.domain}),
    dailyBackup:f.daily?'02:00':''
  }
  const open = f.private ? { access: 'private', address: f.previewAddress.split(':')[0] } : { access: 'public', domain: f.domain }
  if (f.type === 4) return {
    type: 'proxy', ...open, upstream: f.upstream.trim(), ...(given && { upstreamAddress: given }), healthPath: f.health, follow: !!f.follow,
    ...(f.customPreserve && { keepHost: !!f.preserve }), dailyBackup: f.daily ? '02:00' : ''
  }
  const laravel = isLaravel(f)
  const newWordPress = f.source === 'wordpress'
  const plain = ({ text, limit }) => ({ text, limit })
  const saved = f.commandSet && list(f.commandSet)
  return {
    type: f.type === 5 ? 'node' : types[f.type][0].toLowerCase(),
    ...(programFor(f.type) && fromFiles(f) && { startCommand: f.startCommand.trim() }),
    ...(f.type === 0 && { preset: f.preset.toLowerCase() }),
    // Without a command the image starts with its own.
    ...(f.type === 3 && { writableFolders: f.kept.map((path) => ({ path, kind: 'kept', leaveOut: [] })), ...(f.customStart && f.startCommand.trim() && { startCommand: f.startCommand.trim() }) }),
    ...(f.type === 6 && fromFiles(f) && { packageGroups: packageGroups(f.packageGroups), pythonVersion: f.version }),
    ...open,
    ...(newWordPress ? { preparedId: given, wordpress: {
      title: f.wpTitle.trim(), administrator: f.wpAdmin.trim(), email: f.wpEmail.trim(), password: '',
      language: f.wpLanguage === english.value ? '' : f.wpLanguage, mode: f.wpMode.toLowerCase(), network: f.multi
    } } : fromFiles(f)
      ? { preparedId: given, writableFolders: writableRows(f.folders) }
      : { [f.source]: sourceName(f), digest: given }),
    port: Number(f.port),
    healthPath: f.health,
    folder: newWordPress ? '.' : f.root,
    memoryMiB: Number(f.memory),
    database: f.database,
    ...(isWordPress(f) && f.database && { databaseEngine: 'mysql' }),
    ...(choosesDatabase(f) && {
      ...(f.databaseEngine === 'mysql' && { databaseEngine: 'mysql' }),
      ...(f.databaseName.trim() && { databaseName: f.databaseName.trim() })
    }),
    // Saved commands name their own migration.
    migrate: !saved && laravel && f.database && f.migrate,
    ...(saved?.length && {
      commandSet: {
        ...(f.commandSet.fileCommands?{fileCommands:f.commandSet.fileCommands.map(plain)}:{}),migration: f.commandSet.migration.text.trim() ? plain(f.commandSet.migration) : null,
        commands: f.commandSet.commands.map(plain)
      }
    }),
    ...(laravel && {
      encryptionKey: { mode: f.keyMode, ...(f.keyMode === 'existing' && { value: f.keyValue }) }
    }),
    variables: f.vars.map(({ name, value, secret = true, link }) => (link ? { name, value: '', secret: true, link } : { name, value, secret })),
    workers: laravel ? Number(f.workers) : 0,
    scheduler: laravel && f.scheduler,
    dailyBackup: f.daily ? '02:00' : ''
  }
}

// Size the UTF-8 JSON, including escaping. Reserve space for the lookup digest.
export const setupBytes = (f) => bytes(JSON.stringify(setupRequest(f, 'sha256:' + '0'.repeat(64))))

export function siteDraft(previewAddress) {
  return {
    domain: '',
    previewAddress,
    type: null,
    source: 'git',
    repo: '',
    branch: 'main',
    file: '',
    upstream: '',
    image: '',
    preset: 'Generic PHP',
    engine: 'FrankenPHP',
    health: '/health',
    root: '.',
    port: 8080,
    daily: true,
    private: false,
    database: false,
    databaseEngine: 'postgresql',
    databaseName: '',
    migrate: true,
    keyMode: 'generate',
    keyValue: '',
    memory: 512,
    workers: 0,
    scheduler: false,
    vars: [],
    spa: false,
    wpMode: 'Standard',
    wpLanguage: english.value,
    wpTitle: 'My site',
    wpAdmin: 'editor',
    wpEmail: '',
    multi: false
  }
}

// What a form may leave in the browser: no key and no value of a variable.
const extras = { choice: '', repository: '', projectFolder: '', version: '', customPort: false, customHealth: false, customRoot: false, customVersion: false,
  customPreset: false, customFolders: false, customCommands: false, customSpa: false, startCommand: '', customStart: false, packageGroups: '' }
export function harmless(f) {
  const { keyValue, vars, ...rest } = siteDraft('')
  const out = Object.fromEntries(Object.keys({ ...rest, ...extras }).map((key) => [key, f[key]]))
  return JSON.parse(JSON.stringify({ ...out, folders: f.folders, commandSet: f.commandSet, vars: f.vars.map((v) => (v.link ? { name: v.name, link: v.link } : v.name)) }))
}
export function fillAgain(f, saved) {
  const known = { ...siteDraft(''), ...extras }
  for (const [key, value] of Object.entries(known))
    if (key === 'type' ? [0, 1, 2, 5, 6].includes(saved.type) : key !== 'keyValue' && key !== 'vars' && typeof saved[key] === typeof value) f[key] = saved[key]
  f.vars = (Array.isArray(saved.vars) ? saved.vars : []).flatMap((v) =>
    typeof v === 'string' ? [{ name: v, value: '' }]
      : typeof v?.name === 'string' && databaseNames.includes(v.link) ? [{ name: v.name, value: '', link: v.link }] : [])
  f.folders = Array.isArray(saved.folders) ? saved.folders : []
  if (typeof saved.commandSet?.migration?.text === 'string' && Array.isArray(saved.commandSet.commands)) f.commandSet = saved.commandSet
}

export function sourceName(f) {
  return { wordpress: sources.wordpress, git: f.repository??f.repo, files: f.file, image: f.image, proxy: f.upstream }[f.source]?.trim()
}

export function selectPreset(f, preset) {
  f.preset = preset
  if (!isLaravel(f)) {
    f.keyMode = 'generate'
    f.keyValue = ''
  }
  if (!f.customHealth) f.health = isWordPress(f) ? '/wp-login.php' : preset === 'Laravel' ? '/up' : '/health'
  if (isWordPress(f) && fromFiles(f) && !f.customFolders) f.folders = wordpressFolders()
}

export function selectType(f, name, version) {
  const type = choices.find((c) => c[0] === name)?.[1]
  if (type == null) return false
  if (f.choice !== name) {
    Object.assign(f, {
      choice: name,
      multi: false,
      type,
      version: version || (type === 1 ? '' : types[type][3]),
      source: [1,5].includes(type) ? 'files' : type === 4 ? 'proxy' : type === 3 ? 'image' : 'git',
      memory: type === 1 ? 256 : 512,
      database: type === 0,
      root: type === 0 ? 'public' : '.'
    })
    // What was chosen or found for one type says nothing about another one.
    Object.assign(f,{customPreset:false,customRoot:false,customHealth:false,customCommands:false,customVersion:false,customFolders:false})
    delete f.commandSet
    delete f.savedFileCommands
    if(type===4)Object.assign(f,{preserve:false,customPreserve:false,follow:false})
    if(type===3) Object.assign(f,{kept:[],customKept:false,customPort:false,startCommand:'',customStart:false})
    if(type===2) Object.assign(f,{private:false,spa:false,customSpa:false,root:''})
    if(programFor(type)) Object.assign(f,{startCommand:'',customStart:false,packageGroups:''})
    if (!f.customPort) f.port = type === 5 ? 3000 : 8080
    selectPreset(f, 'Generic PHP')
    if(type===4)f.health='/'
  }
  return true
}

export function domainError(domain, validDomain, inUse) {
  if (/(^|\.)localhost(:\d+)?$/i.test(domain))
    return 'Choose a domain outside the temporary preview addresses.'
  if (!validDomain(domain)) return 'Enter a domain like shop.example.com, without https:// or a path.'
  if (inUse(domain)) return 'This domain is already in use. Choose another one.'
  return ''
}
export function validateDraft(f, checkDomain) {
  if (!f.private) {
    f.domain = f.domain.trim().toLowerCase()
    const error = checkDomain(f.domain)
    if (error) return error
  }
  f = submissionDraft(f)
  if (!sourceName(f)) return 'Choose a source for your site.'
  if (f.source === 'proxy') return upstreamError(f.upstream)
  if (f.source === 'wordpress') {
    if (!f.wpTitle.trim()) return 'Enter a site title.'
    if (!/^(?=.*[A-Za-z])[A-Za-z0-9_][A-Za-z0-9 _.@-]{0,59}$/.test(f.wpAdmin.trim())) return 'Use a name with a letter in it, from letters, digits, spaces and _ . @ - for the administrator, up to 60 characters.'
  }
  if (f.source === 'files' && !/\.zip$/i.test(f.file)) return 'Choose a ZIP archive.'
  if (f.source === 'git' && !/^(https:\/\/[^/@\s]+\/)?[\w.-]+\/[\w./-]+$/.test(sourceName(f)))
    return 'Enter a repository URL or owner/repository without credentials.'
  if (f.source === 'git' && ![0,2,6].includes(f.type) && !f.branch.trim()) return 'Enter a branch to deploy.'
  if (f.source === 'image' && !/^[\w./:-]+(:[\w.-]+|@sha256:[a-f0-9]{64})$/.test(sourceName(f)))
    return 'Include an image tag or SHA-256 digest.'
  if (!f.root || f.root.startsWith('/') || f.root.split('/').includes('..'))
    return 'Choose a folder inside the release.'
  if (f.type === 2) return ''
  const program = fromFiles(f) && programFor(f.type)
  const startProblem = program && program.validate(f.startCommand, f.checked)
  if (startProblem) return startProblem
  if (databaseNameProblem(f)) return databaseNameProblem(f)
  if (!f.health.startsWith('/')) return 'Start the health path with /.'
  if (f.vars.length > 500) return 'Add up to 500 variables when creating a site.'
  const names = new Set()
  for (const v of f.vars) {
    if (program && reserved(f.type, v.name)) return program.createHint
    if (v.link && !choosesDatabase(f)) return v.name + ' is filled from the site’s database. Create the database, or remove this variable.'
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(v.name) || (!v.value && !v.link && !v.empty))
      return 'Give each variable a name and a value.'
    if (isLaravel(f) && v.name === 'APP_KEY')
      return 'Remove APP_KEY from variables and use Application encryption key in Advanced settings.'
    if (names.has(v.name)) return v.name + ' is already set.'
    const error = valueError(v.name, v.value)
    if (error) return error
    names.add(v.name)
  }
  if (isLaravel(f) && f.keyMode === 'existing') {
    const error = keyError(f.keyValue)
    if (error) return error
  }
  if (setupBytes(f) > 65536)
    return 'The setup form exceeds 64 KiB. Shorten the values or add some variables later.'
  return ''
}
