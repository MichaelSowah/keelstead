export const presets={HTTP:80,HTTPS:443,SSH:22}
export function portRange(text) {
  if(!/^\d{1,5}(-\d{1,5})?$/.test(text))return
  const [first,last=first]=String(text).split('-').map(Number)
  if(first>0&&last<=65535&&first<=last)return [first,last]
}
export function countdown(seconds){
  return Math.floor(seconds/60)+':'+String(seconds%60).padStart(2,'0')
}
export const providers={
  Amazon:'s3.eu-west-1.amazonaws.com',Cloudflare:'account.r2.cloudflarestorage.com',
  Backblaze:'s3.us-west-004.backblazeb2.com',DigitalOcean:'fra1.digitaloceanspaces.com',
  Wasabi:'s3.eu-central-1.wasabisys.com','Hetzner Object Storage':'fsn1.your-objectstorage.com'
}
export const localOnly='Only on this server'
export const siteDiskColumns=['Versions','Files','Database','Backups','Images']
export const overLimit=site=>!!site?.diskLimit && site.diskUsed>=site.diskLimit
export const limitMessage=site=>'This site has reached its limit of '+site.diskLimit+' GB.'
// Nobody could measure a part without a value yet.
export const size=value=>value==null?'—':Number(value.toFixed(2))+' GB'
export const restartable=name=>['Keelstead agent','Keelstead API','File transfer'].includes(name)
