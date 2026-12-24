# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Send
# what the Add site and Deploy update forms send.
#   setup.py whole      create a site, then update it with migrations
#   setup.py plain      the same for PHP without a framework
#   setup.py stops      setups and updates that fail, and Continue
#   setup.py kill N     kill the agent at every 4th write, starting at N

from kill import *
from laravel import load

REPOSITORY = '127.0.0.1:5015/demo/app'
SECRET = 'keep "this" $private'
FORM = {'type': 'php', 'preset': 'laravel', 'access': 'public', 'port': 8080, 'healthPath': '/up', 'folder': 'public', 'memoryMiB': 512, 'database': True, 'migrate': True,
        'encryptionKey': {'mode': 'generate'}, 'variables': [{'name': 'MAIL_PASSWORD', 'value': SECRET, 'secret': True}, {'name': 'FEATURE_FLAG', 'value': '1', 'secret': True}], 'workers': 1, 'scheduler': True, 'dailyBackup': '02:00'}
# What an older Laravel version needs in the form.
older = LAB / 'extra/form.json'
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
    form = {**FORM, 'domain': domain, 'image': REPOSITORY + ':' + tag, 'digest': lookup(web, tag), **change}
    # The page leaves out what a type does not have.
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


def offline(domain):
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
    want = {'release': release, 'driver': 'pgsql', 'env': 'production', 'url': 'https://' + domain, 'extra': extra, 'mail': hashlib.sha256(SECRET.encode()).hexdigest()}
    assert {k: got[k] for k in want} == want, got
    assert got['key'] != hashlib.sha256(b'').hexdigest(), 'no application key'
    # The application must not own its tables: migrations use another user.
    owner = run('runuser', '-u', 'postgres', '--', 'psql', '-tAc', "select tableowner from pg_tables where tablename='notes'", got['user']['d']).stdout.strip()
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
    hba = pathlib.Path('/etc/postgresql/16/main/pg_hba.conf')
    text, rule = hba.read_text(), re.compile(r'^local\s+all\s+all\s', re.M)
    assert len(rule.findall(text)) == 1, text
    hba.write_text(rule.sub(lambda m: 'local other other scram-sha-256\n' + m.group(0), text))
    admin("create role other login password 'other'")
    admin('create database other owner other')
    admin('select pg_reload_conf()')
    admin('create table kept(id int); insert into kept values(7); alter table kept owner to other', 'other')


def admin(sql, database='postgres'):
    return run('runuser', '-u', 'postgres', '--', 'psql', '-v', 'ON_ERROR_STOP=1', '-tAc', sql, database).stdout.strip()


def untouched():
    tables = admin("select string_agg(tablename, ',') from pg_tables where schemaname='public'", 'other')
    assert tables == 'kept' and admin('select id from kept', 'other') == '7', tables


def whole(web):
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded' and all(s['state'] == 'done' for s in job['stages']) and job['committedRevision'] == 1, job
    assert [s['id'] for s in job['stages']] == ['register', 'repository', 'database', 'variables', 'check', 'migrate', 'online', 'workers', 'schedule'], job
    got = works('shop.test', env)
    print('     Laravel %(laravel)s on PHP %(php)s with PostgreSQL' % got, flush=True)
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
    assert 'migrations' in admin("select string_agg(tablename, ',') from pg_tables where schemaname='public'", 'other')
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
    assert (job['state'], job['resultCode']) == ('failed', 'pdo_pgsql_missing'), job
    ok('an image without the PostgreSQL driver is named')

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


class Death:
    """Kill the agent after a number of writes, counted from the submission."""

    def __init__(self, at):
        self.at, self.killer = at, None

    def begin(self):
        self.killer = Killer(self.at)

    def stop(self):
        return self.killer.stop() if self.killer else False


def kills(web, first):
    counts, hits, at = {}, 0, first + 1
    while True:
        domain = 'kill%d.test' % at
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


def main():
    # The whole flow runs on a new installation, the others on an old server.
    new = sys.argv[1] == 'whole'
    install('overlay2', new)
    listen(5015, Tagged)
    if not new:
        upgrade()
    for tag in {'plain': ['one', 'plain-1', 'plain-2'], 'whole': ['one', 'two', 'broken', 'cached', 'second', 'owned'],
                'stops': ['one', 'two', 'broken', 'cached', 'nopg', 'elsewhere', 'plain-1']}.get(sys.argv[1], ['one']):
        tags[tag] = load(tag).split('@')[1]
    web = Browser()
    if not new:
        # Schema 28 refuses and says so. Nothing else changes.
        digest = lookup(web, 'one')
        status, body = web.call('POST', 'environments/setup/preview', {**FORM, 'domain': 'early.test', 'image': REPOSITORY + ':one', 'digest': digest})
        assert (status, body['code']) == (409, 'setup_upgrade'), (status, body)
        ks('agent', 'pause')
        saved_data()
        ks('agent', 'resume')
        ok('schema 28 refuses a setup, schema 29 accepts it')
    {'whole': whole, 'plain': plain, 'stops': stops}.get(sys.argv[1], lambda w: kills(w, int(sys.argv[2])))(web)
    print('SETUP-OK')


if __name__ == '__main__':
    main()
