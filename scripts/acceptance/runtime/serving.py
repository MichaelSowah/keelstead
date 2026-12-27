# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. Port, health path, memory and grace period on a real server.
#   serving.py ports         right and wrong values, a version with another
#                            port, rollback, a staging copy and a proxy
#   serving.py limits        memory and grace period, later and now
#   serving.py kill OP N     kill the agent at every 4th write, starting at N.
#                            OP is runtime, or update with another port.
from common import *

ENDS = {'succeeded', 'switched'}


def refused_change(web, env, choice, failure, op='runtime'):
    """It fails, says why, and leaves nothing behind."""
    before, boxes = web.runtime(env), containers(env)
    job = web.act(op, env, choice, 'readiness_failed' if op == 'update' else 'checks_failed')
    assert job.get('failure') == failure, job
    assert web.runtime(env) == before and containers(env) == boxes, (web.runtime(env), containers(env))
    return job


def ports():
    begin()
    web = Console()
    image(1)
    image(2, 'LAB_PORT=9000', 'LAB_HEALTH=/up')
    image(3, 'LAB_PORT=7000')
    web.protect()
    web.share()
    env, job = add_site(web, 'shop.test', 'v1')
    assert job['state'] == 'succeeded', job
    processes('shop.test')
    crowd = [Crowd('shop.test', '/port', KINDS[3:]), Crowd('before.test', '/', KINDS[3:4])]
    first = (8080, '/', 256, 15)
    assert one_story(web, 'shop.test', first) == ['scheduler', 'web', 'worker']

    begun = time.time()
    refused_change(web, env, {'port': 9000, 'restart': True}, {'port': 9000, 'healthPath': '/'})
    print('     a wrong port took %.0f s' % (time.time() - begun), flush=True)
    refused_change(web, env, {'port': 9000, 'healthPath': '/up', 'restart': True}, {'port': 9000, 'healthPath': '/up'})
    # An image on another port, without telling the new port.
    job = refused_change(web, env, {'digest': tags['v2'], 'backup': False}, {'port': 8080, 'healthPath': '/'}, 'update')
    assert one_story(web, 'shop.test', first) and port('shop.test') == (8080, 1)
    ok('a wrong port or health path, alone or with an image: the answer names it, the site stays online and nothing is saved')

    web.act('update', env, {'digest': tags['v2'], 'backup': True, 'port': 9000, 'healthPath': '/up'})
    second = (9000, '/up', 256, 15)
    assert one_story(web, 'shop.test', second) and port('shop.test') == (9000, 2)
    refused_change(web, env, {'healthPath': '/missing', 'restart': True}, {'port': 9000, 'healthPath': '/missing'})
    web.act('rollback', env, None)
    assert one_story(web, 'shop.test', first) and port('shop.test') == (8080, 1)
    web.act('rollback', env, None)
    assert one_story(web, 'shop.test', second) and port('shop.test') == (9000, 2)
    ok('Deploy update with an image on another port and health path, then back and forward: each version keeps its own')

    # The application reads its port from a variable. Both change together.
    web.act('update', env, {'digest': tags['v1'], 'backup': False, 'port': 8080, 'healthPath': '/'})
    ks('site', 'env', 'set', 'shop.test', 'LAB_PORT=8181')
    status, plan = web.call('POST', 'environments/%s/runtime/preview' % env, {'port': 8181, 'restart': True})
    assert status == 200 and plan['savedEarlier'] == ['variables'] and plan['running']['port'] == 8080 and plan['next']['port'] == 8181, (status, plan)
    web.act('runtime', env, {'port': 8181, 'restart': True})
    assert one_story(web, 'shop.test', (8181, '/', 256, 15)) and port('shop.test') == (8181, 1)
    ks('site', 'env', 'unset', 'shop.test', 'LAB_PORT')
    ks('site', 'runtime', 'shop.test', '--port=8080', '--restart')
    assert one_story(web, 'shop.test', first)
    ok('a port together with the variable that the application reads, in the dashboard and in the terminal')

    # A staging copy answers somewhere else, and takes that along.
    sid = staged(web, env, 'stage.test', 'v1')
    launch(web, sid, 'stage.test', digest=tags['v3'], port=7000)
    assert port('stage.test') == (7000, 3) and one_story(web, 'shop.test', first)
    refused_change(web, sid, {'port': 7001, 'restart': True}, {'port': 7001, 'healthPath': '/'}, 'stage-runtime')
    web.act('stage-runtime', sid, {'memoryMiB': 300, 'graceSeconds': 20, 'restart': True})
    assert web.runtime(sid)[0] == (7000, '/', 300, 20), web.runtime(sid)
    status, plan = web.call('POST', 'environments/%s/stage-promote/preview' % env, {})
    assert status == 200 and plan['running']['port'] == 8080 and plan['next']['port'] == 7000, plan
    web.act('stage-promote', env, more={'schemaUnchanged': True})
    # Memory and grace period belong to the site, not to the version.
    third = (7000, '/', 256, 15)
    assert one_story(web, 'shop.test', third) and port('shop.test') == (7000, 3)
    web.act('rollback', env, None)
    assert one_story(web, 'shop.test', first)
    ok('a staging copy on another port: production takes the port with the version and keeps its own limits')

    copies = [c.close() for c in crowd]
    assert not any(n for _, failed in copies for n in failed.values()), [f for _, f in copies]
    ok('no visitor of the site or of its neighbor noticed anything')

    # A proxy has only a health path, a static site nothing.
    listen(18151, Application)
    origin = 'http://127.0.0.1:18151'
    ks('site', 'create', 'proxy.test', '--type=proxy', '--health=/ready')
    ks('site', 'authorize', 'proxy.test', '--upstream=' + origin)
    Site('proxy.test').deploy('--upstream=' + origin)
    pid = Site('proxy.test').id()
    web.act('runtime', pid, {'healthPath': '/other', 'restart': True})
    rows = web.call('GET', 'environments/%s/settings' % pid)[1]['runtime']
    assert rows['healthPath']['active'] == rows['healthPath']['saved'] == '/other' and 'port' not in rows, rows
    expect('proxy.test', (200, 'app GET /'))
    rows = web.call('GET', 'environments/%s/settings' % Site('before.test').id())[1]['runtime']
    assert set(rows) >= {'healthPath'} and rows['healthPath']['reason'] == 'fixed', rows
    ks('doctor')
    ok('a proxy changes only its health path, a static site nothing')


def through(web, env, wait):
    """A slow request that began before a restart. Returns the old copy, and
    the answer or nothing. It must still be open when the new copy answers."""
    old, found = get('shop.test', '/copy')[1], []
    slow = threading.Thread(target=lambda: found.append(get('shop.test', '/copy?wait=%ds' % wait, '--max-time', '60')))
    slow.start()
    time.sleep(1)
    restart = threading.Thread(target=lambda: web.act('restart', env))
    restart.start()
    while get('shop.test', '/copy')[1] == old:
        time.sleep(.1)
    assert slow.is_alive(), 'the slow request ended too early to show anything'
    slow.join()
    restart.join()
    return old, found[0] if found else None


def limits():
    begin()
    web = Console()
    image(1)
    web.protect()
    web.share()
    env, job = add_site(web, 'shop.test', 'v1')
    assert job['state'] == 'succeeded', job
    processes('shop.test')
    neighbor = Crowd('before.test', '/', KINDS[3:4])
    boxes = containers(env)

    # For later: nothing restarts, and the page shows both values.
    web.act('runtime', env, {'memoryMiB': 300, 'graceSeconds': 30})
    assert containers(env) == boxes
    assert web.runtime(env) == [(8080, '/', 256, 15), (8080, '/', 300, 30)], web.runtime(env)
    status, plan = web.call('POST', 'environments/%s/runtime/preview' % env, {'graceSeconds': 20, 'restart': True})
    assert status == 200 and plan['savedEarlier'] == ['memory'] and plan['memorySumMiB'] == 900, plan
    web.act('restart', env)
    assert one_story(web, 'shop.test', (8080, '/', 300, 30)) == ['scheduler', 'web', 'worker']
    ok('memory and grace period for later: the next restart takes them, also for the worker and the scheduler')

    web.act('runtime', env, {'memoryMiB': 384, 'graceSeconds': 12, 'restart': True})
    now = (8080, '/', 384, 12)
    assert one_story(web, 'shop.test', now) == ['scheduler', 'web', 'worker']
    ok('the same now, in one step')

    boxes = containers(env)
    free = web.call('GET', 'environments/%s/settings' % env)[1]['runtime']['free']
    # The first one fits nowhere. The second would fit for the website alone.
    for memory in (65536, int(free * .6)):
        job = web.act('runtime', env, {'memoryMiB': memory, 'restart': True}, 'capacity')
        assert job['failure']['needed'] > job['failure']['free'] > 0, job
        assert containers(env) == boxes and web.runtime(env) == [now, now], (containers(env), web.runtime(env))
    print('     %d MiB free, %d MiB needed for three containers of %d MiB' % (job['failure']['free'], job['failure']['needed'], memory), flush=True)
    ok('a limit that does not fit, for the website or for its worker and scheduler: the numbers are named and nothing changes')

    # An open request lives as long as the grace period lets it.
    for grace, wait, answered in [(12, 9, True), (2, 15, False)]:
        if grace != 12:
            web.act('runtime', env, {'graceSeconds': grace, 'restart': True})
        old, got = through(web, env, wait)
        assert (got == (200, old)) == answered, (grace, wait, got)
    ok('a slow request finishes during the stop within the grace period, and is cut off after a shorter one')
    _, failed = neighbor.close()
    assert not any(failed.values()), failed
    ks('site', 'reconcile')
    ks('doctor')


# Two sets of values that must never be mixed. The image listens on both ports.
OLD, NEW = (8080, '/', 256, 15), (9000, '/up', 320, 9)


def prepared():
    """One site that can switch between both sets, and two images for it."""
    web = Console()
    for n in (1, 2):
        image(n, 'LAB_PORT=8080,9000', 'LAB_HEALTH=/up')
    web.protect()
    web.share()
    env, job = add_site(web, 'shop.test', 'v1')
    assert job['state'] == 'succeeded', job
    processes('shop.test')
    return web, env


def choice_for(op, wanted, rev):
    """The request that takes the site to the other set."""
    port, health, memory, grace = wanted
    if op == 'update':
        return {'digest': tags['v%d' % rev], 'backup': True, 'port': port, 'healthPath': health}
    return {'port': port, 'healthPath': health, 'memoryMiB': memory, 'graceSeconds': grace, 'restart': True}


def judged(web, env, job, before, wanted, revs, helped):
    """Old or new, never a mixture. Before anybody helps, only the values that
    a visitor and the page see are compared, because an unfinished follow-up
    may still wait for its reconcile."""
    page = web.runtime(env)[0]
    shown = port('shop.test')
    done = {(*wanted, revs[1]): True, (*before, revs[0]): False}.get((*page, shown[1]))
    assert done is not None and shown[0] == page[0], ('a mixture', job, page, shown, before, wanted, revs)
    assert not job or done == (job['state'] in ENDS), (job, page, shown)
    if helped:
        roles = one_story(web, 'shop.test', wanted if done else before)
        assert roles == ['scheduler', 'web', 'worker'], roles
    return done


def kill(op, first):
    begin()
    web, env = prepared()
    site = Site('shop.test')
    crowd = [Crowd('shop.test', '/port', KINDS[3:4]), Crowd('before.test', '/', KINDS[3:4])]
    now, rev, at, counts, hits = OLD, 1, first, {}, 0
    while True:
        wanted = NEW if now[0] == OLD[0] else OLD
        if op == 'update':
            # A version brings its port and path. The limits stay.
            wanted = (*wanted[:2], *now[2:])
        revs = (rev, 3 - rev if op == 'update' else rev)
        killed, job = web.submit(op, env, choice_for(op, wanted, revs[1]), {}, at)
        hits += killed
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        done = judged(web, env, job, now, wanted, revs, False)
        settle(job, {})
        waiting = record(site)[3]
        if waiting:
            # The tested copy can still go online, with its own port.
            assert not done, (at, job)
            if op == 'update':
                web.act('activate', env, {'candidateId': waiting[1], 'visibility': 'local'})
                counts['then online'] = counts.get('then online', 0) + 1
                job, done = None, True
            else:
                ks('site', 'discard', site.domain, '--candidate=' + waiting[1])
        assert judged(web, env, job, now, wanted, revs, True) == done
        print('     write %3d: %s, now port %d' % (at, found, web.runtime(env)[0][0]), flush=True)
        if done:
            now, rev = wanted, revs[1]
        if not killed:
            break
        at += 4
    assert hits > 3, counts
    for c in crowd:
        _, failed = c.close()
        assert not any(failed.values()), failed
    ks('doctor')
    ok('%s: agent killed at %d writes; results %s; always all old or all new values, and no failed request' % (op, hits, counts))


if __name__ == '__main__':
    what, *more = sys.argv[1:]
    if what == 'kill':
        kill(more[0], int(more[1]))
    else:
        {'ports': ports, 'limits': limits}[what]()
    print('SERVING-OK')
