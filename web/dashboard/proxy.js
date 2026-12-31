export const upstreamHint = 'HTTPS to any name. HTTP to this server or a private address.'
export const privateWarning = 'This is in your private network. Approve it only if you know the service there.'
export const followWarning = 'Keelstead then uses a new address by itself, if it is public, has the right certificate and answers.'
export const proxyErrors = {
  insecure: 'HTTP is not encrypted. Use HTTPS, or a private address.',
  forbidden: 'This address belongs to Keelstead or to another site.',
  certificate: 'The certificate of this service does not fit its name.'
}
export function proxyProblem(result) {
  if(!result)return ''
  if(result.status && result.status!==200)
    return 'The service answered '+result.status+' at '+result.path+'. Enter a health path that answers 200.'
  return proxyErrors[result.code] || result.error || ''
}
export const newAddress = info => info.host+' now has another address'

export const proxyReady = result => !!result?.address && !result.checking && !proxyProblem(result)
