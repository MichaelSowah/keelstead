export const stopLabel = 'Stop the old version before starting the new one'
export const interruption = 'Brief interruption expected. This application uses persistent storage. Keelstead will stop the current version before starting the new one.'
export const administrator = 'This image starts as administrator. Keelstead runs every site without these rights, so it may not start.'
export const noPort = 'The image does not name a port. Enter the one it listens on.'
export const missingPath = path => 'This image keeps data in '+path+'. Add it as a kept folder.'
export const missingFolders = (paths,image) => (image?.folders || []).filter(p=>!paths.includes(p))
export function folderInvalid(path,paths) {
  const reserved=['/etc','/proc','/sys','/dev','/run','/bin','/boot','/root','/tmp','/usr','/sbin','/lib','/lib64',
    '/uploads','/var/run','/var/lib/mysql','/var/lib/postgresql']
  return !/^\/(?:[^\s/]+\/)*[^\s/]+$/.test(path)
    || reserved.some(p=>p===path || p.startsWith(path+'/') || path.startsWith(p+'/'))
    || /\.sock$/.test(path)
    || path.split('/').some(p=>p==='.'||p==='..')
    || paths.filter(p=>p===path).length>1
    || paths.some(p=>path.startsWith(p+'/') || p.startsWith(path+'/'))
}
export function imageSummary(image) {
  return [image.platform,image.port && 'port '+image.port,image.folders.length && 'keeps data in '+image.folders.join(', ')].filter(Boolean).join(' · ')
}
