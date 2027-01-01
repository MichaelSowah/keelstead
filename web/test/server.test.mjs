import test from 'node:test'
import assert from 'node:assert/strict'
import {imageUsage,serverTools,siteStorage} from '../review/server.js'
import {countdown,portRange,overLimit,restartable,siteDiskColumns} from '../dashboard/server.js'

test('disk totals deduplicate within sites and leave shared images in the server total only',()=>{
  const {usage,total}=imageUsage([
    {site:1,id:'shared',gb:3},{site:2,id:'shared',gb:3},
    {site:1,id:'a',gb:4},{site:1,id:'a',gb:4},{site:2,id:'b',gb:5}
  ])
  assert.equal(total,12)
  assert.deepEqual([...usage],[[1,4],[2,5]])
  const sites=[1,2].map(id=>({id,db:[],container:true,php:true}))
  const {images,rows}=siteStorage({sites})
  assert.equal(images,5.4)
  assert.equal(rows[0].Images,1.2)
  assert.equal(rows[0].Total,11.2)
  assert.equal(rows[1].Total,3.45)
  assert.equal(siteDiskColumns.at(-1),'Images')
  assert.equal(overLimit({diskLimit:4,diskUsed:4}),true)
  assert.equal(overLimit({diskLimit:null,diskUsed:4}),false)
})
test('firewall accepts a port or ordered range only',()=>{
  for(const bad of ['','0','1-0','-42','8000-7999','1-65536','123,456','22-'])assert.equal(portRange(bad),undefined)
  assert.deepEqual(portRange('8000-8010'),[8000,8010])
  assert.deepEqual(portRange('22'),[22,22])
})
test('only risky changes need Keep and expire in two minutes',async t=>{
  t.mock.timers.enable({apis:['Date','setInterval'],now:1000})
  const m=serverTools({firewall:[],sites:[]})
  m.changeFirewall('Turn on',{})
  const rule={Action:'Deny',Protocol:'TCP',Port:'8000-8010'}
  m.changeFirewall('Add rule',{rule})
  assert.ok(!m.pending)
  rule.Port='20-22'
  m.changeFirewall('Add rule',{rule})
  t.mock.timers.tick(15000)
  assert.equal(countdown(m.seconds),'1:45')
  t.mock.timers.tick(105000)
  assert.ok(!m.pending)
  assert.equal(m.rules.at(-1).Port,'8000-8010')
  m.changeFirewall('Add rule',{rule})
  await m.settle(true)
  t.mock.timers.tick(121000)
  assert.equal(m.rules.at(-1).Port,'20-22')
  m.changeFirewall('Remove',{rule:m.rules[0]})
  assert.ok(m.pending)
  await m.settle(false)
  assert.equal(m.rules[0].Port,'22')
})
test('service restart is limited to the three Keelstead services',()=>{
  for(const name of ['Keelstead API','Keelstead agent','File transfer'])assert.ok(restartable(name))
  for(const name of ['Caddy','PostgreSQL','MySQL','Docker'])assert.equal(restartable(name),false)
})
test('renaming a destination preserves schedules and prevents removal while in use',async()=>{
  const s={sites:[],firewall:[],schedules:[{Scope:'Server',Destination:'A'}],destinations:[{id:1,Name:'A'}]}
  const m=serverTools(s)
  const destination={id:1,Name:'B'}
  await m.save('Destinations','Test and save',{destination,password:'sample',accessKey:'sample'})
  assert.deepEqual(s.destinations,[destination])
  assert.equal(m.inUse('B'),'Server')
  await m.save('Destinations','Remove',{destination})
  assert.equal(s.destinations.length,1)
})
