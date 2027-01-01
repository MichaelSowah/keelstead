import {computed,ref,watch} from 'vue'

// Follow late or refreshed data until the operator edits this field. Once the
// model acknowledges the edit, follow it again. Never use this for secrets.
export function draftField(read) {
  const draft=ref()
  watch(read,value=>{if(value===draft.value)draft.value=undefined})
  return computed({
    get:()=>draft.value ?? read(),
    set:value=>{draft.value=value===read()?undefined:value}
  })
}
export const zone=ref('UTC')
export const zones=['UTC',...Intl.supportedValuesOf('timeZone').filter(x=>x!=='UTC')]
export function localTime(value, timeZone=zone.value) {
  if(!value)return '—'
  const d=new Date(value)
  if(!Number.isFinite(+d))return value
  const parts=Object.fromEntries(new Intl.DateTimeFormat('en-GB',{timeZone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).formatToParts(d).map(x=>[x.type,x.value]))
  return parts.year+'-'+parts.month+'-'+parts.day+' '+parts.hour+':'+parts.minute+' '+timeZone
}
export function scheduleTime(time,date=new Date(),timeZone=zone.value) {
  if(!time||!/^\d{2}:\d{2}$/.test(time))return time||''
  const at=new Date(new Date(date).toISOString().slice(0,10)+'T'+time+':00Z')
  return time+' UTC · '+localTime(at,timeZone).slice(11,16)+' your time'
}
export const roles={
  Administrator:'Everything, also the server and the team.',
  'Site manager':'Everything in the chosen sites.',
  User:'Deploys, files, logs and backups in the chosen sites.',
  Viewer:'Sees the chosen sites and changes nothing.'
}
export const denied='Your role cannot do this.'
export const lastAdmin='The server needs one administrator.'
export const isLast=(people,row)=>row?.Role==='Administrator'&&row.Status==='Active'&&people.filter(u=>u.Role==='Administrator'&&u.Status==='Active').length===1
export const onSite=(person,site)=>person.Sites==='All sites'||person.Sites.includes(site.stagingOf?.name||site.name)
export function actorLabel(entry,team) {
  const person=entry.actorId && team?.find(u=>u.id===entry.actorId)
  return (person?.Name || (entry.actor==='Agent'?'Keelstead':entry.actor) || (entry.ci?'CI':entry.by || '—')) + (entry.removed?' (removed)':'')
}
export function takeFields(form) {
  const fields=Object.fromEntries(new FormData(form))
  for(const input of form.querySelectorAll('[type=password],[data-secret],[name=code]'))input.value=''
  return fields
}

export function scheduleStamp(value){
  if(!value||!/^\d{4}-\d{2}-\d{2} \d\d:\d\d/.test(value))return value
  return value.slice(0,11)+scheduleTime(value.slice(11,16),value.slice(0,10))+value.slice(16).replace(/^ UTC/,'')
}
