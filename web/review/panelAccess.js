import {reactive} from 'vue'
import {pause,refused} from './notifications.js'
export function panelAccess(validDomain){
  const key='keelstead-review-panel-suggestion-dismissed'
  let dismissed=false
  try{dismissed=localStorage.getItem(key)==='1'}catch{ /* Storage unavailable. */ }
  const m=reactive({
    dismissed,
    get suggest(){return !this.on && !this.domain && !this.dismissed},
    dismiss(){
      m.dismissed=true
      try{localStorage.setItem(key,'1')}catch{ /* Keep dismissed for this page. */ }
    },
    command:'ssh -N -L 9443:127.0.0.1:9443 operator@server.example.com',
    on:false,domain:'',basic:false,networks:[],timeout:30,myAddress:'192.0.2.42',
    async save(action,fields){
      if(m.busy)return
      const invalid=refused(fields)
      const {domain,basic,user,networks,timeout}=fields
      fields=null
      m.busy=true
      m.section=action
      m.done=m.error=m.step=''
      try{
        await pause()
        if(invalid){m.error='The password or code is not correct.';return}
        if(action==='Save')Object.assign(m,{basic,user,networks,timeout})
        if(action==='Turn off')m.on=false
        if(action==='Turn on'){
          for(const step of ['Domain points here','Certificate','Address answers']){
            m.step=step
            await pause()
            if(!validDomain(domain)||domain.startsWith('wrong.')||m.failure===step){
              m.error=step+' · Failed'
              return
            }
          }
          Object.assign(m,{domain,on:true,wildcard:!domain.startsWith('tunnel.'),expires:'2027-04-01T12:00:00Z'})
        }
        m.done='Saved.'
      }finally{m.busy=false}
    }
  })
  return m
}
