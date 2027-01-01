import {reactive} from 'vue'
import {events,destinations} from '../dashboard/alerts.js'
export const pause=()=>new Promise(resolve=>setTimeout(resolve,220))
export const refused=data=>data.password==='wrong'||data.code&&data.code.replaceAll(' ','')!=='123456'
export function notifications(s){
  const model=reactive({
    email:null,slack:false,test:null,busy:'',error:'',done:'',failure:null,
    events:Object.fromEntries(events.map(name=>[name,true])),
    rules:[{id:1,Metric:'Disk usage',Threshold:80,Destination:'Email',Status:'Enabled'}],
    now:{CPU:'14%',Memory:'48%','Disk usage':'39.5%','Load average':'0.7'},
    reset(){model.error=model.done=model.busy=model.section=''},
    async save(section,action,data={}){
      if(model.busy)return
      model.reset()
      model.busy=action
      model.section=section
      const bad=refused(data)
      const rejected=['key','smtpPassword','webhook'].some(k=>data[k]?.includes('wrong'))
      const {service,from,server,port,user,name,value,rule,site}=data
      data=null
      await pause()
      model.busy=''
      if(bad){model.error='The password or code is not correct.';return}
      if(rejected){
        model.error=section==='Email'?service+' did not accept the message.':'Slack did not accept the message.'
        if(section==='Slack'&&model.slack)model.failure={reason:model.error,time:Date.now()}
        return
      }
      if(section==='Email'){
        if(action==='Send test'){
          model.test={service,from,...(service==='Other (SMTP)'?{server,port,user}:{})}
          model.done=service+' accepted the message.'
          return true
        }
        if(action==='Save'&&!model.test)return false
        model.email=action==='Remove'?null:model.test
        model.test=null
      }
      if(section==='Slack'){
        if(action==='Connect')model.slack=true
        if(action==='Disconnect')model.slack=false
        if(action==='Send test')model.done='Slack accepted the message.'
      }
      if(section==='Alerts'){
        if(action==='Remove')model.rules=model.rules.filter(r=>r.id!==rule.id)
        else if(rule.id)Object.assign(model.rules.find(r=>r.id===rule.id),rule)
        else model.rules.push({...rule,id:crypto.randomUUID()})
      }
      if(section==='What to report')model.events[name]=value
      if(section==='Check that it is up')site.checkInterval=value
      if(['Slack','Email'].includes(section)){
        model.failure=null
        const choices=destinations(model)
        for(const r of model.rules)if(!choices.includes(r.Destination))r.Destination=choices[0]||''
      }
      model.done||='Saved.'
      return true
    }
  })
  return model
}
