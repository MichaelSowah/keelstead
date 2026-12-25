# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Restart
# and update a site as the dashboard does, while visitors keep asking for it.
#   continuity.py restarts            20 restarts of a plain PHP site
#   continuity.py laravel IMAGE DB    20 restarts of a Laravel site
#   continuity.py failures            nothing that fails may take a site down
#   continuity.py kill-restart        kill the agent at every write
#   continuity.py kill-update         the same, for backup, start and switch
import base64
import shutil

from kill import *

ROUNDS = 20
KINDS = [('1', 'new', '0ms'), ('1', 'new', '20ms'), ('1', 'keep', '0ms'), ('2', 'new', '20ms'), ('2', 'keep', '0ms')]


class Crowd:
    """One process for every kind of visitor, so that none delays another."""

    def __init__(self, domain, path, kinds=KINDS):
        self.domain, self.list = domain, []
        for kind in kinds:
            out = open(LAB / ('visit-%s-%s.log' % (domain, '-'.join(kind))), 'w+')
            self.list.append((kind, out, subprocess.Popen([str(LAB / 'visit'), CA, domain, path, *kind], stdout=out)))
        time.sleep(.5)

    def close(self, answers=None):
        """Every answer, in order. Failed requests are returned by kind."""
        rows, failed = [], {}
        for kind, out, process in self.list:
            process.terminate()
            assert process.wait() == 0
            out.seek(0)
            mine = [line.split() for line in out]
            assert len(mine) > 20, (self.domain, kind, len(mine))
            bad = [r for r in mine if r[3] != 'ok']
            again = sum(int(r[2]) > 1 for r in mine)
            wrong = [r for r in bad if r[3] == 'wrong' or answers and r[4] not in answers and r[3] == 'ok']
            if wrong:
                blame(wrong)
            assert not wrong, (self.domain, kind, wrong[:3])
            print('     %-14s HTTP/%s %-4s %-4s  %6d requests  %3d failed  %3d sent again on a new connection' % (self.domain, *kind, len(mine), len(bad), again), flush=True)
            for why in sorted({r[4][-60:] for r in bad}):
                print('       ' + why, flush=True)
            failed[kind] = len(bad)
            rows += [(float(r[0]), float(r[1]), r[4]) for r in mine if r[3] == 'ok']
        return sorted(rows), failed


def blame(rows):
    """What else happened within a second of a wrong answer."""
    log = run('journalctl', '-o', 'short-unix', '--no-pager', '-u', 'caddy', '-u', 'docker', '-u', 'keelstead-agent').stdout.splitlines()
    for r in rows[:6]:
        print('     wrong %s' % r, flush=True)
        for line in log:
            at = re.match(r'(\d+\.\d+) ', line)
            if at and (abs(float(at[1]) - float(r[0])) < .7 or abs(float(at[1]) - float(r[1])) < .3):
                print('       ' + line[:420], flush=True)


def never_back(rows, copies):
    """No request that began after an answer of the new copy got the old one."""
    first = {}
    for _, end, copy in rows:
        first[copy] = min(end, first.get(copy, end))
    unknown = set(first) - set(copies)
    assert not unknown, unknown
    late = [(copies.index(c), round(1000 * (begun - first[n]), 1)) for begun, _, c in rows
            for n in copies[copies.index(c) + 1:copies.index(c) + 2] if n in first and begun > first[n]]
    return late


def one_at_a_time(site, name):
    """Proof of life from one process never appears after its successor's."""
    hosts = [line.split()[0] for line in sorted(site.noted(name + '-beats'), key=lambda l: int(l.split()[1]))]
    turns = [h for i, h in enumerate(hosts) if i == 0 or hosts[i - 1] != h]
    assert len(turns) == len(set(turns)), (name, turns)
    return len(turns)


def php_site(domain='shop.test', images=1, extras=True):
    made = [publish('php', n + 1) for n in range(images)]
    site = Site(domain)
    ks('site', 'create', domain, '--type=php', '--port=8080', '--health=/', '--database=postgresql')
    site.application = site.id()
    ks('site', 'uploads', domain, '--enable')
    ks('site', 'env', 'set', domain, 'LAB_BEAT=1')
    ks('site', 'authorize', domain, '--repository=' + REPO)
    site.deploy('--image=' + made[0])
    if extras:
        ks('site', 'worker', domain, '--enable', '--replicas=1', '--drain-timeout=5', '--', 'php', 'artisan', 'queue:work')
        ks('site', 'scheduler', domain, '--enable', '--drain-timeout=5', '--', 'php', 'artisan', 'schedule:work')
    return site, made


def copy_of(site):
    status, body = get(site.domain, '/copy')
    assert status == 200, (status, body)
    return body


def restarts(site, web, copy, path):
    """20 one-click restarts under steady traffic."""
    env = site.id()
    copies, took = [copy(site)], []
    crowd, neighbor = Crowd(site.domain, path), Crowd('before.test', '/', KINDS[1:2] + KINDS[3:])
    for n in range(ROUNDS):
        begun = time.time()
        _, job = web.submit('restart', env, {}, {}, 0)
        assert job['state'] == 'succeeded', job
        took.append(time.time() - begun)
        copies.append(copy(site))
        assert copies[-1] not in copies[:-1], copies
    time.sleep(1)
    rows, failed = crowd.close()
    _, beside = neighbor.close({'before_web'})
    print('     %d restarts, %.1f to %.1f s each' % (ROUNDS, min(took), max(took)), flush=True)
    return rows, copies, failed, beside


def judge(failed, beside, before):
    """A reload can close a new connection before its first request, F-1. A
    restart does not reload Caddy, so no visitor may ever see an error."""
    assert reloads() == before and not any([*failed.values(), *beside.values()]), (reloads() - before, failed, beside)


def plain():
    site, _ = php_site()
    web = Browser()
    ks('site', 'env', 'set', site.domain, 'LAB_NOTE=saved later')
    expect(site.domain, (200, ''), '/note')
    # Requests that are still running when the site switches.
    slow = {n: subprocess.Popen(['curl', '-sS', '--noproxy', '*', '--max-time', '90', '--cacert', CA, '--resolve', site.domain + ':8443:127.0.0.1', '-w', ' %{http_code} %{time_total}',
                                 'https://%s:8443/copy?wait=%ds' % (site.domain, n)], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) for n in (5, 15, 45)}
    old = copy_of(site)
    time.sleep(.5)
    _, job = web.submit('restart', site.id(), {}, {}, 0)
    assert job['state'] == 'succeeded', job
    expect(site.domain, (200, 'saved later'), '/note')
    ok('restart applies a variable that was saved before it')
    for n, p in slow.items():
        print('     a %d s request across the restart: %s' % (n, p.communicate()[0].replace(old, 'old copy').strip()), flush=True)
    before = reloads()
    rows, copies, failed, beside = restarts(site, web, copy_of, '/copy')
    judge(failed, beside, before)
    late = never_back(rows, copies)
    print('     answers from the old copy after the new one answered: %d %s' % (len(late), late[:6]), flush=True)
    ok('schedulers took %d turns and never overlapped; workers %d' % (one_at_a_time(site, 'scheduler'), one_at_a_time(site, 'worker')))
    ks('doctor')
    ok('%d restarts: no failed request on the site or its neighbor, and no Caddy reload' % ROUNDS)
    assert not late, 'a visitor went back to the old copy'


def laravel(name, driver):
    from laravel import load
    site = Site('laravel.test')
    image = load(name + '-1')
    ks('site', 'create', site.domain, '--type=php', '--port=8080', '--health=/up', '--database=postgresql')
    site.application = site.id()
    ks('site', 'uploads', site.domain, '--enable')
    values = ['APP_KEY=base64:' + base64.b64encode(secrets.token_bytes(32)).decode(), 'APP_ENV=production', 'LOG_CHANNEL=stderr', 'SESSION_DRIVER=array',
              'CACHE_STORE=array', 'QUEUE_CONNECTION=database', 'DB_CONNECTION=' + driver] + ['DB_DATABASE=/uploads/lab.sqlite'] * (driver == 'sqlite')
    ks('site', 'env', 'import', site.domain, '--stdin', input=''.join(v + '\n' for v in values))
    ks('site', 'authorize', site.domain, '--repository=' + REPO)
    site.deploy('--image=' + image)
    ks('site', 'backup', site.domain)
    ks('site', 'run', site.domain, '--image=' + image, '--migration', '--migration-id=base', '--backup-confirmed', '--', 'php', 'artisan', 'migrate', '--force')
    ks('site', 'worker', site.domain, '--enable', '--replicas=1', '--drain-timeout=20', '--', 'php', 'artisan', 'queue:work', '--sleep=1')
    ks('site', 'scheduler', site.domain, '--enable', '--drain-timeout=20', '--', 'php', 'artisan', 'schedule:work')
    web = Browser()

    def copy(s):
        return re.search(r'^Active deployment: (\S+)', ks('site', 'status', s.domain), re.M)[1]

    queued = 0
    begun = time.time()
    done = threading.Event()

    def orders():
        nonlocal queued
        while not done.is_set():
            queued += get(site.domain, '/ks/queue') == (202, 'queued')
            done.wait(1)
    t = threading.Thread(target=orders)
    t.start()
    try:
        before = reloads()
        _, _, failed, beside = restarts(site, web, copy, '/marker.txt')
        judge(failed, beside, before)
    finally:
        done.set()
        t.join()
    for _ in range(60):
        notes = json.loads(get(site.domain, '/ks')[1])['notes']
        if sum(n['kind'] == 'job' for n in notes) >= queued:
            break
        time.sleep(1)
    jobs, ticks = (sum(n['kind'] == k for n in notes) for k in ('job', 'tick'))
    assert jobs == queued, (jobs, queued)
    assert ticks <= (time.time() - begun) // 60 + 1, ticks
    ok('every one of %d queued jobs ran once; %d scheduler ticks in %d s' % (queued, ticks, time.time() - begun))
    ok('%d restarts: no failed request on the site or its neighbor, and no Caddy reload' % ROUNDS)


def failures():
    site, [one, two, three] = php_site(images=3)
    web = Browser()
    env = site.id()

    def attempt(op, selection={}):
        """What the operator sees, and which copy visitors see."""
        old, rev, before = copy_of(site), record(site)[1], reloads()
        visitor = Crowd(site.domain, '/copy', KINDS[3:])
        _, job = web.submit(op, env, selection, {}, 0)
        time.sleep(1)
        rows, failed = visitor.close()
        assert not any(failed.values()), failed
        now = copy_of(site)
        assert reloads() == before, op
        assert (now != old) == (job['state'] == 'succeeded') and record(site)[1] == rev + (now != old), (op, job, old, now)
        print('     %s: %s %s' % (op, job['state'], job['resultCode']), flush=True)
        return job

    digest = lambda image: {'digest': image.split('@')[1], 'backup': False}
    assert attempt('update', digest(two))['state'] == 'succeeded'
    kept = dict(files)
    files.clear()
    assert attempt('restart')['state'] == 'succeeded'
    assert attempt('rollback', None)['state'] == 'succeeded'
    assert attempt('update', digest(two))['state'] == 'succeeded'
    assert attempt('update', digest(three))['resultCode'] == 'image_pull_failed'
    files.update(kept)
    ok('without a registry: restart, rollback and a known version work, a new version is refused and the site stays online')

    ks('site', 'env', 'set', site.domain, 'LAB_BROKEN=1')
    assert attempt('restart')['state'] == 'failed'
    assert attempt('update', digest(three))['state'] == 'failed'
    ks('site', 'env', 'unset', site.domain, 'LAB_BROKEN')
    assert attempt('restart')['state'] == 'succeeded'
    ok('a new copy that fails its health check never replaces the old one')

    for disk in ['/var/lib/docker', '/var/lib/keelstead']:
        assert os.path.ismount(disk)
        full = pathlib.Path(disk, 'lab-full')
        with full.open('wb', buffering=0) as f:
            for size in (1 << 20, 4096):
                try:
                    while f.write(bytes(size)) == size:
                        pass
                except OSError:
                    pass
        old, rev = copy_of(site), record(site)[1]
        for op, selection in [('restart', {}), ('update', {**digest(three), 'backup': True})]:
            try:
                _, job = web.submit(op, env, selection, {}, 0)
                said = job['state'] + ' ' + job['resultCode']
                assert disk != '/var/lib/docker' or said == 'failed storage' or job['state'] == 'succeeded', job
            except (AssertionError, SystemExit) as e:
                said = 'not accepted: ' + str(e)[-160:]
            print('     %s full, %s: %s' % (disk, op, said), flush=True)
            now = copy_of(site)
            assert (now != old) == said.startswith('succeeded'), (op, said, 'the old copy went away')
            old, rev = now, rev + (now != old)
        full.unlink()
        ks('site', 'reconcile')
        ks('site', 'reconcile')
        for held in re.findall(r'[0-9a-f-]{36}', ks('job', 'list')):
            run('keelstead', 'job', 'ack', held, ok=False)
        assert record(site)[1] == rev and copy_of(site) == old
        assert attempt('restart')['state'] == 'succeeded'
    ok('a full disk leaves the old copy online, and the site restarts once there is space')

    ks('site', 'env', 'set', site.domain, 'LAB_STUBBORN=1')
    assert attempt('restart')['state'] == 'succeeded'
    time.sleep(1)
    for op, selection in [('restart', {}), ('update', digest(three))]:
        job = attempt(op, selection)
        assert (job['state'], job['resultCode']) == ('failed', 'worker_drain_pending'), job
        ks('site', 'discard', site.domain, '--candidate=' + record(site)[3][1])
    ok('a worker that never stops keeps the old copy online')


def kills(op):
    site, images = php_site('kill.test', 2)
    web = Browser()
    env = site.id()
    visitor, neighbor = Crowd(site.domain, '/', KINDS[3:]), Crowd('before.test', '/', KINDS[3:4])
    counts, hits, at, turn = {}, 0, int(os.environ.get('LAB_FROM', '0')), 0
    pages = {'1': (200, '1|/app|public'), '2': (200, '2|/app|public')}

    def online():
        got = get(site.domain)
        assert got in pages.values(), got
        return got[1][0]

    while True:
        at += 1
        _, rev, _, waiting = record(site)
        now = online()
        assert not waiting
        wanted = {'1': '2', '2': '1'}[now]
        selection = {'digest': images[int(wanted) - 1].split('@')[1], 'backup': True} if op == 'update' else {}
        killed, job = web.submit(op, env, selection, {}, at)
        hits += killed
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        if op == 'restart':
            settle(job, {})
        # From here nobody helped an update: the agent repaired the site.
        _, after, _, waiting = record(site)
        shown = online()
        if job['state'] in ('succeeded', 'switched'):
            assert after == rev + 1 and not waiting and (op == 'restart' or shown == wanted), (at, job, rev, after)
            if job['state'] == 'switched':
                ks('site', 'reconcile')
                run('keelstead', 'job', 'ack', job['id'], ok=False)
        elif op == 'update':
            assert job['state'] == 'failed' and after == rev and shown == now, (at, job, rev, after, shown)
            assert bool(waiting) == (job['resultCode'] == 'ready_to_continue') == (job.get('next') == 'continue'), (at, job, waiting)
            if waiting:
                turn += 1
                more = 'activate' if turn % 2 else 'discard'
                choice = {'candidateId': waiting[1], **({'visibility': 'local'} if more == 'activate' else {})}
                _, end = web.submit(more, env, choice, {}, 0)
                assert end['state'] == 'succeeded' and online() == (wanted if more == 'activate' else now), (at, more, end)
                counts[more + ' afterwards'] = counts.get(more + ' afterwards', 0) + 1
        else:
            assert after in (rev, rev + 1) and shown == now, (at, job, rev, after)
            if waiting:
                ks('site', 'discard', site.domain, '--candidate=' + waiting[1])
        agree(site, 'php', ('/', {'': pages[online()][1]}))
        if not killed:
            break
    ks('doctor')
    for crowd in (visitor, neighbor):
        _, failed = crowd.close()
        assert not any(failed.values()), failed
    assert hits > 5
    ok('%s: agent killed at each of %d writes; results %s' % (op, hits, counts))
    ok('schedulers took %d turns and never overlapped; workers %d' % (one_at_a_time(site, 'scheduler'), one_at_a_time(site, 'worker')))


def small_disks():
    """Full disks need disks of their own, never the one of the host."""
    for n in range(16):
        if not os.path.exists('/dev/loop%d' % n):
            run('mknod', '/dev/loop%d' % n, 'b', '7', str(n))
    for name, size, target in [('docker', '3G', '/var/lib/docker'), ('state', '3G', '/var/lib/keelstead')]:
        run('truncate', '-s', size, '/root/%s.img' % name)
        run('mkfs.ext4', '-q', '-m', '0', '/root/%s.img' % name)
        os.makedirs(target, exist_ok=True)
        run('mount', '-o', 'loop', '/root/%s.img' % name, target)
        shutil.rmtree(target + '/lost+found')
        os.chmod(target, 0o700)


if __name__ == '__main__':
    part = sys.argv[1]
    if part == 'failures':
        run('systemctl', 'stop', 'docker', 'docker.socket', 'containerd')
        small_disks()
    install('overlay2')
    listen(5015, Registry)
    upgrade()
    if part == 'restarts':
        plain()
    elif part == 'laravel':
        laravel(*sys.argv[2:])
    elif part == 'failures':
        failures()
    else:
        kills(part.removeprefix('kill-'))
    print('CONTINUITY-OK')
