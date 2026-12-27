# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. Gate C of the v0.4.3 rehearsal, in the order of its guide and with
# its two images: a private image on port 8080, an update to one on port 3000,
# a wrong port, new limits, a page of 25 seconds during a restart, a rollback.
from common import *
from laravel import load
from serving import refused_change


def backend(name):
    """The port of this server where the current copy answers."""
    [live] = pathlib.Path('/etc/caddy/keelstead', name).glob('*.live')
    return live, int(live.name.split('-')[0])


def ask(name, path='/'):
    """What Caddy receives, without the login of a private preview."""
    out = run('curl', '-fsS', '--max-time', '60', '--noproxy', '*', '-H', 'Host: %s:9443' % name, '-H', 'X-Forwarded-Proto: https',
              'http://127.0.0.1:%d%s' % (backend(name)[1], path)).stdout
    return json.loads(out)


def box(env):
    [id] = run('docker', 'ps', '-q', '--no-trunc', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()
    return id


def main():
    begin()
    web = Console()
    for n in ('1', '2'):
        tags[n] = load('rehearsal-' + n).split('@')[1]
    assert tags['1'] != tags['2'], tags
    web.protect()
    find = lambda: web.call('POST', 'images/lookup', {'image': IMAGES + ':1'})
    status, body = find()
    assert (status, body['code']) == (409, 'image_private'), (status, body)
    web.share()
    status, body = find()
    assert status == 200 and body['digest'] == tags['1'], (status, body)
    name = setup.reserve(web)
    env, job = add_site(web, None, '1', access='private', address=name, healthPath='/health', memoryMiB=512, variables=[])
    assert job.get('state') == 'succeeded', (env, job)

    def app_is(rev, release, port, memory, grace):
        got = ask(name)
        assert (got['release'], got['port']) == (release, ':%d' % port), got
        [c] = json.loads(run('docker', 'inspect', box(env)).stdout)
        assert c['Config']['Image'].endswith(tags[release]) and c['HostConfig']['Memory'] == memory << 20, c['Config']['Image']
        assert web.runtime(env) == [(port, '/health', memory, grace)] * 2, web.runtime(env)
        assert field(ks('site', 'status', name), 'Revision') == str(rev)

    app_is(1, '1', 8080, 512, 15)
    ok('a private preview from private image 1, which listens on port 8080')
    web.act('update', env, {'digest': tags['2'], 'backup': True, 'port': 3000})
    app_is(2, '2', 3000, 512, 15)
    ok('updated to image 2, which listens on port 3000 through SERVER_NAME')

    old, begun = box(env), time.time()
    refused_change(web, env, {'port': 3001, 'restart': True}, {'port': 3001, 'healthPath': '/health'})
    assert box(env) == old
    app_is(2, '2', 3000, 512, 15)
    ok('a wrong port failed after %.0f s, and the same container still answers' % (time.time() - begun))

    web.act('runtime', env, {'memoryMiB': 384, 'graceSeconds': 30, 'restart': True})
    app_is(3, '2', 3000, 384, 30)
    old, found = box(env), []
    slow = threading.Thread(target=lambda: found.append((ask(name, '/slow'), time.time())))
    slow.start()
    time.sleep(2)
    ks('site', 'restart', name)
    switched = backend(name)[0].stat().st_ctime
    assert box(env) != old
    slow.join()
    assert found, 'the page of 25 seconds was cut off'
    page, ended = found[0]
    assert page['path'] == '/slow' and page['release'] == '2' and ended - switched > 15, (page, ended - switched)
    app_is(4, '2', 3000, 384, 30)
    ok('the old container finished a page of 25 seconds, %.0f s after the switch' % (ended - switched))

    web.act('rollback', env, None)
    app_is(5, '1', 8080, 384, 30)
    ok('rolled back to image 1 on its own port, with the limits of today')
    token = re.search(r'--confirm=(\S+)', ks('site', 'delete', name))[1]
    ks('site', 'delete', name, '--confirm=' + token)
    assert not run('docker', 'ps', '-aq', '--filter', 'label=dev.keelstead.site=' + env).stdout.split()
    [saved] = web.credentials()
    _, job = web.credential('remove', credentialId=saved['id'])
    assert job['state'] == 'succeeded' and web.credentials() == [], job
    expect('before.test', (200, 'before web'))
    ks('doctor')
    ok('the site is retired and the credential removed, and the neighbor still answers')


if __name__ == '__main__':
    main()
    print('REHEARSAL-OK')
