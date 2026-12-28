# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. CI sends
# versions, as sshd starts the program for it. The guest has no SSH service: that
# part is in ../ci-keys.sh.
#   pushes.py steps    the switch off and on, failures, lost connections, two
#                      pushes at once, the dashboard beside CI, a stopped key and
#                      a staging copy without a backup
#   pushes.py staging  only the staging copy
#   pushes.py kill N   kill the agent at every 4th write of a push, from N
#   pushes.py copy N   the same for a push to a staging copy, which has no backup
import base64
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from files import *

COMMIT = 'c' * 40
TOOL = (LAB / 'extra/glueful').read_text()
SECRET_OUTPUT = 'output-that-stays-here'
# Composer writes it last. CI sends a complete vendor folder.
BUILT = {'vendor/composer/installed.php': "<?php return ['versions' => ['acme/tool' => ['version' => '1.0.0.0']]];\n"}
NO_BACKUP = 'Keelstead makes no backup of a staging copy. If a migration fails halfway, its database stays as it is then.'
BEGAN = {'command_failed', 'not_switched'}


def tool(name, body):
    text = TOOL.replace("    case '%s':\n" % name, "    case '%s':\n        %s\n" % (name, body), 1)
    assert text != TOOL
    return {'glueful': text}


def pushed(n):
    """One more migration, so that Keelstead has something new to run."""
    return {**BUILT, 'database/migrations/%03d_more.php' % n: "<?php return 'create table more%d(a int)';\n" % n}


class CI:
    def __init__(self, domain):
        blob = b''.join(len(p).to_bytes(4, 'big') + p for p in (b'ssh-ed25519', os.urandom(32)))
        self.line = 'ssh-ed25519 ' + base64.b64encode(blob).decode()
        self.id = hashlib.sha256(blob).hexdigest()
        out = subprocess.run(['keelstead', 'ci', 'key', domain, '--local'], input=self.line, capture_output=True, text=True)
        assert out.returncode == 0, out.stderr
        self.command = re.search(r'command="([^"]+)"', out.stdout)[1].split()

    def start(self, request, stdin=subprocess.DEVNULL):
        return subprocess.Popen(self.command, stdin=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True,
                                env={'PATH': '/usr/bin:/bin', 'SSH_ORIGINAL_COMMAND': request})

    def ask(self, request='status'):
        p = self.start(request)
        out, err = p.communicate(timeout=60)
        assert p.returncode == 0, (request, err)
        return json.loads(out)

    def begin(self, data):
        """The files are complete when this returns, and the connection is open."""
        size, digest = len(data), hashlib.sha256(data).hexdigest()
        request = 'deploy-files %d %s %d %s' % (self.ask()['revision'], COMMIT, size, digest)
        p = self.start(request, subprocess.PIPE)
        try:
            p.stdin.write(data)
            p.stdin.close()
        except BrokenPipeError:
            pass # Refused before the first byte.
        p.stdin = None
        return p

    def push(self, data):
        return self.end(self.begin(data))

    def online(self, data):
        got, lines = self.push(data)
        assert isinstance(got, dict), (got, lines, self.last())
        return got, lines

    def end(self, p):
        out, err = p.communicate(timeout=600)
        err = err.decode()
        for private in (MIGRATE, SYNC, CACHE, SECRET_OUTPUT, '/srv/', '/var/lib'):
            assert private not in err and private not in out.decode(), err
        steps = [l[11:] for l in err.splitlines() if l.startswith('Keelstead: ')]
        reasons = [l for l in err.splitlines() if re.match(r'[a-z_]+: ', l)]
        assert len(reasons) == (p.returncode != 0) and len(steps) + len(reasons) == len(err.splitlines()), (p.returncode, err)
        return json.loads(out) if p.returncode == 0 else reasons[0].split(':')[0], steps

    def last(self, state=None, limit=120):
        end = time.time() + limit
        while True:
            last = self.ask()['last']
            if last['state'] == state or state is None or time.time() > end:
                assert state is None or last['state'] == state, (state, last)
                return last
            time.sleep(.3)


def shown(web, env):
    status, page = web.call('GET', 'environments/%s/ci/access' % env)
    assert status == 200, (status, page)
    return page


def new_site(web, domain):
    env = small(web, domain, web.zipped('shop.zip', changed('a'), writableFolders=WRITABLE))
    page(domain, '/visit')
    return env, CI(domain)


def backups():
    return len({p.parent for p in pathlib.Path('/var/lib/keelstead/backups').glob('[!.]*/*.age')})


def reads(process, text):
    """Follow what CI prints until this line."""
    for line in process.stderr:
        if text in line.decode():
            return
    raise SystemExit('FAIL never printed: ' + text)


def steps(web):
    image = neighbor(web)
    before = untouched(image)
    env, ci = new_site(web, 'push.test')
    count = backups()
    got, lines = ci.online(changed('b', pushed(1)))
    assert got['commands'] == 'ci_skipped_commands' and got['revision'] == 2 and got['commit'] == COMMIT and backups() == count, got
    shows('push.test', release='b', templates=['a'], visits=1)
    assert lines[-1] == 'The new version is online.' and not any('ackup' in l for l in lines), lines
    ok('switch off: the files go online, the cache command ran, no data command and no backup')

    act(web, 'ci-commands-on', env)
    data = changed('c', pushed(2))
    got, lines = ci.online(data)
    assert 'commands' not in got and got['revision'] == 3 and backups() == count + 1, (got, backups(), count)
    shows('push.test', release='c', templates=['a', 'c'], visits=1)
    wanted = ['Makes a backup.', 'The backup is complete.', 'Command 1 of 2 finished.', 'Command 2 of 2 finished.', 'The new version is online.']
    assert [l for l in lines if l in wanted] == wanted, lines
    last = shown(web, env)['last']
    status, job = web.call('GET', 'jobs/' + last['jobId'])
    assert status == 200 and last['state'] == 'done' and job['push'] == last and job['source'] == 'ci' and job['state'] == 'succeeded', (last, job)
    ok('switch on: a backup, the migration and the other command, then online. CI printed each step')

    got, lines = ci.push(data)
    assert got == 'needs_operator' and lines[-1] == 'The exact reason is commands_finished.' and backups() == count + 1, (got, lines)
    last = shown(web, env)['last']
    assert (last['reason'], last['code'], last['command']) == ('needs_operator', 'commands_finished', MIGRATE), last
    shows('push.test', release='c', templates=['a', 'c'])
    ok('the same version again: refused before anything, and the page names the command')

    got, lines = ci.push(changed('d', {**pushed(3), **tool('migrate:run', "fwrite(STDERR, '%s'); exit(3);" % SECRET_OUTPUT)}))
    last = shown(web, env)['last']
    assert got == 'command_failed' and (last['code'], last['command']) == ('command_failed', MIGRATE) and SECRET_OUTPUT not in json.dumps(last), (got, last)
    shows('push.test', release='c', templates=['a', 'c'])
    got, lines = ci.push(changed('d', pushed(3)))
    assert got == 'needs_operator' and lines[-1] == 'The exact reason is migration_doubt.', (got, lines)
    act(web, 'update', env, {'preparedId': web.zipped('shop.zip', changed('d', pushed(3)), env)['id'], 'backup': True})
    shows('push.test', release='d', templates=['a', 'c', 'd'], visits=1)
    ok('a failed migration: the earlier version stays, the next push waits for the owner, who goes on in the dashboard')

    broken = "<?php\nif ($_SERVER['REQUEST_URI'] === '/health') {\n    http_response_code(500);\n    exit;\n}\n"
    got, _ = ci.push(changed('x', {**pushed(4), 'public/index.php': broken}))
    assert got == 'start_failed' and page('push.test')['templates'] == ['a', 'c', 'd'], got
    got, _ = ci.push(changed('x', {**pushed(4), **tool('extensions:cache', "exit(2);")}))
    last = shown(web, env)['last']
    assert got == 'start_failed' and last['command'] == CACHE and page('push.test')['templates'] == ['a', 'c', 'd'], (got, last)
    ok('a version that does not start, and a failed file command: no data command ran')

    # The connection is lost while the job works.
    slow = tool('migrate:run', 'sleep(8);')
    for how, release in (('closed', 'e'), ('hung up', 'f'), ('killed', 'g')):
        key = str(uuid.uuid4())
        restart = web.review('restart', env, {}, {}, key)
        p = ci.begin(changed(release, {**pushed({'e': 5, 'f': 6, 'g': 7}[release]), **slow}))
        reads(p, 'passed its checks')
        if how == 'closed':
            p.stdout.close()
            p.stderr.close()
        else:
            os.killpg(p.pid, signal.SIGHUP if how == 'hung up' else signal.SIGKILL)
        assert ci.last()['state'] == 'running'
        busy = ci.begin(changed('z', BUILT))
        assert ci.end(busy)[0] == 'busy'
        status, body = web.call('POST', 'environments/%s/restart' % env, restart, key)
        assert status == 409 and body['code'] in ('change_pending', 'stale_plan'), (status, body)
        done = ci.last('done')
        got = shows('push.test', release=release, visits=1)
        assert got['templates'][-1] == release and got['templates'].count(release) == 1 and ci.ask()['job'] == done['job'], (got, done)
        if how != 'killed':
            p.wait(20)
        ok('connection %s during the migration: the job ended alone, status knows, and nothing else could begin' % how)
    # And before: during the transfer, and during the check.
    data = changed('h', pushed(8))
    kept, revision = ci.last()['id'], ci.ask()['revision']
    p = ci.start('deploy-files %d %s %d %s' % (revision, COMMIT, len(data), hashlib.sha256(data).hexdigest()), subprocess.PIPE)
    p.stdin.write(data[:len(data) // 2])
    p.stdin.flush()
    time.sleep(1)
    p.stdin.close()
    p.stdin = None
    assert ci.end(p)[0] == 'archive_refused' and ci.last()['id'] == kept
    p = ci.begin(data)
    p.stdout.close()
    p.stderr.close()
    steady('the files arrive', lambda: ci.last()['id'] != kept)
    ci.last('done')
    shows('push.test', release='h', visits=1)
    ok('connection lost in the transfer: nothing. Lost before the check: the version went online')

    # Two keys at the same moment.
    other = CI('push.test')
    both = [k.begin(changed(r, pushed(9))) for k, r in ((ci, 'i'), (other, 'j'))]
    results = [k.end(p)[0] for k, p in zip((ci, other), both)]
    won = [r for r in results if isinstance(r, dict)]
    assert len(won) == 1 and {r for r in results if not isinstance(r, dict)} <= {'busy', 'old_revision'}, results
    release = 'ij'[results.index(won[0])]
    shows('push.test', release=release, visits=1)
    ok('two pushes at once: one version is online, the other key heard ' + str([r for r in results if r not in won]))

    # A dashboard deployment first, then CI.
    check = web.zipped('shop.zip', changed('k', {**pushed(10), **tool('migrate:run', 'sleep(15);')}), env)
    result = []
    owner = threading.Thread(target=lambda: result.append(web.submit('update', env, {'preparedId': check['id'], 'backup': True}, {}, 0)[1]))
    owner.start()
    steady('the job of the owner', lambda: query("select 1 from jobs where finished_at is null"))
    got, _ = ci.push(changed('l', pushed(11)))
    owner.join()
    assert got in ('busy', 'old_revision') and result[0]['state'] == 'succeeded', (got, result)
    shows('push.test', release='k', visits=1)
    ok('a deployment of the owner goes on beside a push, which heard ' + got)

    # Stopped during the migration. It ends, and nothing else begins.
    p = ci.begin(changed('m', {**pushed(12), **slow}))
    reads(p, 'passed its checks')
    time.sleep(2)
    status, body = web.call('POST', 'environments/%s/ci/stop' % env, {'keyId': ci.id})
    assert status in (200, 204), (status, body)
    got, lines = ci.end(p)
    last = shown(web, env)['last']
    assert got == 'not_switched' and last['code'] == 'stopped_key', (got, last)
    state = shows('push.test', release='k', visits=1)
    assert 'm' not in state['templates'] and not record(Site('push.test'))[3], state
    ok('a key stopped during the migration: it ended, no other command began, nothing went online')
    assert untouched(image) == before, (before, untouched(image))

    staging(web)


def sql(env, text):
    """Ask the database of a site. A copy records the name of the one it is for."""
    [[database]] = query("""select coalesce(n.name,'ks_'||replace(d.id,'-','')) from databases d
 left join database_names n on n.database_id=d.id where d.site_id=?""", env)
    return run('runuser', '-u', 'postgres', '--', 'psql', '-XAtd', database, '-c', text).stdout.strip()


def moved(env, n):
    """Migration n left its row in the database of this site."""
    return sql(env, "select count(*) from done where name='%03d_more.php'" % n)


def halfway(env):
    return sql(env, "select count(*) from pg_tables where tablename='halfway'")


def new_copy(web, live):
    """A staging copy that is online, with a key of its own."""
    act(web, 'stage-prepare', live, {'stageDomain': 'stage.test'})
    status, body = web.call('GET', 'environments/%s/staging' % live)
    act(web, 'stage-create', live, {'stageDomain': 'stage.test', 'baselineId': body['baselineId']})
    stage = Site('stage.test').id()
    act(web, 'stage-launch', stage, {'preparedId': web.zipped('shop.zip', changed('a'), live)['id']})
    act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    return stage, CI('stage.test')


def staging(web):
    live = small(web, 'live.test', web.zipped('shop.zip', changed('a'), writableFolders=WRITABLE))
    act(web, 'ci-commands-on', live)
    stage, copy = new_copy(web, live)
    assert sql(live, 'select current_database()') != sql(stage, 'select current_database()')
    count, runs = backups(), page('stage.test')['templates']
    production = page('live.test')
    before = moved(live, 1)
    access = shown(web, stage)
    assert not access['runCommands'] and access['noBackup'] == NO_BACKUP and shown(web, live)['runCommands'], access
    got, lines = copy.online(changed('s', pushed(1)))
    assert got['commands'] == 'ci_skipped_commands' and moved(stage, 1) == '0' and NO_BACKUP not in lines, (got, lines)
    shows('stage.test', release='s', templates=runs)
    ok('a new staging copy starts with its switch off, though that of production is on')

    status, plan = web.call('POST', 'environments/%s/ci-commands-on/preview' % stage, {})
    assert status == 200 and plan['noBackup'] == NO_BACKUP and 'password' in plan['requires'], (status, plan)
    act(web, 'ci-commands-on', stage)
    got, lines = copy.online(changed('t', pushed(2)))
    said = [l for l in lines if 'ackup' in l or l.startswith('Starts')]
    assert 'commands' not in got and moved(stage, 2) == '1' and said == [NO_BACKUP, 'Starts the new version. The earlier one stays online.'], (got, lines)
    assert lines[-1] == 'The new version is online.', lines
    shows('stage.test', release='t', templates=runs + ['t'])
    last = shown(web, stage)['last']
    status, job = web.call('GET', 'jobs/' + last['jobId'])
    assert last['noBackup'] == NO_BACKUP and job['push'] == last, (last, job)
    ok('switch on: the commands ran in the copy, and the page, the job and CI say that there is no backup')

    # It changes a table and then fails, as a migration does that stops halfway.
    got, lines = copy.push(changed('u', {**pushed(3), **tool('migrate:run', "database()->exec('create table halfway(a int)'); exit(3);")}))
    last = shown(web, stage)['last']
    assert got == 'command_failed' and (last['code'], last['command']) == ('command_failed', MIGRATE), (got, last)
    assert halfway(stage) == '1', 'the copy did not keep what the migration changed'
    shows('stage.test', release='t', templates=runs + ['t'])
    got, lines = copy.push(changed('u', pushed(3)))
    assert got == 'needs_operator' and lines[-1] == 'The exact reason is migration_doubt.', (got, lines)
    assert halfway(live) == '0' and page('live.test') == {**production, 'visits': page('live.test')['visits']}, page('live.test')
    assert [moved(live, n) for n in (1, 2, 3)] == [before, '0', '0'] and backups() == count, backups()
    ok('a failed migration in the copy: its earlier version stays, and production and its database are untouched')

    # The owner promotes the version that CI tested.
    act(web, 'stage-promote', live, {}, {'schemaUnchanged': True})
    assert backups() == count + 1 and moved(live, 2) == '1' and moved(live, 3) == '0', backups()
    shows('live.test', release='t')
    assert shown(web, live)['runCommands'] and shown(web, stage)['runCommands']
    ok('the promotion takes only the files: production made its backup and ran its own commands on its own data')

    act(web, 'stage-retire', stage, {}, {'consent': True})
    p = copy.start('status')
    out, err = p.communicate(timeout=60)
    assert p.returncode and not out and b'CI request failed' in err, (out, err)
    assert shown(web, live)['runCommands'] and page('live.test')['release'] == 't'
    ok('after the copy was deleted, its key does nothing, and production keeps its switch')


def deploy(web, env, check, copy):
    """The owner deploys files in the dashboard."""
    if not copy:
        act(web, 'update', env, {'preparedId': check, 'backup': True})
        return
    act(web, 'stage-launch', env, {'preparedId': check})
    act(web, 'stage-activate', env, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})


def killed_pushes(web, first, copy=False):
    image = neighbor(web)
    before = untouched(image)
    if copy:
        domain, live = 'stage.test', small(web, 'live.test', web.zipped('shop.zip', changed('a'), writableFolders=WRITABLE))
        env, ci = new_copy(web, live)
        page(domain, '/visit')
        production, saved = page('live.test'), backups()
        rows = sql(live, 'select count(*) from done')
    else:
        domain = 'push.test'
        env, ci = new_site(web, domain)
    act(web, 'ci-commands-on', env)
    now, at, hits, counts = 'a', first + 1, 0, {}
    while True:
        new = 'r%d' % at
        data = changed(new, pushed(at))
        had = page(domain)['templates']
        killer = kill.Killer(at)
        got, lines = ci.push(data)
        assert not copy or not any('ackup' in l for l in lines if l != NO_BACKUP), (at, lines)
        dead = killer.stop()
        web.ready()
        hits += dead
        last = shown(web, env)['last']
        reason = 'done' if isinstance(got, dict) else got
        counts['CI heard ' + reason] = counts.get('CI heard ' + reason, 0) + 1
        for _ in range(300):
            if not query('select 1 from jobs where finished_at is null'):
                break
            time.sleep(.2)
        assert last['state'] == ('done' if reason == 'done' else 'failed') and last.get('reason', 'done') == reason, (at, got, last)
        assert ci.last()['state'] == last['state'], (at, last)
        now = new if reason == 'done' else now
        if last.get('jobId'):
            # The owner confirms what waits for a look, as after any other job.
            status, job = web.call('GET', 'jobs/' + last['jobId'])
            assert status == 200, (at, job)
            settle(job, counts)
        ks('site', 'reconcile')
        state = shows(domain, release=now, visits=1, logged=1)
        ran = state['templates'][len(had):]
        # Nothing ran twice, and the reason is true about the data.
        assert state['templates'][:len(had)] == had and ran in ([], [new]), (at, had, state)
        done = moved(env, at) == '1'
        assert reason == 'done' and ran and done or reason in BEGAN or reason != 'done' and not ran and not done, (at, reason, last, ran, done)
        waiting = record(Site(domain))[3]
        if waiting:
            counts['left private'] = counts.get('left private', 0) + 1
            assert reason == 'not_switched', (at, last)
            ks('site', 'discard', domain, '--candidate=' + waiting[1])
        if reason != 'done' and dead:
            # The second run of the workflow, with the same files.
            again, lines = ci.push(data)
            code = shown(web, env)['last'].get('code', '')
            print('     %d %s/%s, then %s %s' % (at, reason, last.get('code'), again if isinstance(again, str) else 'done', code), flush=True)
            if reason in BEGAN:
                assert isinstance(again, dict) or again == 'needs_operator' and code in ('commands_finished', 'migration_doubt'), (at, again, code)
            else:
                assert isinstance(again, dict), (at, reason, again, lines)
            if isinstance(again, dict):
                now = new
            else:
                deploy(web, env, web.zipped('shop.zip', data, live if copy else env)['id'], copy)
                now = new
            shows(domain, release=now, visits=1, logged=1)
        [mounts] = folders(env)
        assert pathlib.Path(mounts['/app'][0], 'release.txt').read_text().strip() == now, (at, mounts)
        assert not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.command').stdout, at
        if not dead:
            assert reason == 'done', (at, got, last)
            break
        at += 4
    assert untouched(image) == before, (before, untouched(image))
    if copy:
        assert page('live.test') == production and backups() == saved and sql(live, 'select count(*) from done') == rows, page('live.test')
        assert not query("select 1 from planned_stages p join ci_files f on f.id=p.change_id where p.stage='backup'")
    print('     ' + '\n     '.join('%s: %d' % i for i in sorted(counts.items())), flush=True)
    assert hits > 5, hits
    ok('agent killed at %d writes from write %d of a push%s: every reason was true, and no command ran twice by itself' % (hits, first + 1, ' to a staging copy' if copy else ''))


def main():
    sites.interrupted = lambda _: None
    install('overlay2', True)
    listen(5015, Large)
    offer('8.5')
    web = setup.operator = Console()
    if sys.argv[1] in ('kill', 'copy'):
        killed_pushes(web, int(sys.argv[2]), sys.argv[1] == 'copy')
    elif sys.argv[1] == 'staging':
        staging(web)
    else:
        steps(web)
    ks('site', 'reconcile')
    ks('doctor')
    print('PUSHES-OK')


if __name__ == '__main__':
    main()
