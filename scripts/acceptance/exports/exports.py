# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh only. Export
# databases as the dashboard does, on an installed server.
#   exports.py slow   512 MiB on a slow line, and single parts that take longer
#                     than any other answer may
#   exports.py ends   the file elsewhere, and everything that ends an export
import gzip
import sys

sys.path.insert(0, '/root/lab')
import setup
from setup import *
from continuity import Crowd

MIB = 1 << 20
FILES = pathlib.Path('/var/lib/keelstead/transfers')


def listed():
    return sorted(f.name for f in FILES.iterdir()) if FILES.exists() else []


def fill(database, mib):
    """Rows that hardly compress: twice as many characters in the copy."""
    admin('drop table if exists bulk', database)
    if MYSQL:
        command = ['mysql', '--no-defaults', database]
        admin('create table bulk(id int primary key, data mediumblob)', database)
    else:
        command = ['runuser', '-u', 'postgres', '--', 'psql', '-qXv', 'ON_ERROR_STOP=1', database]
        admin('create table bulk(id int primary key, data bytea)', database)
    p = subprocess.Popen(command, stdin=subprocess.PIPE)
    if not MYSQL:
        p.stdin.write(b'copy bulk from stdin;\n')
    for n in range(mib * 4):
        data = os.urandom(MIB // 4).hex()
        p.stdin.write((('insert into bulk values(%d,0x%s);\n' if MYSQL else '%d\t\\\\x%s\n') % (n, data)).encode())
    if not MYSQL:
        p.stdin.write(b'\\.\n')
    p.stdin.close()
    assert p.wait() == 0


def begin(web, env, database):
    """What Prepare export sends. Returns the job at once."""
    key = str(uuid.uuid4())
    body = web.review('database-export', env, {'database': database}, {}, key)
    status, reply = web.call('POST', 'environments/%s/database-export' % env, body, key)
    assert status in (200, 202), (status, reply)
    return reply['jobId']


def made(web, env, database):
    job = begin(web, env, database)
    got = ended(web, job)
    assert got['state'] == 'succeeded', got
    assert listed().count(job) == 1, listed()
    info = (FILES / job).stat()
    assert (FILES.stat().st_mode & 0o777, info.st_mode & 0o777, info.st_uid, info.st_gid) == (0o700, 0o600, 0, 0), info
    return job


def part(web, job, number, seconds=0, most=MIB):
    """One part, read evenly over that time. The line holds next to nothing."""
    name = web.host.split(':')[0]
    raw = socket.socket()
    raw.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 8192 if seconds else 262144)
    raw.settimeout(70)
    raw.connect(('127.0.0.1', 9443))
    sock = ssl.create_default_context(cafile=CA).wrap_socket(raw, server_hostname=name)
    c = http.client.HTTPConnection(name, 9443)
    c.sock = sock
    start = time.time()
    c.request('POST', '/api/v1/jobs/%s/export/parts/%d' % (job, number), '{}', {
        'Host': web.host, 'Cookie': '; '.join('%s=%s' % i for i in web.cookies.items()), 'Origin': 'https://' + web.host,
        'X-CSRF-Token': web.proof, 'Content-Type': 'application/json'})
    r = c.getresponse()
    size, data = int(r.headers.get('Content-Length', 0)), b''
    try:
        while len(data) < min(size, most):
            got = r.read1(8192)
            if not got:
                break
            data += got
            time.sleep(max(0, start + seconds * len(data) / size - time.time()))
    except OSError:
        pass
    sock.close()
    return r.status, data, r.headers, time.time() - start


def whole(web, job, seconds=0):
    """Every part in turn, as the dashboard asks for them."""
    data, total, number, start = hashlib.sha256(), None, 0, time.time()
    kept = bytearray()
    while total is None or number * MIB < total:
        status, got, headers, _ = part(web, job, number)
        assert status == 200, (number, status, got[:200])
        assert total in (None, int(headers['X-Keelstead-Size'])) and headers['Cache-Control'] == 'no-store'
        total = int(headers['X-Keelstead-Size'])
        assert len(got) == min(MIB, total - number * MIB), (number, len(got))
        data.update(got)
        if total < 400 * MIB:
            kept += got
        number += 1
        time.sleep(max(0, start + seconds * number * MIB / total - time.time()))
    return total, data.hexdigest(), bytes(kept), time.time() - start


def done(web, job, end='done'):
    status, reply = web.call('POST', 'jobs/%s/export/%s' % (job, end), {})
    assert status == 204, (status, reply)
    assert job not in listed()
    assert part(web, job, 0)[0] == 404


def gave_up(web, job):
    """A browser without the whole file. The audit must not say otherwise."""
    done(web, job, 'stop')
    assert 'database-export.download-completed' not in events(job), events(job)


def events(job):
    db = sqlite3.connect('file:/var/lib/keelstead/queue.db?mode=ro', uri=True)
    try:
        return [e for e, in db.execute("select event from audit where job=? and event like 'database-export%' order by rowid", (job,))]
    finally:
        db.close()


def memory(unit):
    """The most that the program itself used, without files in the cache."""
    pid = run('systemctl', 'show', '-p', 'MainPID', '--value', unit).stdout.strip()
    return int(re.search(r'VmHWM:\s+(\d+) kB', pathlib.Path('/proc/%s/status' % pid).read_text())[1]) / 1024


# Speaks to the web service as Caddy does, which waits for a whole request.
STALLED = """
import socket, sys, time
s = socket.socket(socket.AF_UNIX)
s.settimeout(30)
s.connect('/run/keelstead-http/api.sock')
at = time.time()
s.sendall(('POST /api/v1/reauth HTTP/1.1\\r\\nHost: %s\\r\\nContent-Length: 100\\r\\nContent-Type: application/json\\r\\n\\r\\n{' % sys.argv[1]).encode())
answer = b''
while got := s.recv(4096):
    answer += got
print(round(time.time() - at, 1), answer.split(b'\\r')[0].decode())
"""


def slow(web):
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    # A private site gives every request of this address 60 seconds in Caddy.
    name = reserve(web)
    env2, job = create(web, name, 'one')
    assert job['state'] == 'succeeded', job
    assert 'read_body 60s' in pathlib.Path('/etc/caddy/Caddyfile').read_text()
    # Nothing on the way may hold a whole part.
    run('sysctl', '-w', 'net.ipv4.tcp_wmem=4096 16384 16384')
    shop, side = main_name(web, env), main_name(web, env2)
    fill(side, 2)
    fill(shop, 505)

    crowd = Crowd('shop.test', '/ks')
    start = time.time()
    big = made(web, env, shop)
    took = time.time() - start
    _, failed = crowd.close()
    assert not any(failed.values()), failed
    size = (FILES / big).stat().st_size
    assert size >= 512 * MIB, size
    ok('%d MiB prepared and checked in %d s, and no visitor noticed' % (size / MIB, took))

    small = made(web, env2, side)
    original = (FILES / small).read_bytes()
    assert len(original) > 2 * MIB
    sums = hashlib.sha256()
    with (FILES / big).open('rb') as f:
        while block := f.read(MIB):
            sums.update(block)
    results, slowest = {}, 0

    def both(key, work):
        try:
            results[key] = work()
        except BaseException as e:
            results[key] = e
    download = threading.Thread(target=both, args=('big', lambda: whole(web, big, 100)))
    parts = threading.Thread(target=both, args=('small', lambda: [part(web, small, 0, s) for s in (10, 42, 75)] + [part(web, small, 0)]))
    download.start(), parts.start()
    while download.is_alive() or parts.is_alive():
        at = time.time()
        status, _ = web.call('GET', 'jobs/' + big)
        assert status == 200
        slowest = max(slowest, time.time() - at)
        time.sleep(.5)
    for got in results.values():
        if isinstance(got, BaseException):
            raise got
    total, digest, _, took = results['big']
    assert (total, digest) == (size, sums.hexdigest()) and took > 90, (total, size, took)
    ok('all %d parts arrived unchanged in %d s, longer than any single request may last' % (-(-total // MIB), took))
    a, b, c, again = results['small']
    for status, data, _, took in (a, b, again):
        assert status == 200 and data == original[:MIB], (status, len(data), took)
    assert a[3] > 9 and b[3] > 40, (a[3], b[3])
    # The server stops after 50 s. What is on the line by then still arrives.
    assert c[0] == 200 and len(c[1]) < MIB and 48 < c[3] < 66, (c[0], len(c[1]), c[3])
    ok('single parts of %d and %d s arrive. One that needs 75 s ends after %d s and can be asked for again' % (a[3], b[3], c[3]))
    api, agent = memory('keelstead-api'), memory('keelstead-agent')
    assert slowest < 2 and api < 64 and agent < 128, (slowest, api, agent)
    ok('meanwhile other answers took at most %.2f s. Most memory: web service %d MiB, agent %d MiB' % (slowest, api, agent))

    # A request for anything else still has 5 seconds to arrive.
    took, answer = run('runuser', '-u', 'caddy', '--', 'python3', '-c', STALLED, web.host).stdout.split(' ', 1)
    assert 4 < float(took) < 8 and re.match(r'HTTP/1.1 4\d\d', answer), (took, answer)
    ok('a stalled request for another address still ends after %s s' % took)

    # Only the first of its three parts was sent.
    assert web.call('POST', 'jobs/%s/export/done' % small, {})[0] == 400 and listed().count(small) == 1
    done(web, big)
    gave_up(web, small)
    begun = ['database-export.accepted', 'database-export.transition', 'database-export.transition', 'database-export.download-started']
    assert listed() == [] and events(small) == begun and events(big) == begun + ['database-export.download-completed'], (events(small), events(big))
    silent()
    ok('both copies are gone, and the audit says which download was only started')


def login(web):
    """The same operator in another browser."""
    other = object.__new__(Browser)
    other.__dict__.update(host=web.host, password=web.password, cookies={}, proof='')
    signed_in(other)
    return other


def elsewhere(text, first):
    """Import the file with the ordinary tools, into a database of nobody."""
    plain = gzip.decompress(text)
    assert not re.search(rb'^(ALTER .* OWNER TO|GRANT |REVOKE |SET SESSION AUTH)|DEFINER=', plain, re.M), 'names an owner or a right'
    if MYSQL:
        admin('create database elsewhere')
        subprocess.run(['mysql', '--no-defaults', 'elsewhere'], input=plain, check=True)
        sums = 'select count(*), md5(group_concat(md5(data) order by id)) from bulk'
    else:
        admin('create database elsewhere')
        subprocess.run(['runuser', '-u', 'postgres', '--', 'psql', '-qXv', 'ON_ERROR_STOP=1', 'elsewhere'], input=plain, check=True, stdout=subprocess.DEVNULL)
        sums = "select count(*), md5(string_agg(md5(data), ',' order by id)) from bulk"
    assert admin(sums, 'elsewhere') == admin(sums, first), 'other rows'
    assert sorted(tables('elsewhere')) == sorted(tables(first))
    # What named the first database uses this one, and row rules came along.
    if MYSQL:
        # Only comments of mysqldump say where the file came from.
        said = [line for line in plain.split(b'\n') if first.encode() in line and not line.startswith(b'-- ')]
        assert not said, said[0][:200]
        admin('delete from bulk where id=0', 'elsewhere')
        here, there = admin('call totals()', 'elsewhere'), admin('call totals()', first)
        assert int(here) == int(there) - 1, (here, there)
    else:
        rules = 'select polname, pg_get_expr(polqual, polrelid) from pg_policy'
        assert admin(rules, 'elsewhere') == admin(rules, first) != '', 'other rules'
    admin('drop database elsewhere')


def refused_names(web, env, database):
    """What an export cannot carry is named, and nothing is copied."""
    if MYSQL:
        make, drop = 'create procedure held() with bulk as (select 1 as id) select id from `%s`.bulk' % database, 'drop procedure held'
        want = ('export_same_name', 'procedure held')
    else:
        users = web.call('GET', 'environments/%s/databases' % env)[1]['items'][0]['users']
        [name] = [u['name'] for u in users if u['permission'] == 'application' and u['system']]
        make, drop = 'create policy held on bulk to "%s" using (true)' % name, 'drop policy held on bulk'
        want = ('export_needs_account', 'policy held on public.bulk (%s)' % name)
    admin(make, database)
    got = ended(web, begin(web, env, database))
    assert (got['state'], got['resultCode'], got.get('resultDetail')) == ('failed', *want), got
    assert listed() == [] and not tools(), (listed(), tools())
    admin(drop, database)


def tools():
    return run('pgrep', '-af', 'mysqldump' if MYSQL else 'pg_dump', ok=False).stdout


def ends(web):
    env, job = create(web, 'shop.test', 'one')
    assert job['state'] == 'succeeded', job
    env2, job = create(web, 'blog.test', 'one', workers=0, scheduler=False, dailyBackup='')
    assert job['state'] == 'succeeded', job
    shop, blog = main_name(web, env), main_name(web, env2)
    fill(shop, 2)
    admin('create procedure totals() select count(*) from `%s`.bulk' % shop if MYSQL else 'create policy few on bulk using (id < 7)', shop)
    refused_names(web, env, shop)
    ok('what cannot be exported is refused by its name')
    file = made(web, env, shop)
    _, digest, text, _ = whole(web, file)
    assert digest == hashlib.sha256((FILES / file).read_bytes()).hexdigest()
    elsewhere(text, shop)
    ok('the file names no owner or right, and imports with the ordinary tools')

    # Only this session may read it. Asking again takes nobody's place.
    other = login(web)
    assert part(other, file, 0)[0] == 404 and other.call('POST', 'jobs/%s/export/done' % file, {})[0] == 404
    assert part(web, file, 9)[0] == 400
    without = login(web)
    without.cookies = {}
    assert part(without, file, 0)[0] == 401
    without = login(web)
    without.proof = 'x' * 43
    assert part(without, file, 0)[0] == 403
    assert web.call('POST', 'environments/%s/database-export/preview' % env, {'database': 'nothing'})[0] == 404
    body = {'database': blog}
    status, plan = web.call('POST', 'environments/%s/database-export/preview' % env2, body)
    assert status == 200 and plan['requires'] == ['password'], (status, plan)
    status, reply = web.call('POST', 'environments/%s/database-export' % env2, {**body, 'expectedRevision': plan['revision'], 'planDigest': plan['planDigest']}, str(uuid.uuid4()))
    assert status == 403, ('exported without the password', status, reply)
    assert part(web, file, 0)[0] == 200
    ok('another session, no session, a wrong proof and no password: nothing is given out')

    # Signing out ends it, also in the middle of a part.
    run('sysctl', '-w', 'net.ipv4.tcp_wmem=4096 16384 16384')
    cut = {}
    reader = threading.Thread(target=lambda: cut.update(got=part(web, file, 0, 30)))
    reader.start()
    time.sleep(2)
    status, _ = web.call('POST', 'logout')
    at = time.time()
    assert status == 204 and listed() == [], (status, listed())
    reader.join()
    # What the web service and Caddy already had may still arrive.
    assert len(cut['got'][1]) < MIB and time.time() - at < 20, (len(cut['got'][1]), time.time() - at)
    signed_in(web)
    assert part(web, file, 0)[0] == 404
    # All of it was sent once, but the browser never said that it has it.
    assert events(file)[-1] == 'database-export.download-started', events(file)
    ok('signing out ends a running part and deletes the copy')

    fill(blog, 300)

    def copying():
        for _ in range(600):
            if job in listed() and (FILES / job).stat().st_size > 5 * MIB:
                return
            time.sleep(.05)
        raise SystemExit('FAIL no copy began: %r' % (listed(),))

    # The same while the copy is being made.
    job = begin(web, env2, blog)
    copying()
    assert web.call('POST', 'logout')[0] == 204 and listed() == []
    at = time.time()
    signed_in(web)
    got = ended(web, job)
    assert got['state'] == 'cancelled' and time.time() - at < 10 and not tools(), (got, time.time() - at, tools())
    ok('signing out while the copy is made stops it')

    # The agent dies in the middle of a copy.
    job = begin(web, env2, blog)
    copying()
    run('systemctl', 'kill', '-s', 'KILL', 'keelstead-agent')
    web.ready()
    got = ended(web, job)
    assert (got['state'], got['resultCode']) == ('failed', 'export_failed') and listed() == [], (got, listed())
    for _ in range(100):
        if not tools():
            break
        time.sleep(.1)
    assert not tools(), tools()
    assert state('blog.test')['release'] == '1'
    ok('after the agent was killed the job says so, and no copy or tool is left')

    # A finished copy is forgotten as well: only this agent knew its session.
    job = made(web, env, shop)
    run('systemctl', 'restart', 'keelstead-agent')
    web.ready()
    assert listed() == [] and part(web, job, 0)[0] == 404
    ok('a restart of the agent deletes a copy that nobody took')

    # An emergency rollback does not wait for a copy.
    _, got = web.submit('update', env2, {'digest': lookup(web, 'two'), 'label': 'Two', 'backup': False}, {}, 0)
    assert got['state'] == 'succeeded', got
    job = begin(web, env2, blog)
    copying()
    at = time.time()
    _, got = web.submit('rollback', env2, {}, {}, 0)
    took = time.time() - at
    assert got['state'] == 'succeeded' and state('blog.test')['release'] == '1', got
    got = ended(web, job)
    assert got['state'] == 'cancelled' and listed() == [] and not tools(), (got, listed(), tools())
    ok('a rollback of the site stops the copy and is done in %d s' % took)

    # The other site is not held up, and a backup follows the copy.
    fill(blog, 500)
    job = begin(web, env2, blog)
    copying()
    _, got = web.submit('restart', env, {}, {}, 0)
    assert got['state'] == 'succeeded', got
    assert not web.call('GET', 'jobs/' + job)[1].get('finishedAt'), 'the copy was too quick for this check'
    # Like any backup typed while another one runs.
    sites.refused('admission timed out', 'site', 'backup', 'shop.test')
    [[revision]] = query('select active_revision from site_policies where site_id=?', env)
    status, reply = web.call('POST', 'environments/%s/backups' % env, {'revision': revision}, str(uuid.uuid4()))
    assert status in (200, 202), (status, reply)
    assert ended(web, job)['state'] == 'succeeded'
    got = ended(web, reply['jobId'])
    assert got['state'] == 'succeeded', got
    # The page opens the download and is closed before a byte is read.
    sent = part(web, job, 0, most=0)
    assert sent[:2] == (200, b'') and events(job)[-1] == 'database-export.download-started', (sent[:2], events(job))
    gave_up(web, job)
    ok('during a copy another site restarts, and its backup from the dashboard waits and succeeds')
    silent()
    ks('site', 'reconcile')
    ks('doctor')


def main():
    install('overlay2', True)
    listen(5015, Tagged)
    if MYSQL:
        packages()
        confirm('database', 'install', 'mysql')
    for tag in ['one', 'two']:
        tags[tag] = load(tag).split('@')[1]
    web = setup.operator = Browser()
    {'slow': slow, 'ends': ends}[sys.argv[1]](web)
    print('EXPORTS-OK')


if __name__ == '__main__':
    main()
