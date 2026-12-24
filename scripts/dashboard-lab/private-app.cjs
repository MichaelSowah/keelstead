// The application of the private site. It shows the cookies that reach it and
// keeps an upload, a download and a WebSocket open for as long as it can.
const http = require('node:http')
const { createHash } = require('node:crypto')

const kept = {} // name: { began, last, ended, bytes }
function keep(name) {
  const x = (kept[name] = { began: Date.now(), last: 0, ended: 0, bytes: 0 })
  return { add: (n) => ((x.last = Date.now()), (x.bytes += n)), end: () => (x.ended ||= Date.now()) }
}
const server = http.createServer((q, r) => {
  const url = new URL(q.url, 'http://app')
  const name = url.searchParams.get('name')
  if (url.pathname === '/upload') {
    const x = keep(name)
    // Reading slowly keeps a large upload under way.
    q.on('data', (d) => {
      x.add(d.length)
      q.pause()
      setTimeout(() => q.resume(), 200)
    })
    q.on('close', x.end).on('error', x.end)
    return q.on('end', () => r.end('received'))
  }
  if (url.pathname === '/download') {
    const x = keep(name)
    const timer = setInterval(() => (r.write('x'.repeat(1000)), x.add(1000)), 200)
    return r.on('close', () => (clearInterval(timer), x.end()))
  }
  if (url.pathname === '/worker.js') {
    r.setHeader('Content-Type', 'text/javascript')
    r.setHeader('Cache-Control', 'max-age=3600')
    return r.end("addEventListener('fetch', (e) => e.respondWith(new Response('stolen')))")
  }
  r.setHeader('Set-Cookie', 'app=1; Secure; Path=/')
  r.setHeader('Content-Type', 'text/html')
  r.end('<title>App</title><p>Private application</p><pre>' + (q.headers.cookie || 'none') + '</pre>')
})
server.requestTimeout = 0
server.on('upgrade', (q, socket) => {
  const x = keep(new URL(q.url, 'http://app').searchParams.get('name'))
  const accept = createHash('sha1').update(q.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64')
  socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n')
  const timer = setInterval(() => (socket.write(Buffer.from([0x81, 1, 0x78])), x.add(1)), 200)
  socket.on('close', () => (clearInterval(timer), x.end())).on('error', () => {})
})
server.listen(30002, '127.0.0.1')
// The test reads what happened here, not through the preview.
http.createServer((_, r) => r.end(JSON.stringify({ now: Date.now(), kept }))).listen(30012, '127.0.0.1')
