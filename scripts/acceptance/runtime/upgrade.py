# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. A server of the released v0.4.2 gets the current programs, stays on
# inventory 30 for a while, and then takes the one-way upgrades to 31 and 32.
from common import *
from return_ import LAYOUT, NEW, OLD, PROGRAMS, UNITS, arrange, enter, files_now, installed


def programs(kept):
    """Install one set of programs with its units. Nothing is started."""
    run('systemctl', 'stop', *UNITS)
    for name in PROGRAMS:
        run('install', '-m', '0755', str(kept / name), '/usr/local/bin/' + name)
    for unit in (kept / 'packaging/systemd').iterdir():
        run('install', '-m', '0644', str(unit), '/etc/systemd/system/' + unit.name)
    run('systemctl', 'daemon-reload')


def schemas():
    """The layout versions of the inventory and the queue."""
    found = []
    for name in LAYOUT:
        with sqlite3.connect('file:/var/lib/keelstead/%s.db?mode=ro' % name, uri=True) as db:
            found.append(db.execute('pragma user_version').fetchone()[0])
    return found


class Writing:
    """Another program writes to the queue again and again, one second each. The
    first write goes on already when the block begins. Every one is taken back."""

    def __enter__(self):
        self.ended, self.writes, self.failed, ready = threading.Event(), 0, [], threading.Event()
        self.thread = threading.Thread(target=self.write, args=(ready,))
        self.begun = time.time()
        self.thread.start()
        assert ready.wait(20) and not self.failed, self.failed
        return self

    def write(self, ready):
        db = sqlite3.connect('/var/lib/keelstead/queue.db', timeout=20, isolation_level=None)
        try:
            while not self.ended.is_set():
                db.execute('begin immediate')
                db.execute('update control set paused=1-paused')
                assert os.path.exists('/var/lib/keelstead/queue.db-journal')
                ready.set()
                time.sleep(1)
                db.execute('rollback')
                self.writes += 1
                time.sleep(.2)
        except Exception as e:
            self.failed.append(repr(e))
            ready.set()
        finally:
            db.close()

    def __exit__(self, failed, *_):
        self.ended.set()
        self.thread.join()
        assert failed or not self.failed and self.writes > 1, (self.failed, self.writes)
        print('the queue was written %d times in %.1f seconds' % (self.writes, time.time() - self.begun))


def main():
    arrange()
    begin(schema=30)
    web = Console()
    installed(OLD)
    for n in (1, 2):
        image(n, 'LAB_PORT=8080,9000', 'LAB_HEALTH=/up')
    env, job = add_site(web, 'shop.test', 'v1', REPO)
    assert job['state'] == 'succeeded', job
    processes('shop.test')
    web.act('update', env, {'digest': tags['v2'], 'backup': True})
    assert port('shop.test') == (8080, 2) and schemas() == [30, 6]
    crowd = [Crowd('shop.test', '/port', KINDS[3:]), Crowd('before.test', '/', KINDS[3:4])]
    ok('a new server of the released v0.4.2 with a site, a worker, a scheduler and two versions')

    ks('agent', 'pause')
    ks('api', 'disable')
    programs(NEW)
    run('systemctl', 'start', *UNITS)
    web.ready()
    installed(NEW)
    ks('network', 'protect', '--apply')
    ks('agent', 'resume')
    enter(web)
    assert schemas() == [30, 6], schemas()
    web.act('restart', env)
    web.act('rollback', env, None)
    assert port('shop.test') == (8080, 1)
    web.act('rollback', env, None)
    web.act('memory', env, {'memoryMiB': 288})
    web.act('update', env, {'digest': tags['v1'], 'backup': True})
    web.act('rollback', env, None)
    assert port('shop.test') == (8080, 2) and {c[1] for c in containers(env)} == {288}, containers(env)
    command = 'keelstead inventory upgrade --to=31'
    for path, body in [('two-factor/enroll', {'password': web.password}),
                       ('environments/%s/runtime/preview' % env, {'port': 9000, 'restart': True}),
                       ('server/credential-add/preview', {'registry': HOME, 'owner': 'team', 'username': 'robot', 'token': account['token']})]:
        status, reply = web.call('POST', path, body)
        assert (status, reply['code']) == (409, 'upgrade_required') and reply['command'].startswith(command), (path, status, reply)
    rows = web.call('GET', 'environments/%s/settings' % env)[1]['runtime']
    assert all(rows[k]['reason'] == 'upgrade_required' and not rows[k]['editable'] for k in ('port', 'healthPath', 'memory', 'grace')), rows
    refused('--to=31', 'site', 'runtime', 'shop.test', '--port=9000', '--restart')
    for part in ('routing', 'commands', 'cron'):
        status, page = web.call('GET', 'environments/%s/%s' % (env, part))
        assert status == 200 and page['upgrade'] == command, (part, status, page)
    refused('run ' + command + ' first', 'site', 'domain', 'shop.test', '--add=www.shop.test', '--serve', '--check')
    assert schemas() == [30, 6], schemas()
    ok('the current programs on inventory 30: restart, rollback, memory and update work, everything new names the upgrade, and the queue stays at 6')

    ks('agent', 'pause')
    bid = field(ks('backup', 'create'), 'Backup')
    refused('keelstead inventory upgrade --to=31', 'inventory', 'upgrade', '--to=32', '--backup=' + bid)
    saved_data(31, Writing())
    ks('agent', 'resume')
    assert schemas()[0] == 31 and port('shop.test') == (8080, 2)
    web.protect()
    assert schemas() == [31, 7], schemas()
    ok('the one-way upgrade to inventory 31 while something writes to the queue, then queue 7 with the first use of two-factor login')

    # A person installs the earlier release again, against the guide.
    ks('agent', 'pause')
    ks('api', 'disable')
    programs(OLD)
    before = files_now()
    r = run('keelstead', 'site', 'list', ok=False)
    assert r.returncode and 'unsupported inventory schema 31' in r.stdout, r.stdout
    run('systemctl', 'start', *UNITS, ok=False)
    time.sleep(3)
    assert run('keelstead', 'agent', 'status', ok=False).returncode
    said = run('journalctl', '-u', 'keelstead-agent', '-n', '20', '--no-pager', '-o', 'cat').stdout
    assert 'unsupported' in said, said
    assert files_now() == before, 'v0.4.2 changed something'
    programs(NEW)
    run('systemctl', 'reset-failed', ok=False)
    run('systemctl', 'start', *UNITS)
    web.ready()
    assert files_now().keys() == before.keys() and schemas() == [31, 7]
    ks('agent', 'resume')
    web.host = re.search(r'https://(ks-[a-z0-9-]+\.localhost):9443', ks('api', 'enable'))[1] + ':9443'
    status, body = web.enter(code=web.code())
    assert status == 200, (status, body)
    assert port('shop.test') == (8080, 2)
    ok('v0.4.2 refuses this inventory and queue and leaves both as they are, while the site stays online')

    # The versions from before know no port of their own.
    was = web.runtime(env)[0]
    assert was == (8080, '/', 288, 15), was
    web.act('runtime', env, {'port': 9000, 'healthPath': '/up', 'graceSeconds': 20, 'restart': True})
    one_story(web, 'shop.test', (9000, '/up', 288, 20))
    web.act('rollback', env, None)
    one_story(web, 'shop.test', (8080, '/', 288, 20))
    web.act('rollback', env, None)
    one_story(web, 'shop.test', (9000, '/up', 288, 20))
    web.act('update', env, {'digest': tags['v1'], 'backup': True})
    one_story(web, 'shop.test', (9000, '/up', 288, 20))
    ok('another port after the upgrade, a rollback to a version from before it with the port of then, and forward again')

    # What v0.4.4 adds waits for the next upgrade, which takes nothing away.
    login = web.share()
    routing = 'environments/%s/routing' % env
    status, page = web.call('GET', routing)
    assert status == 200 and page['refusal'] == 'needs_32' and page['upgrade'].startswith('keelstead inventory upgrade --to=32'), (status, page)
    ks('agent', 'pause')
    saved_data(32, Writing())
    ks('agent', 'resume')
    assert schemas() == [32, 7], schemas()
    one_story(web, 'shop.test', (9000, '/up', 288, 20))
    assert [c['id'] for c in web.credentials()] == [login] and web.call('GET', 'session')[1]['twoFactor']
    ok('the one-way upgrade to inventory 32 while something writes to the queue: the ports, the limits, the login and two-factor login stay')

    # A rule may cover the health path of another version, and then that one waits.
    web.act('runtime', env, {'port': 8080, 'healthPath': '/', 'restart': True})
    status, page = web.call('GET', routing)
    page['document']['rules'] = [{'type': 'Redirect', 'path': '/up', 'dest': '/other', 'code': '302'}]
    status, reply = web.call('POST', routing + '/draft', {'number': (page.get('draft') or {}).get('number', 0), 'document': page['document']})
    assert status == 200, (status, reply)
    web.act('routing-apply', env, {'draft': reply['draft']['number'] if 'draft' in reply else reply['number']})
    status, reply = web.call('POST', 'environments/%s/runtime/preview' % env, {'port': 9000, 'healthPath': '/up', 'restart': True})
    assert (status, reply['code']) == (400, 'rule_health'), (status, reply)
    status, reply = web.call('GET', 'environments/%s/rollback/preview' % env)
    assert status == 200 and not reply['eligible'] and reply['refusal'] == 'rule_health', (status, reply)
    refused('covers its health path /up', 'site', 'rollback', 'shop.test', '--expected-revision=%d' % reply['currentRevision'])
    one_story(web, 'shop.test', (8080, '/', 288, 20))
    ok('a rule that covers the health path of the previous version refuses the rollback and says so')
    for c in crowd:
        _, failed = c.close()
        assert not any(failed.values()), failed
    ks('site', 'reconcile')
    assert 'WARN' not in ks('doctor')
    ok('no visitor noticed the installation, the upgrade or any change')


if __name__ == '__main__':
    main()
    print('UPGRADE-OK')
