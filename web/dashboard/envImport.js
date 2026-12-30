// What becomes of a pasted .env file: one row for every variable that can be
// saved, and what to look at. Nothing here is sent or kept.
import { ownComputer, readEnv } from './dotenv.js'
import { databaseNames, keyError, laravelNames, valueError } from './siteDraft.js'

export const maxVariables = 512
// The server accepts this much for one import, written as JSON.
export const maxImport = 97 * 1024

const databases = { postgresql: ['PGSQL', 'POSTGRES', 'POSTGRESQL', 'PG'], mysql: ['MYSQL'] }
const parts = {
  HOST: 'DB_HOST', PORT: 'DB_PORT', DATABASE: 'DB_DATABASE', NAME: 'DB_DATABASE', DB: 'DB_DATABASE',
  USERNAME: 'DB_USERNAME', USER: 'DB_USERNAME', PASSWORD: 'DB_PASSWORD', PASS: 'DB_PASSWORD', URL: 'DATABASE_URL'
}
const connection = new RegExp(
  '^(?:(?:DB|DATABASE)(?:_(' + Object.values(databases).flat().join('|') + '))?|(' + Object.values(databases).flat().join('|') + '))_(' + Object.keys(parts).join('|') + ')$'
)
export const reserved = /^(PGHOST|PGUSER|PGPASSWORD|PGDATABASE|PGPORT|PGSERVICE|PGSERVICEFILE)$/

// The variable of the site's own database that says the same as this one, such
// as DB_HOST for DB_PGSQL_HOST. The standard names themselves are not links.
export function linkFor(name, engine) {
  const found = connection.exec(name)
  if (!found || !databases[engine] || databaseNames.includes(name)) return ''
  const own = found[1] || found[2]
  return !own || databases[engine].includes(own) ? parts[found[3]] : ''
}

const left = {
  unreadable: () => 'This is not a line of a .env file.',
  name: () => 'A name needs letters, numbers and underscores, and starts with a letter or an underscore.',
  large: () => 'The names that this line refers to make its value too long.',
  multiline: (name) => name + ' has more than one line, which a variable cannot hold.'
}
const remarks = {
  repeated: 'Set more than once. The last one counts.',
  cut: 'The value ends at the #. Put it in quotes to keep the rest.',
  unresolved: 'Refers to a name that is not set above it.'
}

// saved are the variables that the site or the form has. supplied are the names
// that Keelstead sets. engine is empty without a database. adding is the form
// for a new site, where Laravel's key has a field of its own. asked are the only
// names that a form can take.
export function importRows(text, { saved = [], supplied = [], managed = [], engine = '', laravel = false, adding = false, asked } = {}) {
  const { entries, notes } = readEnv(text)
  const rows = entries.filter((e) => !asked || asked.includes(e.name)).map(({ name, value, line }) => {
    const old = saved.find((v) => v.name === name)
    const row = {
      name, value, line, type: old && !old.secret && !adding ? 'Setting' : 'Secret', old: !!old, locked: !!old?.secret, link: linkFor(name, engine), key: false, adding,
      own: ownComputer(value), blocked: '', use: true, notes: []
    }
    const problem = valueError(name, value)
    if (reserved.test(name) || managed.includes(name)) row.blocked = 'Managed by Keelstead.'
    else if (problem) row.blocked = problem
    else if (laravel && name === 'APP_KEY') {
      row.locked = true
      if (keyError(value)) row.blocked = 'Not a valid Laravel key.'
      else if (!adding) {
        row.use = false
        row.notes.push('Another key can make encrypted data unreadable.')
      }
      else {
        row.key = true
        row.notes.push('Goes to Application encryption key.')
      }
    } else if (!asked && (supplied.includes(name) || laravel && laravelNames.includes(name))) {
      row.use = false
      row.notes.push('Keelstead sets this.')
    }
    if (row.blocked) row.use = false
    // Nobody should lose a saved value to a blank line.
    const clears = !!old && !adding && !value && !row.link && !row.blocked
    if (clears) {
      row.use = false
      row.notes.push('Empty in this file. Tick it to clear the saved value.')
    } else if (old) row.notes.push(adding ? 'Replaces the value in this form.' : 'Replaces the saved value.')
    for (const n of notes) if (n.name === name && remarks[n.kind]) row.notes.push(remarks[n.kind])
    row.attention = clears || row.own || notes.some((n) => n.name === name && remarks[n.kind]) || !!row.blocked
    return row
  })
  return { rows, left: notes.filter((n) => left[n.kind]).map((n) => 'Line ' + n.line + ': ' + left[n.kind](n.name)) }
}

export const linked = (row, connect) => !!(connect && row.link)
// Connect is off, so a blank line would clear what is saved.
const blanks = (row, connect) => row.link && row.old && !row.value && !row.adding && !linked(row, connect)
export function rowNotes(row, connect) {
  if (row.blocked) return [row.blocked]
  if (blanks(row, connect)) return ['Empty in this file. It clears the saved value.']
  if (linked(row, connect)) return [...row.notes.filter((n) => !Object.values(remarks).includes(n))]
  return [...row.notes, ...(row.own ? ['Points to your own computer.'] : [])]
}
export const needsAttention = (row, connect) => !!blanks(row, connect) || row.attention && !(linked(row, connect) && !row.blocked)

// What the server saves. A linked variable has no value of its own.
export function importRequest(rows, connect) {
  return rows.filter((r) => r.use && !r.blocked).map((r) => ({
    name: r.name,
    kind: linked(r, connect) || r.type === 'Secret' ? 'secret' : 'setting',
    mode: r.old ? 'replace' : 'add',
    ...(linked(r, connect) ? { link: r.link } : { value: r.value })
  }))
}
export function importProblem(variables, count) {
  if (!variables.length) return 'Choose at least one variable.'
  if (count + variables.filter((v) => v.mode === 'add').length > maxVariables) return 'A site can have ' + maxVariables + ' variables.'
  if (new TextEncoder().encode(JSON.stringify({ variables, restart: true })).length > maxImport)
    return 'These variables are too large to import at once. Untick some and import them afterwards.'
  return ''
}
