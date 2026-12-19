// Loopback only. Never serve the project tree or proxy operator requests.
import { createServer as https } from 'node:https'
import { createServer as http } from 'node:http'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'

const root = resolve('../bin/ui-review')
const key = root + '/localhost.key'
const cert = root + '/localhost.crt'
if (!existsSync(key) || !existsSync(cert) || Date.now() - statSync(cert).mtimeMs > 6 * 86400000) {
  execFileSync(
    'openssl',
    [
      'req',
      '-x509',
      '-newkey',
      'rsa:2048',
      '-nodes',
      '-days',
      '7',
      '-subj',
      '/CN=localhost',
      '-addext',
      'subjectAltName=DNS:localhost,IP:127.0.0.1',
      '-keyout',
      key,
      '-out',
      cert
    ],
    { stdio: 'ignore' }
  )
}
const types = {
  html: 'text/html; charset=utf-8',
  css: 'text/css',
  js: 'text/javascript',
  woff2: 'font/woff2',
  svg: 'image/svg+xml'
}
function serve(req, res) {
  const path = req.url.split('?')[0]
  if (
    !['GET', 'HEAD'].includes(req.method) ||
    !/^(localhost|127\.0\.0\.1):(?:9444|9445)$/.test(req.headers.host) ||
    !/^\/(?:index\.html|assets\/[\w.-]+\.(?:css|js|woff2|svg))?$/.test(path)
  ) {
    res.writeHead(404).end()
    return
  }
  const file = root + '/public' + (path === '/' ? '/index.html' : path)
  if (!existsSync(file)) return res.writeHead(404).end()
  res.writeHead(200, {
    'Content-Type': types[file.split('.').pop()],
    'Cache-Control': 'no-store',
    'Content-Security-Policy':
      "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'",
    'X-Content-Type-Options': 'nosniff'
  })
  res.end(req.method === 'HEAD' ? undefined : readFileSync(file))
}
https({ key: readFileSync(key), cert: readFileSync(cert) }, serve).listen(9444, '127.0.0.1', () =>
  console.log('https://localhost:9444/#/sites')
)
http(serve).listen(9445, '127.0.0.1', () => console.log('http://localhost:9445/#/sites'))
