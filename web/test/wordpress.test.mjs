import {test} from 'node:test'
import assert from 'node:assert/strict'
import {generatePassword,changeText,variableNames,wordpressRow} from '../dashboard/wordpress.js'
import {publicNote} from '../dashboard/project.js'
import {applyChanges,wordpressCode} from '../review/wordpress.js'

test('Generated administrator passwords are 24 characters',()=>{
  const value=generatePassword()
  assert.match(value,/^[A-Za-z0-9_-]{24}$/)
  assert.notEqual(value,generatePassword())
})
test('WordPress changes keep a separate version for rollback',()=>{
  const plugin={id:'woocommerce',name:'WooCommerce',version:'11.4.1',next:'11.4.2',active:true}
  const wp={Plugins:[plugin],Themes:[],version:'7.2'}
  const previous=wordpressCode(wp)
  const update={id:plugin.id,action:'Update',group:'Plugins',item:{...plugin}}
  assert.equal(changeText(update),'WooCommerce 11.4.1 → 11.4.2')
  applyChanges(wp,[update,{action:'Add',group:'Plugins',id:'gallery',item:{id:'gallery',name:'Gallery'}}])
  assert.equal(wp.Plugins[0].version,'11.4.2')
  assert.equal(wp.Plugins[1].active,false)
  assert.equal(previous.Plugins[0].version,'11.4.1')
  assert.equal(previous.Plugins.length,1)
})

test('The wp-config review displays variable names only',()=>{
  assert.deepEqual(variableNames([
    'DB_HOST','DB_HOST','DB_USERNAME',13, {name:'DB_PASSWORD',value:'example'},
    "getenv('DB_HOST')", 'DB_PASSWORD=example'
  ]),['DB_HOST','DB_USERNAME'])
  assert.deepEqual(variableNames(null),[])
})

test('Identical titles never merge two plugin folders',()=>{
  const first={id:'media',name:'Gallery',version:'1.0'}
  const second={id:'showcase',name:'Gallery',version:'1.1',next:'2.0'}
  const wp={Plugins:[first,second]}
  const change=action=>({id:second.id,group:'Plugins',item:{...second},action})
  applyChanges(wp,[change('Update'),change('Activate')])
  assert.deepEqual(wp.Plugins.map(p=>p.version),['1.0','2.0'])
  assert(!first.active && second.active)
  applyChanges(wp,[change('Remove')])
  assert.deepEqual(wp.Plugins,[first])
})

test('Runtime settings and folders of WordPress say what is true for it', () => {
  assert.deepEqual(wordpressRow(['Build preset', undefined], { project: false }), ['Build preset', 'WordPress'])
  assert.deepEqual(wordpressRow(['Source', ''], { project: false }), ['Source', 'New WordPress'])
  assert.deepEqual(wordpressRow(['Source', ''], { project: true }), ['Source', ''])
  // Both pages fill what they do not know with a dash.
  assert.deepEqual(wordpressRow(['Build preset', '—'], { project: false }), ['Build preset', 'WordPress'])
  assert.deepEqual(wordpressRow(['Source', '—'], { project: false }), ['Source', 'New WordPress'])
  assert.deepEqual(wordpressRow(['Source', '—'], { project: true }), ['Source', '—'])
  assert.deepEqual(wordpressRow(['Uploads', 'Disabled'], { project: false }), ['Uploads', 'Kept in wp-content/uploads'])
  assert.deepEqual(wordpressRow(['Uploads', 'Disabled'], { project: true }), ['Uploads', 'Disabled'])
  for (const name of ['plugins', 'themes', 'languages']) assert.match(publicNote('wp-content/' + name), /only as part of WordPress/)
  assert.match(publicNote('wp-content/uploads'), /never run/)
})
