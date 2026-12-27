# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. The whole server stops and starts again with a changed port.
#   stops.py first N  change the port of a site
#   stops.py turn     judge the last stop, then print STOP-CLEAN or STOP-HARD
#                     when the host must stop this guest: once after the
#                     change, then in the middle of others, from write N on
from serving import *

SAVED = pathlib.Path('/root/lab-turn')


def turn():
    """Judge the last stop, then ask for the next one."""
    last = pickle.loads(SAVED.read_bytes())
    if not last['how']:
        last['how'] = 'stopped after the change'
        SAVED.write_bytes(pickle.dumps(last))
        os.sync()
        print('STOP-CLEAN', flush=True)
        time.sleep(60)
        raise SystemExit('FAIL the server did not stop')
    web = Console.__new__(Console)
    web.__dict__.update(last['web'])
    begun = time.time()
    while True:
        try:
            port('shop.test')
            break
        except (SystemExit, AssertionError, OSError):
            if time.time() - begun > 90:
                evidence()
                raise SystemExit('FAIL the site stays away after a stop')
            time.sleep(.2)
    took = time.time() - begun
    web.ready()
    status, body = web.enter(code=web.code())
    assert status == 200, (status, body)
    env = last['env']
    for _ in range(600):
        jobs = web.call('GET', 'environments/%s/activity' % env)[1]['items']
        if all(j.get('finishedAt') or j['state'] == 'review' for j in jobs):
            break
        time.sleep(.2)
    [job] = [web.call('GET', 'jobs/' + j['id'])[1] for j in jobs[:1] if j['id'] != last['job']] or [None]
    done = judged(web, env, job, last['now'], last['wanted'], (1, 1), False)
    if job:
        settle(job, {})
    assert not record(Site('shop.test'))[3], job
    assert judged(web, env, job, last['now'], last['wanted'], (1, 1), True) == done
    expect('before.test', (200, 'before web'))
    now = last['wanted'] if done else last['now']
    print('     %s: %s, port %d, online %.0f s after the server was up' % (last['how'], '%s/%s' % (job['state'], job['resultCode']) if job else 'no new job', now[0], took), flush=True)
    if not last['stops']:
        ok('the whole server stopped %d times: the site comes back by itself, with all old or all new values' % last['count'])
        print('STOPS-OK', flush=True)
        os._exit(0)
    at = last['stops'].pop(0)
    wanted = NEW if now == OLD else OLD
    last.update({'web': web.__dict__, 'now': now, 'wanted': wanted, 'how': 'stopped at write %d' % at, 'count': last['count'] + 1, 'job': jobs[0]['id']})
    SAVED.write_bytes(pickle.dumps(last))
    os.sync()
    threading.Thread(target=stop_at, args=(at,), daemon=True).start()
    try:
        web.submit('runtime', env, choice_for('runtime', wanted, 1), {}, 0)
        # The change needed fewer writes than that. Stop right after it.
        last['how'] += ', after its end'
        SAVED.write_bytes(pickle.dumps(last))
        os.sync()
        print('STOP-HARD', flush=True)
    except OSError:
        pass
    time.sleep(60)
    raise SystemExit('FAIL the server did not stop')


def stop_at(left):
    before = signature()
    while left:
        now = signature()
        if now != before:
            before = now
            left -= 1
    os.kill(int(run('systemctl', 'show', '-p', 'MainPID', '--value', 'keelstead-agent').stdout), signal.SIGSTOP)
    print('STOP-HARD', flush=True)


def first(at):
    begin()
    web, env = prepared()
    web.act('runtime', env, choice_for('runtime', NEW, 1))
    one_story(web, 'shop.test', NEW)
    job = web.call('GET', 'environments/%s/activity' % env)[1]['items'][0]['id']
    SAVED.write_bytes(pickle.dumps({'web': web.__dict__, 'env': env, 'now': NEW, 'wanted': OLD, 'how': '', 'count': 1, 'job': job, 'stops': [at, at + 14, at + 110]}))
    os.sync()


if __name__ == '__main__':
    if sys.argv[1] == 'first':
        first(int(sys.argv[2]))
    else:
        turn()
    print('STOPS-OK')
