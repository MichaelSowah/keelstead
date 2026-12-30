import { watch } from 'vue'

// Signing in with a code takes two screens and one request. The server judges
// the password and the code together, so that nobody learns that a password
// alone was right. Until the code is there, the password waits here.
const patience = 5 * 60000

export function createSignIn({ c, s }) {
  let kept = '', timer
  function forget() {
    clearTimeout(timer)
    kept = ''
    s.codeStep = false
  }
  function ask() {
    c.refused.value = c.notice.value = ''
    s.codeStep = true
    clearTimeout(timer)
    timer = setTimeout(() => {
      if (!s.codeStep) return
      forget()
      if (s.login) c.notice.value = 'Enter your password again.'
    }, patience)
  }
  function submit({ password, code }) {
    if (!c.canLogin.value || c.busy.value || c.session.value) return
    if (!s.codeStep) {
      kept = password || ''
      if (c.twoFactor.value) return ask()
    }
    c.password.value = kept
    c.code.value = code || ''
    c.login()
  }
  function back() {
    forget()
    c.refused.value = c.notice.value = ''
  }
  watch([c.session, c.canLogin, c.busy, c.refused, c.twoFactor], () => {
    if (c.session.value) return forget()
    if (c.busy.value) return
    if (!c.canLogin.value) return forget()
    if (c.twoFactor.value && kept && c.refused.value === 'code_required') return ask()
    if (!s.codeStep || !c.twoFactor.value) forget()
  })
  return { submit, back }
}
