export const stopLabel = 'Stop the old version before starting the new one'
export const interruption = 'Brief interruption expected. This application uses persistent storage. Keelstead will stop the current version before starting the new one.'
export const administrator = 'This image starts as administrator. Keelstead runs every site without these rights, so it may not start.'
export const portNote = image => image.ports?.length>1
  ? 'The image names the ports '+image.ports.join(', ')+'. Enter the one for its web page.'
  : 'The image does not name a port. Enter the one it listens on.'
export const missingPath = path => 'This image keeps data in '+path+'. Add it as a kept folder.'
export const dockerRollback = 'The old image comes back. The data in its folders stays as it is now.'
export const stopFirstNotice = 'Keelstead stops the current version, then starts the new one. If the new one fails, the current version starts again.'
export const folderLimit = 8
const system = [
  '/proc','/sys','/dev','/run','/var/run','/tmp','/bin','/sbin','/lib','/lib32','/lib64','/libx32','/usr','/boot','/root',
  '/uploads','/keelstead','/var/lib/mysql','/var/lib/postgresql','/etc/hosts','/etc/hostname','/etc/resolv.conf',
  '/etc/passwd','/etc/group','/etc/ssl'
]
export const cleanPath = path => path.length>1 && path.endsWith('/') ? path.slice(0,-1) : path
const key = path => cleanPath(path).toLowerCase()
const overlaps = (a,b) => a.startsWith(b+'/') || b.startsWith(a+'/')
export function missingFolders(paths=[],image) {
  const listed=new Set(paths.map(key))
  return (image?.folders || []).filter(path=>!listed.has(key(path)))
}
export function folderProblem(path,paths) {
  const p=key(path)
  if(!p.startsWith('/'))return 'Enter a full path, such as /data.'
  if(p==='/' || system.some(s=>s===p || overlaps(s,p)))return 'This folder belongs to the system. Choose another one.'
  if(p.length>200)return 'Use at most 200 characters.'
  const parts=p.slice(1).split('/')
  if(parts.length>8)return 'Use at most 8 levels.'
  if(parts.some(x=>x==='.' || x==='..' || !/^[a-z0-9._-]+$/.test(x)))
    return 'Use letters, digits, dots, underscores and hyphens in each folder name.'
  if(paths.length>folderLimit)return 'Keep up to 8 folders.'
  const all=paths.map(key)
  if(all.filter(x=>x===p).length>1)return 'This folder is already listed.'
  if(all.some(x=>overlaps(x,p)))return 'One kept folder cannot be inside another folder.'
  return ''
}
export const folderInvalid = (path,paths) => !!folderProblem(path,paths)
export function foldersInvalid(paths=[],image){
  return paths.some(p=>folderInvalid(p,paths)) || missingFolders(paths,image).length>0
}
export function imageSummary(image) {
  const text=[image.platform,image.port && 'port '+image.port,image.folders?.length && 'keeps data in '+image.folders.join(', ')].filter(Boolean).join(' · ')
  return text.charAt(0).toUpperCase()+text.slice(1)
}
