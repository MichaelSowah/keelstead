import test from 'node:test'
import assert from 'node:assert/strict'
import {panelAccess} from '../review/panelAccess.js'
test('A public address works without extra protection. Failed checks leave only the tunnel',async()=>{
  const m=panelAccess(()=>true)
  const fields={domain:'panel.example.com',password:'sample-secret'}
  m.failure='Certificate'
  await m.save('Turn on',fields)
  assert.equal(m.step,'Certificate')
  assert(!m.on)
  m.failure=''
  await m.save('Turn on',fields)
  assert(m.on&&!m.basic&&!m.networks.length)
  await m.save('Turn off',{})
  assert(!m.on&&m.command)
  assert(!JSON.stringify(m).includes(fields.password))
})
