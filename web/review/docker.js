import {reactive} from 'vue'
import {pending} from './pending.js'

// Fixture names exercise the optional fields of the registry description.
export function describeImage(source) {
  if(!source || !/[:@]/.test(source))return null
  return {
    platform:'Linux AMD64',port:source.includes('no-port')?null:3001,
    folders:source.includes('stateless')?[]:source.includes('extra')?['/data','/media']:['/data'],
    startCommand:source.includes('custom')?'./server':'',
    administrator:/root|admin/.test(source)
  }
}
export function dockerSettings(site,initial={}) {
  const image=describeImage(site.settings.Source) || describeImage(site.settings.Source+':latest')
  const m=reactive({
    image,unused:[],paths:[...(initial.kept || image.folders)],startCommand:initial.startCommand||'',
    stopFirst:!!(initial.kept || image.folders).length,busy:false,
    reset(){m.done=m.error=''},
    save({paths,startCommand,stopFirst,remove,password}) {
      const refused=(stopFirst===false || startCommand!==undefined || remove!==undefined) && (!password || password==='wrong')
      pending(m,()=>{
        if(refused){m.error='The password is not correct.';return}
        if(paths)setPaths(m,paths)
        if(remove)m.unused=m.unused.filter(row=>row.path!==remove)
        if(startCommand!==undefined)m.startCommand=startCommand
        if(stopFirst!==undefined)m.stopFirst=stopFirst
        m.done='Done'
      })
    }
  })
  return m
}
export function setPaths(m,paths) {
  m.stopFirst=!!paths.length && (!m.paths.length || m.stopFirst)
  m.unused=m.unused.filter(row=>!paths.includes(row.path))
  for(const path of m.paths)if(!paths.includes(path))m.unused.push({path,bytes:0})
  m.paths=[...paths]
}
