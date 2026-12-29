# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. PHP
# projects go online from ZIP files, as the dashboard sends them.
#   files.py whole    a small framework and a Laravel application, unchanged:
#                     setup, updates, another PHP version, staging, promotion
#                     and rollback, beside a site with a finished image
#   files.py composer the real Composer makes vendor, and again for another PHP
#   files.py saved    the backup that an update or a promotion makes first brings
#                     files, database, kept folder and variables back
#   files.py many     twenty deployments with steady disk use, and the clean-up
#                     while a cron job and a container use an old version
#   files.py kill N   kill the agent at every 4th write of an update, from N
#   files.py promote N  kill it at every 4th call to Docker of a promotion with
#                     a migration, from N, while Docker does what it was asked
#   files.py away HOW stop and kill Docker during deployments and before the agent
#                     starts. HOW is live, with live restore as the installer sets
#                     it, or plain, where the containers stop with Docker
#   files.py answers  what the pages of the dashboard read: finished commands,
#                     warnings of backups, a staging copy with a kept folder, and
#                     a promotion that has to wait or needs another check
import pathlib
import struct
import sys
import threading

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent))
import zipfile

import kill
import setup
import sites
from setup import *

STORE = pathlib.Path('/srv/keelstead/files')
MIGRATE, SYNC = 'php glueful migrate:run --force', 'php glueful mail:sync-templates'
CACHE, DISCOVER = 'php glueful extensions:cache', 'php artisan package:discover'
WRITABLE = [{'path': 'storage', 'kind': 'kept'}, {'path': 'bootstrap/cache', 'kind': 'version'}]
# An update without a backup must leave out the migration.
QUICK = {'backup': False, 'omit': [0]}
# This version is ready only where its kept folder has no file with this name.
SICK = "if ($path === '/health' && file_exists(__DIR__ . '/../storage/sick')) {\n    http_response_code(500);\n    exit;\n}\n"
REPORT = 'php glueful report:long %d'


class Large(Tagged):
    """The PHP images stay in their files: together they are 750 MB."""

    def do_GET(self):
        found = sites.files.get(self.path.split('/')[-1])
        if not found or not isinstance(found[1], tuple):
            return super().do_GET()
        media, (path, at, size) = found
        self.send_response(200)
        for name, value in [('Content-Type', media), ('Content-Length', str(size)), ('Docker-Content-Digest', self.path.split('/')[-1])]:
            self.send_header(name, value)
        self.end_headers()
        if self.command != 'HEAD':
            with open(path, 'rb') as f:
                f.seek(at)
                while size:
                    data = f.read(min(size, 1 << 20))
                    self.wfile.write(data)
                    size -= len(data)
    do_HEAD = do_GET


def offer(version):
    path = LAB / 'extra' / ('php-%s.tar' % version)
    with tarfile.open(path) as t:
        blobs = {m.name: m for m in t if m.isfile()}

        def text(name):
            return t.extractfile(blobs[name]).read()

        def add(entry):
            body = text('blobs/' + entry['digest'].replace(':', '/'))
            parsed = json.loads(body)
            for each in parsed.get('manifests', []): # A published image has one for each processor.
                add(each)
            for v in [parsed['config'], *parsed['layers']] if 'config' in parsed else []:
                m = blobs['blobs/' + v['digest'].replace(':', '/')]
                sites.files[v['digest']] = (v['mediaType'], (path, m.offset_data, m.size))
            sites.files[entry['digest']] = (parsed.get('mediaType') or entry['mediaType'], body)
        [entry] = json.loads(text('index.json'))['manifests']
        add(entry)


def published(name):
    """The registry of the published images, under its real name. Caddy has the
    port here, so it is in a network of its own behind a cable."""
    run('ip', 'netns', 'add', 'images')
    run('ip', 'link', 'add', 'images0', 'type', 'veth', 'peer', 'name', 'images1', 'netns', 'images')
    run('ip', 'addr', 'add', '192.0.2.1/30', 'dev', 'images0')
    run('ip', 'link', 'set', 'images0', 'up')
    run('ip', '-n', 'images', 'addr', 'add', '192.0.2.2/30', 'dev', 'images1')
    run('ip', '-n', 'images', 'link', 'set', 'images1', 'up')
    with open('/etc/hosts', 'a') as f:
        f.write('192.0.2.2 %s\n' % name)
    trusted = pathlib.Path('/etc/docker/certs.d', name)
    trusted.mkdir(parents=True)
    run('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=' + name, '-addext', 'subjectAltName=DNS:' + name,
        '-keyout', str(LAB / 'images.key'), '-out', str(trusted / 'ca.crt'))
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(trusted / 'ca.crt', LAB / 'images.key')
    ready = threading.Event()

    def serve():
        with open('/run/netns/images') as f:
            os.setns(f.fileno(), os.CLONE_NEWNET) # Only this thread.
        server = http.server.ThreadingHTTPServer(('192.0.2.2', 443), Large)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        ready.set()
        server.serve_forever()
    threading.Thread(target=serve, daemon=True).start()
    assert ready.wait(10), 'no registry for the published images'


class Console(Browser):
    def piece(self, path, data):
        """One piece of a ZIP."""
        name = self.host.split(':')[0]
        sock = ssl.create_default_context(cafile=CA).wrap_socket(socket.create_connection(('127.0.0.1', 9443), timeout=20), server_hostname=name)
        c = http.client.HTTPConnection(name, 9443)
        c.sock = sock
        c.request('POST', '/api/v1/' + path, data, {'Host': self.host, 'Cookie': '; '.join('%s=%s' % i for i in self.cookies.items()),
                                                  'Origin': 'https://' + self.host, 'X-CSRF-Token': self.proof, 'Content-Type': 'application/octet-stream'})
        r = c.getresponse()
        body = r.read()
        sock.close()
        assert r.status == 200, (path, r.status, body[:300])

    def upload(self, name, data):
        status, up = self.call('POST', 'files/uploads', {'name': name, 'size': len(data)})
        assert status == 200, (status, up)
        size = up['pieceSize']
        for n in range(0, len(data), size):
            self.piece('files/uploads/%s/pieces/%d' % (up['id'], n // size), data[n:n + size])
        status, up = self.call('POST', 'files/uploads/%s/finish' % up['id'], {'size': len(data), 'sha256': hashlib.sha256(data).hexdigest()})
        assert status == 200, (status, up)
        return up['id']

    def check(self, choice, env=None, wanted='ready'):
        path = 'environments/%s/files/check' % env if env else 'files/checks'
        status, got = self.call('POST', path, choice)
        assert status == 200, (status, got)
        for _ in range(1200):
            if got['state'] in ('ready', 'refused', 'failed', 'stopped'):
                break
            time.sleep(.1)
            status, got = self.call('GET', 'files/checks/' + got['id'])
            assert status == 200, (status, got)
        assert got['state'] == wanted, got
        return got

    def zipped(self, name, data=None, env=None, **more):
        """Upload a ZIP and check it."""
        if data is None:
            data = (LAB / 'extra' / name).read_bytes()
        return self.check({'source': 'files', 'uploadId': self.upload(name, data), **more}, env)


def changed(release, more={}):
    """The small project again, with another release and other files."""
    out = io.BytesIO()
    more = {'release.txt': '%s\n' % release, **more}
    with zipfile.ZipFile(LAB / 'extra/glueful.zip') as old, zipfile.ZipFile(out, 'w', zipfile.ZIP_DEFLATED, compresslevel=1) as new:
        for i in old.infolist():
            if i.filename not in more:
                new.writestr(i.filename, old.read(i))
        for path, body in more.items():
            new.writestr(path, body)
    return out.getvalue()


def add(web, domain, check, **change):
    """The form of a new site, sent as the page does."""
    form = {**FORM, 'domain': domain, 'preparedId': check['id'], 'writableFolders': WRITABLE, 'workers': 0, 'scheduler': False, 'dailyBackup': '', 'memoryMiB': 256, **change}
    form = {k: v for k, v in form.items() if v is not None}
    status, plan = web.call('POST', 'environments/setup/preview', form)
    assert status == 200 and plan['project']['id'] == check['id'], (status, plan)
    assert SECRET not in json.dumps(plan)
    return finish(web, 'environments/setup', 'setup', plan)


def finish(web, path, op, plan):
    key = str(uuid.uuid4())
    if 'password' in plan['requires']:
        status, reply = web.call('POST', 'reauth', {'environmentId': plan['environmentId'], 'operation': op, 'planDigest': plan['planDigest'], 'password': web.password}, key)
        assert status == 204, (status, reply)
    return send(web, path, plan, key=key)


def small(web, domain, check, **change):
    commands = {'migration': {'text': MIGRATE, 'limit': 5}, 'commands': [{'text': SYNC, 'limit': 5}], 'fileCommands': [{'text': CACHE, 'limit': 1}]}
    env, job = add(web, domain, check, preset='generic php', healthPath='/health', encryptionKey=None, migrate=False, commandSet=commands, **change)
    assert job['state'] == 'succeeded' and job['committedRevision'] == 1, job
    return env


def act(web, op, env, choice={}, more={}):
    _, job = web.submit(op, env, choice, more, 0)
    assert job['state'] == 'succeeded', (op, job)
    return job


def page(domain, path='/'):
    code, body = get(domain, path)
    assert code == 200, (domain, path, code, body[-1500:])
    got = json.loads(body)
    # The command that creates files ran for exactly this version.
    assert (got['tool'], got['code'], got['cached']) == ('tool', 'closed', got['release']), got
    return got


def shows(domain, **want):
    got = page(domain)
    assert {k: got[k] for k in want} == want, (want, got)
    return got


def trees():
    """The stored versions, without what is being made or on its way out."""
    return sorted(p.name for p in STORE.iterdir() if not p.name.startswith('.'))


def folders(env):
    """What holds the files of a running container."""
    ids = run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()
    return [{m['Destination']: (m['Source'], m['RW']) for m in c['Mounts']} for c in json.loads(run('docker', 'inspect', *ids).stdout)]


def deployment(domain):
    return re.search(r'^Active deployment: (\S+)', ks('site', 'status', domain), re.M)[1]


def steady(what, check, limit=60):
    end = time.time() + limit
    while time.time() < end:
        got = check()
        if got:
            return got
        time.sleep(.5)
    raise SystemExit('FAIL never: %s: %r' % (what, trees()))


def neighbor(web):
    """A site with a finished image, as every release before this one made it."""
    tags['bare'] = sites.publish('php', 1).split('@')[1]
    env, job = create(web, 'image.test', 'bare', preset='generic php', healthPath='/', encryptionKey=None, database=False, migrate=False, workers=0, scheduler=False)
    assert job['state'] == 'succeeded', job
    return env


def untouched(env):
    status = re.sub(r'(?m)^Uptime:.*\n', '', ks('site', 'status', 'image.test'))
    [[places]] = [[sorted(m) for m in folders(env)]]
    return status, get('image.test'), places, run('docker', 'ps', '-q', '--no-trunc', '--filter', 'label=dev.keelstead.site=' + env).stdout


def whole(web):
    image = neighbor(web)
    before = untouched(image)
    first = web.zipped('shop.zip', changed(1), writableFolders=WRITABLE)
    assert first['phpVersion'] == '8.5' and [p.split('/')[-1] for p in first['migrations']] == ['001_create_visits.php'], first
    env = small(web, 'shop.test', first)
    shows('shop.test', release='1', php='8.5', visits=0, templates=['1'])
    assert page('shop.test', '/visit')['logged'] == 1
    for path in ['/composer.json', '/../src/app.php', '/glueful', '/.env.example', '/storage/templates.txt', '/%2e%2e/release.txt']:
        code, body = get('shop.test', path)
        assert 'acme' not in body and 'namespace' not in body and '#!/usr' not in body, (path, code, body[:200])
    [mounts] = folders(env)
    assert not mounts['/app'][1] and mounts['/app/storage'][1] and mounts['/app/bootstrap/cache'][1] and mounts['/app'][0].startswith(str(STORE)), mounts
    ok('a small framework from a ZIP to online, unchanged: migration, command, kept and own folders, closed code')

    more = {'.env.example': 'APP_NAME=\nMAIL_HOST=\nMAIL_PASSWORD=\n', 'database/migrations/002_note.php': "<?php\nreturn 'alter table visits add note text';\n"}
    second = web.zipped('shop.zip', changed(2, more), env)
    status, plan = web.call('POST', 'environments/%s/update/preview' % env, {'preparedId': second['id'], 'backup': True})
    assert status == 200 and [p.split('/')[-1] for p in plan['project']['migrations']] == ['002_note.php'], (status, plan)
    assert [(c['text'], c.get('fileCommand', False)) for c in plan['commands']] == [(CACHE, True), (MIGRATE, False), (SYNC, False)] and plan['set'] == 1, plan['commands']
    said = json.dumps(plan['project']['notices'])
    assert 'MAIL_HOST' in said and 'MAIL_PASSWORD' not in said, said
    job = act(web, 'update', env, {'preparedId': second['id'], 'backup': True})
    assert job['safetyBackup'], job
    shows('shop.test', release='2', visits=1, logged=1, templates=['1', '2'])
    ok('an update shows its new migration and the missing variable, and keeps the data and the kept folder')

    other = web.check({'source': 'online', 'phpVersion': '8.6'}, env)
    act(web, 'update', env, {'preparedId': other['id'], 'backup': True})
    shows('shop.test', release='2', php='8.6', visits=1, logged=1)
    act(web, 'rollback', env)
    shows('shop.test', release='2', php='8.5', visits=1, logged=1)
    # As with images, a second one returns to where the first one came from.
    act(web, 'rollback', env)
    shows('shop.test', release='2', php='8.6', visits=1, logged=1)
    ok('the same files on PHP 8.6, and a rollback of the PHP version alone')

    act(web, 'stage-prepare', env, {'stageDomain': 'stage.test'})
    status, body = web.call('GET', 'environments/%s/staging' % env)
    assert status == 200, body
    act(web, 'stage-create', env, {'stageDomain': 'stage.test', 'baselineId': body['baselineId']})
    stage = Site('stage.test').id()
    third = web.zipped('shop.zip', changed(3, more), env)
    [[digest]] = query("select substr(image,instr(image,'@')+1) from candidates where job_id=?", deployment('shop.test'))
    for choice in [{'digest': digest}, {'preparedId': third['id']}]:
        act(web, 'stage-launch', stage, choice)
        act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    shows('stage.test', release='3', visits=0, logged=0)
    shows('shop.test', release='2', visits=1, logged=1)
    act(web, 'stage-promote', env, {}, {'schemaUnchanged': True})
    shows('shop.test', release='3', visits=1, logged=1)
    act(web, 'rollback', env)
    shows('shop.test', release='2', visits=1, logged=1)
    ok('a staging copy tries other files with its own data, and the promotion brings only the files')

    laravel = web.zipped('laravel-1.zip', writableFolders=WRITABLE, phpVersion='8.4')
    assert laravel['detected']['preset'] == 'laravel', laravel
    commands = {'migration': {'text': 'php artisan migrate --force', 'limit': 15}, 'commands': [], 'fileCommands': [{'text': DISCOVER, 'limit': 2}]}
    env2, job = add(web, 'laravel.test', laravel, workers=1, scheduler=True, dailyBackup='02:00', memoryMiB=512, migrate=False, commandSet=commands)
    assert job['state'] == 'succeeded', job
    got = works('laravel.test', env2)
    assert got['php'].startswith('8.4'), got
    print('     Laravel %(laravel)s on PHP %(php)s' % got, flush=True)
    check = web.zipped('laravel-2.zip', env=env2)
    act(web, 'update', env2, {'preparedId': check['id'], 'label': 'Second', 'backup': True})
    after = works('laravel.test', env2, '2', True)
    assert after['key'] == got['key'] and after['migrations'] == got['migrations'] + 1, (got, after)
    act(web, 'rollback', env2)
    assert works('laravel.test', env2, '1', True)['php'].startswith('8.4')
    act(web, 'rollback', env2)
    check = web.check({'source': 'online', 'phpVersion': '8.5'}, env2)
    act(web, 'update', env2, {'preparedId': check['id'], 'backup': True})
    assert works('laravel.test', env2, '2', True)['php'].startswith('8.5')
    act(web, 'rollback', env2)
    assert works('laravel.test', env2, '2', True)['php'].startswith('8.4')
    ok('a Laravel application from a ZIP to online, unchanged: migrations, worker, scheduler, update, PHP version, rollback')

    status, body = web.call('GET', 'server/services')
    assert status == 200, body
    found = {v['phpVersion']: (v['state'], sorted(s['domain'] for s in v['sites'])) for v in body['phpVersions']}
    assert found == {'8.4': ('installed', ['laravel.test']), '8.5': ('installed', []), '8.6': ('installed', ['shop.test', 'stage.test'])}, found
    assert untouched(image) == before, (before, untouched(image))
    ok('the page of runtimes names each site, and the site with a finished image is exactly as before')
    silent()


def composer(web):
    """A project without packages of others, so nothing needs a network."""
    lock = {'content-hash': '0' * 32, 'packages': [], 'packages-dev': [], 'aliases': [], 'minimum-stability': 'stable', 'stability-flags': {}, 'prefer-stable': False,
            'prefer-lowest': False, 'platform': {'php': '>=8.4'}, 'platform-dev': {}, 'plugin-api-version': '2.6.0'}
    out = io.BytesIO()
    with zipfile.ZipFile(out, 'w') as z:
        for path, body in {
                'composer.json': json.dumps({'name': 'acme/small', 'require': {'php': '>=8.4'}, 'autoload': {'psr-4': {'Acme\\': 'src/'}}, 'scripts': {'post-install-cmd': 'touch /app/ran'}}),
                'composer.lock': json.dumps(lock), 'src/Page.php': "<?php\nnamespace Acme;\nclass Page { static function text() { return 'loaded on ' . PHP_VERSION; } }\n",
                'public/index.php': "<?php\nrequire __DIR__ . '/../vendor/autoload.php';\necho Acme\\Page::text(), file_exists('/app/ran') ? ' ran' : '';\n"}.items():
            z.writestr(path, body)
    check = web.zipped('small.zip', out.getvalue(), writableFolders=[])
    assert check['packages']['state'] == 'installed' and 'plugins_skipped' in json.dumps(check['notices']), check
    env, job = add(web, 'small.test', check, preset='generic php', healthPath='/', encryptionKey=None, database=False, migrate=False, writableFolders=[])
    assert job['state'] == 'succeeded', job
    code, body = get('small.test')
    assert code == 200 and re.fullmatch(r'loaded on 8\.5\.\d+', body), (code, body)
    first = set(trees())
    check = web.check({'source': 'online', 'phpVersion': '8.6'}, env)
    assert check['packages']['state'] == 'installed' and [s['state'] for s in check['steps']][0] == 'skipped', check
    act(web, 'update', env, {'preparedId': check['id']})
    assert get('small.test')[1].startswith('loaded on 8.6.'), get('small.test')
    act(web, 'rollback', env)
    assert get('small.test')[1].startswith('loaded on 8.5.'), get('small.test')
    # The same packages make the same files, so nothing is stored twice.
    print('     versions stored: %d, then %d' % (len(first), len(trees())), flush=True)
    assert not os.path.exists('/srv/keelstead/packages/work.img') and not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.packages').stdout
    ok('Composer makes vendor without scripts, and again for another PHP version, and nothing of it stays behind')
    silent()


def saved(web):
    with zipfile.ZipFile(LAB / 'extra/glueful.zip') as z:
        program = z.read('glueful').decode()
    # Release 2 empties the table, and its command changes the kept folder and fails.
    at = "        echo 'Templates of release '"
    assert program.count(at) == 1
    program = program.replace(at, "        unlink(__DIR__ . '/storage/logs/visits.log');\n        exit(1);\n" + at)
    bad = {'glueful': program, 'database/migrations/002_empty.php': "<?php\nreturn 'delete from visits';\n"}
    note = [{'name': 'NOTE', 'value': 'before', 'secret': False}]
    env = small(web, 'shop.test', web.zipped('shop.zip', changed(1), writableFolders=WRITABLE), variables=note)
    page('shop.test', '/visit')
    want = {'release': '1', 'visits': 1, 'logged': 1, 'templates': ['1'], 'note': 'before'}
    shows('shop.test', **want)
    check = web.zipped('shop.zip', changed(2, bad), env)
    _, job = web.submit('update', env, {'preparedId': check['id'], 'backup': True}, {}, 0)
    assert job['state'] == 'failed' and job['safetyBackup'], job
    # The first version is online, but its data is not what it was.
    shows('shop.test', release='1', visits=0, logged=0, templates=['1', '2'])
    ks('site', 'env', 'set', 'shop.test', 'NOTE=after')
    sites.restored(Site('shop.test'), 'copy.test', [], bid=job['safetyBackup'])
    shows('copy.test', **want)
    page('copy.test', '/visit')
    shows('copy.test', visits=2, logged=2)
    shows('shop.test', release='1', visits=0, logged=0)
    ok('a failed update emptied the table and changed the kept folder, and its own backup brings all of it back')

    act(web, 'update', env, {'preparedId': web.check({'source': 'online'}, env)['id'], **QUICK})
    page('shop.test', '/visit')
    want = {k: v for k, v in page('shop.test').items() if k in want}
    assert want['note'] == 'after' and want['visits'] == 1, want
    act(web, 'stage-prepare', env, {'stageDomain': 'stage.test'})
    status, body = web.call('GET', 'environments/%s/staging' % env)
    assert status == 200, body
    act(web, 'stage-create', env, {'stageDomain': 'stage.test', 'baselineId': body['baselineId']})
    stage = Site('stage.test').id()
    third = web.zipped('shop.zip', changed(3), env)
    act(web, 'stage-launch', stage, {'preparedId': third['id']})
    act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    job = act(web, 'stage-promote', env, {}, {'schemaUnchanged': True})
    page('shop.test', '/visit')
    shows('shop.test', release='3', visits=2)
    sites.restored(Site('shop.test'), 'promoted.test', [], bid=job['safetyBackup'])
    shows('promoted.test', **want)
    ok('the backup of a promotion does the same')
    silent()


def answers(web):
    """The answers that a page shows, each after what really leads to it."""
    def ask(path, choice, env, code=None):
        status, got = web.call('POST', 'environments/%s/%s/preview' % (env, path), choice)
        assert status == (409 if code else 200) and got.get('code') == code, (path, choice, status, got)
        return got

    def read(path):
        status, got = web.call('GET', path)
        assert status == 200, (path, status, got)
        return got
    env = small(web, 'shop.test', web.zipped('shop.zip', changed(1), writableFolders=WRITABLE))
    page('shop.test', '/visit')
    [mounts] = folders(env)
    kept = pathlib.Path(mounts['/app/storage'][0])

    # A link in a kept folder is not in a backup, and stops a copy to staging.
    link = kept / 'current<b>'
    link.symlink_to('/etc/hosts')
    warning = {'folder': 'storage', 'count': 1, 'notSaved': 1, 'changed': 0, 'files': [{'path': link.name, 'reason': 'link', 'text': 'not saved: a link', 'saved': False}]}

    def warned(got):
        [k] = got['kept']
        assert k.pop('site') in ('shop.test', env) and k == warning and not got.get('keptMore'), got
    # The template command fails after the migration ended.
    program = (LAB / 'extra/glueful').read_text()
    at = "        echo 'Templates of release '"
    assert program.count(at) == 1
    more = {'glueful': program.replace(at, '        exit(1);\n' + at), 'database/migrations/002_note.php': "<?php\nreturn 'alter table visits add note text';\n"}
    second = web.zipped('shop.zip', changed(2, more), env)
    choice = {'preparedId': second['id'], 'backup': True}
    assert not [c for c in ask('update', choice, env)['commands'] if c.get('finished')]
    _, job = web.submit('update', env, choice, {}, 0)
    assert job['state'] == 'failed', job
    warned(job)
    warned(read('environments/%s/backups' % env)['items'][0])
    ks('backup', 'create')
    warned(read('server/backups')['items'][0])
    ok('a backup and the update that made it name what is not in them')
    again = ask('update', choice, env)
    assert [(c['text'], c.get('finished')) for c in again['commands']] == [(CACHE, None), (MIGRATE, True), (SYNC, None)], again['commands']
    third = web.zipped('shop.zip', changed(3), env)
    assert not [c for c in ask('update', {'preparedId': third['id'], 'backup': True}, env)['commands'] if c.get('finished')]
    ok('the next review names the command that already finished with these files, and only with these')

    act(web, 'stage-prepare', env, {'stageDomain': 'stage.test'})
    act(web, 'stage-create', env, {'stageDomain': 'stage.test', 'baselineId': read('environments/%s/staging' % env)['baselineId']})
    stage = Site('stage.test').id()
    # Production runs an image of Keelstead's own list, so nobody approves it.
    assert read('environments/%s/sources' % stage)['repository'] == read('environments/%s/sources' % env)['repository'] != '', stage
    assert [f['path'] for f in read('environments/%s/folders' % stage)['folders']] == ['bootstrap/cache', 'storage']
    copy = ask('stage-copy-uploads', {'path': 'storage'}, stage)['copy']
    assert (copy['refusal'], copy['path']) == ('writable_link', link.name), copy
    link.unlink()
    copy = ask('stage-copy-uploads', {'path': 'storage'}, stage)['copy']
    assert copy['refusal'] == 'writable_running' and copy['entries'] > 0 and copy['bytes'] > 0, copy
    act(web, 'stop', env)
    copy = ask('stage-copy-uploads', {'path': 'storage'}, stage)['copy']
    assert not copy.get('refusal') and not copy.get('unfinished') and copy['entries'] > 0, copy
    act(web, 'stage-copy-uploads', stage, {'path': 'storage'}, {'consent': True})
    act(web, 'start', env)
    act(web, 'stage-launch', stage, {'preparedId': third['id']})
    act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    shows('stage.test', release='3', visits=0, logged=1)
    page('stage.test', '/visit')
    shows('stage.test', visits=1, logged=2)
    shows('shop.test', release='1', visits=1, logged=1)
    ok('a staging copy of files takes the data of a kept folder once production is stopped, and no approval')

    # The files of the staging copy are not what was checked any more.
    [there] = folders(stage)
    file = pathlib.Path(there['/app'][0], 'release.txt')
    text, times = file.read_bytes(), file.stat()
    file.write_bytes(b'9\n')
    _, job = web.submit('stage-promote', env, {}, {'schemaUnchanged': True}, 0)
    assert (job['state'], job['resultCode']) == ('failed', 'prepared_changed') and not job.get('safetyBackup') and not job.get('blocksLaterChanges'), job
    file.write_bytes(text)
    os.utime(file, ns=(times.st_atime_ns, times.st_mtime_ns))
    shows('shop.test', release='1', visits=1, logged=1)
    ok('a promotion of files that changed says so and does nothing')

    # Docker goes away while it removes a promoted version that never answered.
    with zipfile.ZipFile(LAB / 'extra/glueful.zip') as z:
        start, rest = z.read('public/index.php').decode().split("if ($path === '/health')", 1)
    sick = changed(4, {'public/index.php': start + SICK + "if ($path === '/health')" + rest})
    act(web, 'stage-launch', stage, {'preparedId': web.zipped('shop.zip', sick, env)['id']})
    act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    (kept / 'sick').touch()
    result = []
    change = threading.Thread(target=lambda: result.append(web.submit('stage-promote', env, {}, {'schemaUnchanged': True}, 0)[1]), daemon=True)
    seen = happens('kill', 'dev.keelstead.site=' + env)
    time.sleep(.5)
    change.start()
    assert seen()[0], result
    docker(False)
    change.join(90)
    [job] = result
    assert job['state'] == 'failed' and not job.get('blocksLaterChanges'), job
    print('     a promotion while Docker is away: ' + job['resultCode'], flush=True)
    ask('stage-promote', {}, env, 'removal_pending')
    docker(True)
    steady('the page after Docker came back', lambda: get('shop.test')[0] == 200)
    shows('shop.test', release='1', visits=1, logged=1)
    (kept / 'sick').unlink()

    def free():
        return web.call('POST', 'environments/%s/stage-promote/preview' % env, {})[0] == 200
    steady('a promotion after Docker came back', free)
    act(web, 'stage-promote', env, {}, {'schemaUnchanged': True})
    shows('shop.test', release='4')
    ok('a promotion waits while a failed version is not removed, and then works')

    for domain in ('stage.test', 'shop.test'):
        sites.retire(domain)
    old = {r['domain']: r for r in read('server/backups')['retired']}
    assert old['shop.test']['kept'] == old['stage.test']['kept'] == ['storage'], old
    ok('a retired site names its folders with data')


def used():
    """Everything that a deployment can leave behind, in bytes."""
    return sum(int(run('du', '-sxB1', str(p)).stdout.split()[0]) for p in [STORE, '/srv/keelstead/sites', '/var/lib/keelstead', '/var/lib/docker'] if os.path.exists(p))


def many(web):
    image = neighbor(web)
    before = untouched(image)

    def version(n):
        # Eight megabytes that no other version has.
        return changed(n, {'public/large.bin': os.urandom(8 << 20)})
    env = small(web, 'shop.test', web.zipped('shop.zip', version(1), writableFolders=WRITABLE))
    page('shop.test', '/visit')
    # The check of the form keeps its files for a day.
    [form_files] = trees()

    def versions():
        return [t for t in trees() if t != form_files]
    sizes = []
    for n in range(2, 22):
        act(web, 'update', env, {'preparedId': web.zipped('shop.zip', version(n), env)['id'], **QUICK})
        shows('shop.test', release=str(n), visits=1, logged=1)
        steady('two versions after update %d' % n, lambda: len(versions()) == min(n - 1, 2))
        sizes.append(used())
    print('     MiB after each: ' + ' '.join(str(s >> 20) for s in sizes), flush=True)
    assert max(sizes[4:]) - min(sizes[4:]) < 24 << 20 and sizes[-1] - sizes[4] < 12 << 20, sizes
    waiting = [p for p in pathlib.Path('/srv/keelstead/sites').glob('*/*/*/*') if p.name.startswith('.')]
    assert not waiting, waiting
    act(web, 'rollback', env)
    shows('shop.test', release='20')
    ok('twenty deployments: two versions stay, and the disk use is steady')

    # Another program still has an old version open, as a cron job or a backup.
    [mounts] = folders(env)
    old = mounts['/app'][0]
    php = json.loads(run('docker', 'inspect', *run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()).stdout)[0]['Config']['Image']
    held = run('docker', 'run', '-d', '--network=none', '-v', old + ':/app:ro', '-w', '/app', php, 'sleep', '3600').stdout.strip()
    # A cron job that is still busy when the next version is deployed.
    form = {'name': 'Report', 'schedule': '* * * * *', 'command': {'text': REPORT % 25, 'limit': 5}, 'on': True}
    status, plan = web.call('POST', 'environments/%s/cron-save/preview' % env, {'cron': form})
    assert status == 200, (status, plan)
    key, body = str(uuid.uuid4()), {'cron': form, 'expectedRevision': plan.get('revision', 0), 'planDigest': plan['planDigest']}
    if 'password' in plan['requires']:
        assert web.call('POST', 'reauth', {'environmentId': env, 'operation': 'cron-save', 'planDigest': plan['planDigest'], 'password': web.password}, key)[0] == 204
    status, reply = web.call('POST', 'environments/%s/cron-save' % env, body, key)
    assert status in (200, 202) and ended(web, reply['jobId'])['state'] == 'succeeded', (status, reply)
    for n in (30, 31, 32):
        check = web.zipped('shop.zip', version(n), env)
        now = page('shop.test')['release']
        steady('a cron job of release ' + now, lambda: page('shop.test')['long'] == now, 130)
        act(web, 'update', env, {'preparedId': check['id'], **QUICK})
        got = shows('shop.test', release=str(n))
        assert got['long'] in ('%s tool done' % now, str(n)), got
        assert run('docker', 'exec', held, 'cat', '/app/release.txt').stdout == '20\n'
    steady('the open version and two others', lambda: len(versions()) == 3)
    assert os.path.exists(old)
    ok('a deployment waits for the cron job of the old version, and the clean-up leaves what a container uses')
    run('docker', 'rm', '-f', held)
    act(web, 'update', env, {'preparedId': web.zipped('shop.zip', version(33), env)['id'], **QUICK})
    steady('two versions', lambda: len(versions()) == 2)
    assert not os.path.exists(old)
    assert untouched(image) == before, (before, untouched(image))
    ok('without the container the old version goes, and the site with a finished image is exactly as before')


def killed(web, first):
    image = neighbor(web)
    before = untouched(image)
    env = small(web, 'kill.test', web.zipped('shop.zip', changed('a'), writableFolders=WRITABLE))
    [form_files] = trees()
    page('kill.test', '/visit')
    now, templates, hits, at, counts = 'a', ['a'], 0, first + 1, {}
    while True:
        new = 'r%d' % at
        check = web.zipped('shop.zip', changed(new), env)
        dead, job = web.submit('update', env, {'preparedId': check['id'], **({'backup': True} if at % 8 < 4 else QUICK)}, {}, at)
        hits += dead
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        for _ in range(300):
            if not query('select 1 from jobs where finished_at is null'):
                break
            time.sleep(.2)
        if job['state'] in ('succeeded', 'switched'):
            now = new
        else:
            assert job['state'] == 'failed', (at, job)
        settle(job, {})
        got = shows('kill.test', release=now, visits=1, logged=1)
        # The command that changes data ran once at most, for this version.
        assert got['templates'][:len(templates)] == templates and got['templates'][len(templates):] in ([], [new]), (at, templates, got)
        assert now != new or got['templates'][-1] == new, (at, got)
        templates = got['templates']
        waiting = record(Site('kill.test'))[3]
        if waiting:
            counts['left private'] = counts.get('left private', 0) + 1
            ks('site', 'discard', 'kill.test', '--candidate=' + waiting[1])
        [mounts] = folders(env)
        assert pathlib.Path(mounts['/app'][0], 'release.txt').read_text().strip() == now, (at, mounts)
        assert not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.command').stdout, at
        if not dead:
            break
        at += 4
    act(web, 'update', env, {'preparedId': web.zipped('shop.zip', changed('last'), env)['id'], **QUICK})
    steady('two versions after all stops', lambda: len([t for t in trees() if t != form_files]) == 2)
    act(web, 'rollback', env)
    shows('kill.test', release=now, visits=1, logged=1)
    assert untouched(image) == before, (before, untouched(image))
    print('     ' + '\n     '.join('%s: %d' % i for i in sorted(counts.items())), flush=True)
    assert hits > 5, hits
    ok('agent killed at %d writes from write %d: one version is online, whole, and its command ran once' % (hits, first + 1))


class Gate:
    """Stands between the agent and Docker, and kills the agent at one call.
    Docker still gets that call, and does it."""
    REAL = '/run/docker-lab.sock'
    CALL = re.compile(rb'(GET|HEAD|POST|PUT|DELETE) (?:/v[0-9.]+)?(/[^ ?]*)')
    agent = left = 0
    last = ''

    @classmethod
    def open(cls):
        os.rename('/run/docker.sock', cls.REAL)
        door = socket.socket(socket.AF_UNIX)
        door.bind('/run/docker.sock')
        os.chmod('/run/docker.sock', 0o600)
        door.listen(64)
        threading.Thread(target=cls.serve, args=(door,), daemon=True).start()

    @classmethod
    def serve(cls, door):
        while True:
            client, _ = door.accept()
            pid = struct.unpack('3i', client.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))[0]
            docker = socket.socket(socket.AF_UNIX)
            docker.connect(cls.REAL)
            answered = threading.Event()
            threading.Thread(target=cls.copy, args=(client, docker, pid, answered), daemon=True).start()
            threading.Thread(target=cls.copy, args=(docker, client, 0, answered), daemon=True).start()

    @classmethod
    def copy(cls, source, target, pid, answered):
        try:
            while data := source.recv(1 << 16):
                call = pid and pid == cls.agent and cls.CALL.match(data)
                if call:
                    cls.left -= 1
                    answered.clear()
                target.sendall(data)
                if call and cls.left == 0:
                    # Some calls wait for the end of a command.
                    answered.wait(.5)
                    os.kill(pid, signal.SIGKILL)
                    cls.last = (call[1] + b' ' + re.sub(rb'[0-9a-f]{64}|keelstead-[-0-9a-z]+', b'*', call[2])).decode()
                if not pid:
                    answered.set()
        except OSError:
            pass
        for s in (source, target):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    def __init__(self, at):
        Gate.last, Gate.left = '', at
        Gate.agent = at and int(run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout)

    def stop(self):
        Gate.agent = 0
        return bool(Gate.last)


class Watch(threading.Thread):
    """Somebody who looks at the page all the time."""

    def __init__(self, domain):
        super().__init__(daemon=True)
        self.domain, self.seen, self.on = domain, [], True
        self.start()

    def run(self):
        while self.on:
            try:
                code, body = get(self.domain)
                self.seen.append(json.loads(body)['release'] if code == 200 else code)
            except (OSError, ValueError) as e:
                self.seen.append(repr(e))
            time.sleep(.05)

    def end(self):
        self.on = False
        self.join()
        return [v for i, v in enumerate(self.seen) if i == 0 or v != self.seen[i - 1]]


def promoted(web, first):
    # The migration writes down each of its runs, where nothing can repeat it.
    tool = (LAB / 'extra/glueful').read_text().replace("        $db = database();\n", """        $db = database();
        $db->exec('create table if not exists runs(release text)');
        $db->prepare('insert into runs values(?)')->execute([release()]);
""", 1)
    assert 'into runs' in tool

    def ran():
        out = run('runuser', '-u', 'postgres', '--', 'psql', '-XAtd', database, '-c', 'select release from runs', ok=False).stdout.split()
        return out.count('new'), page(live)['templates'].count('new')

    def preview():
        # Without the terminal, as somebody on the page.
        status, plan = web.call('POST', 'environments/%s/stage-promote/preview' % env, {})
        return status == 200 and plan
    Gate.open()
    kill.Killer = Gate
    at, hits, counts, where, waits = first + 1, 0, {}, {}, False
    while True:
        if not waits:
            # A staging copy is good for one promotion.
            live, copy = 'live%d.test' % at, 'stage%d.test' % at
            env = small(web, live, web.zipped('shop.zip', changed('old'), writableFolders=WRITABLE))
            page(live, '/visit')
            [[database]] = query('select name from databases where site_id=?', env)
            act(web, 'stage-prepare', env, {'stageDomain': copy})
            status, body = web.call('GET', 'environments/%s/staging' % env)
            assert status == 200, body
            act(web, 'stage-create', env, {'stageDomain': copy, 'baselineId': body['baselineId']})
            stage = Site(copy).id()
            check = web.zipped('shop.zip', changed('new', {'glueful': tool}), env)
            act(web, 'stage-launch', stage, {'preparedId': check['id']})
            act(web, 'stage-activate', stage, {'candidateId': record(Site(copy))[3][1], 'visibility': 'local'})
        before, watch = ran(), Watch(live)
        dead, job = web.submit('stage-promote', env, {}, {'schemaUnchanged': True}, at)
        call = Gate.last
        hits += dead
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        where.setdefault(found, {}).setdefault(call, []).append(at)
        print('     %d %s: %s' % (at, call, found), flush=True)
        waits = job['state'] not in ('succeeded', 'switched')
        now = 'old' if waits else 'new'
        if job.get('blocksLaterChanges') or job['state'] in ('review', 'switched'):
            counts['needs the terminal'] = counts.get('needs the terminal', 0) + 1
            ks('site', 'reconcile')
            ks('job', 'ack', job['id'])
        shows(live, release=now, visits=1, logged=1)
        seen = watch.end()
        # A route that Caddy has and nobody recorded is taken back.
        assert seen in (['old'], ['old', now], ['old', 'new', 'old']), (at, call, job, seen)
        if waits and 'new' in seen:
            counts['switched back'] = counts.get('switched back', 0) + 1
            where.setdefault('switched back', {}).setdefault(call, []).append(at)
        after = ran()
        times = tuple(b - a for a, b in zip(before, after))
        # One request runs a command once at most, and never the later one alone.
        assert times in ((0, 0), (1, 0), (1, 1)) and (waits or times == (1, 1)), (at, call, job, times)
        assert times == (0, 0) or job.get('safetyBackup'), (at, call, job)
        if waits:
            plan = steady('a promotion after a kill at call %d, %s: %r' % (at, call, job), preview)
            named = {c['text'] for c in plan['commands'] if c.get('finished')}
            assert named <= {t for t, n in ((MIGRATE, after[0]), (SYNC, after[1])) if n}, (at, call, after, plan['commands'])
            assert not times[0] or MIGRATE in named or job['resultCode'] == 'command_unknown', (at, call, job, plan['commands'])
        assert not record(Site(live))[3], (at, call, job)
        assert not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.command').stdout, (at, call)
        [mounts] = folders(env)
        assert pathlib.Path(mounts['/app'][0], 'release.txt').read_text().strip() == now, (at, call, mounts)
        if not dead:
            break
        if not waits:
            ks('site', 'stop', live)
            ks('site', 'stop', copy)
        at += 4
    assert job['state'] == 'succeeded', job
    for found in sorted(counts):
        print('     %s: %d  %s' % (found, counts[found], '; '.join('%s %s' % i for i in where.get(found, {}).items())), flush=True)
    assert hits > 5, hits
    ok('agent killed at %d calls to Docker from call %d of a promotion: one version was always online, the migration ran once per request, and the next one works' % (hits, first + 1))


def docker(on, hard=False):
    """Only the Docker of this guest."""
    if on:
        run('systemctl', 'reset-failed', 'docker.socket', 'docker')  # Its limit of starts
        run('systemctl', 'start', 'docker.socket', 'docker')
        return
    if hard:
        run('systemctl', 'kill', '-s', 'KILL', 'docker')
    run('systemctl', 'stop', 'docker.socket', 'docker')
    assert run('docker', 'version', ok=False).returncode


def happens(kind, label):
    """Wait for something that Docker does to a container with this label."""
    p = subprocess.Popen(['timeout', '60', 'docker', 'events', '--filter', 'type=container', '--filter', 'event=' + kind, '--filter', 'label=' + label, '--format', '{{.Actor.ID}}'], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    return lambda: (p.stdout.readline(), p.kill())


def away(web, live):
    if live:
        path = pathlib.Path('/etc/docker/daemon.json')
        path.write_text(json.dumps({**json.loads(path.read_text()), 'live-restore': True}))
        run('systemctl', 'restart', 'docker')
    tool = (LAB / 'extra/glueful').read_text()
    slow, long = [tool.replace("    case '%s':\n" % name, "    case '%s':\n        sleep(12);\n" % name, 1) for name in ('extensions:cache', 'migrate:run')]
    assert tool not in (slow, long)
    broken = "<?php\nif ($_SERVER['REQUEST_URI'] === '/health') {\n    http_response_code(500);\n    exit;\n}\n"
    env = small(web, 'away.test', web.zipped('shop.zip', changed('a'), writableFolders=WRITABLE))
    page('away.test', '/visit')
    ks('site', 'create', 'still.test', '--type=static')
    Site('still.test').deploy('--dir=' + bundle('still', {'index.html': 'still'}))
    now, n = 'a', 0

    def answers():
        try:
            return get('away.test')[0]
        except (SystemExit, OSError):
            return 0

    def outage(what, op, choice, when, stop, wanted, agent=False):
        """Docker goes away at one moment of a change, and comes back later. The
        owner uses the page only."""
        nonlocal now, n
        n += 1
        result = []
        before = page('away.test')
        address = run('docker', 'inspect', '-f', '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}', run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()[0]).stdout.strip()
        change = threading.Thread(target=lambda: result.append(web.submit(op, env, choice, {}, 0)[1]), daemon=True)
        seen = happens(*when)
        time.sleep(.5)
        change.start()
        assert seen()[0], (what, result)
        if agent:
            os.kill(int(run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout), signal.SIGKILL)
        stop()
        if agent == 'together':
            # As after a reboot. systemd starts the agent after Docker.
            run('systemctl', 'stop', 'keelstead-agent')
            run('systemctl', 'reset-failed', 'docker.socket', 'docker')
            run('systemctl', 'start', '--no-block', 'keelstead-agent', 'docker.socket', 'docker')
        else:
            # Docker serves the port of a container on this server itself, so no
            # container site answers now. With live restore the container goes on.
            code = [answers() for _ in range(20) if not time.sleep(.1)]
            alive = run('curl', '-s', '-o', '/dev/null', '-w', '%{http_code}', '--max-time', '2', 'http://' + address + ':8080/health', ok=False).stdout == '200'
            assert code[-5:] == [502] * 5 and get('still.test') == (200, 'still') and (alive or not live), (what, code, alive)
            if agent:
                # It serves the page, and the change keeps its place.
                time.sleep(6)
                web.ready()
                assert change.is_alive(), (what, result)
                job = web.call('GET', 'jobs')[1]['items'][0]
                assert job['state'] in ('running', 'background'), (what, job)
            else:
                change.join(90)
                assert result, what
                status, plan = web.call('POST', 'environments/%s/restart/preview' % env, {})
                assert status == 409 and plan['code'] == 'removal_pending', (what, status, plan)
            docker(True)
        change.join(90)
        [job] = result
        print('     %s: %s/%s' % (what, job['state'], job['resultCode']), flush=True)
        assert job['state'] == 'failed' and not job.get('blocksLaterChanges') and job['resultCode'] == wanted, (what, job)
        steady('the page after: ' + what, lambda: answers() == 200)
        assert page('away.test') == before, (what, before, page('away.test'))

        def free():
            return web.call('POST', 'environments/%s/restart/preview' % env, {})[0] == 200
        steady('a change after: ' + what, free)
        assert not record(Site('away.test'))[3], what
        assert not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.command').stdout, what
        assert len(run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()) == 1, what
        now = 'n%d' % n
        act(web, 'update', env, {'preparedId': web.zipped('shop.zip', changed(now), env)['id'], **QUICK})
        shows('away.test', release=now, visits=1, logged=1)
        ok('Docker away: ' + what)
        return job

    def calm():
        docker(False)

    def crash():
        # Without live restore Docker does not start a container again after this.
        docker(False, live)

    def version(name, more):
        return {'preparedId': web.zipped('shop.zip', changed(name, more), env)['id'], **QUICK}
    command, web_container = ('start', 'dev.keelstead.command'), 'dev.keelstead.site=' + env
    for how, stop in (('stopped', calm), ('killed', crash))[:1 + live]:
        outage('%s during a file command' % how, 'update', version('x', {'glueful': slow}), command, stop, 'file_command_failed')
    outage('gone during the removal of a failed version', 'update', version('x', {'public/index.php': broken}), ('kill', web_container), crash, 'readiness_failed')
    outage('gone with the agent during a file command, and back later', 'update', version('x', {'glueful': slow}), command, crash, 'failed', True)
    job = outage('gone with the agent during a migration, and back later', 'update', {'preparedId': version('x', {'glueful': long})['preparedId'], 'backup': True},
                 ('start', 'dev.keelstead.command=deploy'), crash, 'failed' if live else 'command_unknown', True)
    # Keelstead waits for a data command that went on, and never repeats it.
    states = [c['state'] for c in job['commands'] if not c.get('fileCommand')]
    assert states == (['done', 'skipped'] if live else ['command_unknown', 'skipped']), job
    outage('gone with the agent during a restart, and back later', 'restart', {}, ('create', web_container), crash, 'failed', True)
    outage('gone with the agent, and both start together', 'restart', {}, ('create', web_container), crash, 'failed', 'together')


def started(versions):
    """The server with these PHP images on offer, and its operator."""
    # The other labs stop the first start at every moment.
    sites.interrupted = lambda _: None
    registry = LAB / 'extra/registry.txt'
    if registry.exists(): # Before Docker starts, which keeps /etc/hosts for seconds.
        published(registry.read_text())
    install('overlay2', True)
    listen(5015, Large)
    for version in versions:
        offer(version)
    setup.operator = Console()
    return setup.operator


def main():
    mode = sys.argv[1]
    web = started({'whole': ['8.4', '8.5', '8.6'], 'composer': ['8.5', '8.6']}.get(mode, ['8.5']))
    if mode == 'away':
        away(web, sys.argv[2] == 'live')
    else:
        {'whole': whole, 'composer': composer, 'saved': saved, 'answers': answers, 'many': many}.get(mode, lambda w: (promoted if mode == 'promote' else killed)(w, int(sys.argv[2])))(web)
    ks('site', 'reconcile')
    ks('doctor')
    print('FILES-OK')


if __name__ == '__main__':
    main()
