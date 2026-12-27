export const laravelMigration = 'php artisan migrate --force'
export function words(line) {
  let text = '',
    quote = '',
    escape = false,
    started = false
  const result = []
  for (const c of line) {
    if (escape) {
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
    if (/\s/.test(c)) {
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
export function lineError({ text, limit }, max, optional = false) {
  if (!text.trim()) return optional ? '' : 'Enter a command.'
  if (/[\0\r\n]/.test(text) || new TextEncoder().encode(text).length > 4096)
    return 'Enter one line up to 4 KiB.'
  const w = words(text)
  if (!w) return 'Close the quote or finish the escape.'
  if (!w[0]) return 'Enter a program name.'
  if (max && (!Number.isInteger(limit) || limit < 1 || limit > max)) return 'Enter 1 to ' + max + ' minutes.'
  return ''
}
export const line = (text = '', limit = 5) => ({ text, limit, words: words(text) })
export const blankSet = () => ({ migration: line('', 15), commands: [] })
export function setError(set) {
  if (!set) return ''
  return lineError(set.migration, 60, true) || set.commands.map((c) => lineError(c, 30)).find(Boolean) || ''
}
export const list = (set) =>
  set ? [...(set.migration?.text.trim() ? [{ ...set.migration, migration: true }] : []), ...set.commands] : []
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
