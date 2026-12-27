# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Saved
# commands as the dashboard sends them, with real containers and databases.
#   commands.py plain    a small PHP project: setup, update, terminal, private
#                        site and Put online, staging and promotion, CI
#   commands.py laravel  the same preset for a real Laravel application
#   commands.py stops    commands that fail, hang or are missing, a stop of the
#                        agent and of Docker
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
    sites.NEWEST = 32  # A new installation starts with it.
    install('overlay2', True)
    listen(5015, Tagged)
    if setup.MYSQL:
        packages()
        confirm('database', 'install', 'mysql')
    for tag in ['one', 'two', 'broken'] if mode == 'laravel' else ['tool-1', 'tool-2', 'tool-3', 'tool-broken']:
        setup.tags[tag] = load(tag).split('@')[1]
    web = setup.operator = Browser()
    {'plain': plain, 'laravel': laravel, 'stops': stops}.get(mode, lambda w: killed(w, int(sys.argv[2])))(web)
    ks('site', 'reconcile')
    ks('doctor')
    print('COMMANDS-OK')


if __name__ == '__main__':
    main()
