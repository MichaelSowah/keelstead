# SPDX-License-Identifier: AGPL-3.0-only
# Run only through mechanisms.sh inside its disposable guest.
import base64, hashlib, http.client, io, json, os, pathlib, socket, subprocess, sys, tarfile, threading, time

assert os.path.exists('/run/.containerenv')
assert os.listdir('/sys/class/net') == ['lo']


def run(*args, ok=True, data=None):
    r = subprocess.run(args, input=data, capture_output=True)
    if ok and r.returncode:
        sys.exit(f'{args}: {r.stderr.decode()}')
    return r


def check(name, got, want):
    print(('ok   ' if got == want else 'FAIL ') + name, '' if got == want else f'got {got!r}, want {want!r}', flush=True)
    if got != want:
        sys.exit(1)


# --- Docker -----------------------------------------------------------------
pathlib.Path('/etc/docker').mkdir(exist_ok=True)
pathlib.Path('/etc/docker/daemon.json').write_text('{"storage-driver":"vfs","features":{"containerd-snapshotter":false}}')
run('systemctl', 'restart', 'docker')
print('docker', run('docker', 'version', '--format', '{{.Server.Version}}').stdout.decode().strip())
program = pathlib.Path('/root/service').read_bytes()


def rootfs(app):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode='w') as t:
        def add(name, kind=tarfile.REGTYPE, mode=0o644, body=b'', link='', gid=0):
            i = tarfile.TarInfo(name)
            i.type, i.mode, i.size, i.linkname, i.gid = kind, mode, len(body), link, gid
            t.addfile(i, io.BytesIO(body))
        add('service', mode=0o755, body=program)
        add('etc', tarfile.DIRTYPE, 0o755)
        add('etc/page.html', body=b'etc')
        if app:
            add('app', tarfile.DIRTYPE, 0o755)
            add('app/web', tarfile.DIRTYPE, 0o755)
            add('app/web/page.html', body=b'web')
            add('app/file', body=b'x')
            add('app/private', tarfile.DIRTYPE, 0o700)
            add('app/group', tarfile.DIRTYPE, 0o750, gid=65532)
            add('app/in', tarfile.SYMTYPE, link='web')
            add('app/out', tarfile.SYMTYPE, link='/etc')
    return out.getvalue()


def image(tag, app, *change):
    args = ['docker', 'import']
    for c in ('USER 65532:65532', 'ENTRYPOINT ["/service"]', *change):
        args += ['--change', c]
    run(*args, '-', tag, data=rootfs(app))


image('old:1', False)
image('new:1', True, 'WORKDIR /app')


class Local(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect('/run/docker.sock')


def stat(container, path):
    c = Local('docker')
    c.request('HEAD', f'/containers/{container}/archive?path={path}')
    r = c.getresponse()
    if r.status == 404:
        return 'missing'
    assert r.status == 200, r.status
    s = json.loads(base64.b64decode(r.headers['X-Docker-Container-Path-Stat']))
    if s['linkTarget']:
        return 'link ' + s['linkTarget']
    return ('dir ' if s['mode'] & 1 << 31 else 'file ') + oct(s['mode'] & 0o777)


harden = ['--network', 'none', '--read-only', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges=true', '--user', '65532:65532']


def create(name, tag, *extra):
    return run('docker', 'create', '--name', name, *harden, *extra, tag).stdout.decode().strip()


def start(name, tag, *extra):
    create(name, tag, *extra)
    r = run('docker', 'start', '-a', name, ok=False)
    run('docker', 'rm', '-f', name)
    return r.stdout.decode() if r.returncode == 0 else 'refused'


base = create('base-check', 'new:1')
want = {'/app': 'dir 0o755', '/app/web': 'dir 0o755', '/app/missing': 'missing', '/app/file': 'file 0o644', '/app/in': 'link /app/web',
        '/app/out': 'link /etc', '/app/private': 'dir 0o700', '/app/group': 'dir 0o750', '/app/WEB': 'missing'}
for path, expected in want.items():
    check('unstarted base container reports ' + path, stat(base, path), expected)
candidate = create('missing-check', 'new:1', '--workdir', '/app/missing')
# Why the candidate itself cannot be checked: Docker makes the folder.
check('Docker creates a missing folder in the candidate', stat(candidate, '/app/missing').split()[0], 'dir')
check('the base container still reports it missing', stat(base, '/app/missing'), 'missing')
state = run('docker', 'inspect', '--format', '{{.State.Status}} {{.State.StartedAt}}', base).stdout.decode().split()
check('the base container never started', state, ['created', '0001-01-01T00:00:00Z'])
run('docker', 'rm', '-f', base, candidate)
check('real folder', start('r1', 'new:1', '--workdir', '/app/web'), '/app/web|web')
check('group folder', start('r2', 'new:1', '--workdir', '/app/group'), '/app/group|')
# Docker enters the folder before it drops privileges, so a start proves
# nothing about access. Permissions must be checked on the base container.
check('unreadable folder starts anyway', start('r3', 'new:1', '--workdir', '/app/private'), '/app/private|')
check('a link to outside is followed by Docker', start('r4', 'new:1', '--workdir', '/app/out'), '/etc|etc')
check('".." is resolved by Docker', start('r5', 'new:1', '--workdir', '/app/../etc'), '/etc|etc')

# --- Go images --------------------------------------------------------------
workdir = lambda tag: run('docker', 'image', 'inspect', '--format', '{{.Config.WorkingDir}}', tag).stdout.decode().strip()
check('current Go image has no usable folder', workdir('old:1') in ('', '/'), True)
check('current Go image starts in', start('g1', 'old:1'), '/|')
check('new Go image folder', workdir('new:1'), '/app')
check('new Go image starts in', start('g2', 'new:1'), '/app|')
check('new Go image starts in a chosen folder', start('g3', 'new:1', '--workdir', '/app/web'), '/app/web|web')
check('no container left', run('docker', 'ps', '-aq').stdout, b'')

# --- Caddy ------------------------------------------------------------------
work = pathlib.Path('/srv/lab')
public = work / 'pub/abc123/public'
folders = {1: '.'}
for depth in range(1, 9):
    folders[depth + 1] = '/'.join(f'level{n}' for n in range(1, depth + 1))
for revision, folder in folders.items():
    (public / folder).mkdir(parents=True, exist_ok=True)
    (public / folder / 'index.html').write_text(f'index {revision}')
    (public / folder / f'only{revision}.txt').write_text(f'only {revision}')
    marker = work / 'roots' / str(revision) / folder
    marker.mkdir(parents=True, exist_ok=True)
    (marker / '.folder').touch()
big = os.urandom(1 << 20) * 8
(public / 'big.bin').write_bytes(big)
(work / 'live').mkdir()
patterns = ' '.join('*/' * n + '.folder' for n in range(9))
config = work / 'Caddyfile'
config.write_text('''{
    admin 127.0.0.1:2019
    auto_https off
    log {
        output file /srv/lab/caddy.log
    }
}
http://127.0.0.1:8088 {
    @live file {
        root "/srv/lab/live"
        try_files *.live *.live *.live
    }
    handle @live {
        route {
            map {file_match.relative} {release} {revision} {
                ~^/?([a-f0-9]+)-([0-9]+)[.]live$ ${1} ${2}
            }
            vars ks_digest {release}
            vars ks_revision {revision}
            @folder file {
                root "/srv/lab/roots/{vars.ks_revision}"
                try_files PATTERNS
            }
            handle @folder {
                map {file_match.relative} {folder} {
                    ~^/?(.*?)/?[.]folder$ "${1}"
                }
                vars ks_folder {folder}
                root * "/srv/lab/pub/{vars.ks_digest}/public/{vars.ks_folder}"
                header X-Keelstead-Revision {vars.ks_revision}
                file_server
            }
            respond 503
        }
    }
    respond 503
}
'''.replace('PATTERNS', patterns))
print('caddy', run('caddy', 'version').stdout.decode().strip())
server = subprocess.Popen(['caddy', 'run', '--config', str(config), '--adapter', 'caddyfile'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def get(path, method='GET'):
    c = http.client.HTTPConnection('127.0.0.1', 8088, timeout=20)
    c.request(method, path)
    r = c.getresponse()
    return r.status, r.headers.get('X-Keelstead-Revision'), r.read()


for _ in range(50):
    try:
        get('/')
        break
    except OSError:
        time.sleep(0.1)


def switch(revision):
    live = work / 'live'
    old = list(live.iterdir())
    new = live / f'abc123-{revision}.live'
    if old:
        old[0].rename(new)
    else:
        new.touch()


check('no marker', get('/')[0], 503)
for revision in [*folders, 1, 9, 2, 1]:
    switch(revision)
    check(f'revision {revision} in {folders[revision]}', get('/'), (200, str(revision), f'index {revision}'.encode()))
    if revision > 1:
        for path in ('/only1.txt', '/../only1.txt', '/%2e%2e/only1.txt', '/..%2fonly1.txt', '/%2e%2e%2fonly1.txt', '/..%5conly1.txt', '/level1/../../only1.txt',
                     '//only1.txt', '/.folder', '/..%252fonly1.txt'):
            status, _, body = get(path)
            check(f'  outside file {path}', (status in (400, 404), b'only 1' in body), (True, False))
switch(1)
done = {}


def slow():
    s = socket.create_connection(('127.0.0.1', 8088))
    s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 65536)
    s.sendall(b'GET /big.bin HTTP/1.1\r\nHost: 127.0.0.1:8088\r\nConnection: close\r\n\r\n')
    data = s.recv(1024)
    done['started'].set()
    done['switched'].wait()
    while chunk := s.recv(65536):
        data += chunk
    head, body = data.split(b'\r\n\r\n', 1)
    done['head'], done['hash'] = head, hashlib.sha256(body).hexdigest()


done.update(started=threading.Event(), switched=threading.Event())
t = threading.Thread(target=slow)
t.start()
done['started'].wait()
switch(5)
check('new request during a transfer', get('/')[1], '5')
done['switched'].set()
t.join()
check('request in flight finished on its own release', (done['hash'], b'X-Keelstead-Revision: 1' in done['head']), (hashlib.sha256(big).hexdigest(), True))
switch(77)
check('missing folder marker', get('/')[0], 503)
log = (work / 'caddy.log').read_text() if (work / 'caddy.log').exists() else ''
check('configuration loads', (server.poll(), log.count('load complete')), (None, 0))
server.terminate()
print('MECHANISMS-OK')
