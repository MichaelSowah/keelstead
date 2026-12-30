# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only, which
# return.sh starts with older.py. The released v0.4.2 makes a Laravel site with
# its database and backs it up. The current programs must keep the names, the
# password and the data through the one-way upgrade, and restore those backups:
# beside the original, and on a new server.
import sys

sys.path.insert(0, '/root/lab')
from setup import *
import setup
from return_ import *

OUT = pathlib.Path('/root/out')
# v0.4.2 saved APP_URL without the port, and an upgrade keeps saved values.
setup.address = lambda domain: 'https://' + domain
ROW = 'written by v0.4.2'


def digest_of(text):
    return hashlib.sha256(text.encode()).hexdigest()


def seen(domain):
    """The site as its application sees it. Digests without a figure,
    because a line with a secret value is hidden, and one of them is 1."""
    text = php(domain, "echo 'USES ', strtr(json_encode([hash('sha256', getenv('DB_DATABASE')), hash('sha256', getenv('DB_USERNAME')), hash('sha256', getenv('DB_PASSWORD')), hash('sha256', getenv('DATABASE_URL')), DB::table('notes')->where('kind', '" + ROW + "')->count(), hash('sha256', config('app.key'))]), '0123456789', 'ghijklmnop'), PHP_EOL;".replace('DB::', 'Illuminate\\Support\\Facades\\DB::'))
    found = re.search(r'USES (\[.*\])', text)
    assert found, text[-2000:]
    return json.loads(found[1].translate(str.maketrans('ghijklmnop', '0123456789')))


def swap(web):
    """The procedure of an upgrade, without a check of every record."""
    ks('agent', 'pause')
    ks('api', 'disable')
    run('systemctl', 'stop', *UNITS)
    for name in PROGRAMS:
        run('install', '-m', '0755', str(NEW / name), '/usr/local/bin/' + name)
    for unit in (NEW / 'packaging/systemd').iterdir():
        run('install', '-m', '0644', str(unit), '/etc/systemd/system/' + unit.name)
    run('systemctl', 'daemon-reload')
    run('systemctl', 'start', *UNITS)
    web.ready()
    installed(NEW)
    ks('network', 'protect', '--apply')
    ks('agent', 'resume')
    enter(web)


def server():
    names = admin("select string_agg(datname,' ' order by datname) from pg_database where not datistemplate")
    users = admin("select string_agg(rolname,' ' order by rolname) from pg_roles where rolname !~ '^pg_'")
    return names, users


def upgraded():
    arrange()
    install('overlay2')
    listen(5015, Tagged)
    upgrade()
    for tag in ('one', 'two'):
        tags[tag] = load(tag).split('@')[1]
    web = setup.operator = Browser()
    installed(OLD)
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    works('shop.test', env)
    site = Site('shop.test')
    database = state(site.domain)['user']['d']
    assert database == 'shop', database
    admin("insert into notes(kind) values('%s')" % ROW, database)
    was, had = seen(site.domain), server()
    assert was[0] == digest_of(database) and was[4] == 1, was
    alone = field(ks('site', 'backup', site.domain), 'Backup')
    whole = field(ks('backup', 'create'), 'Backup')
    for bid in (alone, whole):
        ks('backup', 'verify', bid)
    ok('the released v0.4.2 made a site with a database, a backup of it and one of the server')

    swap(web)
    assert seen(site.domain) == was and server() == had
    works('shop.test', env)
    restored(site, 'copy30.test', [], bid=alone)
    assert seen('copy30.test')[4:] == was[4:]
    ok('the current programs on inventory 30: the same site, and its old backup opens as a copy')

    had = server()
    ks('agent', 'pause')
    saved_data(31)
    ks('agent', 'resume')
    assert seen(site.domain) == was and server() == had
    works('shop.test', env)
    status, got = web.call('GET', 'environments/%s/databases' % env)
    [main] = got['items']
    assert status == 200 and main['connectionDatabase'] == database and main['main'] and main['status'] == 'ready' and was[1] in [digest_of(u['name']) for u in main['users']], got
    ok('the one-way upgrade: the database keeps its name, user, password and data')
    restored(site, 'copy31.test', [], bid=alone)
    assert seen('copy31.test')[4:] == was[4:]
    ok('its old backup opens as a copy on inventory 31')

    # What v0.4.2 added works the same for the old database, also beside a named one.
    for op, choice in [('update', {'digest': lookup(web, 'two'), 'backup': True, 'migrate': True}), ('database-create', {'name': 'analytics'}), ('restart', {}),
                       ('database-app-password', {'database': main['name']}), ('database-user-add', {'database': main['name'], 'name': 'reader', 'permission': 'read'})]:
        _, job = web.submit(op, env, choice, {}, 0)
        assert job['state'] == 'succeeded', (op, job)
    now = seen(site.domain)
    assert now[:2] == was[:2] and now[2] != was[2] and now[3] != was[3] and now[4:] == was[4:], (was, now)
    works('shop.test', env, '2', True)
    ok('then an update with a migration, a second database, a new password and a user')
    ks('site', 'reconcile')
    ks('doctor')

    OUT.mkdir(mode=0o700)
    [sealed] = [p for p in pathlib.Path('/var/lib/keelstead/backups', whole).iterdir() if p.suffix == '.age']
    run('age', '-d', '-i', str(LAB / 'identity'), '-o', str(OUT / 'host.tar'), str(sealed))
    (OUT / 'key').write_bytes(pathlib.Path(KEY).read_bytes())
    (OUT / 'state').write_bytes(pickle.dumps((whole, files, was, env)))


def replacement():
    for f in OUT.iterdir():
        f.chmod(0o600)
    whole, images, was, env = pickle.loads((OUT / 'state').read_bytes())
    files.update(images)
    install('overlay2', True)
    listen(5015, Registry)
    cmd = ['backup', 'restore', whole, '--archive=/root/out/host.tar']
    with open(OUT / 'key', 'rb') as key:
        token = re.search(r'(?:Confirmation:\s+|--confirm=)(\S+)', ks(*cmd, '--check', stdin=key))[1]
    with open(OUT / 'key', 'rb') as key:
        ks(*cmd, '--confirm=' + token, stdin=key)
    web = setup.operator = Browser()
    assert seen('shop.test') == was, 'the restored site differs'
    assert version()[0] == 30, version()
    # A replacement server sends no real mail before the operator hands over.
    got = state('shop.test')
    assert (got['release'], got['env']) == ('1', 'staging'), got
    ks('agent', 'pause')
    for schema in (31, 32):
        saved_data(schema)
    ks('agent', 'resume')
    assert seen('shop.test') == was, 'the upgrades there changed the site'
    ks('site', 'reconcile')
    ks('doctor')
    ok('the v0.4.2 backup of the whole server opens on a new server, with the old names and password, also after both one-way upgrades there')


if __name__ == '__main__':
    replacement() if sys.argv[1:] == ['replacement'] else upgraded()
    print('OLDER-OK')
