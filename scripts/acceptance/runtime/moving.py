# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. A site with a private image and two versions on different ports, in
# a backup of its own and in one of the whole server. sites.sh carries that to
# a second guest and runs "moving.py replacement" there.
from common import *

OUT = pathlib.Path('/root/out')
NOW, EARLIER = (9000, '/up', 300, 20), (8080, '/', 300, 20)


def opened(bid):
    """The decrypted archive of a backup."""
    [sealed] = [p for p in pathlib.Path('/var/lib/keelstead/backups', bid).iterdir() if p.suffix == '.age']
    return subprocess.run(['age', '-d', '-i', str(LAB / 'identity'), str(sealed)], stdout=subprocess.PIPE, check=True).stdout


def leaving():
    begin()
    web = Console()
    image(1)
    for n in (2, 3):
        image(n, 'LAB_PORT=9000', 'LAB_HEALTH=/up')
    web.protect()
    web.share()
    env, job = add_site(web, 'shop.test', 'v1')
    assert job['state'] == 'succeeded', job
    processes('shop.test')
    web.act('runtime', env, {'memoryMiB': 300, 'graceSeconds': 20})
    web.act('update', env, {'digest': tags['v2'], 'backup': True, 'port': 9000, 'healthPath': '/up'})
    one_story(web, 'shop.test', NOW)

    site = Site('shop.test')
    alone = field(ks('site', 'backup', site.domain), 'Backup')
    restored(site, 'copy.test', [], bid=alone)
    assert port('copy.test') == (9000, 2)
    copy = Site('copy.test').id()
    assert web.runtime(copy)[1] == NOW, web.runtime(copy)
    data = opened(alone)
    absent(passwords, 'the backup of one site', data)
    assert HOME.encode() + b'"' not in data and account['name'].encode() not in data, 'the backup of one site names the credential'
    ok('a backup of the site alone opens as a copy on its port, and says nothing about the credential')

    whole = field(ks('backup', 'create'), 'Backup')
    ks('backup', 'verify', whole)
    data = opened(whole)
    absent(passwords, 'the backup of the server', data)
    OUT.mkdir(mode=0o700)
    (OUT / 'host.tar').write_bytes(data)
    (OUT / 'key').write_bytes(pathlib.Path(KEY).read_bytes())
    (OUT / 'state').write_bytes(pickle.dumps((whole, files, tags, account, env)))
    ok('a backup of the whole server, with the token only encrypted')


def replacement():
    for f in OUT.iterdir():
        f.chmod(0o600)
    whole, images, names, known, env = pickle.loads((OUT / 'state').read_bytes())
    files.update(images)
    tags.update(names)
    account.update(known)
    passwords[:] = [known['token']]
    sites.interrupted = lambda _: None
    install('overlay2', True)
    listen(5016, Private)
    cmd = ['backup', 'restore', whole, '--archive=/root/out/host.tar']
    with open(OUT / 'key', 'rb') as key:
        token = re.search(r'(?:Confirmation:\s+|--confirm=)(\S+)', ks(*cmd, '--check', stdin=key))[1]
    account['token'] = 'the token was changed since'
    before = version()
    with open(OUT / 'key', 'rb') as key:
        r = run('keelstead', *cmd, '--confirm=' + token, ok=False, stdin=key)
    assert r.returncode and 'credential_refused' in r.stdout and IMAGES + '@sha256:' in r.stdout and 'docker pull' in r.stdout, r.stdout
    assert version() == before and not run('docker', 'ps', '-aq').stdout, 'the refused restore left something'
    ok('a restore with an expired token stops before it changes anything and names the image')
    account.update(known)
    with open(OUT / 'key', 'rb') as key:
        ks(*cmd, '--confirm=' + token, stdin=key)
    web = Console()
    assert port('shop.test') == (9000, 2)
    one_story(web, 'shop.test', NOW)
    [row] = web.credentials()
    assert row['sites'] == ['copy.test', 'shop.test'], row
    status, body = web.call('POST', 'images/lookup', {'image': IMAGES + ':v1'})
    assert status == 200 and body['credential']['id'] == row['id'], (status, body)
    ok('the restored server: the site on its port and with its limits, the credential present and in use')
    web.act('rollback', env, None)
    one_story(web, 'shop.test', EARLIER)
    assert port('shop.test') == (8080, 1)
    web.protect()
    status, body = web.call('POST', 'images/lookup', {'image': IMAGES + ':v2'})
    assert status == 200 and body['credential']['id'] == row['id'], (status, body)
    # The restored site itself takes no update before its public cutover.
    _, job = add_site(web, 'new.test', 'v3', port=9000, healthPath='/up')
    assert job['state'] == 'succeeded' and port('new.test') == (9000, 3), job
    web.act('rollback', env, None)
    one_story(web, 'shop.test', NOW)
    nowhere(passwords)
    ks('site', 'reconcile')
    ks('doctor')
    ok('there: a rollback to the version on the other port and forward again, and a new site with the restored credential, also with two-factor login on')


if __name__ == '__main__':
    replacement() if sys.argv[1:] == ['replacement'] else leaving()
    print('MOVING-OK')
