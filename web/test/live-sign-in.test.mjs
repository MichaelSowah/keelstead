import assert from 'node:assert/strict'
import { afterEach, beforeEach, mock, test } from 'node:test'
import { nextTick, reactive, ref } from 'vue'
import { createSignIn } from '../src/live/signIn.js'

// The waiting password is forgotten by a timer.
beforeEach(() => mock.timers.enable({ apis: ['setTimeout', 'Date'] }))
afterEach(() => mock.timers.reset())

function setup(twoFactor = true, emailLogin = false) {
  const sent = [], s = reactive({ login: true, codeStep: false })
  const c = {
    session: ref(false), canLogin: ref(true), busy: ref(false), twoFactor: ref(twoFactor),
    refused: ref(''), notice: ref(''), password: ref(''), code: ref(''), email: ref(''), emailLogin: ref(emailLogin),
    login() {
      sent.push([...(emailLogin ? [c.email.value] : []), c.password.value, c.code.value])
      c.password.value = c.code.value = c.refused.value = c.notice.value = ''
      c.canLogin.value = false
      c.busy.value = true
    }
  }
  // As the console: a new challenge first, then the reason, then not busy.
  const refuse = async (reason) => {
    await nextTick()
    c.notice.value = reason
    c.canLogin.value = true
    c.refused.value = reason
    c.busy.value = false
    await nextTick()
  }
  return { s, c, sent, refuse, ...createSignIn({ c, s }) }
}

test('the code has a screen of its own, and both are sent together', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  assert.deepEqual([t.s.codeStep, t.sent], [true, []])
  t.submit({ code: '123456' })
  assert.deepEqual(t.sent, [['pw', '123456']])
  assert.equal(t.s.codeStep, true)
  t.c.session.value = true
  await nextTick()
  assert.equal(t.s.codeStep, false)
})

test('a wrong code needs only a new code', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '111111' })
  await t.refuse('login')
  assert.equal(t.s.codeStep, true)
  t.submit({ code: '222222' })
  assert.deepEqual(t.sent, [['pw', '111111'], ['pw', '222222']])
})

test('Back forgets the password and the message', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '111111' })
  await t.refuse('login')
  t.back()
  assert.deepEqual([t.s.codeStep, t.c.notice.value, t.c.refused.value], [false, '', ''])
  t.submit({ password: 'other' })
  t.submit({ code: '222222' })
  assert.deepEqual(t.sent[1], ['other', '222222'])
})

test('without two-factor login there is one screen', async () => {
  const t = setup(false)
  t.submit({ password: 'pw' })
  assert.deepEqual([t.s.codeStep, t.sent], [false, [['pw', '']]])
  await t.refuse('login')
  assert.equal(t.s.codeStep, false)
})

test('two-factor login turned on meanwhile asks for the code', async () => {
  const t = setup(false)
  t.submit({ password: 'pw' })
  t.c.twoFactor.value = true
  await t.refuse('code_required')
  assert.deepEqual([t.s.codeStep, t.c.notice.value], [true, ''])
  t.submit({ code: '123456' })
  assert.deepEqual(t.sent[1], ['pw', '123456'])
})

test('two-factor login turned off meanwhile returns to the password', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '123456' })
  t.c.twoFactor.value = false
  await t.refuse('login')
  assert.equal(t.s.codeStep, false)
})

test('a lost connection and five minutes forget the password', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '123456' })
  await nextTick()
  assert.equal(t.s.codeStep, true)
  t.c.busy.value = false
  await nextTick()
  assert.equal(t.s.codeStep, false)
  const u = setup()
  u.submit({ password: 'pw' })
  mock.timers.tick(5 * 60000 - 1)
  assert.equal(u.s.codeStep, true)
  mock.timers.tick(1)
  assert.deepEqual([u.s.codeStep, u.c.notice.value], [false, 'Enter your password again.'])
})

test('the time limit says so also after a wrong code', async () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '111111' })
  await t.refuse('login')
  mock.timers.tick(5 * 60000)
  assert.deepEqual([t.s.codeStep, t.c.refused.value, t.c.notice.value], [false, '', 'Enter your password again.'])
})

test('a computer that slept past the limit sends nothing', () => {
  const t = setup()
  t.submit({ password: 'pw' })
  // The clock went on, the timer did not.
  mock.timers.setTime(5 * 60000)
  t.submit({ code: '123456' })
  assert.deepEqual([t.s.codeStep, t.sent, t.c.notice.value], [false, [], 'Enter your password again.'])
})

test('the code screen never sends the password without a code', () => {
  const t = setup()
  t.submit({ password: 'pw' })
  t.submit({ code: '' })
  assert.deepEqual([t.s.codeStep, t.sent], [true, []])
})

test('with an email the password goes first, and a refusal asks for the code', async () => {
  const t = setup(true, true)
  t.submit({ email: 'ama@example.com', password: 'pw' })
  assert.deepEqual([t.s.codeStep, t.sent], [false, [['ama@example.com', 'pw', '']]])
  await t.refuse('login')
  // Whether the password was right stays open.
  assert.deepEqual([t.s.codeStep, t.c.notice.value], [true, ''])
  t.submit({ code: '123456' })
  assert.deepEqual(t.sent[1], ['ama@example.com', 'pw', '123456'])
  await t.refuse('login')
  assert.deepEqual([t.s.codeStep, t.c.refused.value], [true, 'login'])
})

test('with an email and nobody with two-factor login there is one screen', async () => {
  const t = setup(false, true)
  t.submit({ email: 'ama@example.com', password: 'pw' })
  await t.refuse('login')
  assert.deepEqual([t.s.codeStep, t.c.refused.value], [false, 'login'])
})
