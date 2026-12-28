# SPDX-License-Identifier: AGPL-3.0-only
# Runs as root inside the disposable guest of ../folder/sites.sh, which run.sh
# starts. Two-factor login and private images with the real programs.
#   access.py login   turn it on, sign in, wrong and used codes, remove it as
#                     root, and a clock that nothing corrects
#   access.py images  a private image from Add site to a promotion, with a
#                     credential that expires, is replaced and is removed
import ctypes
import warnings

from common import *


def doctor():
    r = run('keelstead', 'doctor', ok=False)
    return r.returncode, r.stdout


def unsynchronised():
    """Doctor with the answer of a kernel whose clock nobody corrects. The
    clock itself belongs to the computer that runs this guest."""
    libc, number = ctypes.CDLL(None, use_errno=True), {'aarch64': 171, 'x86_64': 159}[os.uname().machine]
    libc.ptrace.argtypes = [ctypes.c_long] * 4
    trace, resume, all_threads = libc.ptrace, 24, 0x40000000
    out, into = os.pipe()
    with warnings.catch_warnings():
        # The child starts another program at once.
        warnings.simplefilter('ignore')
        pid = os.fork()
    if pid == 0:
        os.dup2(into, 1)
        os.dup2(into, 2)
        trace(0, 0, 0, 0)
        os.execvp('keelstead', ['keelstead', 'doctor'])
    os.close(into)
    text = []
    reader = threading.Thread(target=lambda: text.append(os.fdopen(out).read()))
    reader.start()
    os.waitpid(pid, 0)
    # Follow its threads, and tell its system calls from other stops.
    assert trace(0x4200, pid, 0, 1 | 8 | 0x100000) == 0
    trace(resume, pid, 0, 0)
    asked, changed, code = {}, 0, None
    while code is None:
        thread, status = os.waitpid(-1, all_threads)
        if not os.WIFSTOPPED(status):
            if thread == pid:
                code = os.waitstatus_to_exitcode(status)
            continue
        sig, deliver = os.WSTOPSIG(status), 0
        if sig == signal.SIGTRAP | 0x80:
            if thread in asked:
                at = asked.pop(thread)
                if at:
                    # maxerror stands after modes, offset and freq.
                    with open('/proc/%d/mem' % pid, 'r+b', buffering=0) as memory:
                        memory.seek(at + 24)
                        memory.write(struct.pack('q', 16000000))
                    changed += 1
            else:
                words = pathlib.Path('/proc/%d/task/%d/syscall' % (pid, thread)).read_text().split()
                asked[thread] = int(words[1], 16) if words[0] == str(number) else 0
        elif sig not in (signal.SIGTRAP, signal.SIGSTOP):
            deliver = sig
        trace(resume, thread, 0, deliver)
    reader.join()
    assert changed == 1, changed
    return code, text[0]


def login():
    begin()
    web = Console()
    assert web.call('GET', 'session')[1]['twoFactor'] is False
    other = Console.__new__(Console)
    other.__dict__.update(web.__dict__)
    status, body = other.enter()
    assert status == 200, body

    # Nothing is on before the first right code.
    web.enroll()
    right = web.at(int(time.time()) // 30)
    wrong = '%06d' % ((int(right) + 1) % 1000000)
    status, body = web.call('POST', 'two-factor/confirm', {'code': wrong})
    assert (status, body['code']) == (409, 'code_wrong') and body['serverTime'], (status, body)
    assert Console.enter(other)[0] == 200
    status, body = web.call('POST', 'two-factor/confirm', {'code': web.code()})
    assert status == 204, (status, body)
    assert web.call('GET', 'session')[1] == {**web.call('GET', 'session')[1], 'authenticated': True, 'twoFactor': True}
    assert other.call('GET', 'session')[1]['authenticated'] is False
    assert query('pragma user_version')[0][0] == 33
    ok('two-factor login is on after the first right code, and the other session ended')

    status, body = other.enter()
    assert (status, body['code']) == (409, 'code_required'), (status, body)
    code = web.code()
    status, body = other.enter(code=code)
    assert status == 200 and 'warning' not in body, (status, body)
    status, body = other.enter(code=code)
    assert (status, body['code']) == (409, 'code_used') and 0 < body['retryAfterSeconds'] <= 90, (status, body)
    ok('sign-in needs the code, and a used one is refused with the time to wait')

    status, body = other.enter(code=wrong)
    assert (status, body['code']) == (401, 'login'), (status, body)
    run('systemctl', 'restart', 'keelstead-agent')
    web.ready()
    status, body = web.enter(code=web.code())
    assert status == 200 and body['warning']['code'] == 'wrong_codes' and body['warning']['count'] == 1, (status, body)
    ok('a wrong code looks like a wrong password, and the next sign-in tells of it, also after a restart of the agent')

    # The phone is lost, and somebody tried codes with the right password.
    time.sleep(2)
    assert other.enter(code=wrong)[0] == 401
    out = ks('operator', 'two-factor', '--remove')
    assert 'every session is signed out' in out and re.search(r'WARN  [12] wrong codes? w', out), out
    assert web.call('GET', 'session')[1]['authenticated'] is False
    assert 'already off' in ks('operator', 'two-factor', '--remove')
    status, body = web.enter()
    assert status == 200, (status, body)
    old = web.secret
    web.protect()
    assert web.secret != old
    status, body = web.enter(code=web.code())
    assert status == 200, (status, body)
    assert 'two_factor' in ks('audit', 'export')
    ok('removed as root without the phone, then turned on again with another key')

    status, body = web.call('POST', 'two-factor/off', {'password': web.password, 'code': web.code()})
    assert status == 204, (status, body)
    assert web.enter()[0] == 200
    web.protect()
    for key in (old, web.secret):
        text = base64.b32encode(key).decode()
        nowhere([text])
        for f in pathlib.Path('/var/lib/keelstead').glob('*.db*'):
            assert key not in f.read_bytes(), f
    ok('turned off with the password and a code; the key is in no file, log, audit or job')

    code, out = doctor()
    assert code == 0 and 'WARN' not in out, (code, out)
    code, out = unsynchronised()
    assert code == 3 and 'WARN' in out and 'the server clock is not synchronised' in out and out.count('WARN') == 1, (code, out)
    ok('doctor warns of a clock that nothing corrects, and is silent otherwise')


def waiting(found):
    """Look at the job with the token while the agent waits for the registry."""
    with sqlite3.connect('file:/var/lib/keelstead/queue.db?mode=ro', uri=True) as db:
        [(state, payload)] = db.execute("select state,payload from requests where operation='credential-add' and payload is not null").fetchall()
    files = {str(f): f.read_bytes() for f in pathlib.Path('/var/lib/keelstead').glob('*.db*')}
    for path, data in files.items():
        absent(passwords, path, data)
    found += [state, any(payload[:200] in data for data in files.values())]


def images():
    begin()
    web = Console()
    watch = Watch()
    for n in (1, 2, 3, 4, 5):
        image(n)
    find = lambda tag='v1': web.call('POST', 'images/lookup', {'image': IMAGES + ':' + tag})
    status, body = web.credential('add', account['token'], registry=HOME, owner='team', username=account['name'])
    assert (status, body['code']) == (409, 'two_factor_required'), (status, body)
    web.protect()
    status, body = find()
    assert (status, body['code'], body['registry']) == (409, 'image_private', HOME), (status, body)
    _, job = web.credential('add', 'Lab-Token-that-nobody-knows', registry=HOME, owner='team', username=account['name'])
    assert (job['state'], job['resultCode']) == ('failed', 'credential_refused') and web.credentials() == [], job
    ok('no credential without two-factor login, a private image is named, and a refused token is not saved')

    # The queue keeps the job with the token sealed until the job has ended.
    found = []
    during.append(lambda: waiting(found))
    saved = web.share()
    assert found == ['running', True], found
    [row] = web.credentials()
    assert (row['registry'], row['owner'], row['username'], row['lastCheck'], row['sites']) == (HOME, 'team', account['name'], 'ok', []), row
    status, body = find()
    assert status == 200 and body['digest'] == tags['v1'] and body['credential']['id'] == saved, (status, body)
    env, job = add_site(web, 'shop.test', 'v1')
    assert job['state'] == 'succeeded', job
    site = Site('shop.test', 1)
    processes(site.domain)
    expect(site.domain, (200, '1|/app|public'))
    assert web.credentials()[0]['sites'] == [site.domain]
    crowd = [Crowd(site.domain, '/', KINDS[3:4]), Crowd('before.test', '/', KINDS[3:4])]
    ok('Add site with a private image')

    def shows(n):
        expect(site.domain, (200, '%d|/app|public' % n))
        ks('site', 'reconcile')

    web.act('update', env, {'digest': tags['v2'], 'backup': True})
    shows(2)
    stage = Site('stage.test')
    sid = staged(web, env, stage.domain, 'v2')
    launch(web, sid, stage.domain, digest=tags['v3'])
    expect(stage.domain, (200, '3|/app|public'))
    shows(2)
    web.act('stage-promote', env, more={'schemaUnchanged': True})
    shows(3)
    web.act('rollback', env, None)
    shows(2)
    out = ks('site', 'run', site.domain, '--image=%s@%s' % (IMAGES, tags['v3']), '--', '/app/bin/where')
    assert out.strip().endswith('/app'), out
    ok('Deploy update, a staging copy with its promotion, a rollback and a command, all with private images')

    # The token ends. Everything that runs keeps running.
    renew()
    job = web.act('update', env, {'digest': tags['v4'], 'backup': False}, 'credential_refused')
    assert job['registry'] == HOME and web.credentials()[0]['lastCheck'] == 'refused', (job, web.credentials())
    status, body = find('v4')
    assert (status, body['code']) == (409, 'credential_refused'), (status, body)
    shows(2)
    web.act('restart', env)
    web.act('rollback', env, None)
    shows(3)
    _, job = web.credential('replace', account['token'], credentialId=saved, username=account['name'])
    assert job['state'] == 'succeeded' and web.credentials()[0]['lastCheck'] == 'ok', job
    web.act('update', env, {'digest': tags['v4'], 'backup': False})
    shows(4)
    ok('an expired token: the update says so and names the registry, restart and rollback work, a new token goes on')

    # Two-factor login is removed while the credential is stored.
    ks('operator', 'two-factor', '--remove')
    assert web.enter()[0] == 200
    status, body = find()
    assert (status, body['code']) == (409, 'two_factor_required'), (status, body)
    status, body = web.call('POST', 'environments/%s/update/preview' % env, {'digest': tags['v1'], 'backup': False})
    assert (status, body['code']) == (409, 'two_factor_required'), (status, body)
    web.act('restart', env)
    web.act('rollback', env, None)
    shows(3)
    web.protect()
    status, body = web.call('POST', 'two-factor/off', {'password': web.password, 'code': web.code()})
    assert (status, body['code'], body['credentials']) == (409, 'credentials_stored', [HOME + '/team']), (status, body)
    ok('without two-factor login the credential is locked, and restart and rollback still work')

    plan, job = web.credential('remove', credentialId=saved)
    assert sorted(plan['sites']) == [site.domain, stage.domain], plan
    assert job['state'] == 'succeeded' and web.credentials() == [], job
    web.act('restart', env)
    shows(3)
    web.act('rollback', env, None)
    shows(4)
    for c in crowd:
        _, failed = c.close()
        assert not any(failed.values()), failed
    web.act('stop', env)
    web.act('start', env)
    shows(4)
    web.act('update', env, {'digest': tags['v5'], 'backup': False}, 'image_private')
    shows(4)
    # This version ran here before, so its image is still on the server.
    web.act('update', env, {'digest': tags['v1'], 'backup': False})
    shows(1)
    ok('after the credential is removed: restart, rollback, stop and start work, and so does a version that ran here; a new one is named as private')

    ks('doctor')
    print('     looked at %d processes and %d files' % (watch.close(passwords), nowhere(passwords)), flush=True)
    ok('no token is in a file of Docker or Keelstead, a log, the journal, a job, the audit or a process')


if __name__ == '__main__':
    {'login': login, 'images': images}[sys.argv[1]]()
    print('ACCESS-OK')
