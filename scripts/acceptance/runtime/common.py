# SPDX-License-Identifier: AGPL-3.0-only
# Shared by the labs of v0.4.3 in this folder. Runs only in the disposable
# guest of ../folder/sites.sh.
import base64
import hmac
import mmap
import struct
import sys

sys.path.insert(0, '/root/lab')
from continuity import *
from setup import Tagged, ended, query, tags
import setup
import sites

HOME = '127.0.0.1:5016'
IMAGES = HOME + '/team/app'
account = {'name': 'robot', 'token': 'Lab-Token-' + secrets.token_urlsafe(24)}
passwords = [account['token']]
# What the registry does before it answers the next login.
during = []
# What it gave out to that login: tags, digests of versions and layers.
pulled = []


def renew():
    """The token of the account ends, and another one takes its place."""
    account['token'] = 'Lab-Token-' + secrets.token_urlsafe(24)
    passwords.append(account['token'])
    return account['token']


class Private(Tagged):
    """A private registry. As at ghcr.io, a token service answers the login."""

    def refuse(self, *head):
        data = b'{"errors":[{"code":"UNAUTHORIZED","message":"authentication required"}]}'
        self.send_response(401)
        for name, value in [('Content-Type', 'application/json'), ('Content-Length', str(len(data))), *head]:
            self.send_header(name, value)
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(data)

    def do_GET(self):
        login = 'Basic ' + base64.b64encode(('%s:%s' % (account['name'], account['token'])).encode()).decode()
        pull = 'Bearer ' + hashlib.sha256(login.encode()).hexdigest()
        given = self.headers.get('Authorization', '')
        if self.path.startswith('/token'):
            if given and given != login:
                return self.refuse()
            if given and during:
                during.pop()()
            data = json.dumps({'token': pull[7:] if given else 'anonymous', 'expires_in': 300}).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(data)))
            self.end_headers()
            return self.wfile.write(data)
        if given != pull:
            return self.refuse(('WWW-Authenticate', 'Bearer realm="http://%s/token",service="lab",scope="repository:team/app:pull"' % HOME))
        pulled.append(self.path.split('/')[-1])
        super().do_GET()
    do_HEAD = do_GET


def image(rev, *env, tag=None):
    """Make an image for the private registry and return its digest."""
    digest = publish('php', rev, env=env).split('@')[1]
    tags[tag or 'v%d' % rev] = digest
    return digest


class Console(Browser):
    """The dashboard, also with an authenticator app."""
    secret, step = None, 0

    def code(self):
        """The next code that was not used yet. One step early is accepted."""
        step = max(self.step + 1, int(time.time()) // 30)
        while step > int(time.time()) // 30 + 1:
            time.sleep(.2)
        self.step = step
        return self.at(step)

    def at(self, step):
        """What the app shows at that step."""
        sum = hmac.new(self.secret, struct.pack('>Q', step), hashlib.sha1).digest()
        return '%06d' % ((struct.unpack_from('>I', sum, sum[19] & 15)[0] & 0x7fffffff) % 1000000)

    def enter(self, **more):
        """Sign in again. Returns the status and the answer."""
        self.cookies = {}
        status, body = self.call('GET', 'session')
        assert status == 200 and not body['authenticated'], (status, body)
        self.proof = body['csrfToken']
        status, body = self.call('POST', 'login', {'password': self.password, **more})
        if status == 429 and body['code'] == 'throttled' and body['retryAfterSeconds'] < 10:
            # The ordinary wait after a wrong password or code.
            time.sleep(body['retryAfterSeconds'])
            return self.enter(**more)
        if status == 200:
            self.proof = body['csrfToken']
        return status, body

    def enroll(self):
        status, body = self.call('POST', 'two-factor/enroll', {'password': self.password})
        assert status == 200 and 'secret=' + body['key'] in body['address'], (status, body)
        self.secret = base64.b32decode(body['key'])
        return body

    def protect(self):
        """Turn two-factor login on."""
        self.enroll()
        status, body = self.call('POST', 'two-factor/confirm', {'code': self.code()})
        assert status == 204, (status, body)

    def credential(self, op, token=None, **fields):
        """Save, replace or remove a registry credential, as the page does."""
        path, sent = 'server/credential-' + op, {'token': token} if token else {}
        status, plan = self.call('POST', path + '/preview', {**fields, **sent})
        if status != 200:
            return status, plan
        assert not token or token not in json.dumps(plan), 'the review shows the token'
        key = str(uuid.uuid4())
        if plan['requires']:
            on = self.call('GET', 'session')[1]['twoFactor']
            assert plan['requires'] == ['password', 'code'][:1 + on], plan
            status, reply = self.call('POST', 'reauth', {'environmentId': plan['serverId'], 'operation': 'credential-' + op, 'planDigest': plan['planDigest'],
                                                         'password': self.password, **({'code': self.code()} if on else {})}, key)
            assert status == 204, (status, reply)
        draft = {'draftId': plan['draftId']} if token else {}
        status, reply = self.call('POST', path, {**fields, **draft, 'expectedRevision': 0, 'planDigest': plan['planDigest']}, key)
        assert status == 202, (status, reply)
        return plan, ended(self, reply['jobId'])

    def credentials(self):
        status, body = self.call('GET', 'server/credentials')
        assert status == 200, (status, body)
        return body['items']

    def share(self):
        """Save the credential of the private registry."""
        plan, job = self.credential('add', account['token'], registry=HOME, owner='team', username=account['name'])
        assert job['state'] == 'succeeded', job
        return self.credentials()[0]['id']

    def act(self, op, env, choice={}, wanted='succeeded', more={}):
        _, job = self.submit(op, env, choice, more, 0)
        got = job['state'] if job['state'] == 'succeeded' else job['resultCode']
        assert got == wanted, (op, choice, job)
        return job

    def runtime(self, env):
        """What the settings page shows: running, saved."""
        status, body = self.call('GET', 'environments/%s/settings' % env)
        assert status == 200, (status, body)
        rows = body['runtime']
        return [tuple(rows[k][at] for k in ('port', 'healthPath', 'memory', 'grace')) for at in ('active', 'saved')]


def add_site(web, domain, tag, home=IMAGES, **change):
    """The Add site form, with an image of the private registry."""
    form = {'type': 'php', 'preset': 'generic php', 'access': 'public', 'domain': domain, 'image': home + ':' + tag, 'digest': tags[tag], 'port': 8080, 'healthPath': '/', 'folder': 'public',
            'memoryMiB': 256, 'database': False, 'migrate': False, 'variables': [{'name': 'LAB_BEAT', 'value': '1', 'secret': False}], 'workers': 0, 'scheduler': False, 'dailyBackup': '', **change}
    # A private preview has an address and no domain.
    form = {k: v for k, v in form.items() if v is not None}
    status, plan = web.call('POST', 'environments/setup/preview', form)
    if status != 200:
        return status, plan
    return setup.send(web, 'environments/setup', plan)


def staged(web, env, domain, tag):
    """A staging copy that runs what production runs."""
    web.act('stage-prepare', env, {'stageDomain': domain})
    status, body = web.call('GET', 'environments/%s/staging' % env)
    assert status == 200, body
    web.act('stage-create', env, {'stageDomain': domain, 'baselineId': body['baselineId']})
    stage = Site(domain).id()
    web.act('stage-approve-repository', stage, {'repository': IMAGES})
    launch(web, stage, domain, digest=tags[tag])
    return stage


def launch(web, stage, domain, **choice):
    web.act('stage-launch', stage, choice)
    web.act('stage-activate', stage, {'candidateId': record(Site(domain))[3][1], 'visibility': 'local'})


def processes(domain):
    """A worker and a scheduler, as on a real site."""
    ks('site', 'worker', domain, '--enable', '--replicas=1', '--drain-timeout=5', '--', 'php', 'artisan', 'queue:work')
    ks('site', 'scheduler', domain, '--enable', '--drain-timeout=5', '--', 'php', 'artisan', 'schedule:work')


def containers(env):
    """Role, memory in MiB and deployment of everything that runs for a site."""
    ids = run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()
    found = []
    for c in json.loads(run('docker', 'inspect', *ids).stdout) if ids else []:
        labels = c['Config']['Labels']
        found.append((labels.get('dev.keelstead.role', 'web'), c['HostConfig']['Memory'] >> 20, labels['dev.keelstead.candidate']))
    return sorted(found)


def port(domain):
    """The port and the image that answer a visitor now."""
    status, body = get(domain, '/port')
    assert status == 200, (domain, status, body)
    return tuple(int(v) for v in body.split('|')[:2])


def one_story(web, domain, wanted):
    """The site page, Docker and a visitor agree on one set of values."""
    env = Site(domain).id()
    running, saved = web.runtime(env)
    assert running == saved == wanted, (domain, running, saved, wanted)
    assert port(domain)[0] == wanted[0], (domain, port(domain), wanted)
    active = re.search(r'^Active deployment: (\S+)', ks('site', 'status', domain), re.M)[1]
    found = containers(env)
    assert all(c[1:] == (wanted[2], active) for c in found), (domain, active, found, wanted)
    return [c[0] for c in found]


# Wherever a program could leave something behind. Not /root/lab: it holds
# only what this lab brought along.
PLACES = ['/etc', '/home', '/opt', '/root/.docker', '/root/.config', '/run', '/srv', '/tmp', '/var']


def forms(value):
    """A secret as it is, and inside of any base64 text."""
    raw = value.encode()
    found = [raw]
    for shift in range(3):
        # Only the characters that no neighbor can change.
        whole = base64.b64encode(b'\0' * shift + raw)
        found.append(whole[-(-shift * 8 // 6):(shift + len(raw)) * 8 // 6])
    return [f for form in found for f in {form, form.replace(b'+', b'-').replace(b'/', b'_')}]


def absent(values, where, data):
    for value in values:
        for form in forms(value):
            assert data.find(form) < 0, 'a secret is in ' + str(where)


class Watch(threading.Thread):
    """Every process that starts, with its arguments and variables."""

    def __init__(self):
        super().__init__(daemon=True)
        self.seen, self.done = set(), False
        self.start()
        run('sleep', '.2', env={**os.environ, 'LAB_MARK': 'seen by the lab'})

    def run(self):
        while not self.done:
            for p in os.listdir('/proc'):
                if p.isdigit() and int(p) != os.getpid():
                    for part in ('cmdline', 'environ'):
                        try:
                            self.seen.add(pathlib.Path('/proc', p, part).read_bytes())
                        except OSError:
                            pass
            time.sleep(.002)

    def close(self, values):
        self.done = True
        self.join()
        assert any(b'seen by the lab' in v for v in self.seen), 'the check misses processes'
        absent(values, 'a process', b'\n'.join(self.seen))
        return len(self.seen)


def nowhere(values):
    """No secret in any file, log or answer of a terminal command."""
    planted = pathlib.Path('/var/tmp/planted')
    for form in forms(values[0]):
        planted.write_bytes(b'a line' + form + b'and more')
        try:
            in_files(values)
        except AssertionError:
            continue
        raise SystemExit('FAIL the check misses a secret')
    planted.unlink()
    files_read = in_files(values)
    jobs = ''.join(ks('job', 'journal', j) for j, in query('select id from request_journal'))
    boxes = run('docker', 'ps', '-aq').stdout.split()
    texts = {'the journal': run('journalctl', '--no-pager', '-o', 'json', '--all').stdout, 'the audit': ks('audit', 'export'), 'a job': jobs,
             'the job list': ks('job', 'list'), 'docker inspect': run('docker', 'inspect', *boxes).stdout if boxes else ''}
    for name, text in texts.items():
        absent(values, name, text.encode())
    return files_read


def in_files(values):
    files_read = 0
    for place in PLACES:
        for folder, _, names in os.walk(place):
            for name in names:
                path = os.path.join(folder, name)
                try:
                    if not os.path.isfile(path) or os.path.islink(path) or not os.path.getsize(path):
                        continue
                    with open(path, 'rb') as f, mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ) as data:
                        absent(values, path, data)
                        files_read += 1
                except (OSError, ValueError):
                    continue
    return files_read


def begin(new=True, schema=35):
    """A server with the programs in the lab folder, and both registries."""
    if new:
        # The labs of setup.py stop the first start at every moment.
        sites.interrupted = lambda _: None
        sites.NEWEST = schema
    install('overlay2', new)
    listen(5015, Tagged)
    listen(5016, Private)
    if not new:
        upgrade()
        return
    before = Site('before.test')
    ks('site', 'create', before.domain, '--type=static')
    before.deploy('--dir=' + bundle('before', {'index.html': 'before web'}))
    expect('before.test', (200, 'before web'))
