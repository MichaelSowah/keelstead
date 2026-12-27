# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Saved
# commands as the dashboard sends them, with real containers and databases.
#   commands.py plain    a small PHP project: setup, update, terminal, private
#                        site and Put online, staging and promotion, CI
#   commands.py laravel  the same preset for a real Laravel application
#   commands.py stops    commands that fail, hang or are missing, a stop of the
#                        agent and of Docker
#   commands.py cron     a job every minute and a worker with its own command,
#                        through a deployment, a rollback and a stop of the agent
#   commands.py registry the same project with images that only a login may
#                        pull: setup, update, promotion and an ended token
#   commands.py kill N   kill the agent at every 4th write, starting at N
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent))
import setup
import sites
from setup import *

MIGRATE = 'php /app/tool.php migrate'
FIRST, SECOND = 'php /app/tool.php note first', 'php /app/tool.php note "second word"'


# A line of output with the value of a secret variable is hidden as a whole, so
# only one variable is secret here.
VALUES = [{**v, 'secret': v['name'] == 'MAIL_PASSWORD'} for v in FORM['variables']]


def line(text, limit=5):
    return {'text': text, 'limit': limit}


def chosen(*lines, migration=MIGRATE):
    return {'migration': migration and line(migration, 15), 'commands': [line(x) for x in lines]}


def confirmed(web, path, env, op, plan, body, wanted):
    """Send a reviewed request, first without the password that it needs."""
    key = str(uuid.uuid4())
    if 'password' in wanted:
        status, reply = web.call('POST', path, body, str(uuid.uuid4()))
        assert status == 403 and reply['code'] == 'reauth_required', (status, reply)
        status, reply = web.call('POST', 'reauth', {'environmentId': env, 'operation': op, 'planDigest': plan['planDigest'], 'password': web.password}, key)
        assert status == 204, (status, reply)
    status, reply = web.call('POST', path, body, key)
    assert status in (200, 202), (status, reply)
    job = ended(web, reply['jobId'])
    # The browser lost the answer and asks again.
    status, again = web.call('POST', path, body, key)
    assert status in (200, 202) and again['jobId'] == reply['jobId'], (status, again)
    return job


def make(web, domain, tag, commands, **change):
    if private(domain):
        change = {**change, 'access': 'private', 'address': domain, 'domain': None}
    form = {**FORM, 'preset': 'generic php', 'healthPath': '/health', 'encryptionKey': None, 'migrate': False, 'workers': 0, 'scheduler': False, 'dailyBackup': '',
            'variables': VALUES, 'domain': domain, 'image': REPOSITORY + ':' + tag, 'digest': lookup(web, tag), 'commandSet': commands, **change}
    status, plan = web.call('POST', 'environments/setup/preview', {k: v for k, v in form.items() if v is not None})
    assert status == 200 and plan['requires'] == ['password'], (status, plan)
    assert [c['words'][0] for c in plan['commands']] == ['php'] * len(plan['commands']) and plan['commands'], plan
    body = {'draftId': plan['draftId'], 'planDigest': plan['planDigest']}
    return plan['environmentId'], confirmed(web, 'environments/setup', plan['environmentId'], 'setup', plan, body, plan['requires'])


def save(web, env, commands):
    path = 'environments/%s/commands-save' % env
    status, plan = web.call('POST', path + '/preview', {'commandSet': commands})
    assert status == 200 and plan['requires'] == ['password'], (status, plan)
    body = {'commandSet': commands, 'expectedRevision': plan.get('revision', 0), 'planDigest': plan['planDigest']}
    job = confirmed(web, path, env, 'commands-save', plan, body, plan['requires'])
    assert job['state'] == 'succeeded', job
    return plan


def saved(web, env):
    status, got = web.call('GET', 'environments/%s/commands' % env)
    assert status == 200, (status, got)
    return got


def runs(env):
    [[name]] = query("select coalesce(n.name,'ks_'||replace(d.id,'-','')) from databases d left join database_names n on n.database_id=d.id where d.site_id=?", env)
    if 'runs' not in tables(name):
        return []
    text = admin("select concat(line,'|',version,'|',who,'|',place) from runs order by id", name)
    return [tuple(x.split('|')) for x in text.splitlines()]


def lines(rows):
    return [r[0] for r in rows]


def page(domain):
    code, body = get(domain, '/')
    assert code == 200, (code, body[-600:])
    return json.loads(body)['release']


def states(job):
    return [c['state'] for c in job.get('commands') or []]


def update(web, env, tag, at=0, **more):
    return web.submit('update', env, {'digest': lookup(web, tag), 'label': tag, 'backup': True, **more}, {}, at)


def tidy(domain):
    """No command container, no waiting version and no value where it must not be."""
    left = run('docker', 'ps', '-a', '--format', '{{.Names}} {{.Labels}}', '--filter', 'label=dev.keelstead.command').stdout
    assert not left, left
    assert not record(Site(domain))[3], 'a version still waits'
    assert not query("select 1 from jobs where finished_at is null")
    silent()


def owners(rows):
    """Only the migration is the owner of the tables, and only it is alone."""
    owner, app = {r[2] for r in rows if r[0] == 'migrate'}, {r[2] for r in rows if r[0] != 'migrate'}
    assert len(owner) == 1 and len(app) == 1 and owner != app, rows
    assert {r[3] for r in rows if r[0] == 'migrate'} == {'alone'} and {r[3] for r in rows if r[0] != 'migrate'} == {'network'}, rows


def plain(web):
    env, job = make(web, 'plain.test', 'tool-1', chosen(FIRST, SECOND))
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 3, job
    rows = runs(env)
    assert lines(rows) == ['migrate', 'note first', 'note second word'] and {r[1] for r in rows} == {'1'}, rows
    owners(rows)
    for c in job['commands']:
        assert c['exitCode'] == 0 and 'end' in c['output'] and ' as 65532' in c['output'] and '[redacted]' in c['output'] and SECRET not in c['output'] and 'duration' in c, c
    assert [c['position'] for c in job['commands']] == [0, 1, 2] and job['commands'][0]['migration'], job
    tidy('plain.test')
    got = saved(web, env)
    assert (got['set'], got['approved'], got['commands'][1]['words'][-1], got['migration']['missing']) == (1, True, 'second word', False), got
    ok('one form: the migration as owner without a network, two commands as the application, each once')

    _, job = update(web, env, 'tool-2')
    assert job['state'] == 'succeeded' and job['safetyBackup'] and states(job) == ['done'] * 3 and page('plain.test') == '2', job
    assert len(runs(env)) == 6, runs(env)
    _, job = update(web, env, 'tool-3', omit=[0, 2])
    assert job['state'] == 'succeeded' and states(job) == ['skipped', 'done', 'skipped'], job
    assert lines(runs(env))[6:] == ['note first'] and page('plain.test') == '3'
    for op in ['restart', 'rollback']:
        _, job = web.submit(op, env, {}, {}, 0)
        assert job['state'] == 'succeeded', job
    web.submit('memory', env, {'memoryMiB': 300}, {}, 0)
    replace(web, env, 'MAIL_PASSWORD', SECRET + '2')
    _, job = web.submit('restart', env, {}, {}, 0)
    assert job['state'] == 'succeeded' and len(runs(env)) == 7 and page('plain.test') == '2', job
    ok('an update runs them, some can be left out; restart, rollback, memory and variables run none')

    # The terminal shows the words and saves exactly what it showed.
    args = ['site', 'commands', 'set', 'plain.test', '--migration=' + MIGRATE, '--limit=20', '--command=' + SECOND]
    shown = ks(*args)
    token = re.search(r'--confirm=(\S+)', shown)[1]
    refused('changed since the preview', *args[:-1], '--command=' + FIRST, '--confirm=' + token)
    assert 'Version 2 saved' in ks(*args, '--confirm=' + token) and '"second word"' in ks('site', 'commands', 'show', 'plain.test')
    assert len(runs(env)) == 7, 'saving ran something'
    save(web, env, chosen(SECOND, 'php8 nothing'))
    got = saved(web, env)
    assert got['set'] == 3 and [c['missing'] for c in got['commands']] == [False, True], got
    save(web, env, chosen(SECOND))
    ok('saving asks for the password, runs nothing and names a program that is missing')

    # Staging starts with these commands. Three versions there, one promotion.
    rev = record(Site('plain.test'))[1]
    base = field(ks('site', 'clone', 'plain.test', 'stage.test', '--prepare', '--expected-revision=%d' % rev), 'Baseline')
    ks('site', 'clone', 'plain.test', 'stage.test', '--allocate=' + base)
    ks('site', 'authorize', 'stage.test', '--repository=' + REPO)
    sid = Site('stage.test').id()
    assert saved(web, sid)['approved'] and len(saved(web, sid)['commands']) == 1
    before = runs(env)
    for tag in ['tool-2', 'tool-1', 'tool-3']:
        _, job = web.submit('stage-launch', sid, {'digest': lookup(web, tag)}, {}, 0)
        assert job['state'] == 'succeeded', (tag, job)
        waiting = record(Site('stage.test'))[3][1]
        _, job = web.submit('stage-activate', sid, {'candidateId': waiting, 'visibility': 'local'}, {}, 0)
        assert job['state'] == 'succeeded' and states(job) == ['done'] * 2, (tag, job)
    assert lines(runs(sid)) == ['migrate', 'note second word'] * 3 and runs(env) == before, (runs(sid), runs(env))
    # A change that staging never ran cannot reach production.
    save(web, env, chosen(SECOND, migration=MIGRATE + ' again'))
    assert denied(web, env, 'stage-promote', {}) == 'migration_untested'
    save(web, env, chosen(SECOND))
    _, job = web.submit('stage-promote', env, {}, {'schemaUnchanged': True}, 0)
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 2, job
    assert lines(runs(env)[len(before):]) == ['migrate', 'note second word'] and page('plain.test') == '3', runs(env)
    owners(runs(env))
    tidy('plain.test')
    ok('three deployments in staging, one promotion: production ran its own commands once, and only the tested migration')

    # A deployment of the terminal or of CI runs none, and says so.
    count = len(runs(env))
    # Any 32 bytes are a public key. Nobody signs in with it here.
    kind = b'ssh-ed25519'
    public = b''.join(len(x).to_bytes(4, 'big') + x for x in [kind, os.urandom(32)])
    grant = ks('ci', 'key', 'plain.test', '--public' if query("select mode from route_changes where site_id=? and committed=1 order by revision desc limit 1", env) == [('public',)] else '--local', input='ssh-ed25519 ' + base64.b64encode(public).decode())
    forced = re.search(r'command="/usr/local/bin/keelstead (.*?)"', grant)[1].split()
    answer = json.loads(run('keelstead', *forced, env={**os.environ, 'SSH_ORIGINAL_COMMAND': 'deploy %d %s@%s' % (record(Site('plain.test'))[1], REPOSITORY, lookup(web, 'tool-1'))}).stdout.splitlines()[-1])
    assert answer['commands'] == 'ci_skipped_commands' and len(runs(env)) == count and page('plain.test') == '1', answer
    assert web.call('GET', 'environments/' + env)[1]['ci_skipped_commands'] and saved(web, env)['ci_skipped_commands']
    assert web.call('GET', 'environments/%s/ci' % env)[1]['items'][0]['code'] == 'ci_skipped_commands'
    ok('CI ran none, and its answer, its history and the site say so')

    if (LAB / 'caddy').exists():
        name = reserve(web)
        hid, job = make(web, name, 'tool-1', chosen(FIRST, SECOND))
        assert job['state'] == 'succeeded' and states(job) == ['done'] * 3 and len(runs(hid)) == 3, job
        assert page(name) == '1'
        save(web, hid, chosen(FIRST))
        status, plan = web.call('POST', 'environments/%s/publish/preview' % hid, {'domain': 'now.test'})
        assert status == 200 and plan['requires'] == [] and plan['commandsChanged'], (status, plan)
        body = {'domain': 'now.test', 'expectedRevision': plan['revision'], 'planDigest': plan['planDigest']}
        job = confirmed(web, 'environments/%s/publish' % hid, hid, 'publish', plan, body, [])
        assert job['state'] == 'succeeded' and lines(runs(hid)) == ['migrate', 'note first', 'note second word'] and page('now.test') == '1', (job, runs(hid))
        tidy('now.test')
        ok('Put online runs no command again, also after a lost answer and a repeated request')


def laravel(web):
    env, made = make(web, 'shop.test', 'one', {'migration': line('php artisan migrate --force', 15), 'commands': [line('php artisan view:clear'), line('php artisan migrate:status')]},
                     preset='laravel', healthPath='/up', encryptionKey={'mode': 'generate'}, workers=1, scheduler=True, dailyBackup='02:00',
                     variables=VALUES + [{'name': 'VIEW_COMPILED_PATH', 'value': '/tmp', 'secret': False}])
    assert made['state'] == 'succeeded' and states(made) == ['done'] * 3, made
    assert 'create_notes' in made['commands'][0]['output'] or 'notes' in made['commands'][0]['output'], made
    got = works('shop.test', env)
    print('     Laravel %(laravel)s on PHP %(php)s, database driver %(driver)s' % got, flush=True)
    ok('Laravel from one form with its preset migration')
    _, job = update(web, env, 'two')
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 3 and job['safetyBackup'], job
    after = works('shop.test', env, '2', True)
    assert after['migrations'] == got['migrations'] + 1 and after['key'] == got['key'], after
    _, job = update(web, env, 'broken')
    assert (job['state'], job['resultCode'], states(job)) == ('failed', 'command_failed', ['command_failed', 'skipped', 'skipped']) and job['safetyBackup'], job
    assert 'broken on purpose' in job['commands'][0]['output'] and SECRET not in job['commands'][0]['output'], job
    works('shop.test', env, '2', True)
    tidy('shop.test')
    ok('an update migrates; a broken migration keeps the version online and shows why')
    status, plan = web.call('POST', 'environments/%s/update/preview' % env, {'digest': lookup(web, 'two'), 'backup': True})
    assert status == 200 and plan['requires'] == ['password'] and plan['retryMigration'], (status, plan)
    ok('after the failed migration the next one asks for the password')

    # A Laravel site without saved commands keeps its own choice.
    old, job = create(web, 'old.test', 'one', workers=0, scheduler=False, dailyBackup='')
    assert job['state'] == 'succeeded' and not job.get('commands'), job
    assert offered(web, old) == 'ready'
    _, job = web.submit('update', old, {'digest': lookup(web, 'two'), 'label': 'two', 'backup': True, 'migrate': True}, {}, 0)
    assert job['state'] == 'succeeded' and state('old.test')['extra'], job
    ok('a Laravel site without saved commands migrates as before')


def begin(web, env, tag, **more):
    """Submit an update and return while it still runs."""
    selection, key = {'digest': lookup(web, tag), 'label': tag, 'backup': True, **more}, str(uuid.uuid4())
    body = web.review('update', env, selection, {}, key)
    status, reply = web.call('POST', 'environments/%s/update' % env, body, key)
    assert status in (200, 202), (status, reply)
    return reply['jobId']


def until(web, job, wanted, limit=90):
    for _ in range(limit * 5):
        try:
            status, got = web.call('GET', 'jobs/' + job)
        except OSError:
            status = 0
        if status == 200 and states(got) == wanted:
            return got
        time.sleep(.2)
    raise SystemExit('FAIL never %r: %r' % (wanted, got))


def stops(web):
    env, job = make(web, 'stops.test', 'tool-1', chosen(FIRST))
    assert job['state'] == 'succeeded', job

    def kept(job, code, found):
        assert (job['state'], job['resultCode'], states(job)) == ('failed', code, found) and job['safetyBackup'], (code, job)
        assert page('stops.test') == '1'
        tidy('stops.test')
    _, job = update(web, env, 'tool-broken')
    kept(job, 'command_failed', ['command_failed', 'skipped'])
    assert job['commands'][0]['exitCode'] == 3 and 'the migration broke' in job['commands'][0]['output'], job
    save(web, env, chosen(FIRST, 'php /app/tool.php fail', SECOND))
    _, job = update(web, env, 'tool-2')
    kept(job, 'command_failed', ['done', 'done', 'command_failed', 'skipped'])
    assert job['commands'][2]['exitCode'] == 7, job
    count = len(runs(env))
    save(web, env, chosen(FIRST, 'php8 missing'))
    _, job = update(web, env, 'tool-2')
    assert job['resultCode'] == 'program_missing' and 'program_missing' in states(job) and len(runs(env)) == count, (job, runs(env))
    ok('a failed migration, a failed command and a missing program keep the version online')

    sleeps = {'migration': None, 'commands': [line('php /app/tool.php sleep 300', 1), line(FIRST)]}
    save(web, env, sleeps)
    start = time.time()
    _, job = update(web, env, 'tool-2')
    kept(job, 'command_timeout', ['command_timeout', 'skipped'])
    assert 60 <= time.time() - start < 110, time.time() - start
    ok('a command that hangs ends at its limit')

    # The agent stops in the middle of a command, and then Docker does.
    save(web, env, {'migration': None, 'commands': [line('php /app/tool.php sleep 15'), line(FIRST)]})
    count = len(runs(env))
    job = begin(web, env, 'tool-2')
    until(web, job, ['running', 'waiting'])
    time.sleep(3)  # The record comes before the container.
    run('systemctl', 'kill', '-s', 'KILL', 'keelstead-agent')
    web.ready()
    got = ended(web, job)
    assert got['state'] == 'failed' and states(got) == ['done', 'skipped'] and got['commands'][0]['exitCode'] == 0 and 'end' in got['commands'][0]['output'], got
    assert lines(runs(env))[count:] == ['sleep 15'] and page('stops.test') == '1', runs(env)
    tidy('stops.test')
    print('     result after a stop of the agent:', got['resultCode'], flush=True)
    ok('a command outlives the agent, its result is recorded and nothing follows it')
    count = len(runs(env))
    job = begin(web, env, 'tool-3')
    until(web, job, ['running', 'waiting'])
    time.sleep(3)  # The record comes before the container.
    run('systemctl', 'kill', '-s', 'KILL', 'keelstead-agent', 'docker', 'containerd')
    run('bash', '-c', 'pkill -KILL containerd-shim; sleep 1; systemctl restart containerd docker')
    web.ready()
    got = ended(web, job)
    assert got['state'] == 'failed' and states(got)[1] == 'skipped' and states(got)[0] in ('command_unknown', 'command_failed'), got
    assert lines(runs(env))[count:] == ['sleep 15'], 'repeated by itself'
    print('     result after a stop of Docker:', got['resultCode'], states(got), flush=True)
    ks('site', 'reconcile')
    run('systemctl', 'restart', 'keelstead-agent')
    web.ready()
    time.sleep(3)
    assert lines(runs(env))[count:] == ['sleep 15'], 'repeated by itself'
    _, job = update(web, env, 'tool-2')
    assert job['state'] == 'succeeded' and page('stops.test') == '2', job
    tidy('stops.test')
    ok('after a stop of everything the result is not guessed, nothing repeats, and the next deployment works')


def change(web, env, op, choice, wanted=()):
    """One reviewed change of a job or a worker."""
    path = 'environments/%s/%s' % (env, op)
    status, plan = web.call('POST', path + '/preview', choice)
    assert status == 200 and plan['requires'] == list(wanted), (op, status, plan)
    body = {**choice, 'expectedRevision': plan.get('revision', 0), 'planDigest': plan['planDigest']}
    job = confirmed(web, path, env, op, plan, body, wanted)
    assert job['state'] == 'succeeded', (op, job)
    return plan


def jobs(web, env):
    status, got = web.call('GET', 'environments/%s/cron' % env)
    assert status == 200, (status, got)
    return got['jobs']


def history(web, env, job):
    status, got = web.call('GET', 'environments/%s/cron/%s/runs' % (env, job))
    assert status == 200, (status, got)
    return got['runs']


def wait(what, check, limit=130):
    for _ in range(limit * 5):
        try:
            got = check()
        except OSError:
            got = None
        if got:
            return got
        time.sleep(.2)
    raise SystemExit('FAIL never: ' + what)


def containers(env, role=''):
    out = run('docker', 'ps', '-a', '--no-trunc', '--format', '{{.ID}} {{.Label "dev.keelstead.role"}} {{.Status}}', '--filter', 'label=dev.keelstead.site=' + env).stdout
    return sorted(x.split()[0] for x in out.splitlines() if role in x)


def original(domain, env):
    """What another site must keep: its version, container, rows and files."""
    status = re.sub(r'(?m)^Uptime:.*\n', '', ks('site', 'status', domain))
    return record(Site(domain))[:3], containers(env), runs(env), status, page(domain)


def cron(web):
    kept, job = make(web, 'plain.test', 'tool-1', chosen(FIRST))
    assert job['state'] == 'succeeded', job
    before = original('plain.test', kept)
    env, job = make(web, 'cron.test', 'tool-1', {'migration': line(MIGRATE, 15), 'commands': []})
    assert job['state'] == 'succeeded', job

    # Saving asks for the password. The review shows the next runs.
    long, work = 'php /app/tool.php sleep 20', 'php /app/tool.php sleep 3600'
    form = {'name': 'Reports', 'schedule': '* * * * *', 'command': line(long, 2), 'on': True}
    plan = change(web, env, 'cron-save', {'cron': form}, ['password'])
    assert len(plan['cron']['next']) == 3, plan
    [got] = jobs(web, env)
    job = got['id']
    change(web, env, 'worker-save', {'group': 'mail', 'replicas': 1, 'definitionId': 'own', 'command': work, 'drainSeconds': 10}, ['password'])

    def worker():
        status, got = web.call('GET', 'environments/%s/processes' % env)
        assert status == 200, got
        [g] = [g for g in got['groups'] if g['group'] == 'mail']
        return g
    g = worker()
    assert g['definitionId'] == 'own' and g['command'][-1] == '3600' and not g.get('hidden') and g['running'] == 1, g
    ok('a job every minute and a worker with its own command, both with the password')

    def ticks():
        return [r for r in runs(env) if r[0] == 'sleep 20']

    def active():
        return next((r for r in history(web, env, job) if r['state'] == 'running'), None)

    def ended_run(run_id):
        return wait('the end of the run', lambda: next((r for r in history(web, env, job) if r['id'] == run_id and r['state'] != 'running'), None))
    wait('two runs by themselves', lambda: len([r for r in history(web, env, job) if r['state'] == 'ok']) == 2, 200)
    found = history(web, env, job)
    assert all(r['exitCode'] == 0 and 20 <= r['duration'] < 40 and 'end' in r['output'] and ' as 65532' in r['output'] and '[redacted]' in r['output'] and SECRET not in r['output'] for r in found if r['state'] == 'ok'), found
    assert len({r['start'][:16] for r in found}) == len(found) and ticks()[0][3] == 'network', (found, ticks())
    status, got = web.call('GET', 'environments/%s/logs?day=today&lines=100&source=cron' % env)
    assert status == 200 and '[Reports] end' in json.dumps(got) and SECRET not in json.dumps(got), (status, got)
    ok('the agent starts it each minute, once, and keeps the masked output')

    # A deployment waits for the run and nothing starts before it is over.
    r = wait('a run', active)
    _, done = update(web, env, 'tool-2')
    assert done['state'] == 'succeeded' and page('cron.test') == '2', done
    assert ended_run(r['id'])['state'] == 'ok', history(web, env, job)
    assert not jobs(web, env)[0]['running'] or active()['start'] > r['start'], history(web, env, job)
    wait('a run of the new version', lambda: ticks()[-1][1] == '2')
    assert worker()['running'] == 1 and runs(env) and [x for x in runs(env) if x[0] == 'sleep 3600'][-1][1] == '2', runs(env)
    ok('a deployment waits for the run; afterwards the job and the worker use the new version')

    # A rollback does not wait.
    r = wait('a run', active)
    start = time.time()
    _, done = web.submit('rollback', env, {}, {}, 0)
    assert done['state'] == 'succeeded' and page('cron.test') == '1', done
    got = ended_run(r['id'])
    assert (got['state'], got['reason']) == ('stopped', 'rollback') and time.time() - start < 60, (got, time.time() - start)
    wait('a run of the old version', lambda: ticks()[-1][1] == '1')
    assert [x for x in runs(env) if x[0] == 'sleep 3600'][-1][1] == '1', runs(env)
    ok('a rollback stops the run, and the job and the worker go back to the old version')

    # The agent dies during a run.
    ended_run(active()['id']) if active() else None
    r = wait('a run', active)
    time.sleep(3)
    count = len(ticks())
    run('systemctl', 'kill', '-s', 'KILL', 'keelstead-agent')
    web.ready()
    got = ended_run(r['id'])
    assert got['state'] == 'ok' and got['exitCode'] == 0 and len(ticks()) == count, (got, ticks())
    ok('a run outlives the agent, and its result is recorded')

    # Run now never starts a second one.
    r = wait('a run', active)
    status, got = web.call('POST', 'environments/%s/cron/run' % env, {'jobId': job}, str(uuid.uuid4()))
    assert status in (200, 202) and (got['state'], got['reason']) == ('skipped', 'overlap'), (status, got)
    status, got = web.call('POST', 'environments/%s/cron/stop' % env, {'jobId': job})
    assert status in (200, 202, 204) and ended_run(r['id'])['reason'] == 'operator', (status, got)
    ks('site', 'cron', 'pause', 'cron.test', 'Reports')
    assert not jobs(web, env)[0]['on'] and '  Off' in ks('site', 'cron', 'list', 'cron.test')
    wait('the last run', lambda: not active())
    count = len(ticks())
    out = run('keelstead', 'site', 'cron', 'run', 'cron.test', 'Reports')
    assert 'end' in out.stdout and 'finished after' in out.stdout and SECRET not in out.stdout and len(ticks()) == count + 1, out
    time.sleep(65)
    assert len(ticks()) == count + 1, 'a paused job ran'
    ok('Run now, stop, pause and the terminal')

    # Another command: the old worker ends, then the new one starts.
    old = containers(env, 'worker')
    change(web, env, 'worker-save', {'group': 'mail', 'replicas': 2, 'definitionId': 'own', 'command': 'php /app/tool.php sleep 7200', 'drainSeconds': 10}, ['password'])
    g = worker()
    assert g['running'] == 2 and g['command'][-1] == '7200' and not set(old) & set(containers(env, 'worker')), g
    assert lines(runs(env))[-2:] == ['sleep 7200'] * 2, runs(env)
    ok('a worker changes its command and its size in one job')

    change(web, env, 'cron-remove', {'jobId': job})
    assert jobs(web, env) == []
    silent()
    sites.retire('cron.test')
    assert not containers(env) or all('Up' not in x for x in containers(env)), containers(env)
    left = run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + env).stdout
    assert not left, left
    after = original('plain.test', kept)
    assert after == before, (before, after)
    tidy('plain.test')
    ok('the site is gone and the other one is exactly as before')


def registry(web):
    import common
    watch = common.Watch()
    status, body = web.call('POST', 'images/lookup', {'image': REPOSITORY + ':tool-1'})
    assert (status, body['code'], body['registry']) == (409, 'image_private', common.HOME), (status, body)
    web.protect()
    login = web.share()

    def fetched(tag):
        """The registry gave the login what only this version has. The lookup
        of a tag reads no layer, so this was Docker."""
        return json.loads(setup.files[setup.tags[tag]][1])['layers'][-1]['digest'] in common.pulled
    assert not fetched('tool-1')
    env, job = make(web, 'private.test', 'tool-1', chosen(FIRST, SECOND))
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 3 and fetched('tool-1'), job
    assert lines(runs(env)) == ['migrate', 'note first', 'note second word'] and page('private.test') == '1', runs(env)
    owners(runs(env))
    tidy('private.test')
    ok('one form with a private image: the migration and both commands ran in the image that the login pulled')

    # The token ends while a command of the new version runs.
    save(web, env, {'migration': line(MIGRATE), 'commands': [line('php /app/tool.php sleep 15'), line(FIRST)]})
    count = len(runs(env))
    lookup(web, 'tool-2')
    assert not fetched('tool-2')
    job = begin(web, env, 'tool-2')
    until(web, job, ['done', 'running', 'waiting'])
    common.renew()
    job = ended(web, job)
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 3 and page('private.test') == '2', job
    assert fetched('tool-2'), common.pulled
    rows = runs(env)[count:]
    assert lines(rows) == ['migrate', 'sleep 15', 'note first'] and {r[1] for r in rows} == {'2'}, rows
    ok('an update pulls through the login, and its commands go on when the token ends meanwhile')

    def fails(op, choice, code, more={}):
        count, shown = len(runs(env)), page('private.test')
        _, job = web.submit(op, env, choice, more, 0)
        assert (job['state'], job['resultCode'], job['registry']) == ('failed', code, common.HOME), job
        assert not {'done', 'running'} & set(states(job)) and len(runs(env)) == count and page('private.test') == shown, (job, runs(env))
        tidy('private.test')
        return job
    save(web, env, chosen(SECOND))
    fails('update', {'digest': setup.tags['tool-broken'], 'label': 'tool-broken', 'backup': True}, 'credential_refused')
    assert web.credentials()[0]['lastCheck'] == 'refused'
    ok('with the ended token an update names the registry, and neither the migration nor a command runs')

    _, job = web.credential('replace', common.account['token'], credentialId=login, username=common.account['name'])
    assert job['state'] == 'succeeded', job
    rev = record(Site('private.test'))[1]
    base = field(ks('site', 'clone', 'private.test', 'stage.test', '--prepare', '--expected-revision=%d' % rev), 'Baseline')
    ks('site', 'clone', 'private.test', 'stage.test', '--allocate=' + base)
    ks('site', 'authorize', 'stage.test', '--repository=' + REPOSITORY)
    sid = Site('stage.test').id()
    before = runs(env)
    assert not fetched('tool-3')
    # The first version of a staging copy is always that of production.
    for tag in ['tool-2', 'tool-3']:
        _, job = web.submit('stage-launch', sid, {'digest': lookup(web, tag)}, {}, 0)
        assert job['state'] == 'succeeded', (tag, job)
        _, job = web.submit('stage-activate', sid, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'}, {}, 0)
        assert job['state'] == 'succeeded' and states(job) == ['done'] * 2, (tag, job)
    assert fetched('tool-3') and lines(runs(sid)) == ['migrate', 'note second word'] * 2 and runs(env) == before, (runs(sid), runs(env))
    _, job = web.submit('stage-promote', env, {}, {'schemaUnchanged': True}, 0)
    assert job['state'] == 'succeeded' and states(job) == ['done'] * 2 and page('private.test') == '3', job
    rows = runs(env)[len(before):]
    assert lines(rows) == ['migrate', 'note second word'] and {r[1] for r in rows} == {'3'}, rows
    owners(runs(env))
    tidy('private.test')
    ok('a new token: staging pulls the next version, and the promotion runs the migration and the command of production')
    ks('doctor')
    print('     looked at %d processes and %d files' % (watch.close(common.passwords), common.nowhere(common.passwords)), flush=True)
    ok('no token is in a file, a log, a job, the audit, a container or a process')


def killed(web, first):
    env, job = make(web, 'kill.test', 'tool-1', chosen(FIRST, SECOND))
    assert job['state'] == 'succeeded', job
    counts, hits, at, now = {}, 0, first + 1, '1'
    while True:
        tag = '2' if now != '2' else '3'
        before = len(runs(env))
        dead, job = update(web, env, 'tool-' + tag, at)
        hits += dead
        found = '%s/%s %s' % (job['state'], job['resultCode'], ','.join(states(job)))
        counts[found] = counts.get(found, 0) + 1
        for _ in range(100):
            if not query('select 1 from jobs where finished_at is null'):
                break
            time.sleep(.2)
        ran = lines(runs(env)[before:])
        want = ['migrate', 'note first', 'note second word']
        assert ran == want[:len(ran)], (at, 'order or repeat', ran, job)
        for n, c in enumerate(job.get('commands') or []):
            assert {'done': n < len(ran), 'skipped': n >= len(ran), 'waiting': n >= len(ran)}.get(c['state'], True), (at, ran, job)
        if job['state'] in ('succeeded', 'switched'):
            assert ran == want and page('kill.test') == tag, (at, ran, job)
            now = tag
        else:
            assert job['state'] == 'failed' and page('kill.test') == now, (at, job, page('kill.test'), now)
        settle(job, {})  # A kill after the switch asks for a look first.
        waiting = record(Site('kill.test'))[3]
        if waiting:
            counts['left private'] = counts.get('left private', 0) + 1
            assert states(job) != ['done'] * 3 or job['resultCode'] == 'ready_to_continue', (at, job)
            ks('site', 'discard', 'kill.test', '--candidate=' + waiting[1])
        tidy('kill.test')
        if not dead:
            break
        at += 4
    ks('doctor')
    print('     ' + '\n     '.join('%s: %d' % i for i in sorted(counts.items())), flush=True)
    assert hits > 5, hits
    ok('agent killed at %d writes from write %d: no command ran twice or out of order' % (hits, first + 1))


def main():
    mode = sys.argv[1]
    if mode == 'registry':
        import common
        # The other parts stop the first start at every moment.
        sites.interrupted = lambda _: None
    install('overlay2', True)
    listen(5015, Tagged)
    if mode == 'registry':
        listen(5016, common.Private)
        setup.REPOSITORY = globals()['REPOSITORY'] = common.IMAGES
    if setup.MYSQL:
        packages()
        confirm('database', 'install', 'mysql')
    for tag in ['one', 'two', 'broken'] if mode == 'laravel' else ['tool-1', 'tool-2', 'tool-3', 'tool-broken']:
        setup.tags[tag] = load(tag).split('@')[1]
    web = setup.operator = common.Console() if mode == 'registry' else Browser()
    {'plain': plain, 'laravel': laravel, 'stops': stops, 'cron': cron, 'registry': registry}.get(mode, lambda w: killed(w, int(sys.argv[2])))(web)
    ks('site', 'reconcile')
    ks('doctor')
    print('COMMANDS-OK')


if __name__ == '__main__':
    main()
