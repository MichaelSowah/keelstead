# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only, which
# return.sh starts. A server on inventory 30 goes from the released v0.4.2 to
# the current programs. Their first start moves the queue, so the way back needs
# the copy of it that docs/UPGRADE-v0.8.1.md keeps, before anything changes. The
# released programs must read everything then.
#   return.py changes     there, back, and there again. Then Save and restart:
#                         done, failed, 16 KiB, for later, removed
import string
import sys

sys.path.insert(0, '/root/lab')
from continuity import *
from setup import ended, query

PROGRAMS = ['keelstead', 'keelstead-agent', 'keelstead-api']
UNITS = ['keelstead-password.socket', 'keelstead-agent.service']
STATE = pathlib.Path('/var/lib/keelstead')
OLD, NEW = LAB / 'programs/released', LAB / 'programs/current'
# The layouts of docs/REHEARSAL-v0.4.2.md. A return needs both unchanged.
LAYOUT = {'keelstead': (30, 'b50ebd96f104c95b05ecd41da92bf72e55d2a07d0126aec9917ee9ca71db04e3'),
          'queue': (6, 'bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8')}
# The queue of the current programs, and the tables that its move changes. All
# others keep every row.
TEAM = (8, '4c3d30190c7c88a6fb88b93c017f2b4c7e24650fc5bbc646951d835757cc5253')
PEOPLE = {'queue.' + t for t in ['operator', 'access', 'accounts', 'account_sites', 'former_accounts', 'unknown_logins',
                                 'finishing', 'expiry_owners', 'sessions', 'second_factor']}
# What v0.4.2 shows about a job in every list. It has one word for a failure
# that it does not know, so resultCode is compared by itself.
SHOWN = ['id', 'operation', 'scope', 'environmentId', 'domain', 'siteActive', 'revision', 'source', 'state', 'acknowledged',
         'submittedAt', 'startedAt', 'finishedAt', 'waitCode', 'blocksLaterChanges', 'holdId', 'safetyBackup', 'archiveId']


def digest(path):
    return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()


def arrange():
    """Keep both sets of programs with their units, in the same layout."""
    release = LAB / 'extra/released'
    run('sha256sum', '--strict', '-c', 'SHA256SUMS', cwd=release)
    for kept in (OLD, NEW):
        kept.mkdir(parents=True)
    for name in PROGRAMS:
        shutil.move(LAB / name, NEW / name)
        shutil.copy2(release / name, OLD / name)
    shutil.move(LAB / 'packaging', NEW / 'packaging')
    for kind in ['sysusers', 'tmpfiles']:
        (OLD / 'packaging' / (kind + '.d')).mkdir(parents=True)
        shutil.copy2(release / ('keelstead-api.' + kind), OLD / 'packaging' / (kind + '.d') / 'keelstead-api.conf')
    (OLD / 'packaging/systemd').mkdir()
    for unit in [*release.glob('*.service'), *release.glob('*.socket')]:
        shutil.copy2(unit, OLD / 'packaging/systemd')
    # The shared helpers install what they find in the lab folder.
    for name in PROGRAMS:
        shutil.copy2(OLD / name, LAB / name)
    shutil.copytree(OLD / 'packaging', LAB / 'packaging')
    assert digest(OLD / 'keelstead-agent') != digest(NEW / 'keelstead-agent')


def installed(kept):
    for name in PROGRAMS:
        assert digest('/usr/local/bin/' + name) == digest(kept / name), (name, kept)
    agent = run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout.strip()
    assert digest('/proc/%s/exe' % agent) == digest(kept / 'keelstead-agent'), 'another agent is running'


def files_now():
    return {f.name: digest(f) for name in LAYOUT for f in sorted(STATE.glob(name + '.db*'))}


class Copy:
    """The two databases as they are on disk, read without touching them."""

    def __init__(self):
        self.path = pathlib.Path('/root/judged')
        shutil.rmtree(self.path, ignore_errors=True)
        self.path.mkdir(mode=0o700)
        self.left = [f.name for f in STATE.glob('*.db-*')]
        for f in STATE.glob('*.db*'):
            shutil.copy2(f, self.path)
        self.db = {name: sqlite3.connect(self.path / (name + '.db')) for name in LAYOUT}

    def __enter__(self):
        return self

    def __exit__(self, *_):
        for db in self.db.values():
            db.close()

    def ask(self, name, sql, *args):
        return self.db[name].execute(sql, args).fetchall()

    def layout(self, name):
        got = hashlib.sha256()
        for row in self.ask(name, "select type,name,tbl_name,coalesce(sql,'') from sqlite_schema where name not glob 'sqlite_stat*' order by type,name"):
            for value in row:
                got.update(value.encode() + b'\0')
        return self.ask(name, 'pragma user_version')[0][0], got.hexdigest()

    def rows(self):
        """Every row of every table, by digest."""
        found = {}
        for name in LAYOUT:
            for table, in self.ask(name, "select name from sqlite_schema where type='table' order by name"):
                rows = sorted(map(repr, self.ask(name, 'select * from "%s"' % table)))
                found[name + '.' + table] = (len(rows), hashlib.sha256('\n'.join(rows).encode()).hexdigest())
        return found


class Kept:
    """The queue from before the current programs, as the upgrade guide keeps it."""

    def __init__(self, rows):
        self.file = (STATE / 'queue.db').read_bytes()
        self.rows = {k: v for k, v in rows.items() if k.startswith('queue.')}

    def put_back(self, rows):
        """Returns what the released programs have to find."""
        (STATE / 'queue.db').write_bytes(self.file)
        return {**{k: v for k, v in rows.items() if not k.startswith('queue.')}, **self.rows}


def started(rows, now, kept):
    """What a start leaves alone: everything, or all but the people. What the
    current programs add is empty."""
    if kept == NEW:
        rows, now = ({k: v for k, v in x.items() if k not in PEOPLE} for x in (rows, now))
        now = {k: v for k, v in now.items() if k in rows or v[0]}
    assert now == rows, ('rows changed by the start', [k for k in {**rows, **now} if rows.get(k) != now.get(k)])


def unsettled(kept=None):
    """Why the programs must not be replaced now. This is the swap check of
    internal/agent/return_test.go and of the rehearsal guide. It changes
    nothing, and says so. kept are the programs that will come."""
    layout = {**LAYOUT, 'queue': TEAM} if kept == OLD else LAYOUT
    before, why = files_now(), []
    with Copy() as c:
        if c.left:
            why.append('unfinished write')
        for name, want in layout.items():
            if c.layout(name) != want or c.ask(name, 'pragma integrity_check') != [('ok',)] or c.ask(name, 'pragma foreign_key_check'):
                why.append('damaged or unknown layout: ' + name)
        for reason, name, sql in [
                ('dispatch runs', 'queue', 'select 1 from control where not paused'),
                ('management is on', 'queue', 'select 1 from %s where enabled' % ('access' if kept == OLD else 'operator')),
                ('unfinished request', 'queue', "select 1 from requests where finished='' or payload is not null or state not in ('succeeded','failed','cancelled','review','switched')"),
                ('review hold', 'queue', 'select 1 from review_holds'),
                ('blocked dispatch', 'queue', 'select 1 from dispatch_block'),
                ('unfinished backup', 'queue', "select 1 from api_backups where state not in ('succeeded','failed','cancelled','review','switched')"),
                ('action without its request', 'queue', """select 1 from api_actions a left join requests r on r.id=a.job where r.id is null or r.actor<>a.actor or r.operation<>a.operation
                    or r.state<>a.state or r.result<>a.outcome or r.revision<>a.revision or r.domain<>a.domain or r.fingerprint<>a.fingerprint"""),
                ('request without its action', 'queue', "select 1 from requests r where actor<>'local-root' and operation<>'backup' and not exists(select 1 from api_actions where job=r.id)"),
                ('unfinished journal', 'keelstead', "select 1 from request_journal where state='started'"),
                ('unfinished step', 'keelstead', 'select 1 from jobs where finished_at is null')]:
            if c.ask(name, sql):
                why.append(reason)
    assert files_now() == before, 'the check changed something'
    return why


def exported():
    """The released programs have a strict check of their own: the copy for an
    earlier queue proves every request, its signature and that all is settled."""
    before, out = files_now(), pathlib.Path('/root/export')
    out.mkdir(mode=0o700, exist_ok=True)
    r = run(str(OLD / 'keelstead'), 'queue', 'export', '--to=5', '--output=' + str(out / uuid.uuid4().hex), ok=False)
    assert r.returncode == 0, r.stdout
    assert files_now() == before, 'the export changed something'


def opened():
    """What the operator sees before a return: open work, or nothing."""
    status = json.loads(ks('agent', 'status'))['Status']
    return {k: status[k] for k in ['Active', 'Backup', 'Background', 'Queued', 'Incompatible', 'Holds', 'Stopping', 'BlockedID', 'BlockReason', 'Waits'] if status.get(k)}


def enter(web):
    """Turn the dashboard on and sign in, as after every installation."""
    web.host = re.search(r'https://(ks-[a-z0-9-]+\.localhost):9443', ks('api', 'enable'))[1] + ':9443'
    web.cookies = {}
    web.proof = web.call('GET', 'session')[1]['csrfToken']
    status, body = web.call('POST', 'login', {'password': web.password})
    assert status == 200, body
    web.proof = body['csrfToken']


def everything(web, path, name='items'):
    found, cursor = [], ''
    while True:
        status, page = web.call('GET', path + ('&' if '?' in path else '?') * bool(cursor) + ('cursor=' + cursor if cursor else ''))
        assert status == 200, (path, status, page)
        found += page[name]
        cursor = page.get('nextCursor')
        if not cursor:
            return found


def facts(web):
    """What the dashboard reads: sites, variable names, releases and jobs."""
    found = {'jobs': {}, 'more': {}}
    for item in everything(web, 'environments'):
        env = item['id']
        found['site ' + item['domain']] = {k: item[k] for k in ('id', 'domain', 'type', 'revision', 'environment')}
        for page in ['settings', 'releases', 'databases', 'activity', 'candidate']:
            status, body = web.call('GET', 'environments/%s/%s' % (env, page))
            assert status in (200, 404, 409), (page, status, body)
            if page == 'settings' and status == 200:
                body = {k: body.get(k) for k in ('variables', 'pending', 'savedConfig', 'activeConfig', 'uploads', 'port', 'healthPath')}
            if page == 'releases' and status == 200:
                # The current programs also say who did it.
                body = [{k: r[k] for k in r if k != 'person'} for r in body['items']]
            if page == 'databases' and status == 200:
                body = [[d['name'], d['engine'], d['status']] for d in body['items']]
            if page == 'activity' and status == 200:
                body = [j['id'] for j in body['items']]
            found['%s %s' % (page, item['domain'])] = (status, body)
    for item in everything(web, 'jobs?view=all&size=100'):
        status, job = web.call('GET', 'jobs/' + item['id'])
        assert status == 200, (item, status, job)
        assert {k: job[k] for k in item if k != 'resultCode'} == {k: item[k] for k in item if k != 'resultCode'}, (item, job)
        found['jobs'][item['id']] = {k: job.get(k) for k in SHOWN}
        found['more'][item['id']] = (item['operation'], job['resultCode'])
    with Copy() as c:
        assert {i for i, in c.ask('queue', 'select id from requests')} == set(found['jobs']), 'a job is missing in the list'
    return found


def same(before, after, into):
    for key in {**before, **after}:
        if key == 'more':
            continue
        assert before.get(key) == after.get(key), ('%s differs in the %s programs' % (key, into), before.get(key), after.get(key))
    unknown = {}
    for job, (op, code) in before['more'].items():
        got = after['more'][job][1]
        if got != code:
            assert into == 'released' and got == 'failed' or into == 'current' and code == 'failed', (op, code, got)
            unknown[(op, code, got)] = unknown.get((op, code, got), 0) + 1
    for (op, code, got), n in unknown.items():
        print('     %d %s job(s) with result %s show %s in the %s programs' % (n, op, code, got, into), flush=True)


class Lab:
    def __init__(self, images=2):
        arrange()
        install('overlay2')
        listen(5015, Registry)
        upgrade()
        self.site, self.images = php_site(images=images)
        self.release = 1
        self.web = Browser()
        self.env = self.site.id()
        self.live, self.saved, self.secrets = {'LAB_BEAT': '1'}, {'LAB_BEAT': '1'}, []
        self.pending = False
        self.visitors = [Crowd('before.test', '/', KINDS[3:4]), Crowd(self.site.domain, '/', KINDS[3:4])]
        installed(OLD)
        self.check()
        # Something from v0.4.2 to keep.
        self.save('LAB_NOTE', self.fresh())
        self.restart()
        ok('started on the released v0.4.2 with inventory 30')

    def fresh(self, size=40):
        value = 'S3cr3t-' + ''.join(secrets.choice(string.ascii_letters + string.digits) for _ in range(size - 7))
        self.secrets.append(value)
        return value

    def check(self):
        """The site runs with its release and values, and names what is saved."""
        expect(self.site.domain, (200, '%d|/app|public' % self.release))
        expect('before.test', (200, 'before web'))
        status, body = get(self.site.domain, '/env')
        got = {line.split()[0]: line.split()[1:] for line in body.splitlines()}
        want = {k: [str(len(v.encode())), hashlib.sha256(v.encode()).hexdigest()] for k, v in self.live.items()}
        assert status == 200 and got == want, (status, got, want)
        status, settings = self.web.call('GET', 'environments/%s/settings' % self.env)
        assert status == 200 and sorted(v['name'] for v in settings['variables']) == sorted(self.saved), (settings, sorted(self.saved))
        # A change that was taken back still waits for its restart.
        assert settings['pending'] == self.pending, (settings, self.pending)

    def ask(self, op, name, value=None, restart=False):
        """Review one change and confirm it with the password. Nothing is sent."""
        choice = {'name': name}
        if op == 'env-set':
            choice.update(kind='secret', mode='replace' if name in self.saved else 'add', value=value)
        if restart:
            choice['restart'] = True
        path = 'environments/%s/%s' % (self.env, op)
        status, plan = self.web.call('POST', path + '/preview', choice)
        if status != 200:
            return status, plan
        assert value is None or value not in json.dumps(plan), 'the review shows the value'
        key = str(uuid.uuid4())
        assert plan['requires'] == ['password'], plan
        status, reply = self.web.call('POST', 'reauth', {'environmentId': self.env, 'operation': op, 'planDigest': plan['planDigest'], 'password': self.web.password}, key)
        assert status == 204, (op, status, reply)
        body = {**choice, 'expectedRevision': plan['revision'], 'planDigest': plan['planDigest']}
        body.pop('value', None)
        if op == 'env-set':
            body['draftId'] = plan['draftId']
        return path, body, key

    def send(self, op, name, value=None, restart=False):
        asked = self.ask(op, name, value, restart)
        assert len(asked) == 3, (op, name, asked)
        status, reply = self.web.call('POST', *asked)
        assert status in (200, 202), (op, status, reply)
        return reply['jobId']

    def applied(self):
        self.live, self.pending = dict(self.saved), False

    def note(self, name, value):
        self.pending = True
        self.saved = {k: v for k, v in self.saved.items() if k != name} | ({} if value is None else {name: value})

    def save(self, name, value=None):
        """For later, with or without a value."""
        job = ended(self.web, self.send('env-unset' if value is None else 'env-set', name, value))
        assert job['state'] == 'succeeded', job
        self.note(name, value)
        self.check()

    def joined(self, name, value=None, works=True):
        """Save and restart, as one request."""
        rev = record(self.site)[1]
        job = ended(self.web, self.send('env-unset' if value is None else 'env-set', name, value, True))
        stages = {s['id']: s['state'] for s in job['stages']}
        self.note(name, value)
        if works:
            assert job['state'] == 'succeeded' and stages == {'save': 'done', 'restart': 'done'} and job['committedRevision'] == rev + 1, job
            self.applied()
        else:
            assert (job['state'], job['resultCode'], stages) == ('failed', 'restart_failed', {'save': 'done', 'restart': 'failed'}), job
            assert not job.get('committedRevision') and record(self.site)[1] == rev, job
        self.check()
        return job

    def act(self, op, choice={}):
        _, job = self.web.submit(op, self.env, choice, {}, 0)
        assert job['state'] == 'succeeded', (op, job)
        return job

    def restart(self):
        self.act('restart')
        self.applied()
        self.check()

    def deploy(self, release):
        self.act('update', {'digest': self.images[release - 1].split('@')[1], 'backup': False})
        self.release = release
        self.applied()
        self.check()

    def swap(self, kept):
        """The procedure of docs/UPGRADE-v0.8.1.md, then compare all records."""
        into = {OLD: 'released', NEW: 'current'}[kept]
        self.check()
        before = facts(self.web)
        ks('agent', 'pause')
        assert not opened(), opened()
        ks('api', 'disable')
        run('systemctl', 'stop', *UNITS)
        why = unsettled(kept)
        assert not why, why
        if kept == NEW:
            exported()
        with Copy() as c:
            rows = c.rows()
        if kept == NEW:
            self.queue = Kept(rows)
        else:
            rows = self.queue.put_back(rows)
        for name in PROGRAMS:
            run('install', '-m', '0755', str(kept / name), '/usr/local/bin/' + name)
        for unit in (kept / 'packaging/systemd').iterdir():
            run('install', '-m', '0644', str(unit), '/etc/systemd/system/' + unit.name)
        run('systemctl', 'daemon-reload')
        run('systemctl', 'start', *UNITS)
        self.web.ready()
        installed(kept)
        assert not opened(), opened()
        with Copy() as c:
            now = c.rows()
        started(rows, now, kept)
        if kept is NEW:
            ks('network', 'protect', '--apply')
        assert 'WARN' not in ks('doctor')
        ks('agent', 'resume')
        enter(self.web)
        same(before, facts(self.web), into)
        self.check()

    def journals(self):
        """Every request in the released or current terminal, without a value."""
        text = ''
        for job, in query('select id from request_journal'):
            text += ks('job', 'journal', job)
        return text

    def used(self):
        """What an operator does next with v0.4.2. All of it must work."""
        self.journals()
        self.restart()
        self.save('LAB_OLD', self.fresh())
        self.deploy(3 - self.release)
        bid = field(ks('backup', 'create'), 'Backup')
        assert 'Verified' in ks('backup', 'verify', bid), bid
        assert 'WARN' not in ks('doctor')

    def close(self):
        """No value in a job, a journal, a log or a database."""
        jobs = json.dumps([self.web.call('GET', 'jobs/' + j)[1] for j in facts(self.web)['jobs']])
        texts = {'jobs': jobs, 'journals': self.journals(), 'logs': run('journalctl', '--no-pager', '-o', 'cat').stdout, 'audit': ks('audit', 'export')}
        raw = {f.name: f.read_bytes() for f in STATE.glob('*.db*')}
        for value in self.secrets:
            for name, text in texts.items():
                assert value not in text, 'a value is in the ' + name
            for name, data in raw.items():
                assert value.encode() not in data, 'a value is in ' + name
        ok('%d values are in no job answer, journal, log, audit or database' % len(self.secrets))
        failed = {}
        for crowd in self.visitors:
            answers = {'before_web'} if crowd.domain == 'before.test' else {'1|/app|public', '2|/app|public'}
            _, failed[crowd.domain] = crowd.close(answers)
        assert not any(n for f in failed.values() for n in f.values()), failed
        ok('no visitor of the site or of its neighbor noticed anything')


def changes():
    lab = Lab()
    lab.swap(NEW)
    ok('the current programs read what the released v0.4.2 wrote')
    lab.swap(OLD)
    lab.used()
    ok('returned to v0.4.2 with its queue: every record reads the same, restart, variable, deploy and backup work')
    lab.swap(NEW)
    lab.joined('LAB_NOTE', lab.fresh())
    ok('Save and restart: the site runs with the new value')
    lab.joined('LAB_BROKEN', lab.fresh(), works=False)
    ok('a copy that fails its health check: saved, not running, the old copy still serves')
    lab.joined('LAB_BROKEN')
    ok('removed and restarted in one request')
    lab.joined('LAB_LARGE', lab.fresh(16384))
    lab.save('LAB_LATER', lab.fresh())
    ok('a value of 16 KiB runs, another one is saved for later')
    lab.joined('LAB_LATER')
    lab.close()


if __name__ == '__main__':
    {'changes': changes}[sys.argv[1]]()
    print('RETURN-OK')
