// Run against the review build using offline.cjs. No network or application services.
const assert=require('node:assert/strict')
const engines=require('./offline.cjs')
const engine=process.argv[2]||'chromium'
const selected=process.argv[3]
async function run(b,width,colorScheme,screen) {
  const p=await b.newPage({viewport:{width,height:840},colorScheme})
  p.setDefaultTimeout(6500)
  const errors=[]
  p.on('pageerror',e=>{errors.push(e.message);console.error(e.message)})
  p.on('requestfailed',r=>errors.push(r.url()))
  const nav=async path=>{await p.goto('http://localhost:9445/#/'+path);await p.waitForTimeout(160)}
  const button=(name,r=p)=>r.getByRole('button',{name,exact:true}).first()
  const press=async(name,r)=>{const t=button(name,r);await t.press('Enter')}
  const see=text=>p.getByText(text,{exact:typeof text==='string'}).first().waitFor()
  const field=(name,r=p)=>r.getByLabel(name,{exact:true}).first()
  const dialog=p.locator('form.taskDialog')
  const narrow=async()=>assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'Overflow at '+p.url())
  const add=async kind=>{
    await nav('sites')
    await press('Add site')
    await p.locator('.types button').filter({hasText:kind}).press('Enter')
  }
  const auth=async()=>field('Operator password',dialog).fill('sample')
  const privateSite=()=>p.getByRole('button',{name:/Only me for now/}).press('Enter')
  try{
    if(screen==='wordpress'){
      await add('PHP')
      await press('New WordPress')
      await see('Keelstead gets the newest WordPress from wordpress.org.')
      await press('Generate')
      const password=field('Administrator password')
      assert.equal((await password.inputValue()).length,24)
      await press('Show')
      assert.equal(await password.getAttribute('type'),'text')
      await press('Hide')
      await privateSite()
      assert(await p.getByRole('checkbox',{name:'Enable multisite'}).isDisabled())
      await see('A network needs a domain.')
      await narrow()
      await password.fill('sample-only-123456')
      await press('Create private preview')
      await see('Installing WordPress')
      await button('Open wp-admin').waitFor({timeout:15000})
      assert(await button('Log in to WordPress').isDisabled())
      assert(!await p.evaluate(()=>[location.href,document.body.innerHTML,JSON.stringify(history.state),JSON.stringify(localStorage),JSON.stringify(sessionStorage)].join('').includes('sample-only-123456')))
      await press('Open wp-admin')
      await see('wp-admin')
      await nav('site/105/settings')
      const wp=p.locator('#wordpress')
      await wp.waitFor()
      await narrow()
      await press('Set a new password',wp)
      await press('Generate',dialog)
      await auth()
      await press('Save changes',dialog)
      await dialog.waitFor({state:'hidden'})
      await wp.getByRole('radio',{name:/Managed/}).press('Space')
      await press('Change',wp)
      await see('These files were changed')
      await auth()
      await press('Save changes',dialog)
      await dialog.waitFor({state:'hidden'})
      await press('Update',wp.getByRole('region',{name:'Plugins'}))
      await press('Review',wp)
      await see('WooCommerce 11.4.1 → 11.4.2')
      await narrow()
      await press('Deploy')
      await wp.waitFor()
      await press('Add',wp.getByRole('region',{name:'Plugins'}))
      await see(/It needs PHP 8.6/)
      await narrow()
      await press('Choose')
      await press('Review',wp)
      await see('Activate it')
      await press('Try in staging')
      await see(/Copies the whole database/)
      await p.keyboard.press('Escape')
      await add('PHP')
      await press('Upload files')
      await p.locator('input[type=file]').first().setInputFiles({
        name:'wordpress-password.zip',mimeType:'application/zip',buffer:Buffer.from('example')
      })
      await see('Remove ZIP')
      await press('Check files')
      await see(/wp-config.php:25/)
      await see(/Your project brings its own WordPress/)
      assert.equal(await field('Administrator password').count(),0)
      await narrow()
    }
    await narrow()
    assert.deepEqual(errors,[])
    console.log(engine,width,colorScheme,screen,'passed')
  }catch(e){
    console.error(p.url(),(await p.locator('body').innerText()).slice(-950))
    throw e
  }finally{await p.close()}
}
;(async()=>{
  const b=await engines[engine].launch(engine==='chromium'?{channel:'chrome'}:{timeout:18000})
  try {
    const modes=[[1366,'light'],[390,'dark'],[390,'light'],[1366,'dark']]
    for(const [width,mode] of modes.slice(0,Number(process.argv[4])||4))
      for(const screen of selected?[selected]:['wordpress'])await run(b,width,mode,screen)
  }finally{await b.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
