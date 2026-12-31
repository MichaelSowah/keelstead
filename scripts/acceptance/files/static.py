# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Finished
# files of a static site go online from ZIP files, as the dashboard sends them.
#   static.py whole   refusals, setup, every choice about addresses, updates, old
#                     files that go, rollback, Stop and Start, CI, a staging copy
#                     and its promotion, a backup and its restore, and a private
#                     site, beside a site from the terminal
#   static.py kill N  kill the agent at every 4th write of an update, from N
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from pushes import *

PUBLIC = pathlib.Path('/srv/keelstead-public')


def build(release, more={}, top='dist/'):
    """A finished build. The page and its script belong to one release."""
    out = io.BytesIO()
    files = {'index.html': '<h1>release %s</h1><script src="/assets/app-%s.js"></script>' % (release, release), 'about.html': 'about %s' % release,
             '404.html': 'missing %s' % release, 'assets/app-%s.js' % release: 'release("%s")' % release, 'same.txt': 'the same in every release', **more}
    with zipfile.ZipFile(out, 'w', zipfile.ZIP_DEFLATED) as z:
        for path, body in files.items():
            if body is not None:
                z.writestr(top + path, body)
        if top:
            z.writestr('README.md', 'beside the finished files')
    return out.getvalue()


def new(web, name, check, **change):
    form = {'type': 'static', 'preparedId': check['id'], 'access': 'public', 'domain': name, 'folder': 'dist', 'spa': False, 'dailyBackup': '', **change}
    status, plan = web.call('POST', 'environments/setup/preview', {k: v for k, v in form.items() if v is not None})
    assert status == 200, (status, plan)
    assert plan['requires'] == [], plan # As for a PHP site: it is reviewed, and one click back.
    env, job = finish(web, 'environments/setup', 'setup', plan)
    assert job['state'] == 'succeeded' and job['committedRevision'] == 1, job
    return env


def answer(domain, release, missing=None):
    """One release answers, whole."""
    code, body = get(domain, '/')
    assert code == 200 and 'release %s<' % release in body, (domain, release, code, body)
    assert get(domain, '/assets/app-%s.js' % release) == (200, 'release("%s")' % release), (domain, release)
    assert get(domain, '/about') == (200, 'about %s' % release), (domain, release)
    assert get(domain, '/nothing/here') == (missing or (404, 'missing %s' % release)), (domain, release, get(domain, '/nothing/here'))
    for path in ('/README.md', '/../README.md', '/dist/index.html', '/.env'):
        code, body = get(domain, path)
        assert 'beside' not in body and code in (404, missing and missing[0]), (domain, path, code, body)


def releases(web, env):
    status, page = web.call('GET', 'environments/%s/releases' % env)
    assert status == 200, page
    return {r['revision']: r.get('kept') for r in page['items']}


def stored(env):
    """The files on the disk, and nothing that is on its way."""
    names = sorted(p.name for p in (PUBLIC / env).iterdir())
    assert not [n for n in names if n.startswith('.')], names
    return names


def whole(web):
    for name, data, code in (('project.zip', build('a', {'index.html': None, 'package.json': '{}', 'src/main.js': ''}, ''), 'static_project'),
                             ('program.zip', build('a', {'old/index.php': '<?php'}), 'static_program'), ('empty.zip', build('a', {'index.html': None}), 'static_project')):
        got = web.check({'type': 'static', 'source': 'files', 'uploadId': web.upload(name, data)}, wanted='failed')
        assert got['refusal']['code'] == code, (name, got)
    ok('a project, a program and files without a page are refused, each with its reason')

    before = Site('before.test')
    ks('site', 'create', before.domain, '--type=static')
    before.deploy('--dir=' + bundle('before', {'index.html': 'before web'}))
    check = web.zipped('one.zip', build('a'), type='static')
    [folder] = check['publicFolders']
    assert (folder['path'], folder['spa']) == ('dist', False) and folder['htmlFiles'] == ['index.html', '404.html', 'about.html'], folder
    env = new(web, 'docs.test', check)
    answer('docs.test', 'a')
    assert get('before.test') == (200, 'before web')
    ok('a ZIP is online: the pages, /about, its own page for a missing address, and nothing beside the chosen folder')

    caddy = run('systemctl', 'show', '-p', 'MainPID', 'caddy').stdout
    act(web, 'update', env, {'preparedId': web.zipped('two.zip', build('b'), env)['id'], 'folder': 'dist', 'spa': True, 'label': 'two.zip'})
    answer('docs.test', 'b', (200, get('docs.test')[1]))
    act(web, 'runtime', env, {'static': {'indexFile': 'about.html', 'spa': False, 'notFound': ''}})
    assert get('docs.test') == (200, 'about b') and get('docs.test', '/nothing')[0] == 404 and 'missing b' not in get('docs.test', '/nothing')[1]
    assert len(stored(env)) == 2, stored(env)
    act(web, 'runtime', env, {'static': {'indexFile': 'index.html', 'spa': False, 'notFound': '404.html'}})
    answer('docs.test', 'b')
    ok('a new version as an application with one page, then another start page: the same files, without a second copy')

    act(web, 'update', env, {'preparedId': web.zipped('three.zip', build('c'), env)['id'], 'folder': 'dist', 'spa': False})
    answer('docs.test', 'c')
    assert steady('the old files are gone', lambda: len(stored(env)) == 2)
    assert releases(web, env) == {1: False, 2: True, 3: True, 4: True, 5: True}, releases(web, env)
    status, plan = web.call('GET', 'environments/%s/rollback/preview' % env)
    assert status == 200 and plan['static'] == {'indexFile': 'index.html', 'spa': False, 'notFound': '404.html'}, plan
    act(web, 'rollback', env)
    answer('docs.test', 'b')
    ok('the third set of files took the first one away, and a rollback brings the second one back')

    act(web, 'stop', env)
    assert [get('docs.test', p)[0] for p in ('/', '/about', '/nothing')] == [503] * 3
    run('systemctl', 'restart', 'keelstead-agent.service')
    ks('site', 'reconcile')
    assert get('docs.test')[0] == 503 and get('before.test') == (200, 'before web')
    act(web, 'start', env)
    answer('docs.test', 'b')
    ok('Stop answers 503, also after the agent was started again, and Start brings the site back')

    ci = CI('docs.test')
    got, lines = ci.online(build('d', top=''))
    assert got['commit'] == COMMIT and 'commands' not in got and lines[-1] == 'The new version is online.', (got, lines)
    answer('docs.test', 'd')
    got, _ = ci.push(build('x', {'old.php': '<?php'}, ''))
    assert isinstance(got, str), got
    answer('docs.test', 'd')
    ok('CI sends the finished files, and a build with a program changes nothing')

    act(web, 'stage-prepare', env, {'stageDomain': 'stage.test'})
    status, body = web.call('GET', 'environments/%s/staging' % env)
    assert status == 200, body
    act(web, 'stage-create', env, {'stageDomain': 'stage.test', 'baselineId': body['baselineId']})
    stage = Site('stage.test').id()
    act(web, 'stage-launch', stage, {'preparedId': web.zipped('five.zip', build('e'), env)['id'], 'folder': 'dist', 'spa': False})
    act(web, 'stage-activate', stage, {'candidateId': record(Site('stage.test'))[3][1], 'visibility': 'local'})
    answer('stage.test', 'e')
    answer('docs.test', 'd')
    act(web, 'stage-promote', env)
    answer('docs.test', 'e')
    ok('other files in a staging copy, and from there to production')

    sites.restored(Site('docs.test'), 'copy.test', [])
    answer('copy.test', 'e')
    ok('a backup of the site brings its files back beside it')

    domain = reserve(web)
    env = new(web, None, web.zipped('six.zip', build('f'), type='static'), access='private', domain=None, address=domain)
    answer(domain, 'f')
    for path in ('/', '/about', '/same.txt', '/nothing'):
        status, headers, body = visit(domain, path)
        assert status != 200 and headers['X-Keelstead-Access'] == 'private' and 'release' not in body and 'missing f' not in body, (path, status, body)
    ok('a private site is there for the operator only')

    assert run('systemctl', 'show', '-p', 'MainPID', 'caddy').stdout == caddy
    # Caddy starts again with files that nobody else on the server can read.
    run('systemctl', 'restart', 'caddy')
    steady('Caddy answers again', lambda: get('docs.test')[0] == 200)
    answer('docs.test', 'e')
    for f in PUBLIC.rglob('*'):
        assert not f.stat().st_mode & 0o022, f
    assert get('before.test') == (200, 'before web')
    ok('Caddy started again and serves the same files')


def killed(web, first):
    env = new(web, 'kill.test', web.zipped('old.zip', build('a'), type='static'))
    now, hits, at, counts = 'a', 0, first + 1, {}
    while True:
        release = 'r%d' % at
        check = web.zipped('new.zip', build(release), env)
        dead, job = web.submit('update', env, {'preparedId': check['id'], 'folder': 'dist', 'spa': False}, {}, at)
        hits += dead
        found = '%s/%s' % (job['state'], job['resultCode'])
        counts[found] = counts.get(found, 0) + 1
        for _ in range(300):
            if not query('select 1 from jobs where finished_at is null'):
                break
            time.sleep(.2)
        if job['state'] in ('succeeded', 'switched'):
            now = release
        else:
            assert job['state'] == 'failed', (at, job)
        settle(job, {})
        answer('kill.test', now)
        waiting = record(Site('kill.test'))[3]
        if waiting:
            counts['left private'] = counts.get('left private', 0) + 1
            ks('site', 'discard', 'kill.test', '--candidate=' + waiting[1])
        if not dead:
            break
        at += 4
    assert job['state'] == 'succeeded', job
    # Two versions at most, and nothing of the stopped ones.
    act(web, 'update', env, {'preparedId': web.zipped('last.zip', build('last'), env)['id'], 'folder': 'dist', 'spa': False})
    answer('kill.test', 'last')
    steady('two sets of files', lambda: len(stored(env)) == 2)
    print('     ' + ', '.join('%s: %d' % i for i in sorted(counts.items())))
    assert hits > 5, hits
    ok('agent killed at %d writes from write %d: one version is online, whole, and nothing of the others stays' % (hits, first + 1))


if __name__ == '__main__':
    web = started([])
    whole(web) if sys.argv[1] == 'whole' else killed(web, int(sys.argv[2]))
    ks('site', 'reconcile')
    ks('doctor')
    print('FILES-OK')
