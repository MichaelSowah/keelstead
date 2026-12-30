# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Send
# what the Add site and Deploy update forms send.
#   setup.py whole      create a site, then update it with migrations
#   setup.py plain      the same for PHP without a framework
#   setup.py stops      setups and updates that fail, and Continue
#   setup.py moves      a moved tag, an old application key, two sites at once
#   setup.py limits     pages that fail behind a healthy check, the largest form
#   setup.py journey    Laravel and PHP without a database, from the form to a
#                       private copy of the backup
#   setup.py databases  a second database, its users and passwords under steady
#                       traffic, then removal, backup and restore
#   setup.py kill N     kill the agent at every 4th write, starting at N
#   setup.py private    a private site from creation to retirement, then the
#                       whole server on a replacement host. Needs LAB_CADDY.
#   setup.py kill N private
#   setup.py publish N  put private sites online and kill the agent at every
#                       2nd write, starting at N. Needs LAB_CADDY.

import base64
import hmac

import sites
from kill import *
from laravel import load

REPOSITORY = '127.0.0.1:5015/demo/app'
SECRET = 'keep "this" $private'
FORM = {'type': 'php', 'preset': 'laravel', 'access': 'public', 'port': 8080, 'healthPath': '/up', 'folder': 'public', 'memoryMiB': 512, 'database': True, 'migrate': True,
        'encryptionKey': {'mode': 'generate'}, 'variables': [{'name': 'MAIL_PASSWORD', 'value': SECRET, 'secret': True}, {'name': 'FEATURE_FLAG', 'value': '1', 'secret': True}], 'workers': 1, 'scheduler': True, 'dailyBackup': '02:00'}
# What an older Laravel version needs in the form.
older = LAB / 'extra/form.json'
# The same checks with a MySQL database. The images were built for it.
MYSQL = (LAB / 'extra/mysql').exists()
if MYSQL:
    FORM['databaseEngine'] = 'mysql'
if older.exists():
    change = json.loads(older.read_text())
    FORM = {**FORM, **change, 'variables': FORM['variables'] + change['variables']}


class Tagged(Registry):
    """A tag answers with the digest it points at."""

    def do_GET(self):
        key = self.path.split('/')[-1]
        if key not in tags:
            return super().do_GET()
        media, data = files[tags[key]]
        self.send_response(200)
        for name, value in [('Content-Type', media), ('Content-Length', str(len(data))), ('Docker-Content-Digest', tags[key])]:
            self.send_header(name, value)
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(data)
    do_HEAD = do_GET


tags = {}


def lookup(web, tag):
    status, found = web.call('POST', 'images/lookup', {'image': REPOSITORY + ':' + tag})
    assert status == 200 and found['digest'] == tags[tag] and found['repository'] == REPOSITORY, (status, found)
    return found['digest']


def ended(web, job, limit=240):
    end = time.time() + limit
    while time.time() < end:
        try:
            status, got = web.call('GET', 'jobs/' + job)
        except OSError:
            status = 0
        if status == 200 and (got.get('finishedAt') or got['state'] == 'review'):
            return got
        time.sleep(.1)
    evidence()
    raise SystemExit('FAIL job did not end: %r' % (got,))


def create(web, domain, tag, killer=None, **change):
    if private(domain):
        change = {**change, 'access': 'private', 'address': domain, 'domain': None}
    form = {**FORM, 'domain': domain, 'image': REPOSITORY + ':' + tag, 'digest': lookup(web, tag), **change}
    # The page leaves out what a type does not have.
    if not form['database']:
        form.pop('databaseEngine', None)
    form = {k: v for k, v in form.items() if v is not None}
    status, plan = web.call('POST', 'environments/setup/preview', form)
    assert status == 200 and plan['requires'] == [] and not plan['publish'], (status, plan)
    assert SECRET not in json.dumps(plan)
    return send(web, 'environments/setup', plan, killer)


def proceed(web, env, given=None, killer=None):
    """Continue, as the button does: ask first, then send what was missing."""
    path = 'environments/%s/setup/continue' % env
    status, plan = web.call('POST', path + '/preview', {})
    assert status == 200, (status, plan)
    if plan.get('missing'):
        assert sorted(plan['missing']) == ['FEATURE_FLAG', 'MAIL_PASSWORD'], plan
        status, plan = web.call('POST', path + '/preview', {'variables': FORM['variables']})
        assert status == 200 and not plan.get('missing'), (status, plan)
    asked = 'password' in plan['requires']
    key = str(uuid.uuid4())
    if asked:
        status, reply = web.call('POST', path, {'draftId': plan['draftId'], 'planDigest': plan['planDigest']}, str(uuid.uuid4()))
        assert status in (403, 409), ('accepted without the password', status, reply)
        status, plan = web.call('POST', path + '/preview', {'variables': FORM['variables']} if given else {})
        assert status == 200, (status, plan)
        status, reply = web.call('POST', 'reauth', {'environmentId': env, 'operation': 'setup-continue', 'planDigest': plan['planDigest'], 'password': web.password}, key)
        assert status == 204, (status, reply)
    return asked, send(web, path, plan, killer, key)


def send(web, path, plan, killer=None, key=None):
    """One submission. A lost reply repeats it with the same key."""
    key, body = key or str(uuid.uuid4()), {'draftId': plan['draftId'], 'planDigest': plan['planDigest']}
    if killer:
        killer.begin()
    for _ in range(200):
        try:
            status, reply = web.call('POST', path, body, key)
            if status in (200, 202):
                assert reply.get('environmentId', plan['environmentId']) == plan['environmentId'], (plan, reply)
                return plan['environmentId'], ended(web, reply['jobId'])
            # The agent was killed before it accepted, and forgot the draft.
            if killer and reply['code'] in ('draft_expired', 'reauth_required', 'reauth_denied'):
                return None, None
            assert killer and status in (409, 429, 502, 503), (status, reply)
        except OSError:
            assert killer
        time.sleep(.1)
    raise SystemExit('FAIL not accepted: %r' % (reply,))


def state(domain):
    code, body = get(domain, '/ks')
    assert code == 200, (domain, code, body[-1500:])
    return json.loads(body)


def private(domain):
    return domain.startswith('site-') and domain.endswith('.localhost')


def address(domain):
    """What a site has as APP_URL. Only a local name carries its port."""
    return 'https://' + domain + (':9443' if private(domain) else ':8443' if domain.endswith('.test') else '')


def reserve(web):
    status, reply = web.call('POST', 'environments/address', {})
    assert status == 200 and private(reply['address']), (status, reply)
    return reply['address']


ENTRY = '/.well-known/keelstead-preview'
secrets_seen = []


def visit(name, path='/', cookie='', sni=None, **head):
    """One request to the private listener, as a browser sends it."""
    sock = ssl.create_default_context(cafile=CA).wrap_socket(socket.create_connection(('127.0.0.1', 9443), timeout=20), server_hostname=sni or name)
    c = http.client.HTTPConnection(name, 9443)
    c.sock = sock
    head = {'Host': name + ':9443', 'Cookie': cookie, **{k.replace('_', '-'): v for k, v in head.items()}}
    c.request('GET', path, None, head)
    r = c.getresponse()
    data = r.read().decode(errors='replace')
    sock.close()
    return r.status, r.headers, data


def entry(name, cookie=''):
    """The site's own first page: this browser's cookie, and the digest shown."""
    status, headers, page = visit(name, ENTRY, cookie)
    value = headers['Set-Cookie']
    assert status == 200 and all(x in value for x in ['__Host-keelstead-preview=', 'Path=/', 'HttpOnly', 'Secure', 'SameSite=Lax']) and 'Domain' not in value, (status, value)
    value = value.split(';')[0]
    secret = value.split('=')[1]
    [challenge] = re.findall(r'data-challenge="([\w-]{43})"', page)
    assert secret not in page and challenge == base64.urlsafe_b64encode(hashlib.sha256(secret.encode()).digest()).decode().rstrip('='), page
    secrets_seen.append(secret)
    return value, challenge


def approve(web, name, challenge):
    [[env]] = query('select id from sites where domain=?', name)
    status, reply = web.call('POST', 'environments/%s/open' % env, {'challenge': challenge})
    assert status == 200 and reply == {'address': name}, (status, reply)


def opened(web, name):
    """Open preview: the site's first page, then the dashboard's approval."""
    cookie, challenge = entry(name)
    approve(web, name, challenge)
    return cookie


operator = None
public_get = sites.get


def get(domain, path='/', *extra):
    if not private(domain):
        return public_get(domain, path, *extra)
    status, headers, body = visit(domain, path, opened(operator, domain))
    assert headers['X-Keelstead-Access'] == 'private' and headers['Cache-Control'] == 'no-store', headers.items()
    return status, body


sites.get = get


def offline(domain):
    if private(domain):
        return not query('select 1 from site_policies p join sites s on s.id=p.site_id where s.domain=? and p.active_revision>0', domain)
    # Caddy has no route and no certificate for it.
    return run('curl', '-s', '--noproxy', '*', '--max-time', '5', '--cacert', CA, '--resolve', domain + ':8443:127.0.0.1', 'https://' + domain + ':8443/up', ok=False).returncode == 35


def query(sql, *args):
    db = sqlite3.connect('file:/var/lib/keelstead/keelstead.db?mode=ro', uri=True)
    try:
        return db.execute(sql, args).fetchall()
    finally:
        db.close()


def works(domain, env, release='1', extra=False):
    """The whole site: its own database, key, values, processes and backup."""
    got = state(domain)
    want = {'release': release, 'driver': 'mysql' if MYSQL else 'pgsql', 'env': 'production', 'url': address(domain), 'extra': extra, 'mail': hashlib.sha256(SECRET.encode()).hexdigest()}
    assert {k: got[k] for k in want} == want, got
    assert got['key'] != hashlib.sha256(b'').hexdigest(), 'no application key'
    # The application must not own its tables: migrations use another user.
    if MYSQL:
        grants = admin('show grants for ' + "'%s'@'%s'" % tuple(got['user']['u'].split('@')))
        assert '`.*' in grants and not re.search('CREATE|ALTER|DROP|ALL', grants), grants
    else:
        owner = admin("select tableowner from pg_tables where tablename='notes'", got['user']['d'])
        assert owner and owner != got['user']['u'], (owner, got['user'])
    code, body = get(domain, '/')
    assert code == 200 and '<title>' in body, (code, body[-600:])
    assert get(domain, '/ks/queue') == (202, 'queued')
    for _ in range(90):
        if {'job', 'tick'} <= set(state(domain)['notes']):
            break
        time.sleep(1)
    else:
        raise SystemExit('FAIL no job or tick: %r' % state(domain)['notes'])
    timer = run('systemctl', 'list-timers', '--all', '--no-pager').stdout
    assert env in timer, timer
    return got


def offered(web, env):
    """What Deploy update says about Laravel migrations."""
    status, got = web.call('GET', 'environments/%s/databases' % env)
    assert status == 200, (status, got)
    return got['items'][0].get('migrations')


def denied(web, env, action, body):
    status, reply = web.call('POST', 'environments/%s/%s/preview' % (env, action), body)
    assert status == 409, (status, reply)
    return reply['code']


def silent():
    """No value in a queue, a journal, a process list or the inventory."""
    for name in ['keelstead.db', 'queue.db']:
        for f in pathlib.Path('/var/lib/keelstead').glob(name + '*'):
            assert SECRET.encode() not in f.read_bytes(), f
    assert SECRET not in run('journalctl', '--no-pager', '-o', 'cat').stdout


def another():
    """A database of the developer on the same server, with a table in it."""
    if MYSQL:
        admin("create user other@localhost identified by 'other'; create database other; grant all on other.* to other@localhost")
        return admin('create table kept(id int); insert into kept values(7)', 'other')
    hba = pathlib.Path('/etc/postgresql/16/main/pg_hba.conf')
    text, rule = hba.read_text(), re.compile(r'^local\s+all\s+all\s', re.M)
    assert len(rule.findall(text)) == 1, text
    hba.write_text(rule.sub(lambda m: 'local other other scram-sha-256\n' + m.group(0), text))
    admin("create role other login password 'other'")
    admin('create database other owner other')
    admin('select pg_reload_conf()')
    admin('create table kept(id int); insert into kept values(7); alter table kept owner to other', 'other')


def admin(sql, database='postgres'):
    if MYSQL:
        return run('mysql', '--no-defaults', '-BN', '-e', sql, *([] if database == 'postgres' else [database])).stdout.strip()
    return run('runuser', '-u', 'postgres', '--', 'psql', '-v', 'ON_ERROR_STOP=1', '-tAc', sql, database).stdout.strip()


def tables(database):
    if MYSQL:
        return admin('show tables', database).split()
    return admin("select tablename from pg_tables where schemaname='public'", database).split()


def untouched():
    found = tables('other')
    assert found == ['kept'] and admin('select id from kept', 'other') == '7', found


def whole(web):
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded' and all(s['state'] == 'done' for s in job['stages']) and job['committedRevision'] == 1, job
    assert [s['id'] for s in job['stages']] == ['register', 'repository', 'database', 'variables', 'check', 'migrate', 'online', 'workers', 'schedule'], job
    got = works('shop.test', env)
    print('     Laravel %(laravel)s on PHP %(php)s, database driver %(driver)s' % got, flush=True)
    silent()
    ok('one form: site, database, variables, migrations, worker, scheduler and daily backup')

    assert offered(web, env) == 'ready'

    # Names that a developer sets always win. Migrations need ours.
    mine = {'name': 'DB_HOST', 'value': 'elsewhere', 'secret': False}
    status, reply = web.call('POST', 'environments/setup/preview', {**FORM, 'domain': 'own.test', 'image': REPOSITORY + ':one', 'digest': tags['one'], 'variables': [mine]})
    assert (status, reply['code'], reply['variable']) == (400, 'migration_target', 'DB_HOST'), (status, reply)
    env2, job = create(web, 'own.test', 'one', migrate=False, workers=0, scheduler=False, dailyBackup='', variables=[{'name': 'APP_ENV', 'value': 'demo', 'secret': False}, mine, *FORM['variables'][1:]])
    assert job['state'] == 'succeeded', job
    names = {v['name'] for v in web.call('GET', 'environments/%s/settings' % env2)[1]['variables']}
    assert {'APP_ENV', 'DB_HOST', 'APP_KEY'} <= names, names
    digest, label = lookup(web, 'two'), 'Release r2 · été'
    assert offered(web, env2) == 'own_connection'
    assert denied(web, env2, 'update', {'digest': digest, 'backup': True, 'migrate': True}) == 'migration_target'
    ok('own values win, turn the database names off and keep migrations away')

    choice = {'digest': digest, 'label': label, 'backup': True, 'migrate': True}
    _, job = web.submit('update', env, choice, {}, 0)
    assert job['state'] == 'succeeded' and job['safetyBackup'] and 'migrate' in [s['id'] for s in job['stages']], job
    after = works('shop.test', env, '2', True)
    assert after['key'] == got['key'] and after['migrations'] == got['migrations'] + 1, (got, after)
    status, detail = web.call('GET', 'environments/%s/releases/2' % env)
    assert status == 200 and detail['label'] == label, detail
    ok('update with a label and migrations, after a verified backup')

    _, job = web.submit('update', env, {'digest': lookup(web, 'broken'), 'label': 'Broken', 'backup': True, 'migrate': True}, {}, 0)
    assert job['state'] == 'failed' and job['resultCode'] == 'migration_failed' and job['safetyBackup'] and job['next'] == 'deploy', job
    assert works('shop.test', env, '2', True)['key'] == got['key']
    assert not record(Site('shop.test'))[3], 'a failed release still waits'
    ks('backup', 'verify', job['safetyBackup'])
    ok('a failed migration keeps the running release and names its verified backup')

    # The site has tables, so only the image can tell where a migration goes.
    another()
    before = state('shop.test')
    for tag in ['cached', 'second', 'owned']:
        _, job = web.submit('update', env, {'digest': lookup(web, tag), 'label': tag, 'backup': True, 'migrate': True}, {}, 0)
        assert (job['state'], job['resultCode'], job['next']) == ('failed', 'migration_target', 'deploy') and job['safetyBackup'], (tag, job)
        untouched()
        now = state('shop.test')
        assert (now['release'], now['migrations']) == (before['release'], before['migrations']), (tag, before, now)
        assert not record(Site('shop.test'))[3], 'a refused release still waits'
    ok('a cached configuration or a second connection stops an update before any migration')
    _, job = web.submit('restart', env, {}, {}, 0)
    assert job['state'] == 'succeeded', job
    _, job = web.submit('rollback', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and state('shop.test')['release'] == '1', job
    ok('restart and rollback after that')

    # Nothing else about such an image is refused.
    image = '--image=%s@%s' % (REPOSITORY, lookup(web, 'cached'))
    _, job = web.submit('update', env, {'digest': lookup(web, 'cached'), 'label': 'Cached', 'backup': False}, {}, 0)
    assert job['state'] == 'succeeded', job
    _, job = web.submit('rollback', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and state('shop.test')['release'] == '1', job
    untouched()
    ok('the same image still deploys without migrations')
    # Prove that its migrations would really have gone there.
    ks('site', 'run', 'shop.test', image, '--', 'php', 'artisan', 'migrate', '--force')
    assert 'migrations' in tables('other')
    ok('run by hand, that image migrates the other database')


def plain(web):
    env, job = create(web, 'plain.test', 'plain-1', preset='generic php', healthPath='/health', encryptionKey=None, migrate=False, workers=0, scheduler=False)
    assert job['state'] == 'succeeded' and job['committedRevision'] == 1, job
    assert [s['id'] for s in job['stages']] == ['register', 'repository', 'database', 'variables', 'check', 'online', 'schedule'], job
    site = Site('plain.test')

    def page(path='/'):
        code, body = get(site.domain, path)
        assert code == 200, (code, body[-600:])
        return json.loads(body)
    got = page()
    assert (got['release'], got['mail'], got['url'], got['laravel']) == ('1', hashlib.sha256(SECRET.encode()).hexdigest(), True, []), got
    assert env in run('systemctl', 'list-timers', '--all', '--no-pager').stdout
    silent()
    ok('plain PHP, one form: site, database, variables and daily backup, with no Laravel names')

    # Its own migration runs in the terminal, as the migration user.
    bid = field(ks('site', 'backup', site.domain), 'Backup')
    ks('backup', 'verify', bid)
    ks('site', 'run', site.domain, '--migration', '--migration-id=first', '--backup-confirmed', '--', 'php', '/app/migrate.php')
    assert int(page('/visit')['visits']) == 1
    ok('tables made in the terminal are ready for the application')

    choice = {'digest': lookup(web, 'plain-2'), 'label': 'Second', 'backup': True}
    assert offered(web, env) is None
    assert denied(web, env, 'update', {**choice, 'migrate': True}) == 'artisan_missing'
    ok('plain PHP is not offered Laravel migrations, and the server refuses them')
    _, job = web.submit('update', env, choice, {}, 0)
    assert job['state'] == 'succeeded' and page()['release'] == '2', job
    _, job = web.submit('restart', env, {}, {}, 0)
    assert job['state'] == 'succeeded', job
    _, job = web.submit('rollback', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and page()['release'] == '1' and int(page('/visit')['visits']) == 2, job
    ok('update, restart and rollback of plain PHP')


def stops(web):
    _, job = create(web, 'port.test', 'one', port=9000, database=False, migrate=False)
    assert (job['state'], job['resultCode'], job.get('next')) == ('failed', 'readiness_failed', 'continue'), job
    assert offline('port.test')
    ok('a wrong port stops at the private check, nothing is online')

    env, job = create(web, 'nopg.test', 'nopg')
    assert (job['state'], job['resultCode']) == ('failed', 'mysql_driver_missing' if MYSQL else 'pdo_pgsql_missing'), job
    ok('an image without the database driver is named')

    env, job = create(web, 'mistake.test', 'plain-1', healthPath='/health', workers=0, scheduler=False)
    assert (job['state'], job['resultCode'], job['next']) == ('failed', 'artisan_missing', 'continue') and offline('mistake.test'), job
    ok('plain PHP created as Laravel stops before any migration')

    env, job = create(web, 'elsewhere.test', 'elsewhere', workers=0, scheduler=False)
    assert (job['state'], job['resultCode'], job['next']) == ('failed', 'migration_target', 'continue') and offline('elsewhere.test'), job
    ok('an image that names its own database never migrates')

    env, job = create(web, 'broken.test', 'broken')
    assert (job['state'], job['resultCode'], job.get('next')) == ('failed', 'migration_failed', 'continue'), job
    site = Site('broken.test')
    assert not record(site)[3], 'an unmigrated release still waits'
    # Continue runs it again, with the password and after a verified backup.
    asked, (_, job) = proceed(web, env)
    assert asked and (job['state'], job['resultCode'], job['next']) == ('failed', 'migration_failed', 'continue') and job['safetyBackup'], job
    ks('backup', 'verify', job['safetyBackup'])
    # The half changed database has tables, and this image names another one.
    another()
    ks('site', 'deploy', site.domain, '--image=%s@%s' % (REPOSITORY, lookup(web, 'cached')), '--private', '--expected-revision=0')
    asked, (_, job) = proceed(web, env)
    assert asked and (job['state'], job['resultCode'], job['next']) == ('failed', 'migration_target', 'continue') and offline(site.domain), job
    untouched()
    ok('Continue refuses an image with a cached configuration before any migration')
    # A tested image takes its place. Only Continue may put it online.
    ks('site', 'deploy', site.domain, '--image=%s@%s' % (REPOSITORY, lookup(web, 'two')), '--private', '--expected-revision=0')
    waiting = record(site)[3][1]
    refused('choose Continue', 'site', 'activate', site.domain, '--candidate=' + waiting, '--local', '--expected-revision=0')
    assert denied(web, env, 'activate', {'candidateId': waiting, 'visibility': 'local'}) == 'setup_pending'
    assert offline(site.domain) and record(site)[3][1] == waiting
    ok('a waiting image cannot go online before its migrations')
    asked, (_, job) = proceed(web, env)
    assert asked, 'the half changed database must ask for the password'
    assert job['state'] == 'succeeded', job
    works('broken.test', env, '2', True)
    assert job['safetyBackup'], job
    ok('after a failed migration another image and Continue finish the setup, with the password')
    status, _ = web.call('POST', 'environments/%s/setup/continue/preview' % env, {})
    assert status == 409, status
    ok('a finished setup cannot continue')


def encrypted(key, text):
    """What an application elsewhere, with this key, wrote to its database."""
    raw, iv = base64.b64decode(key.removeprefix('base64:')), secrets.token_bytes(16)
    sealed = subprocess.run(['openssl', 'enc', '-aes-256-cbc', '-K', raw.hex(), '-iv', iv.hex()], input=text.encode(), stdout=subprocess.PIPE, check=True).stdout
    iv, value = (base64.b64encode(v).decode() for v in (iv, sealed))
    mac = hmac.new(raw, (iv + value).encode(), hashlib.sha256).hexdigest()
    return base64.b64encode(json.dumps({'iv': iv, 'value': value, 'mac': mac, 'tag': ''}).encode()).decode()


def php(domain, code, *args, ok=True):
    """Run PHP inside the application, as an operator can."""
    boot = "require 'vendor/autoload.php'; $a = require 'bootstrap/app.php'; $a->make(Illuminate\\Contracts\\Console\\Kernel::class)->bootstrap(); "
    return run('keelstead', 'site', 'run', domain, '--', 'php', '-r', boot + code, *args, ok=ok).stdout


def wait_both(web, jobs):
    """Follow jobs together. Return their ends and every reason to wait."""
    waits, done, end = {j: set() for j in jobs}, {}, time.time() + 240
    while len(done) < len(jobs):
        assert time.time() < end, (jobs, waits, done)
        for j in jobs:
            status, got = web.call('GET', 'jobs/' + j)
            assert status == 200, (status, got)
            if got['state'] in ('queued', 'waiting'):
                waits[j].add(got['waitCode'])
            if got.get('finishedAt'):
                done[j] = got
        time.sleep(.02)
    return [done[j] for j in jobs], [waits[j] for j in jobs]


def replace(web, env, name, value):
    """Edit a saved variable: the review takes the value, the job a draft."""
    path, key = 'environments/%s/env-set' % env, str(uuid.uuid4())
    choice = {'name': name, 'mode': 'replace', 'kind': 'secret'}
    status, plan = web.call('POST', path + '/preview', {**choice, 'value': value})
    assert status == 200, (status, plan)
    if 'password' in plan['requires']:
        status, reply = web.call('POST', 'reauth', {'environmentId': env, 'operation': 'env-set', 'planDigest': plan['planDigest'], 'password': web.password}, key)
        assert status == 204, (status, reply)
    body = {**choice, 'draftId': plan['draftId'], 'expectedRevision': plan.get('revision', 0), 'planDigest': plan['planDigest'], 'typedDomain': plan['domain']}
    status, reply = web.call('POST', path, body, key)
    assert status in (200, 202), (status, reply)
    return ended(web, reply['jobId'])


def imports(web, env, variables, restart=True):
    """Save the variables of a .env file in one request."""
    path, key = 'environments/%s/env-set' % env, str(uuid.uuid4())
    more = {'restart': True} if restart else {}
    status, plan = web.call('POST', path + '/preview', {'variables': variables, **more})
    assert status == 200, (status, plan)
    assert not [v['value'] for v in variables if len(v.get('value', '')) > 9 and v['value'] in json.dumps(plan)], 'the review repeats a value'
    if 'password' in plan['requires']:
        status, reply = web.call('POST', 'reauth', {'environmentId': env, 'operation': 'env-set', 'planDigest': plan['planDigest'], 'password': web.password}, key)
        assert status == 204, (status, reply)
    status, reply = web.call('POST', path, {'count': len(variables), **more, 'draftId': plan['draftId'], 'expectedRevision': plan.get('revision', 0), 'planDigest': plan['planDigest'], 'typedDomain': plan['domain']}, key)
    assert status in (200, 202), (status, reply)
    return ended(web, reply['jobId'])


def running(domain):
    """The variables that the running application of a site got."""
    [env] = query("select id from sites where domain=?", domain)[0]
    listed = run('docker', 'ps', '--format', '{{.ID}} {{.Label "dev.keelstead.role"}}', '--filter', 'label=dev.keelstead.site=' + env).stdout.splitlines()
    [web] = [x.strip() for x in listed if ' ' not in x.strip()]
    return dict(x.split('=', 1) for x in json.loads(run('docker', 'inspect', web).stdout)[0]['Config']['Env'])


# Names of an application, and what fills them from the database of the site.
LINKS = {'SHOP_DB_HOST': 'DB_HOST', 'SHOP_DB_NAME': 'DB_DATABASE', 'SHOP_DB_USER': 'DB_USERNAME', 'SHOP_DB_PASSWORD': 'DB_PASSWORD', 'SHOP_DB_URL': 'DATABASE_URL'}


def follow(domain):
    got = running(domain)
    wrong = [name for name, source in LINKS.items() if not got.get(name) or got[name] != got[source]]
    assert not wrong, (domain, wrong)
    return got['SHOP_DB_PASSWORD']


SMALL = {'workers': 0, 'scheduler': False, 'dailyBackup': '', 'memoryMiB': 256}


def moves(web):
    small = SMALL
    # The tag moves after the review. What was reviewed is deployed.
    tags['moving'] = tags['one']
    digest = lookup(web, 'moving')
    form = {**FORM, **small, 'domain': 'tag.test', 'image': REPOSITORY + ':moving', 'digest': digest}
    status, plan = web.call('POST', 'environments/setup/preview', form)
    assert status == 200, (status, plan)
    tags['moving'] = tags['two']
    env, job = send(web, 'environments/setup', plan)
    assert job['state'] == 'succeeded' and state('tag.test')['release'] == '1', job
    choice = {'digest': lookup(web, 'moving'), 'label': 'Moved', 'backup': True, 'migrate': True}
    tags['moving'] = tags['broken']
    _, job = web.submit('update', env, choice, {}, 0)
    assert job['state'] == 'succeeded' and state('tag.test')['release'] == '2', job
    ok('a tag that moves after the review changes neither a new site nor an update')

    # An application that comes from another host brings its key.
    old = 'base64:' + base64.b64encode(secrets.token_bytes(32)).decode()
    note = encrypted(old, 'written elsewhere')
    read = "try { echo 'READ ', decrypt($argv[1], false); } catch (Throwable $e) { echo 'FAILED ', get_class($e); }"
    _, job = create(web, 'moved.test', 'one', **small, encryptionKey={'mode': 'existing', 'value': old})
    assert job['state'] == 'succeeded', job
    assert state('moved.test')['key'] == hashlib.sha256(old.encode()).hexdigest()
    assert 'READ written elsewhere' in php('moved.test', read, note)
    env, job = create(web, 'lost.test', 'one', **small)
    assert job['state'] == 'succeeded', job
    assert 'FAILED Illuminate' in php('lost.test', read, note)
    assert old not in run('journalctl', '--no-pager', '-o', 'cat').stdout
    # The key can still be entered afterwards.
    job = replace(web, env, 'APP_KEY', old)
    assert job['state'] == 'succeeded', job
    _, job = web.submit('restart', env, {}, {}, 0)
    assert job['state'] == 'succeeded', job
    assert 'READ written elsewhere' in php('lost.test', read, note)
    ok('an application keeps its old key, and data stays unreadable without it until it is entered')

    # Two sites at once.
    [[first]], [[second]] = (query('select id from sites where domain=?', d) for d in ('moved.test', 'lost.test'))
    jobs = []
    for env in (first, second):
        key = str(uuid.uuid4())
        body = web.review('update', env, {'digest': lookup(web, 'two'), 'label': 'Both', 'backup': True, 'migrate': True}, {}, key)
        status, reply = web.call('POST', 'environments/%s/update' % env, body, key)
        assert status in (200, 202), (status, reply)
        jobs.append(reply['jobId'])
    ends, waits = wait_both(web, jobs)
    assert [j['state'] for j in ends] == ['succeeded'] * 2, ends
    # "Another change is in progress" or "another site's change", by phase.
    # Between the first one's end and its own start nothing is in its way.
    reasons = waits[1] - {'none'}
    assert reasons and reasons <= {'writer', 'another_site'}, waits
    assert [state(d)['release'] for d in ('moved.test', 'lost.test')] == ['2', '2']
    ok('two sites deployed at once: the second waits for the first, says so and finishes')
    ks('doctor')


def limits(web):
    small = SMALL
    # Without migrations /up answers and every page fails.
    env, job = create(web, 'pages.test', 'one', **small, migrate=False)
    assert job['state'] == 'succeeded', job
    assert get('pages.test', '/up')[0] == 200 and get('pages.test', '/')[0] == 500, (get('pages.test', '/up')[0], get('pages.test', '/')[0])
    assert offered(web, env) == 'ready'
    _, job = web.submit('update', env, {'digest': tags['one'], 'backup': True, 'migrate': True}, {}, 0)
    assert job['state'] == 'succeeded', job
    code, body = get('pages.test', '/')
    assert code == 200 and '<title>' in body, (code, body[-400:])
    ok('pages that fail behind a healthy check work after Deploy update with migrations')

    # The largest form, and one step beyond each limit.
    many = [{'name': 'V%03d' % n, 'value': ('%d "$HOME" é ' % n).ljust(300, 'x'), 'secret': bool(n % 2)} for n in range(99)]
    many.append({'name': 'LONGEST', 'value': 'é' * 1024 + 'x' * 14336, 'secret': True})
    env, job = create(web, 'many.test', 'one', **small, variables=many)
    assert job['state'] == 'succeeded', job
    seen = php('many.test', "$v = array_filter(getenv(), fn ($n) => preg_match('/^(V[0-9]{3}|LONGEST)$/', $n), ARRAY_FILTER_USE_KEY); ksort($v); echo 'SUM ', count($v), ' ', hash('sha256', implode(chr(10), $v));")
    want = hashlib.sha256('\n'.join(v['value'] for v in sorted(many, key=lambda v: v['name'])).encode()).hexdigest()
    assert 'SUM 100 ' + want in seen, seen[-600:]
    for change, wanted in [
            ([*many, {'name': 'ONE_MORE', 'value': 'x', 'secret': False}], (400, 'too_many_variables', None)),
            ([{'name': 'TOO_LONG', 'value': 'é' * 1024 + 'x' * 14337, 'secret': True}], (400, 'value_too_large', 'TOO_LONG')),
            ([{'name': 'V%03d' % n, 'value': 'x' * 700, 'secret': True} for n in range(100)], (413, 'setup_too_large', None))]:
        status, reply = web.call('POST', 'environments/setup/preview', {**FORM, **small, 'domain': 'limit.test', 'image': REPOSITORY + ':one', 'digest': tags['one'], 'variables': change})
        assert (status, reply['code'], reply.get('variable')) == wanted, (status, reply)
    assert not query("select 1 from sites where domain='limit.test'")
    ok('100 variables and a value of 16,384 bytes arrive unchanged; one step more is refused by name')
    ks('doctor')


def journey(web):
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    got = works('shop.test', env)
    choice = {'digest': lookup(web, 'two'), 'label': 'Second', 'backup': True, 'migrate': True}
    _, job = web.submit('update', env, choice, {}, 0)
    assert job['state'] == 'succeeded', job
    around(web, env, 'shop.test', lambda n: works('shop.test', env, n, True), ('2', '1'))
    copy = 'copy.test'
    restored(Site('shop.test'), copy, [])
    after = state(copy)
    assert after['key'] == got['key'] and after['user'] != state('shop.test')['user'], after
    works('shop.test', env, '1', True)
    ok('Laravel: form, migration, restart, stop, start, rollback, backup and private restore')

    env, job = create(web, 'bare.test', 'bare-1', preset='generic php', healthPath='/', encryptionKey=None, database=False, migrate=False, workers=0, scheduler=False)
    assert job['state'] == 'succeeded', job
    assert [s['id'] for s in job['stages']] == ['register', 'repository', 'variables', 'check', 'online', 'schedule'], job
    assert web.call('GET', 'environments/%s/databases' % env)[1]['items'] == []
    _, job = web.submit('update', env, {'digest': lookup(web, 'bare-2'), 'label': 'Second', 'backup': True}, {}, 0)
    assert job['state'] == 'succeeded', job

    def page(n):
        expect('bare.test', (200, n + '|/app|public'))
    around(web, env, 'bare.test', page, ('2', '1'))
    restored(Site('bare.test'), 'bare-copy.test', [('/', (200, '1|/app|public'))])
    page('1')
    ok('PHP without a database: the same from the form to the private restore')
    ks('site', 'reconcile')
    ks('doctor')


def databases(web):
    """What v0.4.2 adds to databases, on the real server."""
    from continuity import Crowd
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    first = works('shop.test', env)
    site = Site('shop.test')

    def act(op, choice, wanted='succeeded'):
        _, job = web.submit(op, env, choice, {}, 0)
        assert job['state'] == wanted, (op, job)
        return job

    def login(user, password, database, sql='select 1'):
        if MYSQL:
            got = run('mysql', '--no-defaults', '-BN', '-u', user, '-e', sql, database, ok=False, env={'PATH': '/usr/bin:/bin', 'MYSQL_PWD': password})
            return got.stdout.replace('\t', '|').strip() if got.returncode == 0 else None
        got = run('psql', '-XtAw', '-h', '/var/run/postgresql', '-U', user, '-d', database, '-c', sql, ok=False, env={'PATH': '/usr/bin:/bin', 'PGPASSWORD': password})
        return got.stdout.strip() if got.returncode == 0 else None

    def has(name):
        return php('shop.test', "echo 'HAS ', getenv('%s') === false ? 'no' : 'yes';" % name).count('HAS yes') == 1

    act('database-create', {'name': 'analytics', **({'engine': 'mysql'} if MYSQL else {})})
    act('restart', {})
    assert has('ANALYTICS_DATABASE_URL') and has('DATABASE_URL')
    where = "'mysql:unix_socket='.$v['ANALYTICS_DB_SOCKET']" if MYSQL else "'pgsql:host='.$v['ANALYTICS_DB_HOST'].';port='.$v['ANALYTICS_DB_PORT']"
    used = php('shop.test', "$v = getenv(); $d = new PDO(" + where + ".';dbname='.$v['ANALYTICS_DB_DATABASE'], $v['ANALYTICS_DB_USERNAME'], $v['ANALYTICS_DB_PASSWORD']); echo 'USES ', $d->query('select " + ('database()' if MYSQL else 'current_database()') + "')->fetchColumn();")
    assert 'USES analytics' in used, used[-400:]
    ok('a second database reaches the site with its own variables')

    # A .env file of 120 variables, five of them linked to the database.
    marker = uuid.uuid4().hex
    many = [{'name': 'FEATURE_%03d' % i, 'kind': 'secret', 'mode': 'add', 'value': marker + str(i)} for i in range(114)]
    many += [{'name': 'GREETING', 'kind': 'setting', 'mode': 'add', 'value': 'Hello # there'}]
    many += [{'name': name, 'kind': 'secret', 'mode': 'add', 'link': source} for name, source in LINKS.items()]
    job = imports(web, env, many)
    assert job['state'] == 'succeeded', job
    got, old = running('shop.test'), follow('shop.test')
    assert got['GREETING'] == 'Hello # there' and all(got['FEATURE_%03d' % i] == marker + str(i) for i in range(114))
    status, seen = web.call('GET', 'environments/' + env)
    assert status == 200 and marker not in json.dumps(seen) and old not in json.dumps(seen), 'a secret is readable'
    works('shop.test', env)
    assert not [f for f in ('keelstead.db', 'queue.db') if marker.encode() in (pathlib.Path('/var/lib/keelstead') / f).read_bytes()]
    ok('120 variables are saved in one request; the application gets each of them')

    made = {}
    for name, permission in [('reader', 'read'), ('writer', 'write'), ('mover', 'migration')]:
        out = ks('database', 'user-add', 'shop.test', 'analytics', name, '--permission=' + permission)
        [made[name]] = re.findall(r'^Password: (\S+)$', out, re.M)
    main = first['user']['d']
    assert login('mover', made['mover'], 'analytics', 'create table sales(id int); insert into sales values(1)') is not None
    if not MYSQL:
        assert admin("select tableowner from pg_tables where tablename='sales'", 'analytics') == 'analytics_owner'
    assert login('writer', made['writer'], 'analytics', 'insert into sales values(2)') is not None
    assert login('reader', made['reader'], 'analytics', 'select count(*) from sales') == '2'
    assert login('reader', made['reader'], 'analytics', 'delete from sales') is None
    assert not [n for n in made for d in (main, 'mysql' if MYSQL else 'postgres') if login(n, made[n], d) is not None]
    ok('three users have exactly their permission, and only on their database')

    # The site's own password changes while visitors keep asking.
    before = reloads()
    crowd = Crowd('shop.test', '/ks')
    for database in [main_name(web, env), 'analytics', main_name(web, env)]:
        act('database-app-password', {'database': database})
    ks('database', 'app-password', 'shop.test', 'analytics')
    _, failed = crowd.close()
    assert reloads() == before and not any(failed.values()), (reloads() - before, failed)
    assert works('shop.test', env)['key'] == first['key']
    assert follow('shop.test') != old, 'the linked password is the old one'
    ok('four changes of the application password: no failed request, and linked variables follow')

    ks('database', 'user-remove', 'shop.test', 'analytics', 'mover')
    assert login('mover', made['mover'], 'analytics') is None and login('reader', made['reader'], 'analytics') == '1'
    files = [pathlib.Path('/var/lib/keelstead') / f for f in ('keelstead.db', 'queue.db')]
    log = run('journalctl', '--no-pager', '-o', 'cat').stdout
    assert not [n for n, p in made.items() if p in log or any(p.encode() in f.read_bytes() for f in files)]
    ok('a removed user is out; no added password is kept or logged')

    copy = 'copy.test'
    if not MYSQL:
        limit('analytics', 'analytics_owner', 'analytics_app', 'reader')
        restored(site, None, [], [(copy, 'policy held on public.sales (reader)')])
        assert admin("select count(*) from pg_database where datname like 'ks_%'") == '0'
        admin('drop policy held on sales', 'analytics')
        ok('a rule for a login that a copy does not get refuses the copy, and nothing is made')
    restored(site, copy, [])
    assert state(copy)['user'] != first['user'], state(copy)
    assert follow(copy) != follow('shop.test') and running(copy)['SHOP_DB_NAME'] != running('shop.test')['SHOP_DB_NAME']
    ok('linked variables of a restored copy lead to its own database')
    if not MYSQL:
        see = "$v = getenv(); $d = new PDO(" + where + """.';dbname='.$v['ANALYTICS_DB_DATABASE'], $v['ANALYTICS_DB_USERNAME'], $v['ANALYTICS_DB_PASSWORD']); $rows = $d->query('select id from sales order by id')->fetchAll(PDO::FETCH_COLUMN); try { $d->query('select id from hidden'); $all = true; } catch (PDOException $e) { $all = $e->getCode() !== '42501'; } echo 'SEES ', $rows == [1] ? 'one row' : 'other rows', $all ? ' and the closed table' : ' only';"""
        original, there = ['SEES' + php(name, see).split('SEES')[-1].rstrip() for name in ('shop.test', copy)]
        assert original == there == 'SEES one row only', (original, there)
        ok('the application of the copy sees the same rows and tables as the original, and no more')
    twins = [n for n in admin('show databases' if MYSQL else 'select datname from pg_database').split() if n.startswith('ks_')]
    found = [admin('select count(*) from sales', n) for n in twins if 'sales' in tables(n)]
    assert len(twins) == 2 and found == ['2'], (twins, found)
    ok('a private restore brings both databases under names of their own')

    refused('main database', 'database', 'remove', 'shop.test', main_name(web, env))
    out = confirm('database', 'remove', 'shop.test', 'analytics', question=b'to remove it: ', answer=b'analytics\n')
    names, roles = ('information_schema.schemata where schema_name', 'mysql.user where user') if MYSQL else ('pg_database where datname', 'pg_roles where rolname')
    assert 'Backup: ' in out and admin("select count(*) from %s='analytics'" % names) == '0', out
    assert admin("select count(*) from %s in ('analytics_owner','analytics_app','reader','writer','mover')" % roles) == '0'
    act('restart', {})
    assert not has('ANALYTICS_DATABASE_URL') and has('DATABASE_URL')
    works('shop.test', env)
    ks('site', 'backup', 'shop.test')
    ok('a removed database is gone with its users, and the site and its backups work')
    silent()
    ks('site', 'reconcile')
    ks('doctor')


def limit(database, owner, app, user):
    """Rows and a table that the application must not see, with PostgreSQL's
    own rules: one for everybody that the next ones limit."""
    admin("""set role "%s"; alter table sales enable row level security; create policy few on sales using (true);
create policy never on sales as restrictive to "%s" using (id = 1); create policy held on sales as restrictive to "%s" using (id = 2);
create table hidden(id int); insert into hidden values (7); revoke all on hidden from "%s", "%s" """ % (owner, app, user, app, user), database)


def limits_of(database):
    """The rules and rights as they are, and what each login sees with them."""
    found = [admin("select polname, polpermissive, array(select rolname from pg_roles where oid = any(polroles)), pg_get_expr(polqual, polrelid) from pg_policy order by 1", database),
             admin("select relname, array(select a::text from unnest(relacl) a order by 1) from pg_class where relname in ('sales', 'hidden') order by 1", database)]
    for user in (state('shop.test')['user']['u'], 'reader'):
        found.append(admin('set role "%s"; select id from sales order by id' % user, database))
        found.append(admin("select has_table_privilege('%s', 'hidden', 'select')" % user, database))
    return found


def main_name(web, env):
    status, got = web.call('GET', 'environments/%s/databases' % env)
    assert status == 200 and got['items'][0]['main'], (status, got)
    return got['items'][0]['name']


def around(web, env, domain, check, releases):
    """Restart, stop, start and roll back, as the site page does."""
    now, before = releases
    check(now)
    for op in ['restart', 'stop', 'start', 'rollback']:
        _, job = web.submit(op, env, {}, {}, 0)
        assert job['state'] == 'succeeded', (op, job)
        if op == 'stop':
            code, body = get(domain, '/')
            assert code == 503, (code, body[:300])
        else:
            check(before if op == 'rollback' else now)


class Death:
    """Kill the agent after a number of writes, counted from the submission."""

    def __init__(self, at):
        self.at, self.killer = at, None

    def begin(self):
        self.killer = Killer(self.at)

    def stop(self):
        return self.killer.stop() if self.killer else False


def kills(web, first, hidden=False):
    counts, hits, at = {}, 0, first + 1
    while True:
        domain = reserve(web) if hidden else 'kill%d.test' % at
        death = Death(at)
        env, job = create(web, domain, 'one', death, workers=0, scheduler=False, memoryMiB=256)
        killed = death.stop()
        web.ready()
        found = '%s/%s' % (job['state'], job['resultCode']) if job else 'not accepted'
        if job and job['state'] != 'succeeded':
            assert job['state'] == 'failed', (at, job)
            if not job['siteActive']:
                # Nothing was made, so the same form works again.
                assert not query('select 1 from sites where id=?', env), (at, job)
                job = None
            else:
                assert job['next'] == 'continue', (at, job)
                migrated = {s['id']: s['state'] for s in job['stages']}['migrate'] == 'done'
                assert migrated or not record(Site(domain))[3], (at, 'an unmigrated release still waits')
                before = None if offline(domain) else state(domain)['key']
                _, (_, job) = proceed(web, env, given=False)
                found += ' then ' + job['state']
                assert job['state'] == 'succeeded', (at, found, job)
                assert before in (None, state(domain)['key']), 'the key changed'
        counts[found] = counts.get(found, 0) + 1
        hits += killed
        if not job:
            # A new agent has forgotten the addresses it gave out.
            domain = reserve(web) if hidden else domain
            env, job = create(web, domain, 'one', workers=0, scheduler=False, memoryMiB=256)
            assert job['state'] == 'succeeded', (at, job)
        got = state(domain)
        assert got['migrations'] == 4 and got['mail'] == hashlib.sha256(SECRET.encode()).hexdigest(), (at, got)
        assert not query('select 1 from planned_changes where site_id=? and finished_at is null', env)
        agree(Site(domain), 'php', ('/ks', {'public': get(domain, '/ks')[1]}))
        silent()
        # Free the memory for the next one.
        ks('site', 'stop', domain)
        if not killed:
            break
        at += 4
    ks('site', 'reconcile')
    ks('doctor')
    print('     ' + ', '.join('%s: %d' % i for i in sorted(counts.items())), flush=True)
    assert hits > 2, hits
    ok('agent killed at %d writes from write %d, every setup finished once' % (hits, first + 1))


def gone(name, cookie=''):
    """No route is left at this temporary address, whatever the browser has."""
    try:
        status, headers, _ = visit(name, '/up', cookie)
    except OSError:
        return
    assert status == 421 or status == 401, (name, status, headers.items())
    assert not list(pathlib.Path('/etc/caddy/keelstead').glob(name + '/*.live')), name


def unserved(name):
    """The visitors' listener has no route for this name. Once Caddy holds a
    certificate for it, the answer is an empty page instead of no connection."""
    answer = run('curl', '-s', '--noproxy', '*', '--max-time', '5', '--cacert', CA, '--resolve', name + ':8443:127.0.0.1', '-w', '|%{http_code}|%{size_download}|%header{server}|%header{x-powered-by}', 'https://' + name + ':8443/ks', ok=False)
    print('     %s: curl %d, %r' % (name, answer.returncode, answer.stdout[-200:]), flush=True)
    assert answer.stdout.startswith('|'), (name, answer.returncode, answer.stdout[:600])


def unrouted(domain):
    """Nothing is left of a name that was tried."""
    left = list(pathlib.Path('/etc/caddy/keelstead').glob(domain + '/*.live'))
    assert not left and domain not in pathlib.Path('/etc/caddy/Caddyfile').read_text(), (domain, left)
    unserved(domain)


def publish(web, env, domain, at=0):
    plan = web.call('POST', 'environments/%s/publish/preview' % env, {'domain': domain})[1]
    assert (plan['dns'], plan['newDomain'], plan['requires']) == ('here', domain, []), plan
    return web.submit('publish', env, {'domain': domain}, {}, at)


class Watch:
    """One browser on the temporary address and one visitor on the domain, all
    the time. Between them the site always answers."""
    def __init__(self, name, domain, cookie, port=8443):
        self.name, self.domain, self.cookie, self.port = name, domain, cookie, port
        self.seen, self.log, self.dropped, self.done = [], [], 0, threading.Event()

    def visitor(self):
        with socket.create_connection(('127.0.0.1', self.port), timeout=5) as raw, ssl.create_default_context(cafile=CA).wrap_socket(raw, server_hostname=self.domain) as sock:
            c = http.client.HTTPConnection(self.domain)
            c.sock = sock
            c.request('GET', '/up')
            r = c.getresponse()
            r.read()
            return r.status if r.headers['X-Keelstead-Revision'] or r.status != 200 else 'empty'

    def answers(self, ask):
        # Caddy can drop a request that is under way when it reloads. That is
        # no missing route, so ask once more and count it.
        for _ in range(2):
            start = time.time()
            try:
                got = ask()
            except (OSError, http.client.HTTPException) as e:
                got = repr(e)
            self.log.append('%.3f-%.3f %s' % (start % 1000, time.time() % 1000, got))
            if not re.match('RemoteDisconnected|ConnectionReset|SSLEOF|SSLZeroReturn', str(got)):
                break
            self.dropped += 1
        return got == 200

    def look(self):
        while not self.done.is_set():
            # In this order: the domain works before the address closes.
            self.seen.append((self.answers(lambda: visit(self.name, '/up', self.cookie)[0]), self.answers(self.visitor)))
            time.sleep(.01)

    def __enter__(self):
        self.thread = threading.Thread(target=self.look)
        self.thread.start()
        return self

    def __exit__(self, *_):
        self.done.set()
        self.thread.join()
        self.counts = {x: self.seen.count(x) for x in sorted(set(self.seen), reverse=True)}
        print('     %s, %s (preview, domain): %s, %d dropped' % (self.name, self.domain, self.counts, self.dropped), flush=True)
        if (False, False) in self.counts:
            print('\n'.join(self.log[-60:]), flush=True)
            print(run('journalctl', '--no-pager', '-n', '60', '-o', 'short-precise', '-u', 'caddy', '-u', 'keelstead-agent').stdout, flush=True)


def settled(domain, env):
    """One name, one route, one running release and one APP_URL."""
    assert query('select domain from sites where id=?', env) == [(domain,)]
    assert bool(query('select 1 from private_sites where site_id=?', env)) == private(domain)
    assert get(domain, '/up')[0] == 200, domain
    live = [p.parent.name for p in pathlib.Path('/etc/caddy/keelstead').glob('*/*.live')]
    assert live.count(domain) == 1, (domain, live)
    # Workers and the scheduler carry a role. The release itself has none.
    listed = run('docker', 'ps', '--format', '{{.ID}} {{.Label "dev.keelstead.role"}}', '--filter', 'label=dev.keelstead.site=' + env).stdout.splitlines()
    web = [x.strip() for x in listed if ' ' not in x.strip()]
    assert len(web) == 1, (domain, web)
    values = json.loads(run('docker', 'inspect', web[0]).stdout)[0]['Config']['Env']
    assert 'APP_URL=' + address(domain) in values, [v for v in values if v.startswith('APP_URL')]


def online(name, domain, env, cookie=''):
    """The same site at its own domain, and nothing at the old address."""
    settled(domain, env)
    gone(name, cookie)
    assert not query('select 1 from sites where domain=?', name)


def publishes(web, first):
    """Either still private or fully online, wherever the agent dies."""
    counts, hits, at = {}, 0, first + 1
    while True:
        name, domain = reserve(web), 'online%d.test' % at
        env, job = create(web, name, 'one', database=False, migrate=False, workers=0, scheduler=False, dailyBackup='', memoryMiB=256)
        assert job['state'] == 'succeeded', (at, job)
        cookie = opened(web, name)
        killed, job = publish(web, env, domain, at)
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        hits += killed
        [[now]] = query('select domain from sites where id=?', env)
        assert (job['state'], now) in [('succeeded', domain), ('failed', name)], (at, job, now)
        if now == name:
            # Still private, with no trace of the other name.
            settled(name, env)
            unrouted(domain)
            _, job = publish(web, env, domain)
            assert job['state'] == 'succeeded', (at, found, job)
        online(name, domain, env, cookie)
        silent()
        retire(domain)
        if not killed:
            break
        at += 2
    ks('site', 'reconcile')
    ks('doctor')
    print('     ' + ', '.join('%s: %d' % i for i in sorted(counts.items())), flush=True)
    assert hits > 2 and len(counts) > 1, (hits, counts)
    ok('agent killed at %d writes from write %d, every site private or online' % (hits, first + 1))


def signed_in(web):
    web.cookies = {}
    web.proof = web.call('GET', 'session')[1]['csrfToken']
    status, body = web.call('POST', 'login', {'password': web.password})
    assert status == 200, body
    web.proof = body['csrfToken']


def closed(name, cookie='', want=401):
    status, headers, body = visit(name, '/ks', cookie)
    assert status == want and headers['X-Keelstead-Access'] == 'private' and 'laravel' not in body, (status, headers.items(), body[:300])


def hidden(web):
    name = reserve(web)
    other = 'site-%s.localhost' % secrets.token_hex(4)
    status, body = web.call('POST', 'environments/setup/preview', {**{k: v for k, v in FORM.items() if k != 'domain'}, 'access': 'private', 'address': other, 'image': REPOSITORY + ':one', 'digest': tags['one']})
    assert (status, body['code']) == (409, 'address_expired'), (status, body)
    env, job = create(web, name, 'one')
    assert job['state'] == 'succeeded' and all(s['state'] == 'done' for s in job['stages']), job
    got = works(name, env)
    ok('private site from one form, with database, migrations, worker, scheduler and backup')

    # Only this listener knows it, and only with access.
    assert run('curl', '-s', '--noproxy', '*', '--max-time', '5', '--cacert', CA, '--resolve', name + ':8443:127.0.0.1', 'https://' + name + ':8443/ks', ok=False).returncode
    # The plain listener answers only for its own address.
    plain = run('curl', '-s', '--noproxy', '*', '--max-time', '5', '-H', 'Host: ' + name, 'http://127.0.0.1:8080/ks').stdout
    assert plain == '', plain[:300]
    listeners = [x.split()[3] for x in run('ss', '-Hltn').stdout.splitlines()]
    assert '127.0.0.1:9443' in listeners and not [x for x in listeners if x.endswith(':9443') and x != '127.0.0.1:9443'], listeners
    assert not [x for x in run('ss', '-Hlun').stdout.splitlines() if ':9443 ' in x], 'HTTP/3 is on'
    closed(name)
    closed(name, '__Host-keelstead-preview=' + secrets.token_urlsafe(32))
    closed(name, '; '.join('%s=%s' % i for i in web.cookies.items()))
    dashboard = web.host.split(':')[0]
    for path in ['/check', ENTRY]:
        status, headers, _ = visit(dashboard, path, opened(web, name))
        assert status not in (204, 401) and 'X-Keelstead-Access' not in headers, (path, status)
    status, _, _ = visit(name, sni=dashboard)
    assert status == 421, status
    ok('no other address, port or cookie reaches it, and the dashboard does not answer for it')

    # Only the browser that holds the secret gets in, and only once approved.
    cookie, challenge = entry(name)
    closed(name, cookie)
    approve(web, name, challenge)
    closed(name, '__Host-keelstead-preview=' + challenge)
    closed(name, entry(name, cookie)[0])
    assert visit(name, '/worker.js', cookie, Service_Worker='script')[0] == 403
    assert visit(name, '/up?page=2', cookie)[0] == visit(name, '/up?', cookie)[0] == 200
    status, headers, body = visit(name, '/ks', 'mine=1; ' + cookie)
    assert status == 200 and json.loads(body)['release'] == '1' and headers['X-Robots-Tag'] == 'noindex', (status, body[:300])
    second, job = create(web, reserve(web), 'plain-1', preset='generic php', healthPath='/health', encryptionKey=None, migrate=False, workers=0, scheduler=False)
    assert job['state'] == 'succeeded', job
    [[neighbor]] = query('select domain from sites where id=?', second)
    closed(neighbor, cookie)
    closed(name, opened(web, neighbor))
    ok('only the approved browser gets in, and access to one private site opens no other')

    # Changes keep the open preview. Nothing makes the site public.
    _, job = web.submit('update', env, {'digest': lookup(web, 'two'), 'label': 'Second', 'backup': True, 'migrate': True}, {}, 0)
    assert job['state'] == 'succeeded', job
    assert json.loads(visit(name, '/ks', cookie)[2])['release'] == '2'
    works(name, env, '2', True)
    _, job = web.submit('rollback', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and json.loads(visit(name, '/ks', cookie)[2])['release'] == '1', job
    _, job = web.submit('stop', env, {}, {}, 0)
    assert job['state'] == 'succeeded', job
    closed(name, cookie, 503)
    closed(name)
    status, reply = web.call('POST', 'environments/%s/open' % env, {'challenge': 'x' * 42 + 'A'})
    assert (status, reply['code']) == (409, 'site_stopped'), (status, reply)
    _, job = web.submit('start', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and visit(name, '/up', cookie)[0] == 200, job
    ks('site', 'reconcile')
    ks('doctor')
    assert visit(name, '/up', cookie)[0] == 200
    ok('update, rollback, stop, start and reconcile of a private site')

    # Many requests at once leave the dashboard usable.
    answers, waits, busy = [], [], threading.Event()

    def crowd(value):
        while not busy.is_set():
            try:
                answers.append(visit(name, '/up', value)[0])
            except OSError:
                answers.append(0)
    people = [threading.Thread(target=crowd, args=(c,)) for c in [cookie] * 30 + ['__Host-keelstead-preview=' + 'x' * 43] * 30]
    for t in people:
        t.start()
    for _ in range(20):
        start = time.time()
        status, _ = web.call('GET', 'environments/' + env)
        waits.append(time.time() - start)
        assert status == 200, status
        time.sleep(.2)
    busy.set()
    for t in people:
        t.join()
    counts = {x: answers.count(x) for x in sorted(set(answers))}
    print('     %s, slowest dashboard read %.2f s' % (counts, max(waits)), flush=True)
    assert set(counts) <= {200, 401, 503} and counts[200] > 50 and max(waits) < 3, counts
    ok('60 busy visitors leave the dashboard usable')

    # Every way access ends.
    assert web.call('POST', 'logout')[0] == 204
    closed(name, cookie)
    signed_in(web)
    closed(name, cookie)
    cookie = opened(web, name)
    assert visit(name, '/up', cookie)[0] == 200
    run('systemctl', 'stop', 'keelstead-agent')
    closed(name, cookie, 503)
    run('systemctl', 'start', 'keelstead-agent')
    web.ready()
    closed(name, cookie)
    signed_in(web)
    cookie = opened(web, name)
    ks('api', 'disable')
    try:
        raise SystemExit('FAIL the private listener is still open: %r' % (visit(name, '/up', cookie)[0],))
    except OSError:
        pass
    ks('api', 'enable')
    closed(name, cookie)
    signed_in(web)
    assert visit(name, '/up', opened(web, name))[0] == 200
    ok('sign out, an agent restart and turning the dashboard off each end access')

    # A copy of a private site stays private.
    copy = 'site-%s.localhost' % secrets.token_hex(4)
    restored(Site(name), copy, [], [('copy.test', 'this site is private'), (name, 'restore requires a new hostname')])
    assert state(copy)['key'] == got['key'] and query('select 1 from private_sites p join sites s on s.id=p.site_id where s.domain=?', copy)
    closed(copy)
    ok('a restored copy has its own private address')
    # The address passes to another site. Access to the first one does not.
    here, before = opened(web, name), opened(web, copy)
    assert visit(copy, '/up', before)[0] == 200
    [[first]] = query('select id from sites where domain=?', copy)
    retire(copy)
    restored(Site(name), copy, [])
    [[second]] = query('select id from sites where domain=?', copy)
    assert first != second
    closed(copy, before)
    after = opened(web, copy)
    assert visit(copy, '/up', after)[0] == 200 and visit(name, '/up', here)[0] == 200
    closed(copy, before)
    ok('access ends with its site, also when another one takes over the address')
    retire(neighbor)
    status, headers, _ = visit(name, '/up', opened(web, name))
    assert status == 200
    try:
        assert visit(neighbor)[0] == 421
    except OSError:
        pass
    ok('a retired private site is gone, the other one still opens')

    # Put online: first the restored copy, then the site itself.
    status, body = web.call('POST', 'environments/%s/publish/preview' % env, {'domain': 'shop.example.org'})
    assert (status, body['code']) == (409, 'dns_unavailable'), (status, body)
    status, body = web.call('POST', 'environments/%s/publish/preview' % env, {'domain': other})
    assert (status, body['code']) == (400, 'invalid'), (status, body)
    cookie = opened(web, copy)
    with Watch(copy, 'copy.test', cookie) as watch:
        _, job = publish(web, second, 'copy.test')
    assert job['state'] == 'succeeded' and job['siteActive'], job
    assert (False, False) not in watch.counts and watch.seen[-1] == (False, True), watch.counts
    online(copy, 'copy.test', second, cookie)
    assert state('copy.test')['key'] == got['key'] and state('copy.test')['url'] == address('copy.test')
    assert 'suspended' in ks('site', 'worker', 'copy.test', '--suspended').lower()
    # They can be resumed on a real domain only, never under .test.
    refused = run('keelstead', 'site', 'worker', 'copy.test', '--group=default', '--resume', ok=False)
    assert refused.returncode and 'after public cutover' in refused.stdout, refused
    retire('copy.test')
    ok('a restored private site goes online, with its workers off')

    # No certificate for a public domain: this lab has no network. The preview
    # stays open for the whole wait and after it.
    with open('/etc/hosts', 'a') as f:
        f.write('203.0.113.9 shop.example.org\n')
    # The agent can remember the old file for five seconds.
    for _ in range(12):
        status, plan = web.call('POST', 'environments/%s/publish/preview' % env, {'domain': 'shop.example.org'})
        if status == 200:
            break
        time.sleep(1)
    assert status == 200, (status, plan)
    assert (plan['dns'], plan['newDomain'], plan['visibility']) == ('elsewhere', 'shop.example.org', 'public'), plan
    cookie, start = opened(web, name), time.time()
    with Watch(name, 'shop.example.org', cookie, 443) as watch:
        _, job = web.submit('publish', env, {'domain': 'shop.example.org'}, {}, 0)
    assert (job['state'], job['resultCode']) == ('failed', 'https_failed') and time.time() - start > 85, (job, time.time() - start)
    assert list(watch.counts) == [(True, False)] and len(watch.seen) > 500, watch.counts
    settled(name, env)
    works(name, env, '1', True)
    assert 'shop.example.org' not in pathlib.Path('/etc/caddy/Caddyfile').read_text()
    ok('without a certificate the preview stays open for the whole wait')

    early = field(ks('site', 'backup', name), 'Backup')
    cookie = opened(web, name)
    with Watch(name, 'shop.test', cookie) as watch:
        _, job = publish(web, env, 'shop.test')
    assert job['state'] == 'succeeded' and job['committedRevision'], job
    assert (False, False) not in watch.counts and watch.seen[-1] == (False, True), watch.counts
    online(name, 'shop.test', env, cookie)
    after = works('shop.test', env, '1', True)
    assert after['key'] == got['key'], (got, after)
    status, page = web.call('GET', 'environments/%s/activity' % env)
    done = [j['operation'] for j in page['items']]
    assert done == ['publish', 'publish', 'start', 'stop', 'rollback', 'update', 'setup'][:len(done)] and len(done) > 2 and all(j['siteActive'] for j in page['items']), page
    status, page = web.call('GET', 'environments/%s/releases' % env)
    assert page['items'][0]['action'] == 'publish' and len(page['items']) > 2, page
    status, plan = web.call('GET', 'environments/%s/rollback/preview' % env)
    # The published address stays: a rollback keeps the variables of now.
    assert plan['eligible'] and plan['changedVariables'] == ['APP_URL'], plan
    _, job = web.submit('update', env, {'digest': lookup(web, 'two'), 'label': 'Public', 'backup': True}, {}, 0)
    assert job['state'] == 'succeeded', job
    works('shop.test', env, '2', True)
    _, job = web.submit('rollback', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and state('shop.test')['release'] == '1', job
    status, body = web.call('POST', 'environments/%s/publish/preview' % env, {'domain': 'again.test'})
    assert (status, body['code']) == (400, 'invalid'), (status, body)
    ks('backup', 'verify', field(ks('site', 'backup', 'shop.test'), 'Backup'))
    ks('site', 'reconcile')
    ks('doctor')
    ok('the same site online: its data, key, processes, schedule and history, then an update and a rollback')

    # A backup from before still opens, as a private site.
    copy = 'site-%s.localhost' % secrets.token_hex(4)
    restored(Site('shop.test'), copy, [], [('copy.test', 'this site is private')], early)
    assert state(copy)['key'] == got['key'] and state('shop.test')['url'] == address('shop.test')
    closed(copy)
    retire(copy)
    ok('a backup from before it went online restores as a private site')

    # The whole-server restore below needs a private site as well.
    name = reserve(web)
    env, job = create(web, name, 'one', workers=0, scheduler=False, memoryMiB=256)
    assert job['state'] == 'succeeded', job
    unserved(name)

    silent()
    logs = run('journalctl', '--no-pager', '-o', 'cat').stdout
    audit = ks('audit', 'export')
    assert 'preview.open' in audit
    for value in secrets_seen:
        assert value not in logs and value not in audit
        for f in pathlib.Path('/var/lib/keelstead').glob('*.db*'):
            assert value.encode() not in f.read_bytes(), f
    ok('%d preview secrets are in no log, audit or database' % len(secrets_seen))

    rules = None
    if not MYSQL:
        app, database = [state('shop.test')['user'][k] for k in 'ud']
        owner = admin("select datdba::regrole from pg_database where datname='%s'" % database).strip('"')
        ks('database', 'user-add', 'shop.test', database, 'reader', '--permission=read')
        admin('set role "%s"; create table sales(id int); insert into sales values (1), (2)' % owner, database)
        limit(database, owner, app, 'reader')
        rules = limits_of(database)
        assert [r.splitlines()[-1] for r in rules[2:]] == ['1', 'f', '2', 'f'], rules
    bid = field(ks('backup', 'create'), 'Backup')
    ks('backup', 'verify', bid)
    out = pathlib.Path('/root/out')
    out.mkdir(mode=0o700)
    [sealed] = [p for p in pathlib.Path('/var/lib/keelstead/backups', bid).iterdir() if p.suffix == '.age']
    run('age', '-d', '-i', str(LAB / 'identity'), '-o', str(out / 'host.tar'), str(sealed))
    (out / 'key').write_bytes(pathlib.Path(KEY).read_bytes())
    (out / 'state').write_bytes(pickle.dumps((bid, files, name, state(name)['key'], rules)))


def moved():
    """The whole server on a clean host. A private site keeps its address."""
    out = pathlib.Path('/root/out')
    for f in out.iterdir():
        f.chmod(0o600)
    bid, images, name, key, rules = pickle.loads((out / 'state').read_bytes())
    files.update(images)
    install('overlay2', True)
    listen(5015, Registry)
    cmd = ['backup', 'restore', bid, '--archive=/root/out/host.tar']
    if MYSQL:
        with open(out / 'key', 'rb') as f:
            refused('keelstead database install mysql', *cmd, '--check', stdin=f)
        packages()
        confirm('database', 'install', 'mysql')
    with open(out / 'key', 'rb') as f:
        token = re.search(r'(?:Confirmation:\s+|--confirm=)(\S+)', ks(*cmd, '--check', stdin=f))[1]
    with open(out / 'key', 'rb') as f:
        ks(*cmd, '--confirm=' + token, stdin=f)
    global operator
    operator = Browser()
    assert state(name)['key'] == key
    closed(name)
    # A public site now shares the server with it.
    unserved(name)
    assert state('shop.test')['url'] == address('shop.test')
    if rules:
        found = limits_of(state('shop.test')['user']['d'])
        assert found == rules, (rules, found)
        ok('row rules and rights are as before, also for an added user')
    ks('site', 'reconcile')
    ks('doctor')
    ok('whole server restored: the private site keeps its address and stays private')
    print('SETUP-OK')


def packages():
    """Ubuntu's own MySQL packages, from a folder. There is no network."""
    shutil.copytree(LAB / 'extra/debs', '/opt/debs')
    run('chmod', '-R', 'a+rX', '/opt/debs')
    for f in pathlib.Path('/etc/apt/sources.list.d').iterdir():
        f.unlink()
    pathlib.Path('/etc/apt/sources.list').write_text('deb [trusted=yes] file:/opt/debs ./\n')
    # Containers forbid packages to start their services. A server does not.
    pathlib.Path('/usr/sbin/policy-rc.d').unlink(missing_ok=True)


def main():
    if sys.argv[1] == 'replacement':
        return moved()
    # The whole flow runs on a new installation, the others on an old server.
    new = sys.argv[1] in ('whole', 'private', 'publish', 'moves', 'limits', 'journey', 'databases') or sys.argv[-1] == 'private'
    install('overlay2', new)
    listen(5015, Tagged)
    if not new:
        upgrade()
    if MYSQL:
        packages()
        confirm('database', 'install', 'mysql')
    for tag in {'private': ['one', 'two', 'plain-1'], 'plain': ['one', 'plain-1', 'plain-2'], 'moves': ['one', 'two', 'broken'], 'limits': ['one'], 'journey': ['one', 'two'], 'databases': ['one'], 'whole': ['one', 'two', 'broken', 'cached', 'second', 'owned'],
                'stops': ['one', 'two', 'broken', 'cached', 'nopg', 'elsewhere', 'plain-1']}.get(sys.argv[1], ['one']):
        tags[tag] = load(tag).split('@')[1]
    if sys.argv[1] == 'journey':
        for n in (1, 2):
            tags['bare-%d' % n] = sites.publish('php', n).split('@')[1]
    global operator
    web = operator = Browser()
    if not new and not (LAB / 'schema-29').exists():
        # Schema 28 refuses and says so. Nothing else changes.
        digest = lookup(web, 'one')
        status, body = web.call('POST', 'environments/setup/preview', {**FORM, 'domain': 'early.test', 'image': REPOSITORY + ':one', 'digest': digest})
        assert (status, body['code']) == (409, 'setup_upgrade'), (status, body)
        ks('agent', 'pause')
        saved_data()
        ks('agent', 'resume')
        ok('schema 28 refuses a setup, schema 29 accepts it')
    {'whole': whole, 'plain': plain, 'stops': stops, 'moves': moves, 'limits': limits, 'journey': journey, 'databases': databases, 'private': hidden, 'publish': lambda w: publishes(w, int(sys.argv[2]))}.get(sys.argv[1], lambda w: kills(w, int(sys.argv[2]), sys.argv[-1] == 'private'))(web)
    print('SETUP-OK')


if __name__ == '__main__':
    main()
