# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. The
# command that installs MySQL, beside sites that must not notice it.
import fcntl
import signal
import sys
import tempfile

sys.path.insert(0, '/root/lab')
import setup
from setup import *
from continuity import Crowd

INSTALL = ['database', 'install', 'mysql']
FILES = ['/etc/tmpfiles.d/keelstead-mysql.conf', '/etc/systemd/system/mysql.service.d/keelstead.conf', '/etc/mysql/mysql.conf.d/keelstead.cnf']
SOCKET = '/var/run/mysqld/mysqld.sock'


def nothing():
    """MySQL left no trace."""
    left = [f for f in [*FILES, '/etc/mysql', '/var/lib/mysql', '/usr/sbin/mysqld'] if os.path.exists(f)]
    assert not left and 'mysql-server' not in run('dpkg', '-l').stdout, left


def running():
    """When everything that serves sites was started."""
    names = run('docker', 'ps', '-q', '--no-trunc').stdout.split()
    containers = run('docker', 'inspect', '-f', '{{.Name}} {{.State.StartedAt}} {{.RestartCount}}', *names).stdout
    units = run('systemctl', 'show', '-p', 'Id,MainPID,ActiveEnterTimestampMonotonic', 'docker', 'caddy', 'postgresql@16-main', 'keelstead-agent').stdout
    return sorted(containers.splitlines()), units


def mounts(site):
    name = run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + site.id()).stdout.split()[0]
    return run('docker', 'inspect', '-f', '{{range .Mounts}}{{.Destination}}:{{.RW}} {{end}}', name).stdout


def engine(web):
    status, got = web.call('GET', 'server/services')
    assert status == 200, (status, got)
    [mysql] = [e for e in got['databaseEngines'] if e['name'] == 'mysql']
    return mysql, [s for s in got['services'] if s['name'] == 'mysql']


def wants(web, **change):
    """What the form answers for a new site with MySQL."""
    form = {**FORM, 'domain': 'wants.test', 'image': REPOSITORY + ':one', 'digest': tags['one'], **change}
    return web.call('POST', 'environments/setup/preview', form)


def pid():
    return run('systemctl', 'show', '-p', 'MainPID', '--value', 'mysql').stdout.strip()


def main():
    install('overlay2', True)
    listen(5015, Tagged)
    for tag in ['one', 'two', 'plain-1']:
        tags[tag] = load(tag).split('@')[1]
    tags['bare-1'] = sites.publish('php', 1).split('@')[1]
    web = setup.operator = Browser()
    env, job = create(web, 'before.test', 'bare-1', preset='generic php', healthPath='/', encryptionKey=None, database=False, databaseEngine=None, migrate=False, workers=0, scheduler=False)
    assert job['state'] == 'succeeded', job
    packages()

    # Before it is there.
    found, listed = engine(web)
    assert (found['available'], found['reason'], found['command'], listed) == (False, 'not_installed', 'keelstead database install mysql', []), (found, listed)
    status, reply = wants(web)
    assert (status, reply['code']) == (409, 'engine_missing'), (status, reply)
    refused('keelstead database install mysql', 'database', 'create', 'before.test', 'early', '--engine=mysql')
    nothing()
    ok('without MySQL, every way to a MySQL database names the command')

    out = ks(*INSTALL, '--dry-run')
    assert all(f in out for f in FILES) and 'No' not in out.split('Network:')[0], out
    nothing()
    assert run('keelstead', *INSTALL, ok=False, stdin=subprocess.DEVNULL).returncode != 0
    nothing()
    ok('a dry run and an unanswered question change nothing')

    for path in ['/var/lib/mysql/ibdata1', '/etc/mysql/mysql.conf.d/mysqld.cnf']:
        os.makedirs(os.path.dirname(path))
        pathlib.Path(path).write_text('mine')
        refused('does not take it over', *INSTALL)
        assert pathlib.Path(path).read_text() == 'mine' and not os.path.exists(FILES[0])
        shutil.rmtree('/etc/mysql' if path.startswith('/etc') else '/var/lib/mysql')
    nothing()
    ok('the data or the settings of another MySQL stop it')

    # A first run that never got to the packages owns nothing yet.
    sources = pathlib.Path('/etc/apt/sources.list')
    good = sources.read_text()
    sources.write_text('deb [trusted=yes] file:/nowhere ./\n')
    child, fd = pty.fork()
    if child == 0:
        os.execvp('keelstead', ['keelstead', *INSTALL])
    out, end = b'', time.time() + 60
    while time.time() < end:
        try:
            data = os.read(fd, 4096)
        except OSError:
            break
        out += data
        if b'[y/N]' in data:
            os.write(fd, b'yes\n')
    assert os.waitpid(child, 0)[1] and b'apt-get failed' in out, out[-2000:]
    os.close(fd)
    assert [os.path.exists(f) for f in FILES] == [True, True, False]
    mine = pathlib.Path('/var/lib/mysql/ibdata1')
    mine.parent.mkdir()
    mine.write_text('mine')
    refused('does not take it over', *INSTALL)
    assert mine.read_text() == 'mine' and not os.path.exists(FILES[2])
    shutil.rmtree('/var/lib/mysql')
    sources.write_text(good)
    ok('after a run that stopped before the packages, the MySQL of somebody else still stops it')

    # Close the terminal at several moments, then finish.
    before, crowd = running(), Crowd('before.test', '/')
    seen = []
    for wait in [.3, 1, 2, 3, 4, 5, 6, 8]:
        child, fd = pty.fork()
        if child == 0:
            os.execvp('keelstead', ['keelstead', *INSTALL])
        end, out = time.time() + 20, b''
        while b'[y/N]' not in out and b'Nothing to do' not in out and time.time() < end:
            if select.select([fd], [], [], .2)[0]:
                try:
                    out += os.read(fd, 4096)
                except OSError:
                    break
        if b'[y/N]' in out:
            os.write(fd, b'y\n')
            time.sleep(wait)
        os.killpg(child, signal.SIGKILL)
        os.close(fd)
        os.waitpid(child, 0)
        seen.append(run('dpkg-query', '-W', '-f=${db:Status-Status}', 'mysql-server-8.0', ok=False).stdout.split()[-1:])
    print('     package after each stop:', seen, flush=True)
    confirm(*INSTALL, times=0 if engine(web)[0]['available'] else 1)
    _, failed = crowd.close()
    assert running() == before and not any(failed.values()), (before, running(), failed)
    ok('killed at 8 moments and finished; no container, Docker, Caddy or PostgreSQL restarted and no request failed')

    ports = run('ss', '-lntup').stdout
    assert 'mysqld' not in ports and ':3306' not in ports, ports
    assert admin("select concat(@@skip_networking, @@log_bin, @@performance_schema)") == '100'
    first = pid()
    assert 'Nothing to do' in ks(*INSTALL) and pid() == first
    found, [listed] = engine(web)
    assert found['available'] and 'reason' not in found and listed['state'] == 'running', (found, listed)
    ok('no network port; a repeated command does nothing')

    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    works('shop.test', env)
    before, shop = Site('before.test'), Site('shop.test')
    assert '/var/run/mysqld' in mounts(shop) and 'true' not in [m.split(':')[1] for m in mounts(shop).split() if 'mysqld' in m], mounts(shop)
    assert 'mysqld' not in mounts(before) and 'postgresql' not in mounts(shop), (mounts(before), mounts(shop))
    ok('only the site with a MySQL database has the socket, read-only')

    # A refused database must leave nothing behind.
    refused('pdo_mysql', 'database', 'create', 'before.test', 'nodriver', '--engine=mysql')
    refused('pdo_pgsql', 'database', 'create', 'shop.test', 'nodriver', '--engine=postgresql')
    assert 'nodriver' not in admin('show databases') and 'nodriver' not in setup_postgres()
    ok('an image without the driver is refused before a database exists')

    status, got = web.call('GET', 'server/storage')
    assert status == 200 and 'mysql' in json.dumps(got), got
    # A worker of Laravel ends when it loses its database, and starts again.
    def web_only():
        return [c for c in running()[0] if re.match(r'/keelstead-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12} ', c)]
    started = web_only()
    assert len(started) == 2, running()
    run('systemctl', 'restart', 'mysql')
    assert state('shop.test')['driver'] == 'mysql' and web_only() == started, (started, running())
    works('shop.test', env)
    ok('after a restart of MySQL the site finds the new socket without a restart')

    run('systemctl', 'stop', 'mysql')
    found, [listed] = engine(web)
    assert (found['available'], found['reason']) == (False, 'stopped') and listed['state'] != 'running', (found, listed)
    r = run('keelstead', 'doctor', ok=False)
    assert r.returncode and 'MySQL' in r.stdout, r.stdout
    waiting, job = create(web, 'wants.test', 'one')
    print('     a setup meanwhile:', job['resultCode'], [s['id'] for s in job['stages'] if s['state'] == 'failed'], flush=True)
    assert (job['state'], job['next']) == ('failed', 'continue') and offline('wants.test'), job
    assert run('keelstead', 'site', 'backup', 'shop.test', ok=False).returncode and web.call('GET', 'environments/%s/databases' % env)[0] == 200
    expect('before.test', (200, '1|/app|public'))
    run('systemctl', 'start', 'mysql')
    ks('site', 'backup', 'shop.test')
    _, (_, job) = proceed(web, waiting)
    assert job['state'] == 'succeeded', job
    works('wants.test', waiting)
    ok('a stopped MySQL is reported, only its own sites notice, and a setup continues afterwards')

    # As at boot: Docker may start the sites before MySQL has a socket.
    run('systemctl', 'stop', 'docker', 'docker.socket', 'mysql')
    shutil.rmtree('/run/mysqld')
    run('systemd-tmpfiles', '--create')
    run('systemctl', 'start', 'docker')
    time.sleep(3)
    run('systemctl', 'start', 'mysql')
    for _ in range(60):
        if get('shop.test', '/ks')[0] == 200:
            break
        time.sleep(1)
    works('shop.test', env)
    # Docker waits longer before each new start of a worker, up to a minute.
    for _ in range(24):
        if run('keelstead', 'site', 'reconcile', ok=False).returncode == 0 and run('keelstead', 'doctor', ok=False).returncode == 0:
            break
        time.sleep(5)
    ks('doctor')
    ok('sites that start before MySQL find it later')
    print('SETUP-OK')


def mysqlds(word):
    """MySQL's processes that were started with this word, and their parents."""
    found = []
    for p in filter(str.isdigit, os.listdir('/proc')):
        try:
            args = pathlib.Path('/proc', p, 'cmdline').read_text().split('\0')
            parent = int(pathlib.Path('/proc', p, 'stat').read_text().rsplit(')', 1)[1].split()[1])
        except OSError:
            continue
        if args[0].endswith('mysqld') and word in args:
            found.append((int(p), parent))
    return found


def cut(word, wait=0):
    """Install, and end every process of it at once, as a dying server does."""
    child, fd = pty.fork()
    if child == 0:
        os.execvp('keelstead', ['keelstead', *INSTALL])
    out, end, found = b'', time.time() + 60, []
    while not found:
        assert time.time() < end, out[-3000:].decode()
        if select.select([fd], [], [], .005)[0]:
            try:
                out += os.read(fd, 65536)
            except OSError:
                raise SystemExit('FAIL ended before %s\n%s' % (word, out[-3000:].decode()))
            if out.count(b'[y/N]') == 1:
                os.write(fd, b'y\n')
                out = out.replace(b'[y/N]', b'')
        found = os.path.exists('/var/lib/mysql/ibdata1') and mysqlds(word)
    time.sleep(wait)
    for _ in range(3):
        for p in filter(str.isdigit, os.listdir('/proc')):
            try:
                args = pathlib.Path('/proc', p, 'cmdline').read_text().split('\0')
                if any(w in ' '.join(args[:3]) for w in ('apt-get', 'dpkg', 'postinst', 'debconf')) or args[:2] == ['keelstead', 'database'] or args[0].endswith('mysqld'):
                    os.kill(int(p), signal.SIGKILL)
            except OSError:
                continue
    os.close(fd)
    os.waitpid(child, 0)
    # A killed server stays in the list for a few milliseconds.
    end = time.time() + 10
    while mysqlds(word):
        assert time.time() < end, mysqlds(word)
        time.sleep(.01)


def stopped(text):
    """The confirmed command refuses with this text."""
    try:
        out = confirm(*INSTALL)
    except SystemExit as e:
        assert text in str(e), str(e)[-3000:]
        return str(e)
    raise SystemExit('FAIL expected %r\n%s' % (text, out[-3000:]))


def cuts():
    """Installations that end while Ubuntu's setup works."""
    install('overlay2', True)
    packages()
    data = pathlib.Path('/var/lib/mysql')

    def kept():
        return sorted(data.parent.glob('mysql-*Z'))

    # Ubuntu creates the files only in an empty folder. So each further round
    # also proves that the repeated command moved away what the last one left.
    for n, wait in enumerate([0, .4, .8]):
        time.sleep(1)  # A folder is named after the second in which it is moved.
        cut('--initialize-insecure', wait)
        assert len(kept()) == n, kept()
        assert (data / 'ibdata1').exists() and not (data / 'ib_buffer_pool').exists(), os.listdir(data)
    ok('cut off three times while MySQL creates its files, and each time it starts again')

    # What could be a database stays in its place.
    (data / 'shop').mkdir()
    stopped('dpkg failed')
    assert (data / 'shop').is_dir() and (data / 'ibdata1').exists(), os.listdir(data)
    (data / 'shop').rmdir()
    # Another file is moved with the rest, never deleted.
    (data / 'shop.sql').write_text('orders')
    ok('files beside another database stay')

    # Ubuntu's setup can go on after the terminal is closed.
    with open('/var/lib/dpkg/lock-frontend', 'w') as busy:
        fcntl.lockf(busy, fcntl.LOCK_EX)
        before = sorted(os.listdir(data))
        stopped('Ubuntu is still installing packages')
        assert sorted(os.listdir(data)) == before
    ok('while Ubuntu installs packages nothing is touched')

    # The setup starts a server for itself. Here it is what outlives it.
    cut('--daemonize')
    own = run('mktemp', '-d').stdout.strip()
    shutil.chown(own, 'mysql', 'mysql')
    run('mysqld', '--user=mysql', '--daemonize', '--socket=%s/mysqld.sock' % own, '--pid-file=%s/mysqld.pid' % own, '--skip-networking')
    [(left, _)] = mysqlds('--daemonize')
    # Another MySQL, with files of its own, must not be mistaken for it.
    other = tempfile.mkdtemp()
    shutil.chown(other, 'mysql', 'mysql')
    run('mysqld', '--no-defaults', '--initialize-insecure', '--user=mysql', '--datadir=%s/data' % other)
    run('mysqld', '--no-defaults', '--user=mysql', '--daemonize', '--datadir=%s/data' % other, '--socket=%s/sock' % other, '--pid-file=%s/pid' % other, '--log-error=%s/log' % other, '--skip-networking', '--mysqlx=OFF')
    [independent] = [p for p, _ in mysqlds('--daemonize') if p != left]
    said = stopped('kill %d.' % left)
    assert str(independent) not in said.strip().splitlines()[-1] and sorted(p for p, _ in mysqlds('--daemonize')) == sorted([left, independent]), (left, independent, said)
    print('     ' + said.strip().splitlines()[-1], flush=True)

    def end(process):
        os.kill(process, signal.SIGTERM)
        while process in [p for p, _ in mysqlds('--daemonize')]:
            time.sleep(.2)
    end(left)
    # The same files, but somebody started it and has a database there.
    run('mysqld', '--user=mysql', '--daemonize', '--socket=%s/sock' % own, '--pid-file=%s/pid' % own, '--log-error=%s/log' % own)
    [theirs] = [p for p, _ in mysqlds('--daemonize') if p != independent]
    run('mysql', '--no-defaults', '-uroot', '--socket=%s/sock' % own, '-e', 'create database shop')
    said = stopped('process %d uses /var/lib/mysql.' % theirs).strip().splitlines()[-1]
    assert 'kill' not in said and (data / 'shop').is_dir() and len(kept()) == 3, said
    print('     ' + said, flush=True)
    run('mysql', '--no-defaults', '-uroot', '--socket=%s/sock' % own, '-e', 'drop database shop')
    end(theirs)
    ok("a leftover server of the setup is named with the way to end it, and any other only to look at")

    said = confirm(*INSTALL)
    assert 'MySQL 8.0 is ready.' in said, said
    assert [p for p, _ in mysqlds('--daemonize')] == [independent]
    os.kill(independent, signal.SIGTERM)
    print('     moved away:', [p.name for p in kept()], flush=True)
    assert len(kept()) == 3 and all((p / 'ibdata1').exists() and p.stat().st_mode & 0o777 == 0o700 for p in kept()), kept()
    assert [(p / 'shop.sql').read_text() for p in kept() if (p / 'shop.sql').exists()] == ['orders']
    first = pid()
    assert 'Nothing to do' in ks(*INSTALL) and pid() == first and admin('select 1') == '1'
    assert run('dpkg-query', '-W', '-f=${db:Status-Status}', 'mysql-server-8.0').stdout == 'installed'
    assert run('dpkg', '--audit').stdout == ''
    run('systemctl', 'restart', 'mysql')
    assert admin('select 1') == '1'
    ok('then it finishes')
    print('SETUP-OK')


def setup_postgres():
    return run('runuser', '-u', 'postgres', '--', 'psql', '-tAc', 'select datname from pg_database').stdout


if __name__ == '__main__':
    cuts() if sys.argv[1:] == ['cut'] else main()
