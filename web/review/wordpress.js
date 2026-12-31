import {reactive} from 'vue'
import {pending} from './pending.js'
import {changeText} from '../dashboard/wordpress.js'
const woo = {id:'woocommerce',name:'WooCommerce',version:'11.4.2',author:'Automattic',source:true,testedHere:true}
const catalog = {
  Plugins:[woo,
    {id:'classic-editor',name:'Classic Editor',version:'1.6',author:'WordPress Contributors',testedHere:true},
    {id:'store-tools',name:'Store Tools',version:'2.0',author:'Studio',testedHere:true,requires:[woo.id]},
    {id:'gallery',name:'Gallery',version:'1.0',author:'Studio',testedHere:false},
    {id:'blocks',name:'Blocks',version:'2.1',author:'Studio',php:'8.6',testedHere:true}],
  Themes:[{id:'twentytwentyfive',name:'Twenty Twenty-Five',version:'1.5',author:'WordPress',testedHere:true},
    {id:'studio',name:'Studio',version:'2.0',author:'Studio',testedHere:false}]
}
const copy = data => JSON.parse(JSON.stringify(data))
export function wordpressCode(wp) {
  return copy({version:wp.version,next:wp.next,Plugins:wp.Plugins,Themes:wp.Themes})
}
export function applyChanges(wp,changes) {
  for(const {item,action,group,activate} of changes) {
    if(group==='WordPress') { wp.version=item.next;wp.next='';continue }
    const list=wp[group]
    const current=list.find(x=>x.id===item.id)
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
    mode:wp.mode || 'Standard', automatic:!wp.project, id:'wordpress',name:'WordPress',version:'7.2',next:'7.3',
    checked:new Date().toISOString(),
    changed:journal?['plugins/studio/forms.php']:[],
    Plugins:journal?[{...woo,version:'11.4.1',next:'11.4.2',active:true},
      {id:'studio-forms',name:'Studio Forms',version:'3.0',source:false,own:true,active:false}]:shop?[{...woo,active:true}]:[],
    Themes:[{id:'twentytwentysix',name:'Twenty Twenty-Six',active:true,source:true,version:'1.1',next:'1.2'}]
  })
  site.releases[0].wp=wordpressCode(wp)
  function back(){go('Settings',site,'WordPress')}
  const m=reactive({
    changes:[],results:[],busy:false,loading:false,readError:'',
    reset(){m.done=m.error=m.uploadError=''},
    back,
    backup:()=>makeBackup(site),
    queue({group,item,action}) {
      if (wp.project || m.busy) return
      m.reset()
      const data=group==='WordPress'?{id:item.id,name:item.name,version:item.version,next:item.next}:copy(item)
      m.changes=m.changes.filter(c=>{
        if(c.group!==group)return true
        if(group==='Themes' && action==='Activate' && c.action==='Activate')return false
        return c.id!==item.id || !(action==='Remove'||c.action==='Remove'||c.action===action)
      })
      m.changes.push({group,id:item.id,item:data,action,activate:false})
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
        m.results=catalog[m.group].filter(x=>x.name.toLowerCase().includes(term)&&!wp[m.group].some(p=>p.id===x.id))
          .map(x=>{
            const requires=catalog.Plugins.filter(p=>x.requires?.includes(p.id) && !wp.Plugins.some(installed=>installed.id===p.id))
            return {...x,requires:requires.map(p=>p.id),dependency:requires.map(p=>p.name),source:true}
          })
      })
    },
    choose(item) {
      for(const plugin of catalog.Plugins)
        if(item.requires?.includes(plugin.id))m.queue({group:'Plugins',item:plugin,action:'Add'})
      m.queue({group:m.group,item,action:'Add'})
      back()
    },
    upload({name}) {
      m.reset()
      if(!/\.zip$/i.test(name)||/empty|invalid/i.test(name)) {
        m.uploadError='This ZIP has no plugin or theme.'
        return
      }
      m.choose({id:name.slice(0,-4).toLowerCase().replaceAll(' ','-'),name:name.slice(0,-4).replaceAll('-',' '),version:'3.1',source:false,own:true})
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
    action(action,{password,adminPassword,mode}={}) {
      const refused=(action==='password' && !(adminPassword?.length>=12)) || password==='wrong'||(!password&&!['apply','check'].includes(action))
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
