# SPDX-License-Identifier: AGPL-3.0-only
# The services behind the proxies of proxy.py. Runs in a network of its own.
#   services.py CERTIFICATES ADDRESS PORT NAME [STATUS]
# NAME is the certificate that it shows, or - for plain HTTP.
import base64
import hashlib
import http.server
import json
import socket
import ssl
import sys
import time

folder, address, port, name = sys.argv[1:5]
status = int(sys.argv[5]) if len(sys.argv) > 5 else 200


class Service(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def reply(self, code, data, **head):
        self.send_response(code)
        for k, v in head.items():
            self.send_header(k, v)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == '/redirect':
            return self.reply(302, b'', Location='http://169.254.169.254/latest/meta-data/')
        if self.path == '/socket':
            return self.echo()
        if self.path == '/stream':
            self.send_response(200)
            self.send_header('Transfer-Encoding', 'chunked')
            self.end_headers()
            for n in range(20):
                part = ('%s %d\n' % (address, n)).encode()
                self.wfile.write(b'%x\r\n%s\r\n' % (len(part), part))
                self.wfile.flush()
                time.sleep(.25)
            return self.wfile.write(b'0\r\n\r\n')
        self.reply(status, json.dumps({'address': address, 'host': self.headers['Host'], 'forwarded': self.headers['X-Forwarded-Host'],
                                       'scheme': self.headers['X-Forwarded-Proto'], 'path': self.path}).encode())

    def do_POST(self):
        left, seen = int(self.headers['Content-Length']), hashlib.sha256()
        while left:
            data = self.rfile.read(min(left, 1 << 20))
            if not data:
                return
            seen.update(data)
            left -= len(data)
        self.reply(200, seen.hexdigest().encode())

    def echo(self):
        key = self.headers['Sec-WebSocket-Key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
        self.send_response(101)
        for k, v in {'Upgrade': 'websocket', 'Connection': 'Upgrade', 'Sec-WebSocket-Accept': base64.b64encode(hashlib.sha1(key.encode()).digest()).decode()}.items():
            self.send_header(k, v)
        self.end_headers()
        while data := self.connection.recv(65536):
            self.connection.sendall(address.encode() + b' ' + data)
        self.close_connection = True

    def log_message(self, *_):
        pass


class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True
    request_queue_size = 128

    def handle_error(self, *_):
        pass


server = Server((address, int(port)), Service)
if name != '-':
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain('%s/%s.pem' % (folder, name))
    server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
server.serve_forever()
