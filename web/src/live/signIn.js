import { watch } from 'vue'

// Signing in with a code takes two screens and one request. The server judges
// the password and the code together, so that nobody learns that a password
// alone was right. Until the code is there, the password waits here.
//
// With emails, only the person knows who needs a code. So the password goes first,
// and after a refusal the page asks for the code. The server cannot say more without
// telling a stranger that the password was right.
const patience = 5 * 60000

export function createSignIn({ c, s }) {
  let kept = '', email = '', deadline = 0, timer
  function forget() {
    clearTimeout(timer)
    kept = email = ''
    s.codeStep = false
  }
  function expire() {
    forget()
    c.refused.value = ''
    if (s.login) c.notice.value = 'Enter your password again.'
  }
  function ask() {
    c.refused.value = c.notice.value = ''
    s.codeStep = true
    deadline = Date.now() + patience
    clearTimeout(timer)
    timer = setTimeout(() => s.codeStep && expire(), patience)
  }
  function submit({ email: address, password, code }) {
    if (!c.canLogin.value || c.busy.value || c.session.value) return
    if (s.codeStep) {
      // A timer stands still while the computer sleeps. The clock does not.
      if (Date.now() >= deadline) return expire()
      if (!code) return
    } else {
      kept = password || ''
      email = address || ''
      if (c.twoFactor.value && !c.emailLogin.value) return ask()
    }
    c.email.value = email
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
    if (c.twoFactor.value && kept && (c.refused.value === 'code_required' || c.refused.value === 'login' && c.emailLogin.value && !s.codeStep)) return ask()
    if (!s.codeStep || !c.twoFactor.value) forget()
  })
  return { submit, back }
}
