export const digits = (text) => text.replace(/ /g, '')
export const validCode = (text) => /^[0-9]{6}$/.test(digits(text))
export function submitted(event) {
  const form = event.currentTarget
  const data = Object.fromEntries(new FormData(form))
  if ('code' in data) data.code = digits(data.code)
  for (const field of form.querySelectorAll('[type=password],[name=code]')) field.value = ''
  return data
}
export function codeMessage(code, seconds, time) {
  if (code === 'code_used') return 'This code was already used. Wait for the next one: ' + seconds + ' s.'
  if (code === 'clock_wrong')
    return 'Server time: ' + time + ' UTC. If your phone shows another time, codes will not work.'
  if (code === 'setup_expired') return 'This code is too old. Run keelstead operator setup-code on the server.'
  if (code === 'setup_invalid') return 'This code is wrong or was used.'
  if (['login','disabled','account_disabled'].includes(code)) return 'The password or code is not correct.'
  return code
}
export function waitMessage(s) {
  const n = Math.floor(s / 60),
    rest = s % 60
  return (
    'Too many attempts. Try again in ' +
    [n && n + ' minute' + (n === 1 ? '' : 's'), rest && rest + ' s'].filter(Boolean).join(' ') +
    '.'
  )
}
