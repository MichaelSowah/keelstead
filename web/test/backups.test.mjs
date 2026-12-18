import test from 'node:test'
import assert from 'node:assert/strict'
import { clearIntents, finished, loadIntent, matches, parseIntent, saveIntent, submitBackup } from '../src/backups.ts'

const id = '11111111-1111-4111-8111-111111111111'
const key = '22222222-2222-4222-8222-222222222222'
const jobId = '33333333-3333-4333-8333-333333333333'
const item = {key, environmentId:id, revision:0}

test('recovery requires a complete identity, supports revision zero and accepts no other fields', () => {
  assert.deepEqual(parseIntent(JSON.stringify(item), id), item)
  for (const change of [{revision:-1},{revision:1.1},{revision:'1'},{revision:null},
    {revision:2**53},{environmentId:key},{key:'bad'},{jobId:null},{jobId:'bad'},{domain:'unexpected'}]) {
    assert.throws(()=>parseIntent(JSON.stringify({...item,...change}),id))
  }
})

test('only a matching final job completes the pending record', () => {
  const accepted = {...item,jobId}
  const job = {id:jobId,environmentId:id,revision:0,state:'queued'}
  assert(matches(accepted,job))
  assert(!matches(item,job))
  for (const change of [{id:key},{environmentId:key},{revision:1}]) assert(!matches(accepted,{...job,...change}))
  for (const state of ['queued','waiting','running','unknown','incompatible']) assert(!finished({...job,state}))
  for (const state of ['succeeded','failed','cancelled','review','switched']) assert(finished({...job,state}))
})

test('logout removes all and only backup entries in this tab', t => {
  const entries = new Map([['other','keep']])
  Object.defineProperty(globalThis,'sessionStorage',{configurable:true,value:{
    get length(){return entries.size}, key:i=>[...entries.keys()][i], getItem:k=>entries.get(k)??null,
    setItem:(k,v)=>entries.set(k,v), removeItem:k=>entries.delete(k)
  }})
  t.after(()=>delete globalThis.sessionStorage)
  saveIntent(item)
  saveIntent({...item,environmentId:key,jobId})
  assert.deepEqual(loadIntent(id),item)
  clearIntents()
  assert.deepEqual([...entries],[['other','keep']])
})

test('send only the pinned revision, never a host request, reject ambiguous success', async t => {
  const signal = new AbortController().signal
  const mock = t.mock.method(globalThis,'fetch', async (path, options)=>{
    assert.equal(path,'/api/v1/environments/'+id+'/backups')
    assert.equal(options.method,'POST')
    assert.equal(options.headers['Idempotency-Key'],key)
    assert.equal(options.headers['X-CSRF-Token'],'proof')
    assert.equal(options.body,'{"revision":0}')
    return Response.json({jobId},{status:202})
  })
  for (const change of [{environmentId:''},{environmentId:'../'},{revision:undefined},{jobId}]) {
    await assert.rejects(submitBackup({...item,...change},'proof',signal))
  }
  assert.equal(mock.mock.callCount(),0)
  assert.equal(await submitBackup(item,'proof',signal),jobId)
  mock.mock.mockImplementation(async()=>Response.json({state:'queued'}))
  await assert.rejects(submitBackup(item,'proof',signal))
})
