// SPDX-License-Identifier: AGPL-3.0-only
const assert = require('node:assert/strict')

// The access panel sits in the middle and the page fits the window. Both
// broke on wide windows when the signed-in layout's rail margin applied.
async function centered(p) {
  const size = p.viewportSize()
  for (const [width,height] of [[1920,1080],[1366,886],[1050,800],[390,844]]) {
    await p.setViewportSize({width,height})
    const seen = await p.evaluate(()=>{
      const middle = (...list) => {
        const boxes = list.map(e=>e.getBoundingClientRect())
        return (Math.min(...boxes.map(b=>b.left)) + Math.max(...boxes.map(b=>b.right))) / 2
      }
      const panel = document.querySelector('.authPanel'), page = document.documentElement
      return {
        panel:middle(panel)-page.clientWidth/2, brand:middle(...panel.querySelector('.brand').children)-page.clientWidth/2,
        scroll:page.scrollHeight-innerHeight, source:!!document.querySelector('.review-mark'), text:document.body.innerText
      }
    })
    assert(Math.abs(seen.panel)<=1 && Math.abs(seen.brand)<=2, width+' off centre '+JSON.stringify(seen))
    assert(seen.scroll<=0 && seen.source, width+' scrolls '+JSON.stringify(seen))
    assert.doesNotMatch(seen.text,/Reading…/)
  }
  await p.setViewportSize(size)
}

module.exports = async function session({ctx,base,site,report}) {
  const p = await ctx.newPage()
  p.setDefaultTimeout(6000)
  const endpoint = '**/api/v1/session'
  const deep = base + site + '?from=refresh#routing'
  // Install before Vue. Looking only at the final screenshot misses a
  // password form that mounted and disappeared during the same frame.
  await p.addInitScript(() => {
    const auth = '#auth-password,#auth-title,.login'
    const shell = '.topbar,.ksRail,.workSpace,.dialog'
    const seen = window.startup = { auth:false, focus:false, shell:false, frames:0 }
    function sample(node) {
      if (node.nodeType !== 1) return
      if (node.matches(auth) || node.querySelector(auth)) seen.auth = true
      if (node.matches(shell) || node.querySelector(shell)) seen.shell = true
    }
    new MutationObserver(records => {
      for (const record of records) record.addedNodes.forEach(sample)
    }).observe(document,{childList:true,subtree:true})
    document.addEventListener('focusin',e => {
      if (e.target.closest(auth)) seen.focus = true
    },true)
    requestAnimationFrame(function frame() {
      sample(document.documentElement)
      seen.frames++
      requestAnimationFrame(frame)
    })
  })
  const neutral = async () => {
    await p.getByText('Checking session…',{exact:true}).waitFor()
    await p.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))))
    const seen = await p.evaluate(()=>window.startup)
    assert(seen.frames >= 2 && !seen.auth && !seen.focus && !seen.shell, JSON.stringify(seen))
    assert.equal(await p.title(),'Keelstead · Operator console')
  }
  const hold = async (action, layout) => {
    let release
    const blocked = new Promise(resolve=>{ release=resolve })
    await p.route(endpoint, async route => {
      await blocked
      await route.continue()
    }, {times:1})
    try {
      await action()
      await neutral()
      if (layout) {
        await centered(p)
        await p.screenshot({path:'/results/'+report.browser+'-checking.png'})
      }
    } finally { release() }
  }
  const verified = async selector => {
    await p.locator(selector).first().waitFor()
    const seen = await p.evaluate(()=>window.startup)
    assert(!seen.auth && !seen.focus && seen.shell, JSON.stringify(seen))
  }
  try {
    for (const width of [1366,390]) {
      await p.setViewportSize({width,height:850})
      await hold(()=>p.goto(base+'/environments'),width===1366)
      await verified('.siteItem')
      await hold(()=>p.reload())
      await verified('.siteItem')
      await hold(()=>p.goto(deep))
      await verified('.workSpace')
      assert.equal(p.url(), deep)
      await hold(()=>p.reload())
      await verified('.workSpace')
      assert.equal(p.url(), deep)
      await p.goBack()
      await verified('.siteItem')
      report.routes.push('session-reload-'+width)
    }
    const invalid = {csrfToken:'fixture',expiresAt:new Date(Date.now()+60000).toISOString()}
    let attempt = 0
    const answer = (status,body) => r => status ? r.fulfill({status,json:body}) : r.abort()
    // One lost answer or a short pause: the page opens by itself.
    for (const [status,body] of [[0],[503,{}],[429,{retryAfterSeconds:1}]]) {
      await p.route(endpoint,answer(status,body),{times:1})
      const target = base + site + '?attempt=' + (++attempt) + '#routing'
      await p.goto(target)
      await verified('.workSpace')
      assert.equal(await p.locator('.sessionGate').count(),0)
      assert.equal(p.url(), target)
    }
    // An outage that lasts, a longer pause and a wrong answer offer a retry.
    for (const [status,body] of [[0],[503,{}],[401,{}],[429,{retryAfterSeconds:6}],
      [200,invalid],[200,{...invalid,authenticated:'false'}],[200,{...invalid,authenticated:false,csrfToken:''}]]) {
      const refuse = answer(status,body)
      await p.route(endpoint,refuse,[401,429].includes(status)?{times:1}:{})
      // Changing only the fragment would keep the existing document.
      const target = base + site + '?attempt=' + (++attempt) + '#routing'
      await p.goto(target)
      const retry = p.locator('.sessionGate button')
      await retry.waitFor({timeout:10000})
      await p.unroute(endpoint,refuse)
      const seen = await p.evaluate(()=>window.startup)
      assert(!seen.auth && !seen.focus && !seen.shell, JSON.stringify(seen))
      if (status===429) assert(await retry.isDisabled())
      await retry.click({timeout:10000})
      await verified('.workSpace')
      assert.equal(p.url(), target)
    }
    report.routes.push('session-failures-and-retry')
    // A cached page must lock immediately and recheck even in dark mode.
    await p.setViewportSize({width:1366,height:886})
    await p.goto(base+site)
    await verified('.overview')
    await p.getByRole('button',{name:'Account',exact:true}).click()
    await p.getByRole('button',{name:'Dark mode',exact:true}).click()
    await p.keyboard.press('Escape')
    await p.locator('html.night').waitFor()
    await hold(()=>p.evaluate(async()=>{
      dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true}))
      await new Promise(resolve=>requestAnimationFrame(resolve))
      window.startup.shell = false
      dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true}))
    }))
    await verified('.overview')
    report.routes.push('session-restored-dark')
    // Deliver a delayed success after a sibling tab locks this page.
    await p.route(endpoint, async r=>{
      await p.evaluate(async()=>{
        const other = new BroadcastChannel('keelstead-operator')
        other.postMessage('logout')
        other.close()
      })
      await p.getByText('Signed out in another tab.').waitFor()
      await r.continue()
    },{times:1})
    await p.reload()
    await p.getByText('Signed out in another tab.').waitFor()
    await p.waitForTimeout(150)
    const seen = await p.evaluate(()=>window.startup)
    assert(!seen.auth && !seen.focus && !seen.shell)
    report.routes.push('session-lock-wins')
  } finally { await p.close() }
}
module.exports.centered = centered

// After a wrong password the server names a wait, which grows with each one. The
// long one for wrong codes does not hold for a password alone.
let until = 0
module.exports.wait = ({code,retryAfterSeconds}) => { if (retryAfterSeconds && code !== 'code_throttled') until = Math.max(until,Date.now()+retryAfterSeconds*1000) }
module.exports.rest = async () => {
  const pause = ms => new Promise(done => setTimeout(done,ms))
  await pause(200) // The answer reaches this listener after the page.
  await pause(Math.max(0,until-Date.now()))
}

// The account of an older server has no email. The first sign-in asks for a name
// and an email once, and every later one needs that email.
let email = 'owner@example.com', named = false
module.exports.changed = value => { email = value }
module.exports.email = async p => { if (named) await p.locator('#auth-email').fill(email) }
module.exports.complete = async (p, check) => {
  await p.locator('.workSpace,#auth-name').first().waitFor()
  if (!await p.locator('#auth-name').count()) return
  assert(!named,'asked for the name again')
  assert.equal(await p.locator('#auth-password').count(),0)
  await check?.('complete-account')
  await p.locator('#auth-name').fill('Esi Owner')
  await p.locator('#auth-email').fill(email)
  await p.getByRole('button',{name:'Save',exact:true}).click()
  named = true
}
