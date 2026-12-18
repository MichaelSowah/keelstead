// SPDX-License-Identifier: AGPL-3.0-only
import { createServer } from 'node:http'
import { render } from './page.mjs'

const server = createServer({ requestTimeout: 15000, headersTimeout: 5000 }, async (req, res) => {
  if (req.method === 'GET' && req.url === '/health') {
    return res.writeHead(200, { 'Content-Type': 'text/plain' }).end('ok\n')
  }
  if (req.url !== '/' || !['GET', 'POST'].includes(req.method)) {
    return res.writeHead(404).end()
  }
  let name
  if (req.method === 'POST') {
    if (req.headers['content-type'] !== 'application/x-www-form-urlencoded') {
      return res.writeHead(415).end()
    }
    const parts = []
    let size = 0
    try {
      for await (const chunk of req) {
        size += chunk.length
        if (size > 1024) return res.writeHead(413).end()
        parts.push(chunk)
      }
    } catch {
      return res.destroy()
    }
    name = new URLSearchParams(Buffer.concat(parts).toString()).get('name')
  }
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' }).end(render(name))
})

process.once('SIGTERM', () => {
  server.close()
  setTimeout(() => process.exit(1), 10000).unref()
})
server.listen(8080, '0.0.0.0')
