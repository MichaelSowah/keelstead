# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of sites.sh only. Submit folder
# work as the dashboard does and kill the agent after its first, second,
# third... write to the queue, the inventory, the routes or Docker. After each
# recovery every record must agree and visitors must never see an error.
import http.cookies
import secrets
import signal
import uuid

from sites import *


class Browser:
    """The requests that the dashboard sends."""

    def __init__(self):
        for name in ['keelstead-agent', 'keelstead-api']:
            run('install', '-m', '0755', str(LAB / name), '/usr/local/bin/' + name)
        units = LAB / 'packaging'
        run('install', '-D', '-m', '0644', str(units / 'sysusers.d/keelstead-api.conf'), '/etc/sysusers.d/keelstead-api.conf')
        run('install', '-D', '-m', '0644', str(units / 'tmpfiles.d/keelstead-api.conf'), '/etc/tmpfiles.d/keelstead-api.conf')
        run('systemd-sysusers', '/etc/sysusers.d/keelstead-api.conf')
        run('systemd-tmpfiles', '--create', '/etc/tmpfiles.d/keelstead-api.conf')
        for unit in (units / 'systemd').iterdir():
            run('install', '-m', '0644', str(unit), '/etc/systemd/system/' + unit.name)
        fast = pathlib.Path('/etc/systemd/system/keelstead-agent.service.d')
        fast.mkdir(exist_ok=True)
        (fast / 'lab.conf').write_text('[Unit]\nStartLimitIntervalSec=0\n[Service]\nRestartSec=100ms\n')
        run('systemctl', 'daemon-reload')
        run('systemctl', 'enable', '--now', 'keelstead-password.socket', 'keelstead-agent.service')
        self.ready()
        self.password = 'Lab-' + secrets.token_urlsafe(18)
        confirm('operator', 'create', question=b'assword', answer=self.password.encode() + b'\n', times=2)
        name = re.search(r'https://(ks-[a-z0-9-]+\.localhost):9443', ks('api', 'enable'))
        self.host = name[1] + ':9443'
        self.cookies = {}
        self.proof = self.call('GET', 'session')[1]['csrfToken']
        status, body = self.call('POST', 'login', {'password': self.password})
        assert status == 200, body
        self.proof = body['csrfToken']

    def ready(self):
        for _ in range(200):
            if run('keelstead', 'agent', 'status', ok=False).returncode == 0:
                return
            time.sleep(.05)
        raise SystemExit('FAIL agent did not return\n' + run('journalctl', '-u', 'keelstead-agent', '-n', '20', '--no-pager').stdout)

    def call(self, method, path, body=None, key=None):
        name = self.host.split(':')[0]
        sock = ssl.create_default_context(cafile=CA).wrap_socket(socket.create_connection(('127.0.0.1', 9443), timeout=20), server_hostname=name)
        c = http.client.HTTPConnection(name, 9443)
        c.sock = sock
        head = {'Host': self.host, 'Cookie': '; '.join('%s=%s' % i for i in self.cookies.items())}
        if method == 'POST':
            head.update({'Origin': 'https://' + self.host, 'X-CSRF-Token': self.proof, 'Content-Type': 'application/json'})
        if key:
            head['Idempotency-Key'] = key
        c.request(method, '/api/v1/' + path, None if body is None else json.dumps(body), head)
        r = c.getresponse()
        data = r.read()
        for v in r.headers.get_all('Set-Cookie') or []:
            self.cookies.update({k: m.value for k, m in http.cookies.SimpleCookie(v).items()})
        self.cookies = {k: v for k, v in self.cookies.items() if v}
        sock.close()
        return r.status, json.loads(data) if data.strip() else None

    def review(self, op, env, selection, extra, key):
        """Read the plan and confirm it, with the password where asked."""
        path = 'environments/%s/%s/preview' % (env, op)
        if op == 'rollback':
            status, plan = self.call('GET', path)
            assert status == 200 and plan['eligible'], (op, plan)
            body = {'expectedRevision': plan['currentRevision']}
        else:
            status, plan = self.call('POST', path, selection)
            assert status == 200, (op, plan)
            body = {**selection, **extra, 'expectedRevision': plan.get('revision', 0)}
        if plan.get('protected') or plan.get('publish'):
            status, reply = self.call('POST', 'reauth', {'environmentId': env, 'operation': op, 'planDigest': plan['planDigest'], 'password': self.password}, key)
            assert status == 204, (op, reply)
        return {**body, 'planDigest': plan['planDigest'], 'typedDomain': plan['domain']}

    def submit(self, op, env, selection, extra, at):
        """Send one reviewed action, with a kill at the given write."""
        key = str(uuid.uuid4())
        body = self.review(op, env, selection, extra, key)
        killer = Killer(at)
        answers = []
        for _ in range(100):
            # A lost reply repeats the same request with the same key.
            try:
                status, reply = self.call('POST', 'environments/%s/%s' % (env, op), body, key)
                answers.append((status, reply))
                if status in (200, 202):
                    break
                if status == 403 and reply['code'] == 'reauth_required':
                    # Not accepted. The new agent asks for a fresh review.
                    key = str(uuid.uuid4())
                    body = self.review(op, env, selection, extra, key)
            except OSError:
                status = 0
            time.sleep(.1)
        assert status in (200, 202), (op, at, body, answers[:4])
        for _ in range(1200):
            try:
                status, job = self.call('GET', 'jobs/' + reply['jobId'])
            except OSError:
                status = 0
            if status == 200 and (job.get('finishedAt') or job['state'] == 'review'):
                break
            time.sleep(.05)
        else:
            evidence()
            raise SystemExit('FAIL %s did not end after a kill at write %d: %s, submission %s' % (op, at, job, answers))
        killed = killer.stop()
        self.ready()
        return killed, job


def evidence():
    """What a lasting failure needs: services, sockets, journals and reads."""
    for c in ['date -u +%T.%N', 'systemctl status --no-pager -l keelstead-agent keelstead-api keelstead-api.socket',
              'ls -la /run/keelstead /run/keelstead-control /run/keelstead-http /var/lib/keelstead /var/lib/keelstead/.admission',
              'keelstead agent status', 'keelstead site list', 'ps axf',
              'journalctl -u keelstead-agent -u keelstead-api -n 60 --no-pager -o short-precise']:
        r = subprocess.run(c.split(), capture_output=True, text=True)
        print('$ %s\n%s%s' % (c, r.stdout[-6000:], r.stderr[-1000:]), flush=True)


def signature():
    seen = []
    for name in ['keelstead.db', 'queue.db', 'keelstead.db-journal']:
        try:
            st = os.stat('/var/lib/keelstead/' + name)
            seen.append((st.st_mtime_ns, st.st_size))
        except FileNotFoundError:
            seen.append(None)
    for root in ['/etc/caddy', '/etc/caddy/keelstead', *WATCH]:
        try:
            seen.append((os.stat(root).st_mtime_ns, tuple(sorted(os.listdir(root)))))
        except FileNotFoundError:
            seen.append(None)
    return seen


WATCH = ['/var/lib/docker/containers']


class Killer:
    """A process of its own, so that nothing here delays the kill."""

    def __init__(self, at):
        self.process = None
        if at:
            agent = run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout.strip()
            self.process = subprocess.Popen([sys.executable, '-B', __file__, '--kill', agent, str(at)], stdout=subprocess.PIPE)
            assert self.process.stdout.readline() == b'ready\n'

    def stop(self):
        if self.process is None:
            return False
        self.process.terminate()
        return self.process.wait() == 0


def kill_after(agent, left):
    before = signature()
    print('ready', flush=True)
    while left:
        now = signature()
        if now != before:
            before = now
            left -= 1
    os.kill(agent, signal.SIGKILL)


def record(site):
    """The environment, revision, active folder and any open candidate."""
    text = ks('site', 'status', site.domain)
    folder = re.search(r'^Active (?:folder:|files: \S+ from folder) (.*)$', text, re.M)
    waiting = re.search(r'^Candidate: (\S+)\nLast recorded step: (?!failed|discarded)', text, re.M)
    return field(text, 'ID'), int(re.search(r'^Revision: (\d+)', text, re.M)[1]), folder[1].strip() if folder else '', waiting


def agree(site, kind, folder_pages):
    """The inventory, routes, containers and answers describe one release."""
    env, rev, folder, _ = record(site)
    deployment = re.search(r'^Active deployment: (\S+)', ks('site', 'status', site.domain), re.M)[1]
    site.rev = rev
    page = folder_pages[1]
    assert folder in page, (site.domain, folder)
    expect(site.domain, (200, page[folder]), folder_pages[0])
    live = [p.name for p in pathlib.Path('/etc/caddy/keelstead', site.domain).glob('*.live')]
    assert len(live) == 1, (site.domain, live)
    if kind not in ('static', 'proxy'):
        web = run('docker', 'ps', '--format', '{{.Label "dev.keelstead.candidate"}}', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()
        assert deployment in web and len(web) < 4, (site.domain, deployment, web)
    left = run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.role=folder-check').stdout
    assert not left, left
    return folder


def settle(job, counts):
    counts[job['state']] = counts.get(job['state'], 0) + 1
    ks('site', 'reconcile')
    ks('site', 'reconcile')
    if job.get('blocksLaterChanges') or job['state'] in ('review', 'switched'):
        ks('job', 'ack', job['id'])


def odd_directory(web):
    """An unusual image path must not take the other settings away."""
    site = Site('odd.test')
    ks('site', 'create', site.domain, '--type=docker', '--port=8080', '--health=/')
    ks('site', 'authorize', site.domain, '--repository=' + REPO)
    site.deploy('--image=' + publish('docker', 8, '/app@v2'), '--root=web')
    expect(site.domain, (200, '8|/app@v2/web|web'))
    status, body = web.call('GET', 'environments/%s/settings' % site.id())
    assert status == 200 and body['port'] == 8080 and body['folder'] == {'ready': True, 'active': 'web', 'base': '', 'files': None}, body
    ok('docker: a site in /app@v2 serves its folder and keeps its settings page')


UNFINISHED = """
import os, signal, sqlite3
db = sqlite3.connect('/var/lib/keelstead/keelstead.db', isolation_level=None)
db.execute('PRAGMA cache_size=2')
db.execute('BEGIN IMMEDIATE')
db.execute('CREATE TABLE interrupted(value BLOB)')
db.execute('INSERT INTO interrupted VALUES(zeroblob(65536))')
os.kill(os.getpid(), signal.SIGKILL)
"""


def leftovers(web):
    """What a kill can leave behind must not keep the dashboard away."""
    path = pathlib.Path('/run/keelstead-control/api.sock')
    journal = pathlib.Path('/var/lib/keelstead/keelstead.db-journal')

    def answers(what):
        for _ in range(100):
            status, body = web.call('GET', 'environments')
            if status == 200:
                return
            time.sleep(.05)
        raise SystemExit('FAIL dashboard stays away after ' + what + ': ' + str((status, body)))

    def unfinished():
        # The writer dies inside its transaction, with pages already on disk.
        assert subprocess.run([sys.executable, '-c', UNFINISHED]).returncode == -signal.SIGKILL
        with journal.open('rb') as f:
            assert f.read(1) == b'\xd9'

    failed = []
    for what in ['a half-made socket', 'a killed command', 'a killed agent write']:
        if what != 'a killed command':
            run('systemctl', 'stop', 'keelstead-agent')
        if what == 'a half-made socket':
            path.unlink(missing_ok=True)
            half = socket.socket(socket.AF_UNIX)
            half.bind(str(path))
            half.close()
        else:
            unfinished()
        if what != 'a killed command':
            run('systemctl', 'start', 'keelstead-agent')
            web.ready()
        try:
            answers(what)
        except SystemExit as e:
            failed.append(str(e))
            path.unlink(missing_ok=True)
            ks('site', 'reconcile')
            time.sleep(1.5)
        assert not journal.exists(), what
    assert not failed, failed
    ok('dashboard returns after a half-made socket, a killed command and a killed agent write')


def sweep(kind):
    one, two = ('dist', 'dist/en') if kind == 'static' else ('assets', 'other') if kind == 'proxy' else ('web', 'other')
    site = Site('kill-%s.test' % kind)
    source = extra = None
    launch = {}
    if kind == 'static':
        source = ['--dir=' + bundle('killed', {'index.html': 'top', one + '/index.html': 'first', two + '/index.html': 'second'})]
        pages = ('/', {'': 'top', one: 'first', two: 'second'})
        ks('site', 'create', site.domain, '--type=static')
    elif kind == 'proxy':
        listen(18151, Application)
        listen(18152, Application)
        live, test = 'http://127.0.0.1:18151', 'http://127.0.0.1:18152'
        source = ['--upstream=' + live, '--files=' + bundle('killed', {'top.js': 'x', one + '/app.js': 'first', two + '/app.js': 'second'})]
        pages = ('/app.js', {'': 'app GET /app.js', one: 'first', two: 'second'})
        launch = {'origin': live}
        ks('site', 'create', site.domain, '--type=proxy', '--health=/ready')
        ks('site', 'authorize', site.domain, '--upstream=' + live)
    else:
        source = ['--image=' + publish(kind, 7)]
        # PHP serves from the folder. Its process stays in the application directory.
        start = (lambda f: '/app') if kind == 'php' else (lambda f: '/app/' + f)
        pages = ('/', {'': '7|/app|top', one: '7|%s|web' % start(one), two: '7|%s|other' % start(two)})
        ks('site', 'create', site.domain, '--type=' + kind, '--port=8080', '--health=/')
        ks('site', 'authorize', site.domain, '--repository=' + REPO)
        launch = {}
    site.deploy(*source, '--root=' + one)
    site.root(two)
    env = site.id()
    web = Browser()
    leftovers(web)
    if kind == 'docker':
        odd_directory(web)
    neighbor = Visitor('before.test', ('/', {'before web'}))
    visitor = Visitor(site.domain, (pages[0], {pages[1][one], pages[1][two]}))
    counts, kills = {}, {}

    def step(op, target, selection, at, more={}):
        killed, job = web.submit(op, target, selection, more, at)
        if killed:
            kills[op] = kills.get(op, 0) + 1
        settle(job, counts)
        agree(site, kind, pages)
        return killed, job

    def stage():
        base = field(ks('site', 'clone', site.domain, 'kill-stage.test', '--prepare', '--expected-revision=%d' % site.rev), 'Baseline')
        ks('site', 'clone', site.domain, 'kill-stage.test', '--allocate=' + base)
        st = Site('kill-stage.test')
        if kind == 'proxy':
            ks('site', 'authorize', st.domain, '--test-upstream=' + test)
            st.deploy('--upstream=' + test)
        elif kind == 'static':
            st.activate(ks('site', 'status', st.domain))
        else:
            ks('site', 'authorize', st.domain, '--repository=' + REPO)
            st.activate(ks('site', 'clone', site.domain, st.domain, '--launch=' + base))
        return st

    def clear(target):
        # A kill can leave the finished private candidate for the operator.
        waiting = record(target)[3]
        if waiting:
            kills['candidate left'] = kills.get('candidate left', 0) + 1
            ks('site', 'discard', target.domain, '--candidate=' + waiting[1])

    # Roll production back and forward between its two folders.
    at = 0
    while True:
        at += 1
        before = agree(site, kind, pages)
        killed, job = step('rollback', env, None, at)
        after = agree(site, kind, pages)
        assert job['state'] != 'succeeded' or after != before, (job, before, after)
        clear(site)
        if not killed:
            break
    # Choose, activate and promote a folder on a fresh staging copy.
    at = 0
    while True:
        at += 1
        st = stage()
        sid = st.id()
        tested = agree(st, kind, pages)
        wanted = one if tested == two else two
        hit = False
        for _ in range(3):
            killed, job = step('stage-root', sid, {'folder': wanted}, 0 if hit else at)
            hit = hit or killed
            assert agree(st, kind, pages) == tested, 'a candidate changed staging'
            if job['state'] == 'succeeded':
                break
            clear(st)
        candidate = record(st)[3]
        assert candidate, job
        for _ in range(3):
            if agree(st, kind, pages) == wanted:
                break
            killed, job = step('stage-activate', sid, {'candidateId': candidate[1], 'visibility': 'local'}, 0 if job.get('retry') else at)
            hit = hit or killed
            job['retry'] = True
        assert agree(st, kind, pages) == wanted, job
        for tries in range(3):
            if agree(site, kind, pages) == wanted:
                break
            more = {} if kind in ('static', 'proxy') else {'schemaUnchanged': True}
            killed, job = step('stage-promote', env, launch, 0 if tries else at, more)
            hit = hit or killed
            clear(site)
        assert agree(site, kind, pages) == wanted and agree(st, kind, pages) == wanted, job
        retire(st.domain)
        left = run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.site=' + sid).stdout
        assert not left, left
        if not hit:
            break
    ks('doctor')
    ok('%s: agent killed %s; results %s' % (kind, ', '.join('%s %d times' % i for i in kills.items()), counts))
    ok('visitors: ' + neighbor.close() + '; ' + visitor.close())


if __name__ == '__main__' and sys.argv[1] == '--kill':
    kill_after(int(sys.argv[2]), int(sys.argv[3]))
elif __name__ == '__main__':
    install()
    listen(5015, Registry)
    upgrade()
    for kind in sys.argv[1:]:
        sweep(kind)
    print('KILL-FOLDER-OK')
