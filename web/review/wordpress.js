import {reactive} from 'vue'
import {pending} from './pending.js'
import {changeText} from '../dashboard/wordpress.js'
const woo = {name:'WooCommerce',version:'11.4.2',author:'Automattic',source:true,tested:'7.2'}
const catalog = {
  Plugins:[woo,
    {name:'Classic Editor',version:'1.6',author:'WordPress Contributors',tested:'7.2'},
    {name:'Store Tools',version:'2.0',author:'Studio',tested:'7.2',dependency:woo},
    {name:'Gallery',version:'1.0',author:'Studio'},
    {name:'Blocks',version:'2.1',author:'Studio',php:'8.6',tested:'7.2'}],
  Themes:[{name:'Twenty Twenty-Five',version:'1.5',author:'WordPress',tested:'7.2'},
    {name:'Studio',version:'2.0',author:'Studio'}]
}
const copy = data => JSON.parse(JSON.stringify(data))
export function wordpressCode(wp) {
  return copy({version:wp.version,next:wp.next,Plugins:wp.Plugins,Themes:wp.Themes})
}
export function applyChanges(wp,changes) {
  for(const {item,action,group,activate} of changes) {
    if(group==='WordPress') { wp.version=item.next;wp.next='';continue }
    const list=wp[group]
    const current=list.find(x=>x.name===item.name)
    if(action==='Remove') { if(current)list.splice(list.indexOf(current),1); continue }
    if(action==='Add') {
      if(current)Object.assign(current,item)
      else list.push({...item,active:!!activate})
    } else if(current && action==='Update') {
      current.version=item.next
      current.next=''
    } else if(current) {
      if(group==='Themes')list.forEach(x=>x.active=false)
      current.active=action==='Activate'
    }
  }
}
export function wordpress(site,{flow,go,makeBackup,activate,clone}) {
  const wp=site.wp
  const journal=site.name==='journal.studio'
  const shop=site.settings['Build preset']==='WooCommerce'
  Object.assign(wp,{
    mode:wp.mode || 'Standard', automatic:!wp.project, name:'WordPress',version:'7.2',next:'7.3',
    checked:new Date().toISOString(),
    changed:journal?['plugins/studio/forms.php']:[],
    Plugins:journal?[{...woo,version:'11.4.1',next:'11.4.2',active:true},
      {name:'Studio Forms',version:'3.0',source:false,active:false}]:shop?[{...woo,active:true}]:[],
    Themes:[{name:'Twenty Twenty-Six',active:true,source:true,version:'1.1',next:'1.2'}]
  })
  site.releases[0].wp=wordpressCode(wp)
  function back(){go('Settings',site,'WordPress')}
  const m=reactive({
    changes:[],results:[],busy:false,
    reset(){m.done=m.error=m.uploadError=''},
    back,
    backup:()=>makeBackup(site),
    queue({group,item,action}) {
      if (wp.project || m.busy) return
      m.reset()
      const data=group==='WordPress'?{name:item.name,version:item.version,next:item.next}:copy(item)
      m.changes=m.changes.filter(c=>{
        if(c.group!==group)return true
        if(group==='Themes' && action==='Activate' && c.action==='Activate')return false
        return c.item.name!==item.name || !(action==='Remove'||c.action==='Remove'||c.action===action)
      })
      m.changes.push({group,item:data,action,activate:false})
    },
    remove(i){m.changes.splice(i,1)},
    activate(i,value){m.changes[i].activate=value},
    open(group) {
      m.reset()
      m.group=group
      m.search('')
      flow.show('packages',site.id)
    },
    search(text) {
      m.reset()
      const term=text.toLowerCase().replace(/^https?:\/\/wordpress.org\/(plugins|themes)\//,'').replace(/\/$/,'').replaceAll('-',' ')
      pending(m,()=>{
        if(term==='offline'){m.error='wordpress.org does not answer. Try again later.';return}
        m.results=catalog[m.group].filter(x=>x.name.toLowerCase().includes(term)&&!wp[m.group].some(p=>p.name===x.name))
          .map(x=>({...x,dependency:wp.Plugins.some(p=>p.name===woo.name)?null:x.dependency,source:true}))
      })
    },
    choose(item) {
      if(item.dependency)m.queue({group:'Plugins',item:woo,action:'Add'})
      m.queue({group:m.group,item,action:'Add'})
      back()
    },
    upload({name}) {
      m.reset()
      if(!/\.zip$/i.test(name)||/empty|invalid/i.test(name)) {
        m.uploadError='This ZIP has no plugin or theme.'
        return
      }
      m.choose({name:name.slice(0,-4).replaceAll('-',' '),version:'3.1',source:false})
    },
    review(core) {
      if(core)m.queue({group:'WordPress',item:wp,action:'Update'})
      m.reset()
      flow.show('wp-update',site.id)
    },
    stage(){
      if(!m.changes.length)return
      clone(site,null,m.changes.map(changeText).join(', '),false,{},'',{wp:copy(m.changes)})
    },
    action(action,{password,mode}={}) {
      const refused=password==='wrong'||(!password&&!['apply','check'].includes(action))
      pending(m,()=>{
        if(refused){m.error='The password is not correct.';return}
        if(action==='check')wp.checked=new Date().toISOString()
        if(action==='automatic')wp.automatic=!wp.automatic
        if(action==='mode'||action==='apply'){
          if(wp.project||flow.pending(site)){m.error='This site changed. Review your settings again.';return}
          const version=action==='mode'||wp.mode==='Managed'||m.changes.some(c=>c.group==='WordPress')
          const backup=makeBackup(site)
          backup.verified=true
          if(action==='mode')wp.mode=mode
          else applyChanges(wp,m.changes)
          if(version){
            activate(site,action==='mode'?'Change to '+mode:m.changes.map(changeText).join(', '))
            site.releases[0].wpBackup=backup.id
          }
          m.changes=[]
          if(flow.page==='wp-update')back()
        }
        m.done='Done'
      })
    }
  })
  return m
}
