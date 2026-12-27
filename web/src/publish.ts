// The approved Put online dialog. The server checks the domain, and a problem
// with it brings the dialog back with what was typed.
const problems: Record<string, (domain: string) => string> = {
  dns_missing: d => d + ' does not point to a server yet. Add its DNS record, wait a few minutes and try again.',
  dns_unavailable: d => 'Could not look up ' + d + '. Try again in a moment.',
  dns_elsewhere: d => d + ' points to another address. This is normal behind a proxy such as Cloudflare. Otherwise HTTPS fails and the site stays private. Choose Put online again to continue.',
  domain_taken: () => 'Another site on this server uses this domain. Choose another one.',
  invalid: () => 'Enter a domain like shop.example.com, without https:// or a path.'
}
export const publishProblem = (code: any, domain = 'This domain') => Object.hasOwn(problems, code ?? '') ? problems[code](domain) : ''

export function publishDialog(site: { name: string; rev: number; container?: boolean }, check: (domain: string) => string, domain = '', code = '') {
  const problem = publishProblem(code, domain)
  return {
    title: 'Put site online?',
    text: code === 'dns_elsewhere' ? problem
      : 'Point your domain to this server. It will replace the temporary address and anyone can visit over HTTPS. A .test domain stays local to this server.' + (site.container ? ' This runs no commands.' : ''),
    label: 'Put online',
    facts: [['Private preview', site.name], ['Release', 'r' + site.rev]],
    fields: [['Domain']],
    values: { Domain: domain },
    ...(problem && code !== 'dns_elsewhere' && { error: problem }),
    validate(values: { Domain: string }) {
      values.Domain = values.Domain.trim().toLowerCase()
      return check(values.Domain)
    }
  }
}
