# SPDX-License-Identifier: AGPL-3.0-only
import os, json, hashlib, tarfile, io, gzip, http.server
files = {}

def item(media, data):
    if isinstance(data, dict):
        data = json.dumps(data).encode()
    key = 'sha256:' + hashlib.sha256(data).hexdigest()
    files[key] = (media, data)
    return {'digest': key, 'mediaType': media, 'size': len(data)}
tar = io.BytesIO()
with tarfile.open(mode='w', fileobj=tar) as t:
    b = open('/tmp/service', 'rb').read()
    info = tarfile.TarInfo('service')
    info.size = len(b)
    info.mode = 493
    t.addfile(info, io.BytesIO(b))
    # Stand-in executables record observable work. No framework downloads.
    for name in ['app/bin/worker', 'app/bin/scheduler', 'usr/local/bin/php', 'artisan']:
        link = tarfile.TarInfo(name)
        link.type, link.linkname, link.mode = tarfile.LNKTYPE, 'service', 0o755
        t.addfile(link)
diff = 'sha256:' + hashlib.sha256(tar.getvalue()).hexdigest()
base = 'application/vnd.docker.'
layer = item(base + 'image.rootfs.diff.tar.gzip', gzip.compress(tar.getvalue(), mtime=0))
for v in [1, 2]:
    config = item(base + 'container.image.v1+json', {'architecture': {'x86_64': 'amd64', 'aarch64': 'arm64'}[os.uname().machine], 'os': 'linux', 'rootfs': {'type': 'layers', 'diff_ids': [diff]}, 'config': {'Env': ['PATH=/usr/local/bin:/usr/bin:/bin', 'KS_REV=' + str(v)], 'Entrypoint': ['/service'], 'User': '65532:65532'}})
    typ = base + 'distribution.manifest.v2+json'
    key = item(typ, {'schemaVersion': 2, 'mediaType': typ, 'config': config, 'layers': [layer]})['digest']
    open('/tmp/digest' + str(v), 'w').write(key)

if os.path.isfile('/tmp/laravel_registry.py'):
    import laravel_registry
    laravel_registry.publish(item, base)

class Registry(http.server.BaseHTTPRequestHandler):

    def do_GET(self):
        k = self.path.split('/')[-1]
        if self.path == '/v2/':
            (media, data) = ('application/json', b'{}')
        elif k in files:
            (media, data) = files[k]
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header('Content-Type', media)
        self.send_header('Content-Length', str(len(data)))
        self.send_header('Docker-Distribution-API-Version', 'registry/2.0')
        if k:
            self.send_header('Docker-Content-Digest', k)
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(data)
    do_HEAD = do_GET
http.server.HTTPServer(('127.0.0.1', 5015), Registry).serve_forever()
