// @ts-ignore The dashboard's own words, in plain JavaScript.
import { wordpressMessages as wordpress } from '../dashboard/wordpressRefusals.js'

export const wordpressMessages: Record<string, string> = wordpress
// One sentence for each code of WordPress, of a site from a finished image and of
// a reverse proxy, in a review, in a check and as the result of a job.
export const imageMessages: Record<string, string> = {
  volume_missing: 'The image keeps data in a folder that is not listed. Add it as a kept folder.',
  volume_inside: 'The image keeps data in a folder inside a kept one. Name exactly this folder instead.',
  volume_system: 'The image keeps data in a system folder. Keelstead cannot run it.',
  read_only_folder: 'The application tried to write to a folder that is not kept, and stopped.',
  writable_image: 'The image has a link or a file at this path. Choose another folder.',
  container_stopped: 'The application ended by itself before it answered.',
  needs_administrator: 'The application needs administrator rights. Keelstead runs every site without them.',
  previous_not_ready: 'The update failed, and the version before does not answer either. Check the site now.',
  stops_first: 'This site stops its version before the next one starts, so none can wait privately. Use Deploy update.',
  docker_upgrade: 'Upgrade the server’s inventory first. Refresh to see the command.',
  wrong_platform: 'This image was not built for this server’s processor.'
}
export const upstreamMessages: Record<string, string> = {
  upstream_invalid: 'Enter https:// and a name, or a private address with its port. No path, user name or password.',
  upstream_insecure: 'HTTP is not encrypted. Use HTTPS, or a private address.',
  upstream_forbidden: 'This address belongs to Keelstead or to another site.',
  upstream_mixed: 'This name has public and private addresses at the same time.',
  upstream_ipv6: 'This service has only an IPv6 address, which is not supported yet.',
  upstream_unknown: 'No address was found for this name.',
  upstream_port: 'The server gives this port to other programs. Let the service use a lower one.',
  upstream_certificate: 'The certificate of this service does not fit its name.',
  upstream_unreachable: 'Nothing answers at this address.',
  upstream_status: 'The health path of this service did not answer 200.',
  upstream_changed: 'The address of this service changed. Check it and approve the new one.',
  upstream_address: 'The name of this service has another address now. Check it again.',
  upstream_follow: 'Keelstead can follow only a public HTTPS name.',
  upstream_unsteady: 'The addresses of this name change too often. The present one stays for now.',
  upstream_network: 'This name moved from the internet to a private network, or back. Approve it again if that is right.',
  upstream_shared: 'A staging copy needs a service of its own.',
  proxy_upgrade: 'Upgrade the server’s inventory first. Refresh to see the command.'
}
// The same with what the server found out: a folder, or the answer of a service.
export function appFailure(code: string, f?: { folder?: string; status?: number; healthPath?: string }) {
  if (code === 'upstream_status' && f?.status) return 'The service answered ' + f.status + ' at ' + (f.healthPath || '/') + '. Enter a health path that answers 200.'
  if (!f?.folder) return ''
  if (code === 'volume_missing') return 'The image keeps data in ' + f.folder + ', which is not a kept folder yet.'
  if (code === 'volume_inside') return 'The image keeps data in ' + f.folder + ', inside a kept folder. Name exactly ' + f.folder + ' instead.'
  return code === 'read_only_folder' ? 'The application tried to write to ' + f.folder + ', which is not a kept folder, and stopped.' : ''
}
export const appMessages: Record<string, string> = { ...wordpressMessages, ...imageMessages, ...upstreamMessages }
