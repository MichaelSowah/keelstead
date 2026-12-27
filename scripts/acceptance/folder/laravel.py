# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of sites.sh only. laravel.sh builds
# the two releases of a real Laravel application.
import base64
import secrets

from sites import *

ARCH = {'x86_64': 'amd64', 'aarch64': 'arm64'}[os.uname().machine]


def load(name):
    """Offer a saved image through the lab registry, unchanged."""
    with tarfile.open(LAB / 'extra' / (name + '.tar')) as t:
        blobs = {m.name: t.extractfile(m).read() for m in t if m.isfile()}
    [entry] = json.loads(blobs['index.json'])['manifests']
    for _ in range(2):
        body = blobs['blobs/' + entry['digest'].replace(':', '/')]
        parsed = json.loads(body)
        if 'manifests' not in parsed:
            break
        [entry] = [m for m in parsed['manifests'] if m['platform']['architecture'] == ARCH]
    for v in [parsed['config'], *parsed['layers']]:
        files[v['digest']] = (v['mediaType'], blobs['blobs/' + v['digest'].replace(':', '/')])
    files[entry['digest']] = (parsed.get('mediaType') or entry['mediaType'], body)
    return REPO + '@' + entry['digest']


def limits(site):
    """Give every process of the site more memory and time to stop."""
    ks('site', 'runtime', site.domain, '--memory=384', '--grace=25', '--restart')
    ids = run('docker', 'ps', '-q', '--filter', 'label=dev.keelstead.site=' + site.id()).stdout.split()
    found = json.loads(run('docker', 'inspect', *ids).stdout)
    roles = {c['Config']['Labels'].get('dev.keelstead.role', 'web'): c['HostConfig']['Memory'] >> 20 for c in found}
    assert roles == {'web': 384, 'worker': 384, 'scheduler': 384}, roles
    # Nothing answers on this port, so the site must stay as it is.
    refused('candidate readiness', 'site', 'runtime', site.domain, '--port=9090', '--restart')
    ks('site', 'reconcile')


def main():
    runtime, driver = sys.argv[1:]
    install('overlay2')
    listen(5015, Registry)
    neighbor = upgrade()
    images = [load('%s-%d' % (runtime, n)) for n in (1, 2)]
    # The settings an operator enters, with a new application key.
    values = ['APP_KEY=base64:' + base64.b64encode(secrets.token_bytes(32)).decode(), 'APP_ENV=production', 'LOG_CHANNEL=stderr',
              'SESSION_DRIVER=array', 'CACHE_STORE=array', 'QUEUE_CONNECTION=database', 'DB_CONNECTION=' + driver]
    if driver == 'sqlite':
        values.append('DB_DATABASE=/uploads/lab.sqlite')
    settings = ''.join(v + '\n' for v in values)

    def state(site):
        code, body = get(site.domain, '/ks')
        assert code == 200, (site.domain, code, body[-1500:])
        return json.loads(body)

    def serves(site, folder, release, expanded):
        """Laravel answers from the folder and keeps its project private."""
        got = state(site)
        assert (got['root'], got['base'], got['release'], got['expanded'], got['database']) == ('/app/' + folder, '/app', str(release), expanded, driver), got
        expect(site.domain, (200, folder + '\n'), '/marker.txt')
        code, body = get(site.domain, '/')
        assert code == 200 and '<title>' in body, (code, body[-500:])
        for path in ['/composer.json', '/artisan', '/.env.example', '/release.txt', '/config/database.php', '/../composer.json', '/%2e%2e/composer.json']:
            code, body = get(site.domain, path)
            assert code in (400, 403, 404) and 'laravel/framework' not in body and 'PGPASSWORD' not in body, (path, code, body[:200])
        return got

    def works(site, release):
        """The worker and the scheduler run this release in /app."""
        before = len(state(site)['notes'])
        assert get(site.domain, '/ks/queue') == (202, 'queued')
        for _ in range(100):
            new = state(site)['notes'][before:]
            if {'job', 'tick'} <= {n['kind'] for n in new}:
                break
            time.sleep(1)
        else:
            raise SystemExit('FAIL no job or tick: %r' % state(site)['notes'])
        assert all((n['cwd'], n['release']) == ('/app', str(release)) for n in new), new

    site = Site('laravel.test')
    ks('site', 'create', site.domain, '--type=php', '--port=8080', '--health=/up', '--database=postgresql')
    site.application = site.id()
    ks('site', 'uploads', site.domain, '--enable')
    ks('site', 'authorize', site.domain, '--repository=' + REPO)
    ks('site', 'env', 'import', site.domain, '--stdin', input=settings)
    site.deploy('--image=' + images[0], '--root=public')
    migrate = ['php', 'artisan', 'migrate', '--force']
    ks('site', 'backup', site.domain)
    ks('site', 'run', site.domain, '--image=' + images[0], '--migration', '--migration-id=base', '--backup-confirmed', '--', *migrate)
    first = serves(site, 'public', 1, False)
    print('     Laravel %(laravel)s on PHP %(php)s, %(server)s, %(database)s' % first, flush=True)
    ok('serves public, project files stay private')
    ks('site', 'worker', site.domain, '--enable', '--replicas=1', '--drain-timeout=20', '--', 'php', 'artisan', 'queue:work', '--sleep=1')
    ks('site', 'scheduler', site.domain, '--enable', '--drain-timeout=20', '--', 'php', 'artisan', 'schedule:work')
    works(site, 1)
    ok('migration, queue worker and scheduler run in /app')

    st = stage_of(site, 'stage-laravel.test')
    ks('site', 'authorize', st.domain, '--repository=' + REPO)
    ks('site', 'env', 'import', st.domain, '--stdin', input=settings.replace('APP_ENV=production\n', ''))
    st.activate(ks('site', 'clone', site.domain, st.domain, '--launch=' + st.baseline))
    for folder, text in [('Public', 'no folder with that name'), ('missing', 'no folder with that name')]:
        refused(text, 'site', 'root', st.domain, folder, '--private', '--expected-revision=%d' % st.rev)
    # The project directory has no index.php, so it can never pass the check.
    refused('candidate readiness', 'site', 'root', st.domain, '.', '--private', '--expected-revision=%d' % st.rev)
    ks('site', 'reconcile')
    ks('site', 'backup', st.domain)
    ks('site', 'run', st.domain, '--image=' + images[0], '--migration', '--migration-id=base', '--backup-confirmed', '--', *migrate)
    serves(st, 'public', 1, False)
    st.deploy('--image=' + images[1], '--root=site')
    ks('site', 'backup', st.domain)
    ks('site', 'run', st.domain, '--image=' + images[1], '--migration', '--migration-id=extra', '--backup-confirmed', '--', *migrate)
    serves(st, 'site', 2, True)
    serves(site, 'public', 1, False)
    ok('staging serves another folder of the next release, production is unchanged')

    preview = promote(st, site, stdin=json.dumps([migrate]), schema=['--schema=expand', '--commands-stdin'])
    assert '\nFolder: site\n' in preview, preview
    serves(site, 'site', 2, True)
    works(site, 2)
    ok('promoted with its folder and migration, worker and scheduler follow')
    site.restart()
    serves(site, 'site', 2, True)
    ks('site', 'stop', site.domain)
    ks('site', 'start', site.domain)
    serves(site, 'site', 2, True)
    site.rollback()
    serves(site, 'public', 1, True)
    works(site, 1)
    site.rollback()
    serves(site, 'site', 2, True)
    ok('restart, stop, rollback and roll forward keep each release in its folder')
    if (LAB / 'schema-31').exists():
        limits(site)
        serves(site, 'site', 2, True)
        works(site, 2)
        ok('new limits reach Laravel, its worker and its scheduler, and all three work')
    bid = field(ks('backup', 'create'), 'Backup')
    ks('backup', 'verify', bid)
    ks('site', 'reconcile')
    print(ks('doctor'))
    expect(neighbor.domain, (200, 'before web'))
    print('LARAVEL-FOLDER-OK')


if __name__ == '__main__':
    main()
