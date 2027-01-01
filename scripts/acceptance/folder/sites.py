# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of sites.sh only.
import contextlib
import gzip
import hashlib
import http.client
import http.server
import io
import json
import os
import pathlib
import pickle
import pty
import re
import select
import shutil
import signal
import socket
import sqlite3
import ssl
import subprocess
import sys
import tarfile
import threading
import time
import uuid

LAB = pathlib.Path('/root/lab')
CA = '/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt'
REPO = '127.0.0.1:5015/demo/app'
KEY = '/etc/keelstead/key-v2'
assert pathlib.Path('/run/.containerenv').exists(), 'disposable guest only'
assert not re.search(r'^\S+\t0{8}\t', pathlib.Path('/proc/net/route').read_text(), re.M), 'offline guest only'


def run(*args, ok=True, **kw):
    r = subprocess.run(args, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, **kw)
    if ok and r.returncode:
        raise SystemExit('FAIL %s\n%s' % (' '.join(args), r.stdout[-3000:]))
    return r


def ks(*args, **kw):
    return run('keelstead', *args, **kw).stdout


def refused(text, *args, **kw):
    r = run('keelstead', *args, ok=False, **kw)
    if r.returncode == 0 or text not in r.stdout:
        raise SystemExit('FAIL expected refusal %r from %s\n%d %s' % (text, ' '.join(args), r.returncode, r.stdout[-2000:]))


def field(text, name):
    m = re.search('^' + re.escape(name) + r':\s+(\S+)', text, re.M)
    if not m:
        raise SystemExit('FAIL no %s in\n%s' % (name, text[-2000:]))
    return m[1]


def confirm(*args, question=b'[y/N]', answer=b'yes\n', times=1):
    """Answer terminal questions, as an operator would."""
    pid, fd = pty.fork()
    if pid == 0:
        os.execvp('keelstead', ['keelstead', *args])
    out, asked, end = b'', 0, time.time() + 90
    while time.time() < end:
        if select.select([fd], [], [], 1)[0]:
            try:
                data = os.read(fd, 4096)
            except OSError:
                break
            if not data:
                break
            out += data
        if asked < times and out.count(question) > asked:
            time.sleep(.3)
            os.write(fd, answer)
            asked += 1
    code = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
    if code:
        raise SystemExit('FAIL %s\n%s' % (args, out.replace(answer.strip(), b'***').decode()))
    return out.decode()


# Images: a registry with one program in several folders.
files = {}


def item(media, data):
    if isinstance(data, dict):
        data = json.dumps(data).encode()
    key = 'sha256:' + hashlib.sha256(data).hexdigest()
    files[key] = (media, data)
    return {'digest': key, 'mediaType': media, 'size': len(data)}


# The active lines of the official file, which the engine compares.
SERVER = (LAB / 'frankenphp.txt').read_text()


def layer(folders, server=SERVER, app='app'):
    out = io.BytesIO()
    with tarfile.open(mode='w', fileobj=out) as t:
        def add(name, data=b'', mode=0o644, typ=tarfile.REGTYPE, link=''):
            info = tarfile.TarInfo(name)
            info.size, info.mode, info.type, info.linkname = len(data), mode, typ, link
            t.addfile(info, io.BytesIO(data))
        for name in [app, app + '/bin', *(app + '/' + f.strip('/') for f in folders), app + '/bare', 'usr', 'usr/local', 'usr/local/bin', 'etc', 'etc/frankenphp']:
            add(name, mode=0o755, typ=tarfile.DIRTYPE)
        add(app + '/closed', mode=0o700, typ=tarfile.DIRTYPE)
        add('service', (LAB / 'web').read_bytes(), 0o755)
        for name in [app + '/bin/worker', app + '/bin/scheduler', app + '/bin/where', 'usr/local/bin/php', 'usr/local/bin/node', 'usr/local/bin/frankenphp']:
            add(name, mode=0o755, typ=tarfile.LNKTYPE, link='service')
        add(app + '/link', typ=tarfile.SYMTYPE, link='web')
        for name in ['', *folders]:
            add(app + '/' + name + 'page.html', (name.strip('/') or 'top').encode())
            add(app + '/' + name + 'server.js', b'// entry\n')
        add(app + '/artisan', b'<?php\n')
        add('etc/frankenphp/Caddyfile', server.encode())
    return out.getvalue()


def publish(kind, rev, workdir='/app', folders=('web/', 'other/', 'public/'), server=SERVER, env=()):
    base = 'application/vnd.docker.'
    raw = layer(folders, server, workdir.strip('/') or 'app')
    entry = {'node': ['/usr/local/bin/node', 'server.js'],
             'php': ['/usr/local/bin/frankenphp', 'run', '--config', '/etc/frankenphp/Caddyfile']}.get(kind, ['/service'])
    config = item(base + 'container.image.v1+json', {
        'architecture': {'x86_64': 'amd64', 'aarch64': 'arm64'}[os.uname().machine], 'os': 'linux',
        'rootfs': {'type': 'layers', 'diff_ids': ['sha256:' + hashlib.sha256(raw).hexdigest()]},
        'config': {'Env': ['PATH=/usr/local/bin:/usr/bin:/bin', 'KS_REV=' + str(rev), *env], 'Entrypoint': entry, 'User': '65532:65532', 'WorkingDir': workdir}})
    typ = base + 'distribution.manifest.v2+json'
    return REPO + '@' + item(typ, {'schemaVersion': 2, 'mediaType': typ, 'config': config,
                                   'layers': [item(base + 'image.rootfs.diff.tar.gzip', gzip.compress(raw, 1, mtime=0))]})['digest']


class Registry(http.server.BaseHTTPRequestHandler):
    def handle(self):
        # Docker tries TLS first and falls back only on an HTTP status line.
        if self.rfile.peek(1)[:1] == b'\x16':
            self.wfile.write(b'HTTP/1.0 400 Bad Request\r\nContent-Length: 0\r\n\r\n')
            self.connection.shutdown(socket.SHUT_WR)
            while self.connection.recv(65536):
                pass
            return
        super().handle()

    def do_GET(self):
        key = self.path.split('/')[-1]
        media, data = ('application/json', b'{}') if self.path == '/v2/' else files.get(key, (None, None))
        if media is None:
            return self.send_error(404)
        self.send_response(200)
        self.send_header('Content-Type', media)
        self.send_header('Content-Length', str(len(data)))
        self.send_header('Docker-Distribution-API-Version', 'registry/2.0')
        if key:
            self.send_header('Docker-Content-Digest', key)
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(data)
    do_HEAD = do_GET

    def log_message(self, *_):
        pass


class Application(Registry):
    """The proxied application answers every path it receives."""
    def do_GET(self):
        data = ('app %s %s' % (self.command, self.path)).encode()
        self.send_response(200)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(data)
    do_HEAD = do_POST = do_GET


def listen(port, handler):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', port), handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()


def get(domain, path='/', *extra):
    r = run('curl', '-sS', '--noproxy', '*', '--path-as-is', '--max-time', '5', '--cacert', CA, '--resolve', domain + ':8443:127.0.0.1',
            '-w', '\n%{http_code}', *extra, 'https://' + domain + ':8443' + path)
    body, _, code = r.stdout.rpartition('\n')
    return int(code), body


def expect(domain, want, path='/', *extra):
    got = get(domain, path, *extra)
    if got != want:
        raise SystemExit('FAIL %s%s returned %r, want %r' % (domain, path, got, want))


def reloads():
    return run('journalctl', '-u', 'caddy', '-o', 'cat', '--no-pager').stdout.count('Reloaded caddy')


def moments():
    """When Caddy changed and when systemd saw the agent die, for a drop."""
    text = run('journalctl', '-u', 'caddy', '-u', 'keelstead-agent', '-o', 'short-unix', '--no-pager').stdout
    found = re.findall(r'^(\d+\.\d+) \S+ \S+: (.*(?:Reloading|Reloaded|Started|Stopped) caddy.*|.*caddy.service: .*|.*status=9/KILL.*)$', text, re.M)
    return [(float(at), what.strip()) for at, what in found]


def ok(text):
    print('ok   ' + text, flush=True)


class Visitor(threading.Thread):
    """Open a new connection for every request until told to stop."""

    def __init__(self, domain, pages):
        super().__init__(daemon=True)
        self.domain, self.pages, self.total, self.dropped, self.wrong, self.done = domain, pages, 0, [], [], False
        self.start()

    def run(self):
        context = ssl.create_default_context(cafile=CA)
        while not self.done:
            begun, step = time.time(), 'connect'
            try:
                s = context.wrap_socket(socket.create_connection(('127.0.0.1', 8443), timeout=5), server_hostname=self.domain)
                c = http.client.HTTPConnection(self.domain, 8443)
                c.sock = s
                step = 'request'
                c.request('GET', self.pages[0], headers={'Host': self.domain + ':8443'})
                r = c.getresponse()
                body = r.read().decode()
                s.close()
                if r.status != 200 or body not in self.pages[1]:
                    self.wrong.append((r.status, body[:80]))
            except (OSError, http.client.HTTPException) as e:
                self.dropped.append((begun, time.time(), step, repr(e)))
            self.total += 1
            time.sleep(.01)

    def close(self):
        end = time.time() + 20
        while self.total <= 20 and time.time() < end:
            time.sleep(.1)
        self.done = True
        self.join()
        assert self.total > 20 and not self.wrong, (self.domain, self.total, self.wrong[:3])
        events = moments() if self.dropped else []
        for begun, end, step, error in self.dropped:
            near = min(events, key=lambda e: abs(e[0] - end), default=None)
            print('     dropped %s at %.3f after %.3f s in %s: %s; nearest event %s' % (
                self.domain, end, end - begun, step, error, '%+.3f s %s' % (near[0] - end, near[1]) if near else 'none'), flush=True)
        return '%s %d requests, %d dropped' % (self.domain, self.total, len(self.dropped))


class Site:
    def __init__(self, domain, rev=0):
        self.domain, self.rev = domain, rev

    def activate(self, output):
        ks('site', 'activate', self.domain, '--candidate=' + field(output, 'Candidate'), '--local', '--expected-revision=%d' % self.rev)
        self.rev += 1

    def deploy(self, *args):
        self.activate(ks('site', 'deploy', self.domain, *args, '--private', '--expected-revision=%d' % self.rev))

    def root(self, folder):
        self.activate(ks('site', 'root', self.domain, folder, '--private', '--expected-revision=%d' % self.rev))

    def rollback(self):
        ks('site', 'rollback', self.domain, '--expected-revision=%d' % self.rev)
        self.rev += 1

    def restart(self):
        ks('site', 'restart', self.domain, '--expected-revision=%d' % self.rev)
        self.rev = int(field(ks('site', 'status', self.domain), 'Revision'))

    def id(self):
        return field(ks('site', 'status', self.domain), 'ID')

    def noted(self, name):
        f = '/srv/keelstead/sites/%s/%s/uploads/%s' % (self.application, self.id(), name)
        return pathlib.Path(f).read_text().split('\n')[:-1] if os.path.exists(f) else []


def waited(site, name, count):
    for _ in range(100):
        lines = site.noted(name)
        if len(lines) >= count:
            return lines
        time.sleep(.1)
    raise SystemExit('FAIL %s wrote no %s line %d: %r' % (site.domain, name, count, site.noted(name)))


def stage_of(site, target):
    base = field(ks('site', 'clone', site.domain, target, '--prepare', '--expected-revision=%d' % site.rev), 'Baseline')
    out = ks('site', 'clone', site.domain, target, '--allocate=' + base)
    st = Site(target)
    st.baseline = base
    st.allocated = out
    return st


def retire(domain):
    token = re.search(r'--confirm=(\S+)', ks('site', 'delete', domain))[1]
    ks('site', 'delete', domain, '--confirm=' + token)


def promote(st, site, *extra, stdin=None, schema=()):
    cmd = ['site', 'promote', st.domain, site.domain, '--baseline=' + st.baseline, '--stage-revision=%d' % st.rev, *extra]
    preview = ks(*cmd, '--check')
    ks(*cmd, '--confirm=' + field(preview, 'Confirmation'), *schema, input=stdin)
    site.rev += 1
    return preview


def restored(site, target, checks, wrong=(), bid=None):
    """Back up one site and open a private copy from the decrypted archive.
    Without a target, only see that the wrong ones are refused."""
    bid = bid or field(ks('site', 'backup', site.domain), 'Backup')
    ks('backup', 'verify', bid)
    [sealed] = [p for p in pathlib.Path('/var/lib/keelstead/backups', bid).iterdir() if p.suffix == '.age']
    plain = LAB / ('%s.tar' % target)
    old = os.umask(0o077)
    run('age', '-d', '-i', str(LAB / 'identity'), '-o', str(plain), str(sealed))
    os.umask(old)
    for name, text in wrong:
        with open(KEY, 'rb') as key:
            refused(text, 'backup', 'restore', bid, '--to=' + name, '--archive=' + str(plain), '--check', stdin=key)
    if not target:
        plain.unlink()
        return
    cmd = ['backup', 'restore', bid, '--to=' + target, '--archive=' + str(plain)]
    with open(KEY, 'rb') as key:
        token = re.search(r'(?:Confirmation:\s+|--confirm=)(\S+)', ks(*cmd, '--check', stdin=key))[1]
    with open(KEY, 'rb') as key:
        ks(*cmd, '--confirm=' + token, stdin=key)
    plain.unlink()
    for path, want in checks:
        expect(target, want, path)


def container(kind):
    images = [publish(kind, 1), publish(kind, 2)]
    php = kind == 'php'
    site = Site(kind + '.test')

    def page(rev, folder):
        if php:
            return 200, '%d|/app|%s' % (rev, folder or 'public')
        return 200, '%d|/app%s|%s' % (rev, '/' + folder if folder else '', folder or 'top')

    def place(folder):
        return '/app' if php or not folder else '/app/' + folder

    ks('site', 'create', site.domain, '--type=' + kind, '--port=8080', '--health=/', '--database=postgresql')
    site.application = site.id()
    ks('site', 'uploads', site.domain, '--enable')
    ks('site', 'authorize', site.domain, '--repository=' + REPO)
    site.deploy('--image=' + images[0])
    expect(site.domain, page(1, ''))
    worker = ['php', 'artisan', 'queue:work'] if php else ['/app/bin/worker', 'default']
    scheduler = ['php', 'artisan', 'schedule:work'] if php else ['/app/bin/scheduler']
    ks('site', 'worker', site.domain, '--enable', '--replicas=1', '--drain-timeout=5', '--', *worker)
    ks('site', 'scheduler', site.domain, '--enable', '--drain-timeout=5', '--', *scheduler)
    for name in ['worker', 'scheduler']:
        assert waited(site, name, 1) == ['/app'], site.noted(name)

    st = stage_of(site, 'stage-%s.test' % kind)
    st.application = site.application
    ks('site', 'authorize', st.domain, '--repository=' + REPO)
    st.activate(ks('site', 'clone', site.domain, st.domain, '--launch=' + st.baseline))
    expect(st.domain, page(1, ''))
    before = reloads()
    for folder, text in [('missing', 'no folder with that name'), ('Web', 'no folder with that name'), ('link', 'is a link'),
                         ('web/missing', 'no folder with that name'), ('closed', 'cannot open that folder'), ('/web', 'leading slash'), ('../etc', 'folder inside the release')]:
        refused(text, 'site', 'root', st.domain, folder, '--private', '--expected-revision=1')
        expect(st.domain, page(1, ''))
    if kind == 'node':
        # The folder exists, but the relative entry file does not.
        r = run('keelstead', 'site', 'root', st.domain, 'bare', '--private', '--expected-revision=1', ok=False)
        assert r.returncode, r.stdout
        ks('site', 'reconcile')
        expect(st.domain, page(1, ''))
    left = run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.role=folder-check').stdout
    assert left == '', left
    ok(kind + ': wrong folders refused, staging still serves and no check container remains')

    st.root('web')
    expect(st.domain, page(1, 'web'))
    expect(site.domain, page(1, ''))
    refused('already uses that folder', 'site', 'root', st.domain, 'web', '--private', '--expected-revision=2')
    waiting = ks('site', 'root', st.domain, 'other', '--private', '--expected-revision=2')
    refused('with other is waiting; discard or activate it first', 'site', 'root', st.domain, 'public', '--private', '--expected-revision=2')
    ks('site', 'discard', st.domain, '--candidate=' + field(waiting, 'Candidate'))
    expect(st.domain, page(1, 'web'))

    command = ['/app/bin/where', 'one', 'slow']
    migrate = ['site', 'run', st.domain, '--image=' + images[0], '--migration', '--migration-id=one', '--backup-confirmed']
    if not php:
        refused('--root=FOLDER', *migrate, '--', *command)
        migrate.insert(4, '--root=web')
    ks('site', 'backup', st.domain)
    # Lose the command line while its migration runs in the folder.
    child = subprocess.Popen(['keelstead', *migrate, '--', *command], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    waited(st, 'commands', 1)
    child.send_signal(signal.SIGKILL)
    child.wait()
    refused('still running', 'site', 'reconcile')
    time.sleep(4)
    ks('site', 'reconcile')
    ks('site', 'reconcile')
    assert 'already applied' in ks(*migrate, '--', *command)
    assert st.noted('commands') == ['one ' + place('web')], st.noted('commands')
    history = ks('site', 'migrations', st.domain)
    assert php or ' folder=web ' in history, history
    ok(kind + ': a killed migration finishes once in ' + place('web'))
    promoting = ['site', 'promote', st.domain, site.domain, '--baseline=' + st.baseline]
    backups = os.listdir('/var/lib/keelstead/backups')
    if not php:
        # The same ID cannot be reused from another folder, and a release in
        # another folder does not carry the tested migration.
        refused('it cannot run in other', *[v.replace('--root=web', '--root=other') for v in migrate], '--', *command)
        token = field(ks(*promoting, '--stage-revision=2', '--check'), 'Confirmation')
        st.root('other')
        refused('expected the reviewed active staging revision', *promoting, '--stage-revision=2', '--confirm=' + token, '--schema=expand', '--commands-stdin', input=json.dumps([command]))
        refused('was tested in web, but staging now starts in other', *promoting, '--stage-revision=3', '--check')
        assert os.listdir('/var/lib/keelstead/backups') == backups and site.noted('commands') == []
        expect(site.domain, page(1, ''))
        st.root('web')
        ok(kind + ': a migration tested in web is refused for another folder, before any backup or command')
    else:
        # PHP commands stay in /app, so only the served folder changes.
        st.root('other')
        st.root('web')
    preview = promote(st, site, stdin=json.dumps([command]), schema=['--schema=expand', '--commands-stdin'])
    assert '\nFolder: web\n' in preview and (php or ' folder=web staging-job=' in preview), preview
    expect(site.domain, page(1, 'web'))
    assert site.noted('commands') == ['one ' + place('web')], site.noted('commands')
    for name in ['worker', 'scheduler']:
        assert waited(site, name, 2)[-1] == place('web'), site.noted(name)
    ok(kind + ': promoted with its folder, processes and migration in ' + place('web'))
    assert ks('site', 'run', site.domain, '--', '/app/bin/where').strip().endswith(place('web'))
    if not php:
        refused('--root=FOLDER', 'site', 'run', site.domain, '--image=' + images[0], '--', '/app/bin/where')
        for flag, want in [('--root=other', '/app/other'), ('--default-root', '/app')]:
            assert ks('site', 'run', site.domain, '--image=' + images[0], flag, '--', '/app/bin/where').strip().endswith(want)

    site.restart()
    expect(site.domain, page(1, 'web'))
    ks('site', 'stop', site.domain)
    ks('site', 'start', site.domain)
    expect(site.domain, page(1, 'web'))
    site.rollback()
    expect(site.domain, page(1, ''))
    assert waited(site, 'worker', 4)[-1] == '/app'
    site.rollback()
    expect(site.domain, page(1, 'web'))
    site.deploy('--image=' + images[1])
    expect(site.domain, page(2, 'web'))
    lost = publish(kind, 4, folders=('public/',))
    refused('no folder with that name', 'site', 'deploy', site.domain, '--image=' + lost, '--private', '--expected-revision=%d' % site.rev)
    expect(site.domain, page(2, 'web'))
    if kind == 'go':
        # An image from the earlier template has no working directory.
        old = publish(kind, 3, '')
        refused('does not support choosing a folder', 'site', 'deploy', site.domain, '--image=' + old, '--private', '--expected-revision=%d' % site.rev)
        expect(site.domain, page(2, 'web'))
        site.deploy('--image=' + old, '--default-root')
        assert get(site.domain) == (200, '3|/|'), get(site.domain)
        site.restart()
        assert ks('site', 'run', site.domain, '--', '/app/bin/where').strip().endswith('/')
        site.deploy('--image=' + images[1], '--root=web')
        expect(site.domain, page(2, 'web'))
        site.rollback()
        assert get(site.domain) == (200, '3|/|'), get(site.domain)
        site.rollback()
        expect(site.domain, page(2, 'web'))
        ok('go: earlier image, new image with a folder and rollback to the earlier one')
    if php:
        ks('site', 'env', 'set', st.domain, 'OTHER=1')
        for name in ['SERVER_ROOT=/app', 'CADDY_SERVER_EXTRA_DIRECTIVES=root /app']:
            refused('SERVER_ROOT', 'site', 'env', 'set', st.domain, name)
        # Each of these images would serve the whole project.
        snippet = '(unused) {\nroot {$SERVER_ROOT:public/}\n}\n'
        for n, change in enumerate([
                {'server': snippet + ':8080 {\nroot /app\nphp_server\n}\n'},
                {'server': SERVER.replace('php_server {', 'root /app\nphp_server {')},
                {'env': ['CADDY_SERVER_EXTRA_DIRECTIVES=root /app']},
                {'workdir': '/app data'}]):
            custom = publish(kind, 10 + n, **change)
            refused('standard FrankenPHP configuration', 'site', 'deploy', site.domain, '--image=' + custom, '--private', '--expected-revision=%d' % site.rev)
            expect(site.domain, page(2, 'web'))
        ok('php: an unused snippet, a second root, extra directives and a directory with a space are refused')
        out = ks('site', 'root', st.domain, '.', '--private', '--expected-revision=%d' % st.rev)
        assert 'composer.json' in out, out
        st.activate(out)
        expect(st.domain, (200, '1|/app|top'))
    assert reloads() == before, 'a container folder reloaded Caddy'
    ok(kind + ': restart, stop, rollback and roll forward keep each release in its folder, no Caddy reload')
    restored(site, 'copy-%s.test' % kind, [('/', page(2, 'web'))])
    ok(kind + ': backup, verification and private restore keep the folder')
    for domain in ['copy-%s.test' % kind, st.domain]:
        retire(domain)
    return site


def bundle(name, tree):
    root = LAB / name
    for path, text in tree.items():
        f = root / path
        f.parent.mkdir(parents=True, exist_ok=True)
        f.write_text(text)
    return str(root)


def static():
    site = Site('static.test')
    first = bundle('bundle', {'index.html': 'top', 'secret.txt': 'top only', 'dist/index.html': 'dist', 'dist/a.txt': 'dist file',
                              'dist/en/index.html': 'english', 'empty/readme.txt': 'none'})
    ks('site', 'create', site.domain, '--type=static')
    site.deploy('--dir=' + first)
    expect(site.domain, (200, 'top'))
    st = stage_of(site, 'stage-static.test')
    st.activate(ks('site', 'status', st.domain))
    for folder, text in [('missing', 'no folder with that name'), ('Dist', 'no folder with that name'), ('empty', 'index.html'), ('dist/', 'folder inside the release')]:
        refused(text, 'site', 'root', st.domain, folder, '--private', '--expected-revision=1')
    expect(st.domain, (200, 'top'))
    st.root('dist')
    expect(st.domain, (200, 'dist'))
    for path in ['/secret.txt', '/../secret.txt', '/%2e%2e/secret.txt', '/..%2fsecret.txt', '/dist/a.txt']:
        code, body = get(st.domain, path)
        assert code in (400, 403, 404) and 'top only' not in body, (path, code, body)
    expect(site.domain, (200, 'top only'), '/secret.txt')
    promote(st, site)
    expect(site.domain, (200, 'dist file'), '/a.txt')
    before = reloads()
    site.root('dist/en')
    expect(site.domain, (200, 'english'))
    site.rollback()
    expect(site.domain, (200, 'dist'))
    site.rollback()
    expect(site.domain, (200, 'english'))
    site.root('--default')
    expect(site.domain, (200, 'top'))
    site.rollback()
    expect(site.domain, (200, 'english'))
    second = bundle('bundle2', {'index.html': 'top two', 'other/index.html': 'x'})
    refused('no folder with that name', 'site', 'deploy', site.domain, '--dir=' + second, '--private', '--expected-revision=%d' % site.rev)
    expect(site.domain, (200, 'english'))
    assert reloads() == before, 'a second folder reloaded Caddy'
    ok('static: promoted folder, two more folders, default and rollback without a reload; a bundle without the folder is refused')
    restored(site, 'copy-static.test', [('/', (200, 'english'))])
    ok('static: backup, verification and private restore')
    for domain in ['copy-static.test', st.domain]:
        retire(domain)
    return site


def proxy():
    listen(18141, Application)
    listen(18142, Application)
    live, test = 'http://127.0.0.1:18141', 'http://127.0.0.1:18142'
    site = Site('proxy.test')
    built = bundle('built', {'top.txt': 'top file', 'assets/app.js': 'script', 'assets/a b.txt': 'space', 'assets/health': 'hidden'})
    ks('site', 'create', site.domain, '--type=proxy', '--health=/ready')
    ks('site', 'authorize', site.domain, '--upstream=' + live)
    site.deploy('--upstream=' + live)
    expect(site.domain, (200, 'app GET /app.js'), '/app.js')
    refused('uploaded files', 'site', 'root', site.domain, 'assets', '--private', '--expected-revision=1')
    st = stage_of(site, 'stage-proxy.test')
    ks('site', 'authorize', st.domain, '--test-upstream=' + test)
    out = ks('site', 'deploy', st.domain, '--upstream=' + test, '--files=' + built, '--root=assets', '--dry-run')
    assert '3 files' in out, out
    st.deploy('--upstream=' + test, '--files=' + built, '--root=assets')
    for path, want in [('/app.js', 'script'), ('/a%20b.txt', 'space'), ('/', 'app GET /'), ('/top.txt', 'app GET /top.txt'), ('/app.js/', 'app GET /app.js/')]:
        expect(st.domain, (200, want), path)
    expect(st.domain, (200, 'app POST /app.js'), '/app.js', '-X', 'POST')
    out = promote(st, site, '--upstream=' + live)
    assert '3 files' in out, out
    expect(site.domain, (200, 'script'), '/app.js')
    before = reloads()
    site.root('--default')
    expect(site.domain, (200, 'top file'), '/top.txt')
    expect(site.domain, (200, 'app GET /app.js'), '/app.js')
    site.rollback()
    expect(site.domain, (200, 'script'), '/app.js')
    # The copy has no destination until somebody approves one on this server.
    restored(site, 'copy-proxy.test', [])
    copy = Site('copy-proxy.test')
    refused('authorize this exact upstream', 'site', 'deploy', copy.domain, '--upstream=' + live, '--private')
    ks('site', 'authorize', copy.domain, '--upstream=' + live)
    copy.deploy('--upstream=' + live, '--files=' + built, '--root=assets')
    expect(copy.domain, (200, 'script'), '/app.js')
    ok('proxy: files, folder, promotion, rollback and private restore')
    retire('copy-proxy.test')
    # A tested release without files removes them from production.
    retire(st.domain)
    st = stage_of(site, 'stage-proxy.test')
    ks('site', 'authorize', st.domain, '--test-upstream=' + test)
    st.deploy('--upstream=' + test)
    expect(st.domain, (200, 'script'), '/app.js')
    st.deploy('--upstream=' + test, '--no-files')
    out = promote(st, site, '--upstream=' + live)
    assert 'this removes 3 files' in out, out
    expect(site.domain, (200, 'app GET /app.js'), '/app.js')
    site.rollback()
    expect(site.domain, (200, 'script'), '/app.js')
    ok('proxy: promotion removes the files, rollback brings them back')
    retire(st.domain)
    return site


def evidence(bid):
    db = sqlite3.connect('file:/var/lib/keelstead/keelstead.db?mode=ro', uri=True)
    try:
        return db.execute('select count(*) from purge_coverage where archive_id=?', (bid,)).fetchone()[0]
    finally:
        db.close()


def upgrade():
    def full():
        bid = field(ks('backup', 'create'), 'Backup')
        ks('backup', 'verify', bid)
        return bid
    ks('site', 'worker', '--upgrade')
    for to in [26, 27, 28]:
        if to == 28:
            # Schema 27 keeps working and explains the missing step.
            site = Site('before.test')
            ks('site', 'create', site.domain, '--type=static')
            site.deploy('--dir=' + bundle('before', {'index.html': 'before', 'web/index.html': 'before web'}))
            refused('--to=28', 'site', 'root', site.domain, 'web', '--private', '--expected-revision=1')
            # The backup of a retired site adds removal evidence to the
            # inventory after its own snapshot. It still allows the upgrade.
            old = Site('retired.test')
            ks('site', 'create', old.domain, '--type=static')
            old.deploy('--dir=' + str(LAB / 'before'))
            stale = full()
            retire(old.domain)
            refused('inventory changed since backup', 'inventory', 'upgrade', '--to=28', '--backup=' + stale)
        bid = full()
        if to == 28:
            assert evidence(bid) == 1, 'the lab needs a fully covered retired site'
        out = confirm('inventory', 'upgrade', '--to=%d' % to, '--backup=' + bid)
        assert 'schema %d' % to in out, out
    expect('before.test', (200, 'before'))
    site.root('web')
    expect('before.test', (200, 'before web'))
    ok('schema 27 refuses folders and keeps serving; schema 28 keeps the site and allows them, also with a retired site')
    if (LAB / 'schema-29').exists():
        saved_data()
        expect('before.test', (200, 'before web'))
        ok('schema 29 keeps the sites')
    if (LAB / 'schema-30').exists():
        saved_data(30)
        expect('before.test', (200, 'before web'))
        ok('schema 30 keeps the sites')
    if (LAB / 'schema-31').exists():
        saved_data(31)
        expect('before.test', (200, 'before web'))
        ok('schema 31 keeps the sites')
    if (LAB / 'schema-32').exists():
        saved_data(32)
        expect('before.test', (200, 'before web'))
        ok('schema 32 keeps the sites')
    if (LAB / 'schema-33').exists():
        saved_data(33)
        expect('before.test', (200, 'before web'))
        ok('schema 33 keeps the sites')
    if (LAB / 'schema-34').exists():
        saved_data(34)
        expect('before.test', (200, 'before web'))
        ok('schema 34 keeps the sites')
    if (LAB / 'schema-35').exists():
        saved_data(35)
        expect('before.test', (200, 'before web'))
        ok('schema 35 keeps the sites')
    if (LAB / 'schema-36').exists():
        saved_data(36)
        expect('before.test', (200, 'before web'))
        ok('schema 36 keeps the sites')
    if (LAB / 'schema-37').exists():
        saved_data(37)
        expect('before.test', (200, 'before web'))
        ok('schema 37 keeps the sites')
    if (LAB / 'schema-38').exists():
        saved_data(38)
        expect('before.test', (200, 'before web'))
        ok('schema 38 keeps the sites')
    if (LAB / 'schema-39').exists():
        saved_data(39)
        expect('before.test', (200, 'before web'))
        ok('schema 39 keeps the sites')
    if (LAB / 'schema-40').exists():
        saved_data(40)
        expect('before.test', (200, 'before web'))
        ok('schema 40 keeps the sites')
    return site


def saved_data(to=29, beside=contextlib.nullcontext()):
    """beside is what goes on during the command itself."""
    bid = field(ks('backup', 'create'), 'Backup')
    ks('backup', 'verify', bid)
    with beside:
        out = confirm('inventory', 'upgrade', '--to=%d' % to, '--backup=' + bid)
    assert 'schema %d' % to in out, out
    if to >= 33:
        archives()


def archives():
    """What unpacks PHP projects, as the instructions for v0.4.5 say."""
    for unit in ['keelstead-archive.socket', 'keelstead-archive@.service']:
        run('install', '-m', '0644', str(LAB / 'packaging/systemd' / unit), '/etc/systemd/system/' + unit)
    # The helper of the page Files, as from v0.4.7.
    sockets = ['keelstead-archive.socket']
    if (LAB / 'packaging/systemd/keelstead-files.socket').exists():
        for unit in ['keelstead-files.socket', 'keelstead-files@.service']:
            run('install', '-m', '0644', str(LAB / 'packaging/systemd' / unit), '/etc/systemd/system/' + unit)
        run('systemd-sysusers', str(LAB / 'packaging/sysusers.d/keelstead-api.conf'))
        sockets.append('keelstead-files.socket')
        # The agent starts this one with the first SFTP account.
        run('install', '-m', '0644', str(LAB / 'packaging/systemd/keelstead-sftp.service'), '/etc/systemd/system/')
    run('systemctl', 'daemon-reload')
    run('systemctl', 'enable', '--now', *sockets)


# A new installation starts with it.
NEWEST = 40


def first_inventory(recipient):
    """Start as a server that a release up to v0.3.14 installed."""
    for path in ['/var/lib/keelstead', '/etc/keelstead']:
        os.makedirs(path, 0o700, exist_ok=True)
    db = sqlite3.connect('/var/lib/keelstead/keelstead.db')
    db.executescript((LAB / 'inventory-v1.sql').read_text())
    server, job = str(uuid.uuid4()), str(uuid.uuid4())
    db.execute("insert into jobs(id,operation,target,step) values(?,'init',?,'planned')", (job, server))
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}[os.uname().machine]
    db.execute('insert into server(singleton,id,os,architecture,init_job,recipient,recovery_dir) values(1,?,?,?,?,?,?)', (server, 'ubuntu-24.04', arch, job, recipient, ''))
    db.commit()
    db.close()


def version():
    # A copy, so that Keelstead itself recovers what a kill interrupted.
    copy = pathlib.Path('/root/copy')
    shutil.rmtree(copy, ignore_errors=True)
    copy.mkdir()
    for f in pathlib.Path('/var/lib/keelstead').glob('keelstead.db*'):
        shutil.copy2(f, copy)
    db = sqlite3.connect(copy / 'keelstead.db')
    try:
        assert db.execute('pragma integrity_check').fetchone() == ('ok',)
        return db.execute('pragma user_version').fetchone()[0], db.execute('select id from server').fetchone()[0]
    finally:
        db.close()


def interrupted(recipient):
    """Kill the first initialization at 60 moments. It leaves no inventory or
    a complete one, and the next run finishes either."""
    state = ['/var/lib/keelstead', '/etc/keelstead', '/srv/keelstead', '/run/keelstead', '/var/log/keelstead']
    command = ['keelstead', 'init', '--recipient', recipient]

    def clean():
        for path in state:
            shutil.rmtree(path, ignore_errors=True)
    clean()
    start = time.time()
    run(*command, ok=False)
    length, seen = time.time() - start, [0, 0]
    for n in range(60):
        clean()
        p = subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        time.sleep(length * n / 60)
        p.kill()
        p.wait()
        kept = os.path.exists('/var/lib/keelstead/keelstead.db')
        before = version() if kept else None
        seen[kept] += 1
        r = run(*command, ok=False)
        assert r.returncode in (0, 3), r.stdout
        after = version()
        assert after[0] == NEWEST and (before is None or before == after), (before, after)
    assert min(seen) > 0, seen
    clean()
    ok('init killed at 60 moments: %d times without an inventory, %d with a complete one' % tuple(seen))


def install(storage='vfs', new=False):
    if (LAB / 'nft.deb').exists():
        run('dpkg-deb', '-x', str(LAB / 'nft.deb'), '/')
    os.makedirs('/etc/docker', exist_ok=True)
    pathlib.Path('/etc/docker/daemon.json').write_text(json.dumps({'storage-driver': storage, 'features': {'containerd-snapshotter': False}}))
    pathlib.Path('/etc/caddy/Caddyfile').write_text('http://127.0.0.1:8080 {\n    bind 127.0.0.1\n    respond "Keelstead" 200\n}\n')
    if (LAB / 'caddy').exists():
        run('systemctl', 'stop', 'caddy')
        run('install', '-m', '0755', str(LAB / 'caddy'), '/usr/bin/caddy')
    run('systemctl', 'daemon-reload')
    run('systemctl', 'stop', 'docker', 'docker.socket', 'containerd')
    run('systemctl', 'start', 'docker', 'postgresql', 'caddy')
    run('install', '-m', '0755', str(LAB / 'keelstead'), '/usr/local/bin/keelstead')
    for name, mode in [('composer.phar', '0644'), ('uv', '0755'), ('wp-cli.phar', '0644')]:
        if (LAB / name).exists():
            run('install', '-D', '-m', mode, str(LAB / name), '/usr/local/lib/keelstead/' + name)
    old = os.umask(0o077)
    run('age-keygen', '-o', str(LAB / 'identity'))
    recipient = run('age-keygen', '-y', str(LAB / 'identity')).stdout.strip()
    if new:
        interrupted(recipient)
    else:
        first_inventory(recipient)
    r = run('keelstead', 'init', '--recipient', recipient, ok=False)
    assert r.returncode in (0, 3), r.stdout
    assert version()[0] == (NEWEST if new else 1)
    with open(LAB / 'recovery.age', 'wb') as f:
        subprocess.run(['keelstead', 'recovery', 'export'], stdout=f, check=True)
    ks('recovery', 'confirm', '--sha256', hashlib.sha256((LAB / 'recovery.age').read_bytes()).hexdigest())
    os.umask(old)
    if new and NEWEST >= 33:
        archives()
    ks('network', 'protect', '--apply')
    print(run('caddy', 'version').stdout.strip(), '· Docker', run('docker', 'version', '--format', '{{.Server.Version}}').stdout.strip(), flush=True)


PATHS = ['/', '/app.js', '/a.txt', '/top.txt', '/secret.txt', '/index.html']


def pack(bid, kept):
    """Leave what an operator carries to a replacement server."""
    out = pathlib.Path('/root/out')
    out.mkdir(mode=0o700)
    [sealed] = [p for p in pathlib.Path('/var/lib/keelstead/backups', bid).iterdir() if p.suffix == '.age']
    run('age', '-d', '-i', str(LAB / 'identity'), '-o', str(out / 'host.tar'), str(sealed))
    (out / 'key').write_bytes(pathlib.Path(KEY).read_bytes())
    answers = {s.domain: {p: get(s.domain, p) for p in PATHS} for s in kept}
    (out / 'state').write_bytes(pickle.dumps((bid, files, answers)))


def replacement():
    """Restore the whole host on a clean server and compare every answer."""
    out = pathlib.Path('/root/out')
    for f in out.iterdir():
        f.chmod(0o600)
    bid, images, answers = pickle.loads((out / 'state').read_bytes())
    files.update(images)
    install(new=True)
    for port, handler in [(5015, Registry), (18141, Application), (18142, Application)]:
        listen(port, handler)
    cmd = ['backup', 'restore', bid, '--archive=/root/out/host.tar']
    with open(out / 'key', 'rb') as key:
        token = re.search(r'(?:Confirmation:\s+|--confirm=)(\S+)', ks(*cmd, '--check', stdin=key))[1]
    with open(out / 'key', 'rb') as key:
        ks(*cmd, '--confirm=' + token, stdin=key)
    for domain, pages in answers.items():
        for path, want in pages.items():
            expect(domain, want, path)
    ks('doctor')
    ks('site', 'reconcile')
    before = reloads()
    site = Site('before.test')
    site.rev = int(field(ks('site', 'status', site.domain), 'Revision'))
    # A version from before schema 37 gets the rules of today once.
    site.root('--default')
    expect(site.domain, (200, 'before'))
    assert reloads() - before <= 1, 'a restored folder reloaded Caddy more than once'
    before = reloads()
    site.root('web')
    expect(site.domain, (200, 'before web'))
    assert reloads() == before, 'a restored folder reloaded Caddy'
    ok('whole host restored: %s answer every path as before, folders still change' % ', '.join(answers))
    print('SITES-FOLDER-OK')


def main():
    if sys.argv[1:] == ['replacement']:
        return replacement()
    install()
    listen(5015, Registry)
    neighbor = upgrade()
    chosen = sys.argv[1:] or ['docker', 'go', 'node', 'php', 'static', 'proxy']
    kept = [neighbor]
    visitor = Visitor(neighbor.domain, ('/', {'before web'}))
    for kind in chosen:
        start = time.time()
        result = {'static': static, 'proxy': proxy}.get(kind, lambda: container(kind))()
        if result:
            kept.append(result)
        print('     %s took %.0f s' % (kind, time.time() - start), flush=True)
    # One full backup holds several folders of the same bundle.
    bid = field(ks('backup', 'create'), 'Backup')
    ks('backup', 'verify', bid)
    ks('site', 'reconcile')
    print(ks('doctor'))
    ok('full backup with %d sites, reconcile and doctor' % len(kept))
    ok('unrelated site: ' + visitor.close())
    pack(bid, kept)
    print('SITES-FOLDER-OK')


if __name__ == '__main__':
    main()
