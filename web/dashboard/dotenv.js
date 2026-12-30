// Reads a .env file the way PHP applications read it, with the rules of
// vlucas/phpdotenv 5. The terminal has the same rules in internal/dotenv,
// where every part is explained. Both are tested with the same cases.
// A note holds a line and a name, never a value.
const blank = /^[ \n\r\t\0\v]+|[ \n\r\t\0\v]+$/g
const trim = (text) => text.replace(blank, '')
const space = (c) => c === ' ' || (c >= '\t' && c <= '\r')
const readable = /^(?:[a-zA-Z0-9_.]+|[\p{Ll}\p{Lu}\p{M}\p{N}_.]+)$/u
const storable = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
// All references of a file may add this many bytes together.
const maxAdded = 256 * 1024
const bytes = (text) => new TextEncoder().encode(text).length
const escapes = { '"': '"', '\\': '\\', $: '$', f: '\f', n: '\n', r: '\r', t: '\t', v: '\v' }

const quotes = (line) => (line.replaceAll('\\\\', '').match(/(?<!\\)"/g) || []).length
// A double quoted value starts here and goes on below.
function opens(line) {
  const at = line.indexOf('="')
  const hash = line.indexOf('#')
  return at >= 0 && (hash < 0 || hash > at) && quotes(line) <= 1
}

export function readEnv(text) {
  const lines = text.replace(/^\ufeff/, '').split(/\r\n|\n|\r/)
  const known = new Map()
  const added = { bytes: 0 }
  const notes = []
  let entries = []
  for (let i = 0; i < lines.length; i++) {
    const start = trim(lines[i])
    if (!start || start[0] === '#') continue
    let last = i
    if (opens(lines[i])) {
      last++
      while (last < lines.length && !quotes(lines[last])) last++
    }
    // A quote that is never closed spoils its own line only.
    if (last === lines.length) last = i
    const note = (name, kind) => notes.push({ line: i + 1, last: last + 1, name, kind })
    const { name, value, cut, missing, kind } = entry(lines.slice(i, last + 1).join('\n'), known, added)
    if (kind) {
      last = i
      note('', kind)
      continue
    }
    known.set(name, value)
    if (!storable.test(name)) note('', 'name')
    else {
      if (entries.some((x) => x.name === name)) {
        entries = entries.filter((x) => x.name !== name)
        note(name, 'repeated')
      }
      if (/[\r\n]/.test(value)) note(name, 'multiline')
      else {
        entries.push({ name, value, line: i + 1 })
        if (cut) note(name, 'cut')
        if (missing) note(name, 'unresolved')
      }
    }
    i = last
  }
  return { entries, notes }
}

function entry(text, known, added) {
  const at = text.indexOf('=')
  let name = trim(at < 0 ? text : text.slice(0, at))
  if (at < 0 || !name) return { kind: 'unreadable' }
  if (name.length > 6 && name.startsWith('export') && space(name[6])) name = name.slice(6).replace(/^[ \t\n\r\v\f]+/, '')
  if (name.length > 2 && name[0] === name.at(-1) && (name[0] === '"' || name[0] === "'")) name = name.slice(1, -1)
  if (!readable.test(name)) return { kind: 'name' }
  const right = text.slice(at + 1)
  const read = scan(trim(right))
  if (!read || read.value.includes('\0')) return { kind: 'unreadable' }
  let { value } = read
  const cut = read.cut && (value !== '' || right[0] === '#')
  let missing = false
  // From the right, so that a reference may hold another one.
  for (const mark of read.marks.reverse()) {
    const found = /^\$\{([a-zA-Z0-9_.]+)\}/.exec(value.slice(mark))
    if (!found) continue
    if (!known.has(found[1])) {
      missing = true
      continue
    }
    const more = known.get(found[1])
    added.bytes += bytes(more)
    if (added.bytes > maxAdded) return { kind: 'large' }
    value = value.slice(0, mark) + more + value.slice(mark + found[0].length)
  }
  return { name, value, cut, missing, kind: '' }
}

function scan(text) {
  const marks = []
  let value = ''
  let state = 'start'
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (state === 'start' || state === 'plain') {
      if (c === '#') return { value, marks, cut: true }
      if (state === 'start' && c === "'") state = 'single'
      else if (state === 'start' && c === '"') state = 'double'
      else if (state === 'start' && space(c)) {
        for (; i < text.length && space(text[i]); i++) value += text[i]
        i--
        state = 'plain'
      } else if (space(c)) state = 'after'
      else {
        if (c === '$') marks.push(value.length)
        value += c
        state = 'plain'
      }
    } else if (state === 'single') {
      if (c === "'") state = 'after'
      else value += c
    } else if (state === 'double') {
      if (c === '"') state = 'after'
      else if (c === '\\') state = 'escape'
      else {
        if (c === '$') marks.push(value.length)
        value += c
      }
    } else if (state === 'escape') {
      if (!Object.hasOwn(escapes, c)) return null
      value += escapes[c]
      state = 'double'
    } else if (c === '#') return { value, marks, cut: false }
    else if (!space(c)) return null
  }
  return ['single', 'double', 'escape'].includes(state) ? null : { value, marks, cut: false }
}

// A value that names the computer it was written on, or a name that only
// works there: localhost, http://app.test, a database on 127.0.0.1.
export function ownComputer(value) {
  return value.split(',').some((v) => {
    v = v.trim()
    if (v.includes('://')) {
      v = v.slice(v.indexOf('://') + 3).split(/[/?#]/, 1)[0]
      v = v.slice(v.lastIndexOf('@') + 1)
    }
    const port = /^(\[[^\]]*\]|[^:]*):[^:]*$/.exec(v)
    v = (port ? port[1] : v).replace(/^[[\]]+|[[\]]+$/g, '').toLowerCase()
    if (v === '::1') return true
    if (!v || /[ \t@/:]/.test(v)) return false
    return /^127(\.(\d|[1-9]\d|1\d\d|2[0-4]\d|25[0-5])){3}$/.test(v) || v === 'localhost' || v === 'host.docker.internal' || /\.(test|local|localhost)$/.test(v)
  })
}
