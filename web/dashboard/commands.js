import { copy } from './rules.js'
// What the deploy form says when the server names no database for the commands.
// With a database of Keelstead the site has its own connection, or it does not
// use the new database yet. The server does not say which.
export const databaseNote = (listed) =>
  listed
    ? 'This site does not use its Keelstead database now. If it uses its own database connection, Keelstead has no backup of that database.'
    : 'Keelstead has no database for this site. If it uses its own database connection, Keelstead has no backup of that database.'
// Beside a data command that ended well before with the same version.
export const finishedNote = (text, { choose = false, promotion = false }) => 'Already finished for this version: ' + text + '. ' +
  (promotion ? 'Promoting again runs it again.' : 'It runs again with this deployment.' + (choose ? ' Leave it out if it must not run twice.' : ''))
export const laravelMigration = 'php artisan migrate --force'
// The same characters and rules as CommandWords in internal/site/command.go.
// Only a space and a tab separate words, and nothing invisible gets through.
const printable = /^[\p{L}\p{M}\p{N}\p{P}\p{S} \t]*$/u
const maxWords = 128
function split(line) {
  let text = '',
    quote = '',
    escape = false,
    started = false
  const result = []
  for (const c of line) {
    if (escape) {
      // Between double quotes a backslash protects only these four.
      if (quote === '"' && !'"\\$`'.includes(c)) text += '\\'
      text += c
      escape = false
      continue
    }
    if (c === '\\' && quote !== "'") {
      escape = true
      started = true
      continue
    }
    if (quote) {
      if (c === quote) quote = ''
      else text += c
      continue
    }
    if (c === '"' || c === "'") {
      quote = c
      started = true
      continue
    }
    if (c === ' ' || c === '\t') {
      if (started) result.push(text)
      started = false
      text = ''
      continue
    }
    started = true
    text += c
  }
  if (escape || quote) return null
  if (started) result.push(text)
  return result
}
export function words(line) {
  const list = printable.test(line) ? split(line) : null
  return list && list.length <= maxWords ? list : null
}
// The line for words that the server sent, so that the same words come back.
export const quoted = (list) =>
  list.map((w) => (/^[\w@%+=:,./-]+$/.test(w) ? w : "'" + w.replaceAll("'", "'\\''") + "'")).join(' ')
export function lineError({ text, limit }, max, optional = false) {
  if (!text.trim()) return optional ? '' : 'Enter a command.'
  if (/[\0\r\n]/.test(text) || new TextEncoder().encode(text).length > 4096)
    return 'Enter one line up to 4 KiB.'
  if (!printable.test(text)) return 'Use visible characters only, and normal spaces instead of special spaces.'
  const w = split(text)
  if (!w) return 'Close the quote or finish the escape.'
  if (w.length > maxWords) return 'Use up to 128 words.'
  if (!w[0]?.trim()) return 'Enter a program name.'
  if (max && (!Number.isInteger(limit) || limit < 1 || limit > max)) return 'Enter 1 to ' + max + ' minutes.'
  return ''
}
export const line = (text = '', limit = 5) => ({ text, limit, words: words(text) })
export const blankSet = () => ({ migration: line('', 15), commands: [] })
// The same commands and limits, whatever the spaces between the words.
const content = (set) =>
  JSON.stringify([...(set.fileCommands||[]),null,set.migration?.text.trim() ? set.migration : null, ...(set.commands || [])].map((c) => c && [words(c.text) ?? c.text, c.limit]))
// The form after the saved commands were read again. What was typed since the
// last look stays. `sent` holds what this form saved, so that its own change,
// which can end minutes later, is not taken for one of somebody else.
export function commandForm(saved, form) {
  const base = content(saved)
  const fresh = {
    draft: { set: saved.set, ...(saved.fileCommands?{fileCommands:copy(saved.fileCommands)}:{}), commands: copy(saved.commands || []), migration: copy(saved.migration || blankSet().migration) },
    base, sent: [], newer: false
  }
  if (!form) return fresh
  const typed = content(form.draft)
  if (typed === base || (typed === form.base && !form.sent.length)) return fresh
  const sent = form.sent.filter((set) => content(set) !== base)
  if (base !== form.base && sent.length === form.sent.length) return { ...form, newer: true }
  return { draft: { ...form.draft, set: saved.set }, base, sent, newer: false }
}
export function setError(set) {
  if (!set) return ''
  return lineError(set.migration, 60, true) || [...(set.fileCommands||[]),...set.commands].map((c) => lineError(c, 30)).find(Boolean) || ''
}
export const list = (set) =>
  set ? [...(set.fileCommands||[]).map(c=>({...c,fileCommand:true})),...(set.migration?.text.trim() ? [{ ...set.migration, migration: true }] : []), ...set.commands] : []
export const states = {
  waiting: 'Waiting',
  running: 'Running',
  done: 'Done',
  skipped: 'Left out',
  command_failed: 'Failed',
  command_timeout: 'Time limit reached',
  command_unknown: 'Unknown',
  program_missing: 'Program missing'
}
export function tail(text) {
  const bytes = new TextEncoder().encode(text)
  return new TextDecoder().decode(bytes.slice(-65536))
}
