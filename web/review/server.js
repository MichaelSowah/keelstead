import {reactive} from 'vue'
import {portRange,siteDiskColumns} from '../dashboard/server.js'
import {pause,refused} from './notifications.js'

// Each blob contributes to the server once, even if several releases use it.
export function imageUsage(images){
  const usage=new Map(),seen=new Map()
  for(const {id,gb,site} of images){
    if(!seen.has(id))seen.set(id,{gb,owners:new Set()})
    seen.get(id).owners.add(site)
  }
  let total=0
  for(const {gb,owners} of seen.values()){
    total+=gb
    if(owners.size===1){
      const [id]=owners
      usage.set(id,(usage.get(id)||0)+gb)
    }
  }
  return {usage,total}
}
export function siteStorage(s){
  const sites=s.sites.filter(a=>!a.retired)
  const images=sites.filter(a=>a.container).map(a=>({id:a.id,site:a.id,gb:1.2}))
  for(const site of sites.filter(a=>a.php))images.push({id:'php',site:site.id,gb:3})
  const {total,usage}=imageUsage(images)
  const rows=sites.map((a,i)=>{
    const row={site:a,Versions:i?0.6:4,Files:i?0.45:2,Database:a.db.length?1.5:0,Backups:i?1.2:4,Images:usage.get(a.id)||0}
    row.Total=Number(siteDiskColumns.reduce((sum,key)=>sum+row[key],0).toFixed(2))
    return row
  })
  return {rows:rows.sort((a,b)=>b.Total-a.Total),images:total}
}
export function serverTools(s,makeBackup,record){
  const m=reactive({
    get storage(){return siteStorage(s)},
    failure:'',ssh:22,firewall:false,rules:s.firewall,seconds:0,
    get transfer(){return s.sites.find(a=>a.ops?.sftp?.rows?.length)?.ops.sftp.port},
    listeners:[{name:'Metrics',port:9100},{name:'API',port:8080}],
    get running(){return s.jobs.find(j=>j.state==='Running')?.name},
    get services(){
      const rows=s.services.filter(v=>!(v.name==='MySQL'&&s.flow.mysqlMissing))
      if(m.transfer)rows.push({name:'File transfer',version:'—',mem:'16 MB',on:true})
      return rows
    },
    publicKey:'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA review',
    fingerprint:null,
    async lookupFingerprint({server,port}){
      if(m.busy)return
      m.reset()
      m.busy='Test and save'
      try{
        await pause()
        m.fingerprint={server,port,value:'SHA256:reviewServerFingerprint'}
      }finally{m.busy=''}
    },
    inUse(name){return s.schedules.find(x=>x.Destination===name)?.Scope},
    reset(){m.error=m.done=m.step='';m.fingerprint=null},
    async settle(keep){
      const pending=m.pending
      if(!pending||m.settling)return
      m.settling=true
      m.settleError=''
      try{
        await pause()
        if(m.pending!==pending)return
        if(m.refuseSettlement){m.settleError='Permission denied.';return}
        m.finishFirewall(keep)
      }finally{m.settling=false}
    },
    finishFirewall(keep){
      if(!m.pending)return
      clearInterval(m.timer)
      if(!keep){m.firewall=m.pending.firewall;m.rules=m.pending.rules}
      m.seconds=0
      m.pending=null
    },
    changeFirewall(action,{rule,allowed=[]}){
      const before={firewall:m.firewall,rules:m.rules.slice()}
      const prior=rule&&m.rules.find(r=>r.id===rule.id)
      if(action==='Turn on'||action==='Turn off'){
        m.firewall=action==='Turn on'
        if(m.firewall)for(const item of m.listeners.filter(x=>allowed.includes(x.port)))m.rules.push({id:crypto.randomUUID(),Rule:item.name,Port:String(item.port),Protocol:'TCP',Family:'Both',Action:'Allow',Preset:'Custom',Source:''})
      }else if(action==='Remove')m.rules=m.rules.filter(r=>r.id!==rule.id)
      else if(prior)m.rules=m.rules.map(r=>r.id===rule.id?rule:r)
      else m.rules.push({...rule,id:crypto.randomUUID()})
      function sensitive(r){
        if(!r||r.Protocol==='UDP')return false
        const [start,end]=portRange(r.Port)||[]
        return [m.ssh,443,9443].some(p=>start<=p&&p<=end)
      }
      if(m.firewall&&((action==='Turn on'&&m.rules.some(r=>r.Action==='Deny'&&sensitive(r)))||
        (action!=='Remove'&&rule?.Action==='Deny'&&sensitive(rule))||
        (prior?.Action==='Allow'&&sensitive(prior)&&(action==='Remove'||!sensitive(rule)||prior.Source!==rule.Source||prior.Family!==rule.Family)))){
        m.settleError=''
        m.pending=before
        m.seconds=120
        const until=Date.now()+120000
        m.timer=setInterval(()=>{
          m.seconds=Math.max(0,Math.ceil((until-Date.now())/1000))
          if(!m.seconds)m.finishFirewall(false)
        },500)
      }
    },
    async save(section,action,data){
      if(m.busy)return
      m.reset()
      m.busy=action
      m.section=section
      const bad=refused(data)
      const {rule,allowed,site,limit,service,display,region,zone,destination}=data
      const invalid=data.secretKey==='wrong'||data.remotePassword==='wrong'
      data=null
      try{
        await pause()
        if(bad){m.error='The password or code is not correct.';return}
        if(section==='Firewall')m.changeFirewall(action,{rule,allowed})
        if(section==='Disk limits'){
          site.diskUsed=m.storage.rows.find(row=>row.site.id===site.id).Total
          site.diskLimit=limit
        }
        if(section==='Server settings')Object.assign(s.settings,{'Display name':display,'Server region':region,'Time zone':zone})
        if(section==='Services')record('Restart',service,false)
        if(section==='Destinations'){
          const existing=s.destinations.find(row=>row.id===destination.id)
          if(action==='Remove'){
            if(m.inUse(existing.Name)){m.error='Schedules · '+m.inUse(existing.Name);return}
            s.destinations.splice(s.destinations.indexOf(existing),1)
          }else if(action==='Back up now'){
            const copy=makeBackup()
            copy.remote=true
            copy.destination=existing.Name
            existing.last=Date.now()
          }else{
            if(['Local','Only on this server'].includes(destination.Name)||s.destinations.some(d=>d.Name===destination.Name&&d!==existing)){m.error='This name is already in use.';return}
            for(const step of ['Write','Read back','Compare']){
              m.step=step
              await pause()
              if(invalid||m.failure===step){m.error=step+' · Permission denied.';return}
            }
            if(existing){
              for(const x of s.schedules)if(x.Destination===existing.Name)x.Destination=destination.Name
              const {last,Status}=existing
              s.destinations.splice(s.destinations.indexOf(existing),1,{...destination,...(last&&{last}),...(Status&&{Status})})
            }else s.destinations.push({...destination,id:crypto.randomUUID(),Status:'Connected'})
          }
        }
        m.done='Saved.'
        return true
      }finally{m.busy=''}
    }
  })
  m.rules.forEach((r,i)=>Object.assign(r,{id:i+1,Source:i?'':'192.0.2.0/24'}))
  m.rules.push({id:4,Rule:'SSH',Port:'22',Protocol:'TCP',Family:'IPv6',Action:'Allow',Source:'',Preset:'SSH',terminal:true},
    {id:5,Rule:'ufw limit',Port:'—',Source:'',Protocol:'—',Family:'Both',Action:'Limit',terminal:true,readOnly:true})
  return m
}
