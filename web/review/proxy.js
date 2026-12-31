// Fixtures for the review. No DNS, requests or credentials leave the browser.
import {reactive} from 'vue'
import {pending} from './pending.js'
import {upstreamError} from '../dashboard/serving.js'
import {proxyProblem} from '../dashboard/proxy.js'

export function checkUpstream(origin,path='/',address='') {
  const error=upstreamError(origin)
  if(error)return {error}
  const url=new URL(origin)
  const host=url.hostname
  const ip=address || host
  const local=/^(localhost|127\..*|\[?::1\]?)$/.test(ip)
  const internal=/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[?f[cd][0-9a-f]{2}:)/i.test(ip)
  const tls=url.protocol==='https:'
  const literal=/^[\d.]+$/.test(host)||host.startsWith('[')
  const result={host,local,private:internal,canFollow:tls&&!literal&&!local&&!internal,
    address:address || (host==='localhost'?'127.0.0.1':literal?host:'192.0.2.17')}
  if(address && !isAddress(address))return {code:'forbidden'}
  if(/^(0\.|169\.254\.|172\.17\.|\[?fe80:|\[?::ffff:|2(?:2[4-9]|3\d)\.)/.test(ip) ||
    /^(forbidden|keelstead|database|other-site)\./.test(host) ||
    ['3306','5432','9443','9445','2019'].includes(url.port) ||
    local && (!url.port || Number(url.port)<1024)) return {code:'forbidden'}
  if(!tls&&!local&&!internal)return {code:'insecure'}
  if(!path.startsWith('/'))return {...result,error:'Start the health path with /.'}
  if(tls && host.startsWith('bad-cert.'))return {...result,code:'certificate'}
  if(host.startsWith('redirect.')&&path==='/')return {...result,path,status:302}
  return result
}
function isAddress(value){
  try{
    const host=new URL('https://'+(value.includes(':')&&!value.startsWith('[')?'['+value+']':value)).hostname
    return host.startsWith('[') || /^\d+\.\d+\.\d+\.\d+$/.test(host) && host===value
  }catch{return false}
}
export function proxyInfo(upstream,health,follow=false){
  const {host,address,canFollow}=checkUpstream(upstream,health)
  return {upstream,health,host,address,canFollow,follow:canFollow&&follow}
}
export function changeProxy(site,fields) {
  const old=site.proxy
  const next={...old,...fields}
  if(old.upstream!==next.upstream)Object.assign(next,proxyInfo(next.upstream,next.health,next.follow))
  if(next.address!==old.address || next.upstream!==old.upstream || next.follow){
    next.next=''
    if(next.address!==old.address)Object.assign(next,{previous:old.address,changed:new Date().toISOString()})
  }
  Object.assign(site.settings,{Upstream:next.upstream,'Health path':next.health,'Pinned address':next.address})
  site.proxy=next
}
export function proxyModel(site,activate) {
  const m=reactive({
    busy:false,
    reset(){m.done=m.error=''},
    check(changes){
      const {upstream,health}=site.proxy
      const address=changes.address || (changes.follow && site.proxy.next) || (!changes.upstream && site.proxy.address)
      return checkUpstream(changes.upstream??upstream,changes.health??health,address || '')
    },
    save({password,approvedAddress,...changes}){
      const refused=changes.follow!==false && (!password || password==='wrong')
      const revision=site.rev
      pending(m,()=>{
        if(refused){m.error='The password is not correct.';return}
        if(site.rev!==revision){m.error='This site changed. Review your settings again.';return}
        const answer=m.check(changes)
        if(changes.follow!==false && answer.address!==approvedAddress){m.error='This site changed. Review your settings again.';return}
        m.error=proxyProblem(answer)
        if(m.error)return
        if(changes.follow && site.proxy.next)changes.address=site.proxy.next
        changeProxy(site,changes)
        if(changes.follow===undefined)activate(site,site.proxy.upstream)
        m.done='Done'
      })
    }
  })
  return m
}
