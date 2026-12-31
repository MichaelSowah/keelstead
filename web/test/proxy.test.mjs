import assert from 'node:assert/strict'
import {test} from 'node:test'
import {checkUpstream,proxyInfo,changeProxy} from '../review/proxy.js'
import {proxyProblem} from '../dashboard/proxy.js'

test('The review keeps local, private and public upstream options distinct',()=>{
  const local=checkUpstream('http://localhost:3000')
  const privateTarget=checkUpstream('http://10.0.0.5:8080')
  assert(local.local && !local.canFollow)
  assert(!privateTarget.local && privateTarget.private && !privateTarget.canFollow)
  assert(checkUpstream('https://origin.example:8080').canFollow)
  assert(!checkUpstream('https://192.0.2.17').canFollow)
  for(const [origin,code] of [
    ['http://example.com','insecure'],
    ['http://localhost:9443','forbidden'],
    ['http://169.254.169.254','forbidden'],
    ['https://database.example','forbidden'],
    ['https://bad-cert.example','certificate']
  ])assert.equal(checkUpstream(origin).code,code)
  assert.match(proxyProblem(checkUpstream('https://redirect.example')),/302/)
  assert.equal(proxyProblem(checkUpstream('https://redirect.example','/up')),'')
})
test('Approving an address clears the pending change, and moving to HTTP turns off following',()=>{
  const site={settings:{},proxy:{...proxyInfo('https://origin.example','/'),next:'192.0.2.24'}}
  assert(!site.proxy.follow)
  changeProxy(site,{address:site.proxy.next})
  assert(!site.proxy.next)
  assert.equal(site.settings['Pinned address'],'192.0.2.24')
  changeProxy(site,{follow:true})
  changeProxy(site,{upstream:'http://localhost:3001'})
  assert(!site.proxy.follow)
  assert.equal(site.proxy.address,'127.0.0.1')
})
