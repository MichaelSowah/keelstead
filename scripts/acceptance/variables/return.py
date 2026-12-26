# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only, which
# return.sh starts. A server on inventory 29 goes from the released v0.4.1 to
# the current programs and back. The released programs must read everything.
#   return.py plain       a saved variable and a separate restart
#   return.py changes     Save and restart: done, failed, 16 KiB, for later, removed
#   return.py rollback    a rollback across a change, another one still waiting
#   return.py waiting     a save that waits for a deployment refuses the return
#   return.py kill N AT [save|restart]
#                         kill the agent at every 6th write from N on, and go
#                         back after the first kill in phase AT: save, saved,
#                         start, switch or cleanup. The last word replaces
#                         Save and restart by a plain save or a plain restart.
import string
import sys

sys.path.insert(0, '/root/lab')
from continuity import *
from setup import ended, query

PROGRAMS = ['keelstead', 'keelstead-agent', 'keelstead-api']
UNITS = ['keelstead-password.socket', 'keelstead-agent.service']
STATE = pathlib.Path('/var/lib/keelstead')
OLD, NEW = LAB / 'programs/released', LAB / 'programs/current'
# The layouts of docs/REHEARSAL-v0.4.1.md. A return needs both unchanged.
LAYOUT = {'keelstead': (29, '721247a3c39c1beb212e5205a42591c873888ca7fbfcc48c87f103d2a835f732'),
          'queue': (6, 'bd5520f3b4c6f24c3cd1d48d6656207ceb32e420a076823926c05661eeaa18a8')}
# What v0.4.1 shows about a job in every list. It has one word for a failure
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


def unsettled():
    """Why the programs must not be replaced now. This is the swap check of
    internal/agent/return_test.go and of the rehearsal guide. It changes
    nothing, and says so."""
    before, why = files_now(), []
    with Copy() as c:
        if c.left:
            why.append('unfinished write')
        for name, want in LAYOUT.items():
            if c.layout(name) != want or c.ask(name, 'pragma integrity_check') != [('ok',)] or c.ask(name, 'pragma foreign_key_check'):
                why.append('damaged or unknown layout: ' + name)
        for reason, name, sql in [
                ('dispatch runs', 'queue', 'select 1 from control where not paused'),
                ('management is on', 'queue', 'select 1 from operator where enabled'),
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


def exported(refuses=''):
    """The released programs have a strict check of their own: the copy for an
    earlier queue proves every request, its signature and that all is settled."""
    before, out = files_now(), pathlib.Path('/root/export')
    out.mkdir(mode=0o700, exist_ok=True)
    r = run(str(OLD / 'keelstead'), 'queue', 'export', '--to=5', '--output=' + str(out / uuid.uuid4().hex), ok=False)
    if refuses:
        assert r.returncode and refuses in r.stdout, (refuses, r.returncode, r.stdout)
    else:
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
                # v0.4.1 does not know these. Schema 29 keeps no value that may
                # be shown, so an ordinary setting says that it is hidden.
                for v in body['variables']:
                    value, hidden, _ = v.pop('value', None), v.pop('hidden', None), v.pop('pending', None)
                    assert value is None and hidden in (None, not v['secret']), (item['domain'], v, hidden)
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
        self.swaps, self.visitors = 0, [Crowd('before.test', '/', KINDS[3:4]), Crowd(self.site.domain, '/', KINDS[3:4])]
        installed(OLD)
        self.check()
        # Something from v0.4.1 to keep.
        self.save('LAB_NOTE', self.fresh())
        self.restart()
        ok('started on the released v0.4.1 with inventory 29')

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

    def refuse(self, reason, export=''):
        """The check finds that open work and changes nothing."""
        run('systemctl', 'stop', *UNITS)
        before = files_now()
        why = unsettled()
        assert reason in why, (reason, why)
        if export:
            exported(export)
        assert files_now() == before
        expect(self.site.domain, (200, '%d|/app|public' % self.release))
        expect('before.test', (200, 'before web'))
        run('systemctl', 'start', *UNITS)
        self.web.ready()
        return why

    def swap(self, kept):
        """The procedure of docs/UPGRADE-v0.4.1.md, then compare all records."""
        into = {OLD: 'released', NEW: 'current'}[kept]
        self.check()
        before = facts(self.web)
        ks('agent', 'pause')
        assert not opened(), opened()
        ks('api', 'disable')
        run('systemctl', 'stop', *UNITS)
        why = unsettled()
        if why == ['unfinished write']:
            # A kill can leave an inactive journal that no read clears. The
            # guide has one command for it, and the check starts over.
            print('     cleared a leftover journal: ' + ks('inventory', 'recover').strip().replace('\n', '; '), flush=True)
            why = unsettled()
        assert not why, why
        exported()
        with Copy() as c:
            rows = c.rows()
        self.swaps += 1
        spare = pathlib.Path('/root/spare-%d' % self.swaps)
        spare.mkdir(mode=0o700)
        for f in files_now():
            shutil.copy2(STATE / f, spare)
        assert {f.name: digest(f) for f in spare.iterdir()} == files_now()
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
        assert now == rows, ('rows changed by the start', [k for k in rows if rows[k] != now.get(k)])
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
        """What an operator does next with v0.4.1. All of it must work."""
        self.journals()
        self.restart()
        self.save('LAB_OLD', self.fresh())
        self.deploy(3 - self.release)
        bid = field(ks('backup', 'create'), 'Backup')
        assert 'Verified' in ks('backup', 'verify', bid), bid
        assert 'WARN' not in ks('doctor')

    def back(self, what):
        begun = time.time()
        self.swap(OLD)
        self.used()
        self.swap(NEW)
        ok('%s: returned to v0.4.1, every record reads the same, restart, variable, deploy and backup work, then forward again (%.0f s)' % (what, time.time() - begun))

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


def plain():
    lab = Lab()
    lab.swap(NEW)
    ok('the current programs read what the released v0.4.1 wrote')
    lab.save('LAB_NOTE', lab.fresh())
    lab.restart()
    lab.save('LAB_LATER', lab.fresh(2048))
    # An unfinished job of root keeps the released programs away as well.
    ks('agent', 'pause')
    job = str(uuid.uuid4())
    ks('job', 'submit', input=json.dumps({'ID': job, 'Operation': 'backup'}))
    assert opened().get('Queued') == 1, opened()
    ks('api', 'disable')
    why = lab.refuse('unfinished request', 'settle all work')
    assert why == ['unfinished request'], why
    ks('job', 'cancel', job)
    ks('agent', 'resume')
    enter(lab.web)
    ok('a waiting job refuses the return and nothing changes')
    lab.back('a saved variable, a restart and a value for later')
    lab.close()


def changes():
    lab = Lab()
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
    lab.back('Save and restart')
    lab.joined('LAB_LARGE', lab.fresh(16384))
    lab.joined('LAB_LATER')
    # Return once more in the state that the failed restart leaves.
    lab.joined('LAB_BROKEN', lab.fresh(), works=False)
    lab.swap(OLD)
    lab.save('LAB_BROKEN')
    lab.restart()
    lab.swap(NEW)
    ok('returned with a failed restart: v0.4.1 removes the bad value and restarts')
    lab.close()


def rollback():
    lab = Lab()
    lab.swap(NEW)
    lab.deploy(2)
    lab.joined('LAB_NOTE', lab.fresh())
    lab.save('LAB_LATER', lab.fresh())
    status, plan = lab.web.call('GET', 'environments/%s/rollback/preview' % lab.env)
    assert status == 200 and plan['eligible'] and plan['changedVariables'] == ['LAB_NOTE'], plan
    lab.act('rollback', None)
    lab.release = 1
    lab.check()
    ok('rolled back across a change: the earlier image with the values of now, the later one still pending')
    lab.back('a rollback across a change')
    lab.joined('LAB_NOTE')
    status, plan = lab.web.call('GET', 'environments/%s/rollback/preview' % lab.env)
    assert status == 200 and plan['eligible'], plan
    lab.act('rollback', None)
    lab.release = 3 - lab.release
    lab.check()
    lab.back('a rollback across a removed variable')
    lab.close()


def waiting():
    lab = Lab()
    lab.swap(NEW)

    def candidate():
        out = ks('site', 'deploy', lab.site.domain, '--image=' + lab.images[2 - lab.release], '--private', '--expected-revision=%d' % record(lab.site)[1])
        return field(out, 'Candidate')

    def held():
        """A private release is open and a save waits for it."""
        found, value = candidate(), lab.fresh()
        job = lab.send('env-set', 'LAB_NOTE', value, True)
        time.sleep(1)
        status, got = lab.web.call('GET', 'jobs/' + job)
        assert status == 200 and (got['state'], got['waitCode'], got.get('canCancel')) == ('queued', 'deployment', True), got
        assert all(s['state'] == 'pending' for s in got['stages']), got
        # The next one is refused at its review or when it is sent.
        asked = lab.ask('env-set', 'LAB_OTHER', lab.fresh())
        if len(asked) == 3:
            asked = lab.web.call('POST', *asked)
        assert asked[0] == 409 and asked[1]['code'] == 'change_pending', asked
        lab.check()
        ks('agent', 'pause')
        assert opened(), 'the operator sees no open work'
        why = lab.refuse('unfinished request')
        ks('agent', 'resume')
        status, again = lab.web.call('GET', 'jobs/' + job)
        assert status == 200 and again['state'] == 'queued', again
        lab.check()
        print('     refused: ' + ', '.join(why), flush=True)
        return found, job, value

    def ran(job, value):
        got = ended(lab.web, job)
        assert got['state'] == 'succeeded' and all(s['state'] == 'done' for s in got['stages']), got
        lab.note('LAB_NOTE', value)
        lab.applied()
        lab.check()

    found, job, value = held()
    status, reply = lab.web.call('POST', 'jobs/%s/cancel' % job, {})
    assert status in (200, 202, 204), (status, reply)
    assert ended(lab.web, job)['state'] == 'cancelled'
    lab.act('discard', {'candidateId': found})
    lab.check()
    lab.back('a waiting save, cancelled')
    found, job, value = held()
    lab.act('activate', {'candidateId': found, 'visibility': 'local'})
    lab.release = 3 - lab.release
    ran(job, value)
    ok('the waiting save ran after the new release went online')
    found, job, value = held()
    lab.act('discard', {'candidateId': found})
    ran(job, value)
    ok('the waiting save ran after the new release was discarded')

    def updating(during):
        """Review a save while an update runs. Send it then, or afterwards."""
        wanted, value, rev = 3 - lab.release, lab.fresh(), record(lab.site)[1]
        choice = {'digest': lab.images[wanted - 1].split('@')[1], 'backup': True}
        key = str(uuid.uuid4())
        path = 'environments/%s/update' % lab.env
        status, reply = lab.web.call('POST', path, lab.web.review('update', lab.env, choice, {}, key), key)
        assert status == 202, (status, reply)
        update = reply['jobId']
        while lab.web.call('GET', 'jobs/' + update)[1]['state'] in ('queued', 'waiting'):
            time.sleep(.02)
        asked = lab.ask('env-set', 'LAB_NOTE', value, True)
        assert len(asked) == 3 and asked[1]['expectedRevision'] == rev, asked
        if during:
            status, reply = lab.web.call('POST', *asked)
            assert status == 202, (status, reply)
            status, got = lab.web.call('GET', 'jobs/' + reply['jobId'])
            assert status == 200 and (got['state'], got['waitCode'], got.get('canCancel')) == ('queued', 'deployment', True), got
        still = lab.web.call('GET', 'jobs/' + update)[1]
        assert still['state'] == 'running', ('the update ended too early to show anything', still)
        first = ended(lab.web, update)
        assert first['state'] == 'succeeded' and first['committedRevision'] == rev + 1, first
        lab.release = wanted
        if not during:
            lab.applied()
            lab.check()
            status, reply = lab.web.call('POST', *asked)
            assert status == 202, (status, reply)
        ran(reply['jobId'], value)
        assert record(lab.site)[1] == rev + 2, (rev, record(lab.site))

    updating(True)
    ok('a save that was sent while an update ran waited for it, then ran on the new release')
    updating(False)
    ok('a save that was reviewed during an update and sent after it ran on the new release')
    lab.back('saves that waited')
    lab.close()


def requests():
    with Copy() as c:
        return c.ask('queue', 'select id from requests')


def phase(job):
    """How far the request was when the agent died."""
    with Copy() as c:
        request = c.ask('queue', 'select state,finished from requests where id=?', job) if job else []
        if not request:
            return 'not accepted', 'not accepted'
        if request[0][1]:
            return 'finished', 'finished'
        journal = c.ask('keelstead', 'select state from request_journal where id=?', job)
        steps = c.ask('keelstead', 'select operation,step,finished_at from jobs where request_id=? order by rowid', job)
    if journal and journal[0][0] != 'started':
        return 'cleanup', 'all steps recorded'
    if not steps:
        return 'save', 'started' if journal else request[0][0]
    op, step, done = steps[-1]
    exact = '%s %s%s' % (op, step, '' if done else ' unfinished')
    if op.startswith('site.env'):
        return 'saved' if done else 'save', exact
    if op == 'site.private':
        return 'start', exact
    return 'cleanup' if done else 'switch', exact


def kills(first, wanted, how='joined'):
    lab = Lab()
    lab.swap(NEW)
    # The agent stays away after a kill until the check has looked at it.
    pathlib.Path('/etc/systemd/system/keelstead-agent.service.d/lab.conf').write_text('[Unit]\nStartLimitIntervalSec=0\n[Service]\nRestart=no\n')
    run('systemctl', 'daemon-reload')
    counts, returned, start = {}, False, first
    at = start + 1
    while True:
        killed = turn(lab, how, at, counts)
        if killed == wanted and not returned:
            lab.back('killed in phase ' + wanted)
            returned = True
        at += 6
        if killed:
            continue
        # The sweep reached the end. A narrow phase can need other writes.
        start += 1
        if returned:
            break
        assert start < first + 6, ('no kill in phase ' + wanted, counts)
        at = start + 1
    assert sum(n for (group, _), n in counts.items() if group not in ('not accepted', 'finished')) >= 2, counts
    ok('killed: ' + ', '.join('%s (%s) %d' % (*k, n) for k, n in sorted(counts.items())))
    lab.close()


def turn(lab, how, at, counts):
    web, site = lab.web, lab.site
    _, rev, _, waiting = record(site)
    assert not waiting and not lab.pending
    value, name = lab.fresh(), 'LAB_NOTE'
    if how == 'restart':
        lab.save(name, value)
        path, plan = 'environments/%s/restart' % lab.env, web.review('restart', lab.env, {}, {}, None)
        key = str(uuid.uuid4())
    else:
        path, plan, key = lab.ask('env-set', name, value, how == 'joined')
    known = {i for i, in requests()}
    killer, job, status, reply = Killer(at), None, 0, None
    try:
        status, reply = web.call('POST', path, plan, key)
    except (OSError, http.client.HTTPException, ValueError):
        pass
    if status in (200, 202):
        job = reply['jobId']
    end = time.time() + 90
    while killer.process.poll() is None and time.time() < end:
        try:
            if job and web.call('GET', 'jobs/' + job)[1].get('finishedAt'):
                break
        except (OSError, http.client.HTTPException, ValueError):
            pass
        time.sleep(.02)
    killed = killer.stop()
    if not killed:
        assert job, (status, reply)
        got = ended(web, job)
        assert got['state'] == 'succeeded', got
        group = ''
    else:
        for _ in range(100):
            if run('systemctl', 'is-active', 'keelstead-agent', ok=False).stdout.strip() not in ('active', 'deactivating'):
                break
            time.sleep(.05)
        if not job:
            new = {i for i, in requests()} - known
            assert len(new) < 2, new
            job = new.pop() if new else None
        group, exact = phase(job)
        counts[(group, exact)] = counts.get((group, exact), 0) + 1
        # Nobody may install other programs now, and the check says why.
        before, why = files_now(), unsettled()
        if group not in ('not accepted', 'finished'):
            assert 'unfinished request' in why, (exact, why)
        assert files_now() == before
        expect(site.domain, (200, '%d|/app|public' % lab.release))
        expect('before.test', (200, 'before web'))
        run('systemctl', 'start', 'keelstead-agent')
        web.ready()
        if not job:
            # A lost request is sent again with the same key. The new agent
            # does not know the review, so it must refuse.
            status, reply = web.call('POST', path, plan, key)
            if how == 'restart' and status == 202:
                job = reply['jobId']
            else:
                assert status in (403, 409) and reply['code'] in ('draft_expired', 'reauth_required', 'reauth_denied'), (status, reply)
        got = ended(web, job) if job else None
    settled(lab, how, at, got, rev, name, value)
    return group


def settled(lab, how, at, job, rev, name, value):
    """Every record tells the same story, then the operator tidies up."""
    web, site = lab.web, lab.site
    if how == 'joined':
        # Save and restart never leaves a private release for the operator.
        assert not record(site)[3], (at, job, record(site))
    if job and (job.get('blocksLaterChanges') or job['state'] in ('review', 'switched')):
        assert job['state'] in ('review', 'switched'), job
        assert 'review hold' in unsettled(), 'a job that waits for its review allows the return'
        ks('site', 'reconcile')
        ks('job', 'ack', job['id'])
    else:
        ks('site', 'reconcile')
    ks('site', 'reconcile')
    _, now, _, waiting = record(site)
    if waiting:
        ks('site', 'discard', site.domain, '--candidate=' + waiting[1])
    saved = how != 'restart' and bool(job) and bool(query("select 1 from jobs where request_id=? and operation='site.env' and finished_at is not null", job['id']))
    if how != 'restart':
        if saved:
            lab.note(name, value)
        elif job:
            assert job['state'] in ('failed', 'review'), (at, job)
    if how == 'save':
        assert now == rev and bool(job and job['state'] == 'succeeded') == saved, (at, job, rev, now)
    else:
        switched = now != rev
        assert now in (rev, rev + 1), (at, rev, now)
        if switched:
            lab.applied()
        if job:
            assert (job['state'] in ('succeeded', 'switched')) == switched, (at, job, rev, now)
        if how == 'joined' and job:
            stages = {s['id']: s['state'] for s in web.call('GET', 'jobs/' + job['id'])[1].get('stages', [])}
            if stages:
                assert (stages['save'] == 'done') == saved and (stages['restart'] == 'done') == switched, (at, stages, saved, switched)
            else:
                # Its choices are erased and the journal never got any, so
                # nothing tells that a restart was wanted.
                assert not saved and job['state'] == 'failed', (at, job)
    print('     write %3d: %s' % (at, '%s/%s%s' % (job['state'], job['resultCode'], '' if how != 'joined' or stages else ', no stages') if job else 'not accepted'), flush=True)
    lab.check()
    agree(site, 'php', ('/', {'': '%d|/app|public' % lab.release}))
    if lab.pending:
        lab.restart()


if __name__ == '__main__':
    if sys.argv[1] == 'kill':
        kills(int(sys.argv[2]), *sys.argv[3:])
    else:
        {'plain': plain, 'changes': changes, 'rollback': rollback, 'waiting': waiting}[sys.argv[1]]()
    print('RETURN-OK')
