# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. A server of v0.4.3 on inventory 31 and queue 7 gets the current
# programs and goes back to v0.4.3 with its queue, as docs/UPGRADE-v0.8.1.md
# says. The packaged v0.4.3 must read and use everything. Then the current
# programs work there for a day. After that v0.4.3 must refuse, and change
# nothing.
from common import *
import return_
from return_ import NEW, OLD, STATE, Copy, Kept, arrange, facts, files_now, installed, opened, same, started, unsettled
from upgrade import programs, schemas

# The layouts of v0.4.3. A return needs both unchanged.
return_.LAYOUT.update(keelstead=(31, 'adaf7c8f1cc7a418bac302000a2cdb92a0f8b9ccf331f99e770889df0dcf9044'),
                      queue=(7, '74c49c7e45fe950e7bb0947207b4cbe7fe64687fe180c3157b529f48567ff2b0'))
SHOP = 'shop.test'


def everything(web):
    """What the dashboard reads, with what v0.4.3 added."""
    env = Site(SHOP).id()
    status, workers = web.call('GET', 'environments/%s/processes' % env)
    assert status == 200, workers
    groups = [[g[k] for k in ('group', 'definitionId', 'desired', 'running', 'drainSeconds')] for g in workers['groups']]
    found = facts(web)
    for job in found['jobs'].values():
        # v0.4.3 does not know this one, and calls it "other".
        if job['operation'] == 'worker-save':
            job['operation'] = 'other'
    return {**found, 'runtime': web.runtime(env), 'credentials': web.credentials(), 'workers': groups}


def signed_in(web):
    """Turn the dashboard on and sign in with a code."""
    web.host = re.search(r'https://(ks-[a-z0-9-]+\.localhost):9443', ks('api', 'enable'))[1] + ':9443'
    status, body = web.enter(code=web.code())
    assert status == 200, (status, body)


def swap(web, kept):
    """Install the other programs, for a return with the queue from before the
    current ones, then compare every record."""
    before = everything(web)
    ks('agent', 'pause')
    assert not opened(), opened()
    ks('api', 'disable')
    run('systemctl', 'stop', *return_.UNITS)
    why = unsettled(kept)
    assert not why, why
    with Copy() as c:
        rows = c.rows()
    if kept == NEW:
        web.queue = Kept(rows)
    else:
        rows = web.queue.put_back(rows)
    programs(kept)
    run('systemctl', 'start', *return_.UNITS)
    web.ready()
    installed(kept)
    assert not opened(), opened()
    with Copy() as c:
        now = c.rows()
    started(rows, now, kept)
    assert schemas() == [31, 8 if kept == NEW else 7], schemas()
    if kept == NEW:
        # As docs/UPGRADE-v0.4.5.md says: one new warning, until this command.
        first = not os.path.exists('/etc/keelstead-composer.nft')
        warned = [line for line in run('keelstead', 'doctor', ok=False).stdout.splitlines() if line.startswith(('WARN', 'FAIL'))]
        assert len(warned) == first and all('packages of projects cannot be installed on this server' in line for line in warned), warned
        ks('network', 'protect', '--apply')
    assert 'WARN' not in ks('doctor')
    ks('agent', 'resume')
    signed_in(web)
    same(before, everything(web), {OLD: 'released', NEW: 'current'}[kept])
    ks('site', 'reconcile')


def used(web, env, tag, serving):
    """An ordinary day: update, rollback, forward, limits, workers, variables."""
    web.act('update', env, {'digest': tags[tag], 'backup': True})
    one_story(web, SHOP, serving)
    web.act('rollback', env, None)
    web.act('rollback', env, None)
    one_story(web, SHOP, serving)
    assert port(SHOP) == (serving[0], int(tag[1:])), port(SHOP)
    web.act('worker-scale', env, {'group': 'default', 'replicas': 2})
    web.act('worker-scale', env, {'group': 'default', 'replicas': 1})
    web.act('restart', env)
    _, job = web.credential('replace', renew(), credentialId=web.credentials()[0]['id'], username=account['name'])
    assert job['state'] == 'succeeded', job
    ks('site', 'reconcile')


def calm(crowd):
    _, failed = crowd.close()
    assert not any(failed.values()), failed


def main():
    arrange()
    begin(schema=31)
    web = Console()
    installed(OLD)
    for n in (1, 2, 3, 4, 5):
        image(n, 'LAB_PORT=8080,9000', 'LAB_HEALTH=/up')
    web.protect()
    web.share()
    env, job = add_site(web, SHOP, 'v1')
    assert job['state'] == 'succeeded', job
    processes(SHOP)
    web.act('runtime', env, {'port': 9000, 'healthPath': '/up', 'memoryMiB': 288, 'graceSeconds': 20, 'restart': True})
    serving = (9000, '/up', 288, 20)
    used(web, env, 'v2', serving)
    assert schemas() == [31, 7], schemas()
    visitors, neighbors = Crowd(SHOP, '/port', KINDS[3:4]), Crowd('before.test', '/', KINDS[3:4])
    ok('a server of v0.4.3 on inventory 31 and queue 7: a private image, a port and limits of its own, two-factor login')

    swap(web, NEW)
    ok('the current programs read the same, and only the accounts in the queue move')
    swap(web, OLD)
    used(web, env, 'v3', serving)
    ok('returned to v0.4.3 with its queue: every site, job, worker, credential and limit reads the same, and an ordinary day works')
    swap(web, NEW)
    status, page = web.call('GET', 'environments/%s/routing' % env)
    assert status == 200 and page['refusal'] == 'needs_32', (status, page)
    for path, body in [('commands-save', {'commandSet': {'migration': None, 'commands': [{'text': 'php artisan view:clear', 'limit': 5}]}}),
                       ('cron-save', {'cron': {'name': 'Reports', 'schedule': '* * * * *', 'command': {'text': 'php artisan report', 'limit': 5}, 'on': True}}),
                       ('domain-add', {'names': ['www.shop.test'], 'mode': 'redirect'}),
                       ('worker-save', {'group': 'mail', 'replicas': 1, 'definitionId': 'own', 'command': 'php artisan mail', 'drainSeconds': 5})]:
        status, reply = web.call('POST', 'environments/%s/%s/preview' % (env, path), body)
        assert (status, reply['code']) == (409, 'needs_32'), (path, status, reply)
    used(web, env, 'v2', serving)
    web.act('worker-save', env, {'group': 'mail', 'replicas': 1, 'definitionId': 'laravel-queue-v1', 'queues': 'mail', 'drainSeconds': 5})
    launch(web, staged(web, env, 'stage.test', 'v2'), 'stage.test', digest=tags['v4'])
    alone, whole = field(ks('site', 'backup', SHOP), 'Backup'), field(ks('backup', 'create'), 'Backup')
    assert schemas() == [31, 8], schemas()
    ok('the current programs do an ordinary day, a staging copy and two backups, and everything new names the upgrade')
    web.act('stage-promote', env, more={'schemaUnchanged': True})
    one_story(web, SHOP, serving)
    assert port(SHOP) == (9000, 4)
    used(web, env, 'v5', serving)
    for bid in (alone, whole):
        ks('backup', 'verify', bid)
    restored(Site(SHOP), 'copy.test', [], bid=alone)
    assert port('copy.test') == (9000, 2)
    calm(visitors)
    web.act('stop', env)
    web.act('start', env)
    one_story(web, SHOP, serving)
    ok('they promote the tested version, go on with the site, and restore a backup of it')
    ks('agent', 'pause')
    saved_data(32)
    ks('agent', 'resume')
    assert schemas() == [32, 8], schemas()
    one_story(web, SHOP, serving)

    # A person installs v0.4.3 again, against the guide.
    ks('agent', 'pause')
    ks('api', 'disable')
    programs(OLD)
    before = files_now()
    # Its agent knows queues up to 7, so it does not start.
    run('systemctl', 'start', *return_.UNITS, ok=False)
    time.sleep(3)
    assert run('keelstead', 'agent', 'status', ok=False).returncode
    said = run('journalctl', '-u', 'keelstead-agent', '-n', '20', '--no-pager', '-o', 'cat').stdout
    assert 'unsupported' in said, said
    for args in [('doctor',), ('site', 'list'), ('site', 'reconcile'), ('api', 'enable')]:
        r = run('keelstead', *args, ok=False)
        assert r.returncode and 'unsupported inventory schema 32' in r.stdout, (args, r.stdout)
    assert files_now() == before, 'v0.4.3 changed something'
    programs(NEW)
    run('systemctl', 'reset-failed', ok=False)
    run('systemctl', 'start', *return_.UNITS)
    web.ready()
    assert files_now().keys() == before.keys() and schemas() == [32, 8]
    ks('agent', 'resume')
    signed_in(web)
    one_story(web, SHOP, serving)
    ok('on inventory 32 and queue 8 the agent of v0.4.3 does not start, doctor and every change refuse and nothing is written, while the site stays online')
    calm(neighbors)
    ks('site', 'reconcile')
    assert 'WARN' not in ks('doctor')
    nowhere(passwords)
    ok('no visitor of the neighbor noticed anything, nor one of the site until it was stopped on purpose, and no token is in a file, a log or a job')


if __name__ == '__main__':
    main()
    print('BACK-OK')
