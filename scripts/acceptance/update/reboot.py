# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. The
# whole server stops in the middle of Deploy update, on inventory 28 unless
# LAB_SCHEMA=29, and starts again. Nobody helps it.
#   reboot.py first N     make the site; stop at every second write from N on
#   reboot.py turn        judge the last stop, then update again. Print STOP-HARD
#                         or STOP-CLEAN when the host must stop this guest.
import pickle

import sites
from continuity import *

SAVED = pathlib.Path('/root/lab-turn')
PAGES = {'1': (200, '1|/app|public'), '2': (200, '2|/app|public')}


def reloading(asked, failed):
    """A reload that began before the failure and ended after it, or at most
    two seconds before the request. One that began later explains nothing."""
    began = None
    for at, what in moments():
        if at > failed:
            break
        if 'Reloading caddy' in what:
            began, ended = at, None
        elif 'Reloaded caddy' in what:
            ended = at
        elif 'Started caddy' in what:
            began = None  # the stop cut that reload off
    return began is not None and (ended is None or ended > asked - 2)


def get(*args, plain=sites.get):
    """After a hard stop the agent reloads Caddy once, and Caddy can refuse a
    new connection then. Say so and ask once more. Any other loss is a failure."""
    asked = time.time()
    try:
        try:
            return plain(*args)
        except SystemExit as lost:
            failed = time.time()
            why = re.search(r'^curl: \(7\) .*', str(lost), re.M)
            time.sleep(.5)
            if not why or not reloading(asked, failed):
                raise
            print('     a request was lost while Caddy reloaded: ' + why[0], flush=True)
            return plain(*args)
    except SystemExit:
        evidence()
        print(run('systemctl', 'status', '--no-pager', '-l', 'caddy', ok=False).stdout + run('journalctl', '-u', 'caddy', '-n', '40', '--no-pager', '-o', 'short-precise', ok=False).stdout, flush=True)
        raise


# The shared checks ask in the same way.
sites.get = get


def signed_in(web):
    web.cookies = {}
    web.proof = web.call('GET', 'session')[1]['csrfToken']
    status, body = web.call('POST', 'login', {'password': web.password})
    assert status == 200, body
    web.proof = body['csrfToken']


def online():
    got = get('kill.test')
    assert got in PAGES.values(), got
    return got[1][0]


def updates(web, env):
    """The newest first. The page shows four jobs of any kind."""
    status, page = web.call('GET', 'environments/%s/activity' % env)
    assert status == 200, page
    return [j for j in page['items'] if j['operation'] == 'update']


# An update that was accepted but not started runs after the boot. The registry
# is not part of the server, so it must be there before the agent.
UNIT = """[Unit]
Before=keelstead-agent.service
[Service]
ExecStart=/usr/bin/python3 -B /root/lab/reboot.py registry
ExecStartPost=/bin/bash -c 'until : </dev/tcp/127.0.0.1/5015; do sleep .1; done'
[Install]
WantedBy=multi-user.target
"""


def registry():
    files.update(pickle.loads(SAVED.read_bytes())['files'])
    listen(5015, Registry)
    signal.pause()


def first():
    site, images = php_site('kill.test', 2)
    web = Browser()
    SAVED.write_bytes(pickle.dumps({'web': web.__dict__, 'files': files, 'images': images, 'at': int(sys.argv[2]) - 2, 'counts': {}, 'job': None, 'rev': 1, 'now': '1', 'slowest': 0}))
    pathlib.Path('/etc/systemd/system/lab-registry.service').write_text(UNIT)
    run('systemctl', 'enable', 'lab-registry')


def judge_stop(web, site, last):
    """The site answers by itself and the agent settled what was interrupted."""
    begun = time.time()
    while True:
        try:
            shown = online()
            break
        except (AssertionError, OSError):
            if time.time() - begun > 90:
                evidence()
                raise SystemExit('FAIL the site stays away after a stop at write %d' % last['at'])
            time.sleep(.2)
    last['slowest'] = max(last['slowest'], time.time() - begun)
    web.ready()
    signed_in(web)
    found = updates(web, last['env'])
    if not found or found[0]['id'] == last['job']:
        kind = 'not accepted'
        assert shown == last['now'] and record(site)[1] == last['rev'], (last['at'], shown, record(site))
    else:
        for _ in range(600):
            status, job = web.call('GET', 'jobs/' + found[0]['id'])
            if status == 200 and (job.get('finishedAt') or job['state'] == 'review'):
                break
            time.sleep(.2)
        kind = '%s/%s' % (job['state'], job['resultCode'])
        _, rev, _, waiting = record(site)
        shown = online()
        if job['state'] in ('succeeded', 'switched'):
            assert rev == last['rev'] + 1 and not waiting and shown == last['wanted'], (last['at'], job, rev, shown)
        else:
            assert job['state'] == 'failed' and rev == last['rev'] and shown == last['now'], (last['at'], job, rev, shown)
            assert bool(waiting) == (job['resultCode'] == 'ready_to_continue') == (job.get('next') == 'continue'), (last['at'], job, waiting)
        if waiting:
            # Continue finishes the same update.
            _, end = web.submit('activate', last['env'], {'candidateId': waiting[1], 'visibility': 'local'}, {}, 0)
            assert end['state'] == 'succeeded' and online() == last['wanted'], end
            kind += ' then online'
    agree(site, 'php', ('/', {'': PAGES[online()][1]}))
    for role in ['worker', 'scheduler']:
        beats = len(site.noted(role + '-beats'))
        waited(site, role + '-beats', beats + 1)
    expect('before.test', (200, 'before web'))
    # A backup that was cut off stays visible until the next one is complete.
    doctor = run('keelstead', 'doctor', ok=False)
    cut = kind == 'failed/failed' and 'manual/kill.test unfinished' in doctor.stdout
    assert doctor.returncode == (3 if cut else 0) and doctor.stdout.count('WARN') == cut and 'FAIL' not in doctor.stdout, (last['at'], doctor.returncode, doctor.stdout)
    # Only now. Everything above works without the operator.
    if kind.startswith('switched/'):
        run('keelstead', 'job', 'ack', job['id'], ok=False)
    counts = last['counts']
    counts[kind] = counts.get(kind, 0) + 1
    print('     stop %-5s at write %3d: %s%s' % (last['how'], last['at'], kind, ', its backup was cut off' if cut else ''), flush=True)


def turn():
    last = pickle.loads(SAVED.read_bytes())
    run('systemctl', 'start', 'lab-registry')
    web = Browser.__new__(Browser)
    web.__dict__.update(last['web'])
    site = Site('kill.test')
    if 'env' in last:
        site.application = last['application']
        judge_stop(web, site, last)
    else:
        web.ready()
        site.application = site.id()
    env, rev, _, _ = record(site)
    now = online()
    at, wanted = last['at'] + 2, {'1': '2', '2': '1'}[now]
    how = 'clean' if at % 8 in (3, 4) else 'hard'
    last.update({'at': at, 'env': env, 'application': site.application, 'rev': rev, 'now': now, 'wanted': wanted, 'how': how, 'job': next((j['id'] for j in updates(web, env)), None)})
    SAVED.write_bytes(pickle.dumps(last))
    os.sync()
    threading.Thread(target=stop_at, args=(at, how), daemon=True).start()
    try:
        web.submit('update', env, {'digest': last['images'][int(wanted) - 1].split('@')[1], 'backup': True}, {}, 0)
    except OSError:
        time.sleep(60)
    # The update ended before that write, so every phase had its stop.
    assert online() == wanted
    hits = sum(last['counts'].values())
    assert hits > 10, last['counts']
    ok('update: the whole server stopped at %d moments; results %s' % (hits, last['counts']))
    ok('the site answered by itself at most %.0f s after the server was up' % last['slowest'])
    ok('schedulers took %d turns and never overlapped; workers %d' % (one_at_a_time(site, 'scheduler'), one_at_a_time(site, 'worker')))
    print('REBOOT-OK', flush=True)
    os._exit(0)


def stop_at(left, how):
    """Freeze the agent at that write, so that the slow stop is exact."""
    before = signature()
    agent = int(run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout)
    while left:
        now = signature()
        if now != before:
            before = now
            left -= 1
    if how == 'hard':
        os.kill(agent, signal.SIGSTOP)
    print('STOP-' + how.upper(), flush=True)


if __name__ == '__main__':
    if sys.argv[1] == 'first':
        install('overlay2')
        listen(5015, Registry)
        upgrade()
        first()
    else:
        {'turn': turn, 'registry': registry}[sys.argv[1]]()
