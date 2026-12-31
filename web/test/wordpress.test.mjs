import {test} from 'node:test'
import assert from 'node:assert/strict'
import {generatePassword,changeText,variableNames} from '../dashboard/wordpress.js'
import {applyChanges,wordpressCode} from '../review/wordpress.js'

test('Generated administrator passwords are 24 characters',()=>{
  const value=generatePassword()
  assert.match(value,/^[A-Za-z0-9_-]{24}$/)
  assert.notEqual(value,generatePassword())
})
test('WordPress changes keep a separate version for rollback',()=>{
  const plugin={name:'WooCommerce',version:'11.4.1',next:'11.4.2',active:true}
  const wp={Plugins:[plugin],Themes:[],version:'7.2'}
  const previous=wordpressCode(wp)
  const update={action:'Update',group:'Plugins',item:{...plugin}}
  assert.equal(changeText(update),'WooCommerce 11.4.1 → 11.4.2')
  applyChanges(wp,[update,{action:'Add',group:'Plugins',item:{name:'Gallery'}}])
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
