import test from 'node:test'
import assert from 'node:assert/strict'
import {actorLabel,isLast,onSite,scheduleTime,localTime} from '../dashboard/team.js'
import {sampleRights} from '../review/team.js'
import {codeMessage} from '../dashboard/access.js'

test('Only active administrators keep another administrator from being the last',()=>{
  const me={Role:'Administrator',Status:'Active'}
  assert(isLast([me,{...me,Status:'Disabled'}],me))
  assert(!isLast([me,{...me}],me))
  assert.equal(codeMessage('account_disabled'),codeMessage('login'))
})
test('Review rights follow assigned sites, including copies',()=>{
  const person={Role:'Site manager',Sites:['a.test']}
  assert(onSite(person,{stagingOf:{name:'a.test'}}))
  assert(!onSite(person,{name:'b.test'}))
  assert(!sampleRights(person).add)
  assert(sampleRights({...person,Sites:'All sites'}).add)
  assert(!sampleRights({...person,Role:'Viewer'}).deploy)
  assert.equal(actorLabel({actor:'Sam',removed:true}),'Sam (removed)')
})
test('Account time follows summer time while schedules keep their UTC time',()=>{
  assert.equal(scheduleTime('03:30','2027-07-05','Europe/London'),'03:30 UTC · 04:30 your time')
  assert.equal(localTime('2027-01-01T00:00Z','America/New_York'),'2026-12-31 19:00 America/New_York')
})
