# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Change
# databases and users as the dashboard does, and stop in the middle, on a real
# PostgreSQL or MySQL server.
#   changes.py kill N    kill the agent at every 4th write of each change, from
#                        write N on. For a removal, kill the command.
#   changes.py stop N    the same for the whole server. sites.sh runs it as
#                        first N, then turn after every start.
#   changes.py connect   open both ends of Connect through a real SSH server.
#                        Needs ssh.tar: Ubuntu's ssh, sshd and ssh-keygen with
#                        the libraries and helpers they need, below usr/.
import pickle

import reboot
from setup import *
import setup

SHOP = 'shop.test'
STEP = 4
# In this order each change finds what it needs.
CHANGES = ['create', 'add', 'password', 'owner', 'application', 'remove user', 'remove database']


class Works:
    """Any answer that the application made with its database."""

    def __contains__(self, body):
        return '"driver"' in body and SECRET not in body


def login(user, password, sql='select 1', database='lab'):
    if MYSQL:
        got = run('mysql', '--no-defaults', '-BN', '-u', user, '-e', sql, database, ok=False, env={'PATH': '/usr/bin:/bin', 'MYSQL_PWD': password})
    else:
        got = run('psql', '-XtAw', '-h', '/var/run/postgresql', '-U', user, '-d', database, '-c', sql, ok=False, env={'PATH': '/usr/bin:/bin', 'PGPASSWORD': password})
    return got.returncode == 0


def on_server():
    """The databases and logins that the database server really has."""
    if MYSQL:
        names = set(admin('show databases').split()) - {'information_schema', 'mysql', 'performance_schema', 'sys'}
        users = set(admin('select user from mysql.user').split()) - {'root', 'debian-sys-maint', 'mysql.infoschema', 'mysql.session', 'mysql.sys'}
    else:
        names = set(admin('select datname from pg_database where not datistemplate').split()) - {'postgres'}
        users = set(admin("select rolname from pg_roles where rolname !~ '^pg_'").split()) - {'postgres'}
    return names, users


class Shop:
    """One site, the change that is next and what must be true after it."""

    def __init__(self, web, at):
        self.web, self.at, self.next = web, at, 0
        self.over, self.counts, self.main = set(), {}, None
        self.passwords, self.shown, self.slowest = {}, None, 0

    def begin(self):
        env, job = create(self.web, SHOP, 'one', workers=1, scheduler=False, dailyBackup='')
        assert job['state'] == 'succeeded', job
        self.env, self.main = env, main_name(self.web, env)

    def listen(self):
        """Keep the password that an answer shows once."""
        plain = self.web.call

        def call(*args):
            status, reply = plain(*args)
            if isinstance(reply, dict) and reply.get('password'):
                self.shown = reply['password']
                self.keep()
            return status, reply
        self.web.call = call

    def keep(self):
        pass

    def what(self):
        return CHANGES[self.next]

    def request(self):
        lab = {'database': 'lab'}
        return {'create': ('database-create', {'name': 'lab', **({'engine': 'mysql'} if MYSQL else {})}),
                # This one can act as the owner, so its removal does the most.
                'add': ('database-user-add', {**lab, 'name': 'anna', 'permission': 'migration'}),
                'password': ('database-user-password', {**lab, 'name': 'anna'}),
                'owner': ('database-user-password', {**lab, 'name': 'lab_owner'}),
                'application': ('database-app-password', {'database': self.main}),
                'remove user': ('database-user-remove', {**lab, 'name': 'anna'})}[self.what()]

    def listed(self):
        status, got = self.web.call('GET', 'environments/%s/databases' % self.env)
        assert status == 200, (status, got)
        return got['items']

    def count(self, found):
        key = '%s: %s' % (self.what(), found)
        self.counts[key] = self.counts.get(key, 0) + 1

    def repeat(self):
        """What the page offers after a change that stopped half way."""
        self.shown = None
        op, choice = self.request()
        _, job = self.web.submit(op, self.env, choice, {}, 0)
        assert job['state'] == 'succeeded', (self.at, self.what(), 'repeated', job)

    def settle(self, job):
        """Finish what the stop left, then compare every record."""
        if job is None or job['state'] != 'succeeded':
            assert job is None or job['state'] == 'failed' and not job.get('blocksLaterChanges'), (self.at, self.what(), job)
            self.repeat()
        self.judge()

    def judge(self):
        what, where = self.what(), (self.what(), 'write %d' % self.at)
        items = self.listed()
        lost = [(d['name'], d['status']) for d in items if d['status'] != 'ready'] + [u for d in items for u in d['users'] if u['status'] != 'ready']
        assert not lost, (where, lost)
        want = {d['connectionDatabase'] for d in items}, {u['name'] for d in items for u in d['users']}
        assert on_server() == want, (where, on_server(), want)
        assert ('lab' in want[0]) == (what != 'remove database') and ('anna' in want[1]) == (what in CHANGES[1:5]), (where, want)
        name = {'add': 'anna', 'password': 'anna', 'owner': 'lab_owner'}.get(what)
        if name:
            old = self.passwords.get(name)
            if not self.shown:
                # The answer that showed it was lost, so nobody has it.
                _, job = self.web.submit('database-user-password', self.env, {'database': 'lab', 'name': name}, {}, 0)
                assert job['state'] == 'succeeded' and self.shown, (where, job)
            assert login(name, self.shown), (where, 'the password that was shown does not work')
            assert not old or old == self.shown or not login(name, old), (where, 'the old password still works')
            self.passwords[name] = self.shown
        for user in {'remove user': ['anna'], 'remove database': ['lab_owner']}.get(what, []):
            assert not login(user, self.passwords.pop(user), database=self.main) and user not in want[1], where
        got = state(SHOP)
        assert got['user']['d'] == self.main and got['mail'] == hashlib.sha256(SECRET.encode()).hexdigest(), (where, got)
        if what == 'application':
            # The process that works in the background uses the new one too.
            jobs = got['notes'].count('job')
            assert get(SHOP, '/ks/queue') == (202, 'queued')
            for _ in range(60):
                if state(SHOP)['notes'].count('job') > jobs:
                    break
                time.sleep(.5)
            else:
                raise SystemExit('FAIL %s: the worker does not work' % (where,))

    def advance(self, stopped):
        """On to the next change. After the last one, stop four writes later."""
        if not stopped:
            self.over.add(self.what())
        self.next += 1
        if self.next == len(CHANGES):
            self.next = 0
            self.at += STEP
        return len(self.over) < len(CHANGES)

    def due(self):
        return 0 if self.what() in self.over else self.at

    def quiet(self):
        """No password is in a record, a log or a list of processes."""
        log = run('journalctl', '--no-pager', '-o', 'cat').stdout + run('ps', 'axww').stdout
        for p in self.passwords.values():
            assert p not in log and not [f for f in pathlib.Path('/var/lib/keelstead').glob('*.db*') if p.encode() in f.read_bytes()], 'a password was kept'

    def summary(self):
        print('     ' + ', '.join('%s %d' % i for i in sorted(self.counts.items())), flush=True)
        stops = {c: sum(n for k, n in self.counts.items() if k.startswith(c + ':')) for c in CHANGES}
        assert all(stops.values()), ('never stopped', stops)
        ks('site', 'reconcile')
        ks('doctor')
        silent()
        return sum(stops.values())


def remove(at=0):
    """Remove the database in the terminal, and kill the command at a write."""
    pid, fd = pty.fork()
    if pid == 0:
        os.execvp('keelstead', ['keelstead', 'database', 'remove', SHOP, 'lab'])
    out, asked, killer, end = b'', False, None, time.time() + 90
    while time.time() < end:
        if select.select([fd], [], [], 1)[0]:
            try:
                data = os.read(fd, 4096)
            except OSError:
                break
            if not data:
                break
            out += data
        if not asked and b'to remove it: ' in out:
            asked = True
            if at:
                killer = subprocess.Popen([sys.executable, '-B', str(LAB / 'kill.py'), '--kill', str(pid), str(at)], stdout=subprocess.PIPE)
                assert killer.stdout.readline() == b'ready\n'
            os.write(fd, b'lab\n')
    code = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
    killed = False
    if killer:
        # It ends by itself after the kill, and never without one.
        killed = code == -signal.SIGKILL
        if not killed:
            killer.terminate()
        assert (killer.wait(30) == 0) == killed, (at, code, killer.returncode)
    assert killed or code == 0, (at, code, out.decode())
    return killed


def kills(web, first):
    shop = Shop(web, first + 1)
    shop.begin()
    shop.listen()
    visitor = Visitor(SHOP, ('/ks', Works()))
    going = True
    while going:
        at, shop.shown = shop.due(), None
        if shop.what() == 'remove database':
            killed = remove(at)
            if killed:
                there = 'lab' in {d['name'] for d in shop.listed()}
                shop.count('to repeat' if there else 'finished')
                if there:
                    remove()
            shop.judge()
        else:
            op, choice = shop.request()
            killed, job = web.submit(op, shop.env, choice, {}, at)
            if killed:
                shop.count('%s/%s' % (job['state'], job['resultCode']))
            shop.settle(job)
        going = shop.advance(killed)
    shop.quiet()
    stops = shop.summary()
    print('     ' + visitor.close(), flush=True)
    ok('killed at %d moments of seven changes; each was finished once, and the site kept working' % stops)


class Saved(Shop):
    """The same across a stop of the whole server."""

    def keep(self):
        SAVED.write_bytes(pickle.dumps({'shop': {k: v for k, v in self.__dict__.items() if k != 'web'}, 'web': {k: v for k, v in self.web.__dict__.items() if k != 'call'}, 'files': sites.files}))
        os.sync()


SAVED = reboot.SAVED


def first(web, at):
    shop = Saved(web, at + 1)
    shop.begin()
    shop.job, shop.how = None, None
    shop.keep()
    pathlib.Path('/etc/systemd/system/lab-registry.service').write_text(reboot.UNIT)
    run('systemctl', 'enable', 'lab-registry')


def newest(shop, op):
    status, page = shop.web.call('GET', 'environments/%s/activity' % shop.env)
    assert status == 200, page
    return next((j for j in page['items'] if j['operation'] == op), None)


def returned(shop):
    """The server is up again. Nobody helps it."""
    begun = time.time()
    while True:
        try:
            state(SHOP)
            break
        except (AssertionError, OSError, SystemExit) as e:
            if time.time() - begun > 90:
                evidence()
                raise SystemExit('FAIL the site stays away after a stop at write %d of %s: %s' % (shop.at, shop.what(), e))
            time.sleep(.2)
    shop.slowest = max(shop.slowest, time.time() - begun)
    shop.web.ready()
    reboot.signed_in(shop.web)
    if shop.what() == 'remove database':
        there = 'lab' in {d['name'] for d in shop.listed()}
        found = 'to repeat' if there else 'finished'
        if there:
            remove()
        shop.judge()
    else:
        job = newest(shop, shop.request()[0])
        if job and job['id'] == shop.job:
            job = None
        if job:
            job = ended(shop.web, job['id'])
        found = '%s/%s' % (job['state'], job['resultCode']) if job else 'not accepted'
        shop.settle(job)
    shop.count(found)
    print('     stop %-5s at write %3d of %s: %s' % (shop.how, shop.at, shop.what(), found), flush=True)
    return shop.advance(True)


def turn():
    last = pickle.loads(SAVED.read_bytes())
    run('systemctl', 'start', 'lab-registry')
    web = Browser.__new__(Browser)
    web.__dict__.update(last['web'])
    setup.operator = web
    shop = Saved(web, 0)
    shop.__dict__.update(last['shop'])
    web.ready()
    shop.listen()
    going = not shop.how or returned(shop)
    while going:
        shop.how, shop.shown = 'clean' if (shop.at + shop.next) % 4 == 0 else 'hard', None
        at, terminal = shop.due(), shop.what() == 'remove database'
        before = None if terminal else newest(shop, shop.request()[0])
        shop.job = before and before['id']
        shop.keep()
        if terminal:
            if at:
                stop_at(at, shop.how, lambda: remove())
            else:
                remove()
            shop.judge()
        else:
            op, choice = shop.request()

            def send():
                _, job = web.submit(op, shop.env, choice, {}, 0)
                shop.settle(job)
            if at:
                stop_at(at, shop.how, send)
            else:
                send()
        going = shop.advance(False)
    shop.quiet()
    stops = shop.summary()
    ok('the whole server stopped at %d moments of seven changes; each was finished once' % stops)
    ok('the site answered by itself at most %.0f s after the server was up' % shop.slowest)
    print('CHANGES-OK', flush=True)
    os._exit(0)


def stop_at(at, how, work):
    """Do the work. Return only when it ended before that write."""
    over = threading.Event()

    def watch():
        before, left = signature(), at
        while left:
            if over.is_set():
                return
            now = signature()
            if now != before:
                before = now
                left -= 1
        if how == 'hard':
            # Freeze whoever writes, so that the slow stop is exact.
            for name in ['keelstead-agent', 'keelstead']:
                run('pkill', '-STOP', '-x', name, ok=False)
        print('STOP-' + how.upper(), flush=True)
        time.sleep(120)
        os._exit(1)

    watcher = threading.Thread(target=watch, daemon=True)
    watcher.start()
    try:
        work()
    except (OSError, SystemExit, AssertionError, http.client.HTTPException):
        # Everything fails while the server goes down.
        if watcher.is_alive():
            time.sleep(100)
        raise
    over.set()
    watcher.join()


def connect(web):
    """The values of Connect, used from the other end of a real SSH server."""
    env, job = create(web, SHOP, 'one', workers=0, scheduler=False, dailyBackup='', databaseName='app')
    assert job['state'] == 'succeeded', job
    shop = Shop(web, 0)
    shop.env, shop.main = env, main_name(web, env)
    assert shop.main == 'app'
    # Another site cannot have that name, and nothing of it is made.
    before = on_server()
    form = {**FORM, 'domain': 'second.test', 'image': REPOSITORY + ':one', 'digest': tags['one'], 'databaseName': 'app'}
    status, reply = web.call('POST', 'environments/setup/preview', form)
    assert status == 409 and (reply['code'], reply['field']) == ('name_taken', 'databaseName'), (status, reply)
    status, reply = web.call('POST', 'environments/setup/preview', {**form, 'databaseName': 'app2'})
    assert status == 200 and on_server() == before and not query("select 1 from sites where domain='second.test'"), (status, reply)
    ok('a second site is told that the database name app is taken, and nothing is made')
    shop.listen()
    for shop.next in (0, 1):
        shop.shown = None
        shop.repeat()
    password = shop.shown
    # OpenSSH as Ubuntu installs it, with an ordinary user.
    with tarfile.open(LAB / 'extra/ssh.tar') as t:
        t.extractall('/', [m for m in t if not os.path.exists('/' + m.name)], filter='fully_trusted')
    run('ldconfig')
    # Without PAM, sshd takes a new account for a locked one. This is not.
    run('useradd', '-m', '-p', '*', 'dev')
    if run('id', 'sshd', ok=False).returncode:
        run('useradd', '-r', '-d', '/run/sshd', 'sshd')
    for folder in ['/run/sshd', '/etc/ssh']:
        os.makedirs(folder, exist_ok=True)
    run('ssh-keygen', '-A')
    home = pathlib.Path('/home/dev/.ssh')
    home.mkdir(mode=0o700)
    run('ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-f', '/root/client')
    shutil.copy('/root/client.pub', home / 'authorized_keys')
    run('chown', '-R', 'dev:dev', str(home))
    run('/usr/sbin/sshd', '-f', '/dev/null', '-E', '/root/sshd.log', '-o', 'PidFile=/run/sshd/lab.pid')
    port, there = ('13306', '/run/mysqld/mysqld.sock') if MYSQL else ('15432', '/run/postgresql/.s.PGSQL.5432')
    tunnel = subprocess.Popen(['ssh', '-i', '/root/client', '-o', 'StrictHostKeyChecking=accept-new', '-o', 'ExitOnForwardFailure=yes', '-N', '-L', '127.0.0.1:%s:%s' % (port, there), 'dev@127.0.0.1'])
    for _ in range(100):
        if ':' + port in run('ss', '-ltn').stdout:
            break
        assert tunnel.poll() is None, pathlib.Path('/root/sshd.log').read_text()
        time.sleep(.1)

    def far(sql, user='anna', secret=password, database='lab', tls=True):
        if MYSQL:
            got = run('mysql', '--no-defaults', '-BN', '-h', '127.0.0.1', '-P', port, '--protocol=TCP', '--ssl-mode=' + ('REQUIRED' if tls else 'DISABLED'), '-u', user, '-e', sql, database, ok=False, env={'PATH': '/usr/bin:/bin', 'MYSQL_PWD': secret})
        else:
            got = run('psql', '-XtAw', '-v', 'ON_ERROR_STOP=1', '-c', sql, 'host=127.0.0.1 port=%s user=%s dbname=%s sslmode=%s' % (port, user, database, 'prefer' if tls else 'disable'), ok=False, env={'PATH': '/usr/bin:/bin', 'PGPASSWORD': secret})
        return got.stdout.strip() if got.returncode == 0 else None

    assert far('create table moved(id int); insert into moved values(1),(2)') is not None and far('select count(*) from moved') == '2'
    ok('a table made through SSH, with the port, database, user and TLS setting that Connect shows')
    if not MYSQL:
        assert far('select count(*) from moved', tls=False) == '2'
    assert far('select 1', secret='wrong') is None and far('select 1', user='nobody') is None and far('select 1', database=shop.main) is None
    ok('a wrong password, an unknown user and the database of the application are refused there')
    _, job = web.submit('database-user-remove', env, {'database': 'lab', 'name': 'anna'}, {}, 0)
    assert job['state'] == 'succeeded' and far('select 1') is None, job
    ports = run('ss', '-Hltn').stdout
    open_to = [a for a in (line.split()[3] for line in ports.splitlines()) if re.search(r':(5432|3306)$', a) and not a.startswith(('127.0.0.1:', '[::1]:'))]
    assert not open_to, open_to
    ok('after its removal the user is out, and neither server listens on the network')
    tunnel.terminate()
    ks('doctor')


def start():
    install('overlay2', True)
    listen(5015, Tagged)
    if MYSQL:
        packages()
        confirm('database', 'install', 'mysql')
    tags['one'] = load('one').split('@')[1]
    web = setup.operator = Browser()
    return web


if __name__ == '__main__':
    if sys.argv[1] == 'turn':
        turn()
    web = start()
    if sys.argv[1] == 'first':
        first(web, int(sys.argv[2]))
    else:
        {'kill': lambda: kills(web, int(sys.argv[2])), 'connect': lambda: connect(web)}[sys.argv[1]]()
        print('CHANGES-OK')
