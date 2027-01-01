import { reactive, watch } from 'vue'
import { isLast, lastAdmin, onSite } from '../dashboard/team.js'

// Simulated session responses. The dashboard never translates a role into permissions.
export function sampleRights(person){
  const server=person.Role==='Administrator'
  const manage=server || person.Role==='Site manager'
  const deploy=manage || person.Role==='User'
  return {server,manage,deploy,add:server || (manage && person.Sites==='All sites'),audit:manage,
    sites:person.Sites, hiddenTabs:[...(!deploy?['Logs','Files & SSH','Workers & Cron']:[]),...(!manage?['Environment','Database']:[])],
    readOnly:!deploy, blockedPanels:manage?[]:['Names and certificates','SSH & SFTP','Schedules','Restore','Commands','Build settings','Worker groups','Scheduler','Security','IP and bot rules']}
}
export function sampleAccounts(s,{logout,record,go}){
  s.roles.forEach((r,i)=>Object.assign(r,{id:i+1,otp:false,notify:true,Sites:i?[r.Sites]:r.Sites}))
  s.roles.push({id:3,Name:'Sam Cole',Role:'User',Email:'sam@example.test',Sites:['northline.app'],Zone:'Europe/London',Status:'Active',otp:true},
    {id:4,Name:'Alex Morgan',Role:'Viewer',Email:'alex@example.test',Sites:['northline.app'],Zone:'UTC',Status:'Active',otp:false})
  for(const job of s.jobs)job.actor=job.source==='terminal'?'Terminal':s.roles[0].Name
  for(const a of s.sites) for(const r of a.releases)r.actor=r.ci?'CI':s.roles[0].Name
  for(const [i,event] of s.activity.entries())event.actor=s.jobs[i]?.actor || 'Keelstead'
  function select(person) {
    m.me=person
    s.role=person.Role
    s.rights=sampleRights(person)
    s.access.enabled=person.otp
    s.previewEmail=person.Email
    m.sessions=[{id:1,current:true,browser:'Chrome',address:'127.0.0.1',lastUsed:Date.now()},
      {id:2,browser:'Firefox',address:'192.0.2.31',lastUsed:Date.now()-3600000}]
    m.reset()
  }
  const m=reactive({
    me:null,select,sessions:[],busy:'',done:'',error:'',
    get emailReady(){return !!s.notifications?.email},
    get canNotify(){return s.rights.audit},
    reset(){m.error=m.done=m.section=''},
    async save(action,data){
      if(m.busy)return false
      m.reset()
      m.section=m.busy=action
      const refused=data.password==='wrong'||(data.code && data.code!=='123456')
      const {Name,Email,Role,Sites,Zone,notify,id}=data
      data=null
      await new Promise(resolve=>setTimeout(resolve,220))
      m.busy=''
      const person=id?s.roles.find(r=>r.id===id):m.me
      const fail=message=>{m.error=message;return false}
      if(refused)return fail('The password or code is not correct.')
      if(Email&&s.roles.some(r=>r.id!==(action==='Profile'?m.me.id:id)&&r.Email.toLowerCase()===Email.toLowerCase()))return fail('This name is already in use.')
      if(action==='Profile'){
        Object.assign(m.me,{Name,Email,Zone})
        s.previewEmail=Email
      }else if(action==='Notifications')m.me.notify=notify
      else if(action==='End' && m.sessions.find(r=>r.id===id)?.current)logout()
      else if(action==='End')m.sessions=m.sessions.filter(r=>r.id!==id)
      else if(['End all others','Password'].includes(action))m.sessions=m.sessions.filter(r=>r.current)
      else if(action==='Add user'){
        s.roles.push({id:crypto.randomUUID(),Name,Email,Role,Sites,Zone:s.settings['Time zone'],Status:'Active',otp:false,notify:true})
      }else{
        if(!person)return fail('Your access has changed.')
        if(isLast(s.roles,person) && (['Disable','Remove'].includes(action)||Role && Role!=='Administrator'))return fail(lastAdmin)
        if(action==='Edit')Object.assign(person,{Name,Email,Role,Sites})
        if(action==='Disable'||action==='Enable')person.Status=action==='Enable'?'Active':'Disabled'
        if(action==='Turn off two-factor login'){
          person.otp=false
          if(person===m.me)s.access.enabled=false
        }
        if(action==='Remove'){
          s.roles.splice(s.roles.indexOf(person),1)
          for(const entry of [...s.activity,...s.jobs,...s.sites.flatMap(a=>a.releases)])
            if(entry.actorId===id || !entry.actorId&&entry.actor===person.Name)entry.removed=true
        }
        if(person===m.me){
          if(['Set a new password','Remove','Disable'].includes(action))logout()
          if(action==='Edit'){s.role=Role;s.rights=sampleRights(person);go();s.notice='Your access has changed.'}
        }
      }
      record(action,Name||person?.Name||m.me.Name,false)
      m.done='Saved.'
      return true
    },
    sitesFor(person){return s.sites.filter(a=>!a.retired&&onSite(person,a))}
  })
  select(s.roles[0])
  watch(()=>s.access.enabled,on=>{m.me.otp=on})
  return m
}
