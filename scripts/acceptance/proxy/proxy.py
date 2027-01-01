# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. See run.sh.
import os
import pathlib
import sys

sys.path.insert(0, '/root/lab')
import setup
from setup import *

CERTS = pathlib.Path('/root/certs')
names = {}  # What DNS says now.


def dns():
    """A name server for this guest. Nobody else can be asked."""
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind(('127.0.0.1', 53))
    while True:
        data, peer = sock.recvfrom(512)
        at, labels = 12, []
        while data[at]:
            labels.append(data[at + 1:at + 1 + data[at]].decode())
            at += 1 + data[at]
        question = data[12:at + 5]
        kind = int.from_bytes(data[at + 1:at + 3], 'big')
        found = names.get('.'.join(labels).lower())
        records = []
        for a in found or []:
            family = socket.AF_INET6 if ':' in a else socket.AF_INET
            if kind == (28 if family == socket.AF_INET6 else 1):
                raw = socket.inet_pton(family, a)
                records.append(b'\xc0\x0c' + kind.to_bytes(2, 'big') + b'\0\x01\0\0\0\0' + len(raw).to_bytes(2, 'big') + raw)
        code = b'\x81\x80' if found is not None else b'\x81\x83'
        sock.sendto(data[:2] + code + b'\0\x01' + len(records).to_bytes(2, 'big') + b'\0\0\0\0' + question + b''.join(records), peer)


started = {}


def serve(address, port, name='-', status=200):
    started[address, port] = subprocess.Popen(['ip', 'netns', 'exec', 'outside', 'python3', '-B', str(LAB / 'extra/services.py'), str(CERTS), address, str(port), name, str(status)])


def outside():
    """The internet and a private network, both behind one cable."""
    run('ip', 'netns', 'add', 'outside')
    run('ip', 'link', 'add', 'cable', 'type', 'veth', 'peer', 'name', 'far', 'netns', 'outside')
    for address in ['93.184.216.1/24', '192.168.77.1/24']:
        run('ip', 'addr', 'add', address, 'dev', 'cable')
    run('ip', 'link', 'set', 'cable', 'up')
    for address in ['93.184.216.%d/24' % n for n in (34, 35, 36, 37, 38, 39)] + ['192.168.77.5/24']:
        run('ip', '-n', 'outside', 'addr', 'add', address, 'dev', 'far')
    run('ip', '-n', 'outside', 'link', 'set', 'far', 'up')
    CERTS.mkdir()
    run('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=Lab', '-days', '2', '-keyout', str(CERTS / 'ca.key'), '-out', '/usr/local/share/ca-certificates/lab.crt')
    run('update-ca-certificates')
    for name in ['service.example.com', 'other.example.com']:
        f = CERTS / name
        run('openssl', 'req', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=' + name, '-keyout', str(f) + '.key', '-out', str(f) + '.csr')
        (CERTS / 'names').write_text('subjectAltName=DNS:%s\n' % ('*.example.com' if name.startswith('service') else 'elsewhere.example.org'))
        run('openssl', 'x509', '-req', '-in', str(f) + '.csr', '-CA', '/usr/local/share/ca-certificates/lab.crt', '-CAkey', str(CERTS / 'ca.key'), '-CAcreateserial', '-days', '2', '-extfile', str(CERTS / 'names'), '-out', str(f) + '.crt')
        (CERTS / (name + '.pem')).write_text((CERTS / (name + '.crt')).read_text() + (CERTS / (name + '.key')).read_text())
    for n in (34, 35, 38, 39):
        serve('93.184.216.%d' % n, 443, 'service.example.com')
    serve('93.184.216.36', 443, 'other.example.com')
    serve('93.184.216.37', 443, 'service.example.com', 503)
    serve('93.184.216.34', 8443, 'service.example.com')
    serve('192.168.77.5', 3000)
    pathlib.Path('/etc/resolv.conf').write_text('nameserver 127.0.0.1\n')
    threading.Thread(target=dns, daemon=True).start()
    run('systemctl', 'restart', 'caddy')


def public(*last):
    return ['93.184.216.%d' % n for n in last]


def check(web, upstream, health='/', **more):
    for _ in range(100):
        status, got = web.call('POST', 'upstream/check', {'upstream': upstream, 'healthPath': health, **more})
        if status != 429:
            return status, got
        time.sleep(min(got.get('retryAfter', 5) if got else 5, 60))
    raise SystemExit('FAIL still limited')


def reauth(web, env, op, plan, key):
    status, reply = web.call('POST', 'reauth', {'environmentId': env, 'operation': op, 'planDigest': plan['planDigest'], 'password': web.password}, key)
    assert status == 204, (status, reply)


def add(web, domain, upstream, wanted='succeeded', **more):
    form = {'type': 'proxy', 'domain': domain, 'access': 'public', 'upstream': upstream, 'healthPath': '/', 'follow': False, 'dailyBackup': '02:00', **more}
    if private(domain):
        form.update(access='private', address=form.pop('domain'))
    status, plan = web.call('POST', 'environments/setup/preview', form)
    assert status == 200 and plan['requires'] == ['password'], (status, plan)
    key = str(uuid.uuid4())
    reauth(web, plan['environmentId'], 'setup', plan, key)
    env, job = send(web, 'environments/setup', plan, key=key)
    assert job['state'] == wanted, job
    return env


def change(web, env, wanted='succeeded', **proxy):
    """One change of the runtime settings, and how its job ended."""
    path = 'environments/%s/runtime' % env
    status, plan = web.call('POST', path + '/preview', {'proxy': proxy})
    if status != 200:
        return plan
    key = str(uuid.uuid4())
    if 'password' in plan['requires']:
        reauth(web, env, 'runtime', plan, key)
    else:
        assert proxy == {'follow': False}, plan
    status, reply = web.call('POST', path, {'proxy': proxy, 'expectedRevision': plan['revision'], 'planDigest': plan['planDigest'], 'typedDomain': plan['domain']}, key)
    assert status == 202 or status == 200, (status, reply)
    job = ended(web, reply['jobId'])
    assert job['state'] == wanted, job
    return job


def settings(web, env):
    status, got = web.call('GET', 'environments/%s/settings' % env)
    assert status == 200, (status, got)
    return got['runtime']['proxy']


def page(domain, path='/', *extra):
    code, body = get(domain, path, *extra)
    assert code == 200, (domain, path, code, body[-500:])
    return json.loads(body)


def pins():
    """Every file that decides where the old proxies lead, with its content."""
    found = {}
    for f in ['/etc/caddy/Caddyfile', *map(str, pathlib.Path('/etc/caddy').rglob('*'))]:
        f = pathlib.Path(f)
        if '.pins' in f.parts or f.name == 'Caddyfile':
            found[str(f)] = f.read_bytes() if f.is_file() else os.readlink(f) if f.is_symlink() else None
    return found


def old_proxies():
    listen(18141, Application)
    names['service.example.com'], names['second.example.com'] = public(34), public(35)
    for domain, *upstreams in [('old.test', 'http://127.0.0.1:18141'), ('oldweb.test', 'https://second.example.com', 'https://service.example.com')]:
        site = Site(domain)
        ks('site', 'create', domain, '--type=proxy')
        for upstream in upstreams:
            ks('site', 'authorize', domain, '--upstream=' + upstream)
            site.deploy('--upstream=' + upstream)
    expect('old.test', (200, 'app GET /x'), '/x')
    before = page('oldweb.test')
    assert before['host'] == 'service.example.com' and before['address'] == '93.184.216.34', before
    refused('39', 'site', 'authorize', 'old.test', '--upstream=http://192.168.77.5:3000', '--allow-private')
    return before


def forbidden(web):
    """Nothing here is asked: a refusal tells nothing about what listens."""
    names.update({'inside.example.com': ['127.0.0.1'], 'metadata.example.com': ['169.254.169.254'], 'one-bad.example.com': public(34) + ['169.254.169.254'],
                  'mixed.example.com': public(34) + ['192.168.77.5'], 'here.example.com': public(1), 'six.example.com': ['2606:4700::1111'],
                  'mapped.example.com': ['::ffff:169.254.169.254'], 'docker.example.com': ['172.17.0.1'], 'none.example.com': [], 'multicast.example.com': ['224.0.0.1']})
    docker = Site('container.test')
    ks('site', 'create', docker.domain, '--type=docker', '--port=8080', '--health=/')
    ks('site', 'authorize', docker.domain, '--repository=' + REPO)
    docker.deploy('--image=' + sites.publish('docker', 1))
    backend = re.search(r'Active backend: http://127\.0\.0\.1:(\d+)', ks('site', 'status', docker.domain))[1]
    for upstream, code in {
            'http://127.0.0.1:22': 'upstream_forbidden', 'http://127.0.0.1:2019': 'upstream_forbidden', 'http://127.0.0.1:5432': 'upstream_forbidden',
            'http://localhost:8080': 'upstream_forbidden', 'https://127.0.0.1:9443': 'upstream_forbidden', 'http://127.0.0.1:' + backend: ('upstream_forbidden', 'upstream_port'),
            'http://2130706433:3000': 'upstream_invalid', 'http://0x7f000001:3000': 'upstream_invalid', 'http://127.1:3000': 'upstream_invalid', 'http://[::1]:3000': 'upstream_ipv6',
            'http://169.254.169.254': 'upstream_forbidden', 'http://100.100.100.200': 'upstream_forbidden', 'http://0.0.0.0:3000': 'upstream_forbidden',
            'http://192.168.77.1:22': 'upstream_forbidden', 'http://172.17.0.1:3000': 'upstream_forbidden', 'http://service.example.com': 'upstream_insecure',
            'https://user@service.example.com': 'upstream_invalid', 'https://service.example.com/path': 'upstream_invalid',
            'https://inside.example.com': 'upstream_forbidden', 'https://metadata.example.com': 'upstream_forbidden', 'https://one-bad.example.com': 'upstream_forbidden',
            'https://mapped.example.com': 'upstream_forbidden', 'https://mixed.example.com': 'upstream_mixed', 'https://here.example.com': 'upstream_forbidden',
            'https://here.example.com:5432': 'upstream_forbidden', 'https://six.example.com': 'upstream_ipv6', 'http://docker.example.com:3000': 'upstream_forbidden',
            'https://multicast.example.com': 'upstream_forbidden', 'https://missing.example.com': 'upstream_unknown', 'https://none.example.com': 'upstream_unknown'}.items():
        status, got = check(web, upstream)
        assert status == 409 and got['code'] in code and got.get('field') == 'upstream', (upstream, status, got)
    ok('30 addresses refused before anything was asked, also the port of a container')
    status, got = check(web, 'https://service.example.com')
    assert status == 200 and got['canFollow'] and 'code' not in got and got['address'] == '93.184.216.34:443', got
    names['wrong.example.com'], names['down.example.com'] = public(36), public(37)
    assert check(web, 'https://wrong.example.com')[1]['code'] == 'upstream_certificate'
    got = check(web, 'https://down.example.com', '/up')[1]
    assert (got['code'], got['status'], got['path']) == ('upstream_status', 503, '/up'), got
    got = check(web, 'https://service.example.com', '/redirect')[1]
    assert (got['code'], got['status']) == ('upstream_status', 302), got
    got = check(web, 'http://192.168.77.5:3000')[1]
    assert got['private'] and not got['canFollow'] and 'code' not in got, got
    got = check(web, 'http://localhost:3000')[1]
    assert got['local'] and 'code' not in got, got
    ok('the check names a wrong certificate, a failing health page and a redirect')
    # A name with two addresses, which DNS gives in another order each time.
    names['twice.example.com'] = public(34, 35)
    seen = {check(web, 'https://twice.example.com')[1]['address'] for _ in range(4) if names['twice.example.com'].reverse() is None}
    assert len(seen) == 1, seen
    form = {'type': 'proxy', 'domain': 'order.test', 'access': 'public', 'upstream': 'https://twice.example.com', 'healthPath': '/', 'follow': False, 'dailyBackup': ''}
    for at in public(34, 35):
        for _ in range(2):
            names['twice.example.com'].reverse()
            status, plan = web.call('POST', 'environments/setup/preview', {**form, 'upstreamAddress': at + ':443'})
            assert status == 200 and plan['address'] == at + ':443', plan
    status, plan = web.call('POST', 'environments/setup/preview', {**form, 'upstreamAddress': public(36)[0] + ':443'})
    assert (status, plan['code'], plan['field']) == (409, 'upstream_address', 'upstream'), plan
    ok('the address that the form showed is the one that is used, in whatever order DNS answers')
    # DNS says something else after the review.
    names['twice.example.com'] = public(34)
    form = {'type': 'proxy', 'domain': 'twice.test', 'access': 'public', 'upstream': 'https://twice.example.com', 'healthPath': '/', 'follow': False, 'dailyBackup': '02:00'}
    status, plan = web.call('POST', 'environments/setup/preview', form)
    assert status == 200, plan
    names['twice.example.com'] = ['169.254.169.254']
    key = str(uuid.uuid4())
    reauth(web, plan['environmentId'], 'setup', plan, key)
    status, reply = web.call('POST', 'environments/setup', {'draftId': plan['draftId'], 'planDigest': plan['planDigest']}, key)
    if status in (200, 202):
        job = ended(web, reply['jobId'])
        assert job['state'] == 'failed' and job['resultCode'] in ('upstream_forbidden', 'stale_plan'), job
        reply = job['resultCode']
    assert query('select count(*) from sites where domain=?', 'twice.test') == [(0,)]
    ok('another answer of DNS after the review ends the request: %s' % (reply if isinstance(reply, str) else reply['code']))


def websocket(domain, text):
    s = ssl.create_default_context(cafile=CA).wrap_socket(socket.create_connection(('127.0.0.1', 8443), timeout=10), server_hostname=domain)
    s.sendall(('GET /socket HTTP/1.1\r\nHost: %s:8443\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n' % (domain, base64.b64encode(b'0' * 16).decode())).encode())
    head = b''
    while b'\r\n\r\n' not in head:
        head += s.recv(4096)
    assert b' 101 ' in head.split(b'\r\n')[0], head
    say(s, text)
    return s


def say(s, text):
    s.sendall(text)
    got = b''
    while not got.endswith(text):
        data = s.recv(4096)
        assert data, 'the WebSocket ended'
        got += data
    return got.split(b' ')[0].decode()


def under_load(web, env, domain):
    """New addresses while requests run, one of them a slow page."""
    before, at = reloads(), page(domain)['address']
    visitor = Visitor(domain, ('/robots.txt', {json.dumps({'address': a, 'host': 'moves.example.com', 'forwarded': domain + ':8443', 'scheme': 'https', 'path': '/robots.txt'}) for a in public(34, 35)}))
    talk = websocket(domain, b'before')
    slow = subprocess.Popen(['curl', '-sS', '--noproxy', '*', '--cacert', CA, '--resolve', domain + ':8443:127.0.0.1', 'https://%s:8443/stream' % domain], stdout=subprocess.PIPE, text=True)
    time.sleep(1)
    names['moves.example.com'] = public(34, 35)
    for n in range(8):
        want = public(35 if n % 2 == 0 else 34)[0]
        change(web, env, address=want)
        assert page(domain)['address'] == want
    out, _ = slow.communicate(timeout=30)
    assert slow.returncode == 0 and out == ''.join('%s %d\n' % (at, n) for n in range(20)), out
    assert say(talk, b'after') == at
    talk.close()
    assert reloads() == before, 'Caddy was reloaded'
    text = visitor.close()
    assert not visitor.dropped, text
    ok('8 new addresses without a reload while requests ran: ' + text)


def news(domain):
    rows = query('select n.found from site_news n join sites s on s.id=n.site_id where s.domain=?', domain)
    return json.loads(rows[0][0]) if rows else {}


def watches(web, envs):
    """The agent asks DNS itself. Wait for what it does."""
    names.update({'follows.example.com': public(35), 'dead.example.com': public(39), 'pinned.example.com': public(35), 'off.example.com': public(35), 'bad.example.com': ['10.0.0.9'], 'wrongly.example.com': public(36)})
    started['93.184.216.38', 443].kill()
    began = time.time()
    visitor = Visitor('follows.test', ('/x', {json.dumps({'address': a, 'host': 'follows.example.com', 'forwarded': 'follows.test:8443', 'scheme': 'https', 'path': '/x'}) for a in public(34, 35)}))
    before = reloads()
    while time.time() < began + 330 and not settings(web, envs['dead.test']).get('previousAddress'):
        time.sleep(2)
    assert page('dead.test')['address'] == '93.184.216.39', news('dead.test')
    ok('an address that stopped answering was replaced after %.0f s' % (time.time() - began))
    while time.time() < began + 640 and page('follows.test')['address'] != '93.184.216.35':
        time.sleep(2)
    assert page('follows.test')['address'] == '93.184.216.35', news('follows.test')
    ok('a new address of a working service was taken after %.0f s' % (time.time() - began))
    text = visitor.close()
    assert not visitor.dropped and reloads() == before, text
    ok('nobody noticed: ' + text)
    for domain in ['pinned.test', 'off.test']:
        found = settings(web, envs[domain])['found']
        assert page(domain)['address'] == '93.184.216.34' and found['address'] == '93.184.216.35:443' and not found.get('problem'), found
    for domain, code in [('bad.test', ('upstream_network',)), ('wrongly.test', ('upstream_certificate',))]:
        found = settings(web, envs[domain])['found']
        assert page(domain)['address'] == '93.184.216.34' and found['problem'] in code, (domain, found)
        print('     %s: %s' % (domain, found), flush=True)
    status, listed = web.call('GET', 'environments')
    assert status == 200 and [i['newAddress']['address'] for i in listed['items'] if i['domain'] == 'pinned.test'] == ['93.184.216.35:443'], listed
    ok('a pinned proxy only says so, and neither a private address nor a wrong certificate is taken')
    status, jobs = web.call('GET', 'environments/%s/activity' % envs['follows.test'])
    assert status == 200 and [i['source'] for i in jobs['items'] if i['operation'] == 'proxy-address'] == ['keelstead'], jobs
    # The operator takes it with the password, and goes back.
    change(web, envs['pinned.test'], address='93.184.216.35')
    assert page('pinned.test')['address'] == '93.184.216.35' and not settings(web, envs['pinned.test']).get('found')


def main():
    sites.install('overlay2')
    outside()
    listen(5015, Registry)
    upgrade()
    answer = old_proxies()
    web = setup.operator = Browser()
    before = pins()
    status, got = check(web, 'https://service.example.com')
    assert (status, got['code']) == (409, 'proxy_upgrade'), (status, got)
    ks('agent', 'pause')
    saved_data(39)
    ks('agent', 'resume')
    ks('site', 'reconcile')
    after = pins()
    assert after == before and len(before) > 3, ('an old proxy changed', [k for k in {**before, **after} if before.get(k, 0) != after.get(k, 0)])
    expect('old.test', (200, 'app GET /x'), '/x')
    assert page('oldweb.test') == answer
    count = reloads()
    ks('site', 'rollback', 'oldweb.test', '--expected-revision=2')
    got = page('oldweb.test')
    assert (got['address'], got['host']) == ('93.184.216.35', 'second.example.com') and reloads() == count, got
    [[old]] = query('select id from sites where domain=?', 'old.test')
    ok('two old proxies keep their configuration, their pins and the Host of their service after the upgrade')

    local = subprocess.Popen(['python3', '-B', str(LAB / 'extra/services.py'), str(CERTS), '127.0.0.1', '3000', '-'])
    time.sleep(1)
    forbidden(web)

    # One form, and only for the operator.
    hidden = reserve(web)
    env = add(web, hidden, 'http://localhost:3000')
    got = page(hidden)
    assert got['host'] == hidden + ':9443' and got['address'] == '127.0.0.1', got
    status, headers, _ = visit(hidden)
    assert status == 401, status
    ok('a private preview of a proxy: the operator sees it, a visitor gets 401')

    for name in ['follows', 'dead', 'pinned', 'off', 'bad', 'wrongly', 'moves']:
        names[name + '.example.com'] = public(38 if name == 'dead' else 34)
    envs = {name + '.test': add(web, name + '.test', 'https://%s.example.com' % name, follow=name not in ('pinned', 'moves')) for name in ['follows', 'dead', 'pinned', 'off', 'bad', 'wrongly', 'moves']}
    change(web, envs['off.test'], follow=False)
    got = page('moves.test')
    assert got['host'] == 'moves.example.com' and got['forwarded'] == 'moves.test:8443' and got['scheme'] == 'https', got
    under_load(web, envs['moves.test'], 'moves.test')

    names['moves.example.com'] = public(36)
    job = change(web, envs['moves.test'], 'failed', address='93.184.216.36')
    assert job['resultCode'] == 'upstream_certificate' and page('moves.test')['address'] == '93.184.216.34', job
    names['moves.example.com'] = public(37)
    job = change(web, envs['moves.test'], 'failed', address='93.184.216.37')
    assert job['resultCode'] == 'upstream_status' and job['failure']['status'] == 503, job
    names['moves.example.com'] = public(34, 35)
    change(web, envs['moves.test'], keepHost=True)
    assert page('moves.test')['host'] == 'moves.test:8443', page('moves.test')
    change(web, envs['moves.test'], upstream='http://192.168.77.5:3000')
    assert page('moves.test')['address'] == '192.168.77.5'
    status, plan = web.call('GET', 'environments/%s/rollback/preview' % envs['moves.test'])
    assert status == 200 and plan['eligible'], plan
    ks('site', 'rollback', 'moves.test', '--expected-revision=%d' % plan['currentRevision'])
    got = page('moves.test')
    assert got['address'] == '93.184.216.34' and got['host'] == 'moves.test:8443', got
    ok('a wrong certificate and a failing page change nothing; Host, a private service and the way back work')

    code, _ = get('moves.test', '/redirect')
    where = run('curl', '-sS', '--noproxy', '*', '--cacert', CA, '--resolve', 'moves.test:8443:127.0.0.1', '-o', '/dev/null', '-w', '%{redirect_url}', 'https://moves.test:8443/redirect').stdout
    assert code == 302 and where == 'http://169.254.169.254/latest/meta-data/', (code, where)
    websocket('moves.test', b'hello').close()
    big = pathlib.Path('/root/big')
    with open(big, 'wb') as f:
        for _ in range(200):
            f.write(os.urandom(1 << 20))
    digest = hashlib.sha256(big.read_bytes()).hexdigest()
    assert get('moves.test', '/upload', '--max-time', '120', '-X', 'POST', '-H', 'Expect:', '--data-binary', '@' + str(big)) == (200, digest)
    ok('a redirect to an internal address goes to the visitor unfollowed; a WebSocket and an upload of 200 MiB work')

    # A copy of one site leads nowhere until somebody approves it here.
    site = Site('moves.test')
    restored(site, 'copy.test', [])
    out = ks('site', 'status', 'copy.test')
    assert 'Active deployment: none' in out, out
    refused('authorize this exact upstream', 'site', 'deploy', 'copy.test', '--upstream=https://moves.example.com', '--private')
    ok('a restored proxy has no destination')
    retire('moves.test')
    watches(web, envs)
    ks('site', 'reconcile')
    ks('doctor')
    local.kill()
    for p in started.values():
        p.kill()
    print('PROXY-OK')


if __name__ == '__main__':
    main()
