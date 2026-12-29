# SPDX-License-Identifier: AGPL-3.0-only
# Runs in the guest of schedules.sh.
import datetime
import fcntl
import hashlib
import json
import os
import pathlib
import sqlite3
import subprocess
import time

BACKUPS = pathlib.Path('/var/lib/keelstead/backups')
os.umask(0o077)


def run(*args, fails=False):
    p = subprocess.run(args, capture_output=True, text=True)
    assert (p.returncode != 0) == fails, (args, p.returncode, p.stdout, p.stderr)
    return p.stdout + p.stderr


def now():
    return datetime.datetime.now(datetime.timezone.utc)


def receipts():
    return {p.parent.name: json.loads(p.read_text()) for p in BACKUPS.glob('[0-9a-f]*/receipt.json')}


def move(age):
    """Give each backup the age in days that age(receipt) returns."""
    for name, r in receipts().items():
        r['Completed'] = (now() - datetime.timedelta(days=age(r))).isoformat().replace('+00:00', 'Z')
        (BACKUPS / name / 'receipt.json').write_text(json.dumps(r))


def start():
    before = set(receipts())
    run('systemctl', 'reset-failed', TIMER, SERVICE)
    run('systemctl', 'start', SERVICE)
    made = set(receipts()) - before
    assert len(made) == 1, made
    return made.pop()


def deleted():
    db = sqlite3.connect('file:/var/lib/keelstead/queue.db?mode=ro', uri=True)
    rows = db.execute("SELECT request FROM audit WHERE event='backup.deleted' ORDER BY rowid").fetchall()
    db.close()
    return [r[0] for r in rows]


def until(what, seconds=90):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if what():
            return
        time.sleep(.2)
    raise AssertionError('waited in vain')


def next_minute(least):
    """A minute that begins after at least this many seconds."""
    at = now() + datetime.timedelta(seconds=least + 60)
    return at.replace(second=0, microsecond=0)


def passed(text):
    print('PASS', text, flush=True)


code = subprocess.run(['keelstead', 'init', '--recipient', open('/root/public').read().strip()], capture_output=True, text=True)
assert code.returncode in (0, 3), code
export = subprocess.run(['keelstead', 'recovery', 'export'], capture_output=True, check=True).stdout
run('keelstead', 'recovery', 'confirm', '--sha256', hashlib.sha256(export).hexdigest())
pathlib.Path('/etc/postgresql/16/main').mkdir(parents=True, exist_ok=True)
pathlib.Path('/etc/postgresql/16/main/pg_hba.conf').write_text('# disposable test\n')
agent = subprocess.Popen(['keelstead-agent'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
until(lambda: subprocess.run(['keelstead', 'agent', 'status'], capture_output=True).returncode == 0)

run('keelstead', 'backup', 'create')
hand = set(receipts())
later = (now() + datetime.timedelta(hours=5)).strftime('%H:%M')
out = run('keelstead', 'backup', 'schedule', '--daily=' + later, '--keep=7')
ID = out.split('Schedule: ')[1].split()[0]
TIMER, SERVICE = f'keelstead-backup-{ID}.timer', f'keelstead-backup-{ID}.service'
assert 'Keep: 7 days' in out, out

# Nine daily runs that are one to nine days old, and one by hand of 60 days.
made = [start() for _ in range(9)]
mark = {receipts()[name]['Schedule'] for name in made}
assert len(mark) == 1 and '' not in mark and not any('Schedule' in receipts()[name] for name in hand)
move(lambda r: 60 if r['ID'] in hand else 9 - made.index(r['ID']))
new = start()
left = set(receipts())
assert left == hand | {new} | set(made[3:]), left
assert sorted(deleted()) == sorted(made[:3]), deleted()
assert 'Deleted old backup: ' + made[0] in run('journalctl', '-u', SERVICE, '--no-pager')
passed('a daily schedule deletes its own backups after seven days, and nothing else')

# The newest one is damaged. The next run is complete, and nothing goes.
move(lambda r: 60 if r['ID'] in hand else (10 + made.index(r['ID']) if r['ID'] in made else 1))
archive = next((BACKUPS / new).glob('*.age'))
data = bytearray(archive.read_bytes())
data[len(data) // 2] ^= 1
archive.write_bytes(data)
before = set(receipts())
after = start()
assert set(receipts()) == before | {after}
assert 'kept_damaged' in run('keelstead', 'backup', 'history')
passed('nothing is deleted while one of the newest two is damaged')
again = start()
gone = set(made[3:]) - set(receipts())
assert gone and gone <= set(made[7:]) and hand | {after, again} <= set(receipts()), gone
assert set(deleted()) == set(made[:3]) | gone
passed('the next good pair settles it')

# A weekly schedule cannot keep only seven days.
run('keelstead', 'backup', 'schedule', '--weekly=Sun@02:00', fails=True)
out = run('keelstead', 'backup', 'schedule', '--weekly=Sun@02:00', '--keep=14')
assert 'Weekly: Sun 02:00 UTC' in out and 'Keep: 14 days' in out, out
shown = run('systemctl', 'show', TIMER, '--property=TimersCalendar,NextElapseUSecRealtime,ActiveState')
assert 'OnCalendar=Sun *-*-* 02:00:00 UTC' in shown and 'NextElapseUSecRealtime=Sun ' in shown and 'ActiveState=active' in shown, shown
passed('a weekly timer')

# An hourly timer starts a real run at its minute.
at = next_minute(5)
run('systemctl', 'reset-failed', TIMER, SERVICE)
run('keelstead', 'backup', 'schedule', f'--hourly={at.minute:02d}', '--keep=30')
before = set(receipts())
until(lambda: len(set(receipts()) - before) == 1, 130)
assert now() >= at
until(lambda: 'ActiveState=inactive' in run('systemctl', 'show', SERVICE, '--property=ActiveState'))
passed('an hourly timer starts a backup at its minute')

# The next hour comes while a run still waits for another change.
at = next_minute(10)
run('systemctl', 'reset-failed', TIMER, SERVICE)
run('keelstead', 'backup', 'schedule', f'--hourly={at.minute:02d}', '--keep=30')
before = set(receipts())
held = os.open('/var/lib/keelstead', os.O_RDONLY)
fcntl.flock(held, fcntl.LOCK_EX)
run('systemctl', 'start', '--no-block', SERVICE)
time.sleep(max(0, (at - now()).total_seconds()) + 5)
assert 'ActiveState=activating' in run('systemctl', 'show', SERVICE, '--property=ActiveState')
os.close(held)
until(lambda: 'ActiveState=inactive' in run('systemctl', 'show', SERVICE, '--property=ActiveState'))
time.sleep(5)
assert len(set(receipts()) - before) == 1
skipped = [line for line in run('keelstead', 'backup', 'history').splitlines() if 'reason=still_running' in line]
assert len(skipped) == 1 and skipped[0].startswith(at.strftime('%Y-%m-%dT%H:%M:00Z')), (skipped, at)
passed('an hour that came during a run is skipped and named, and does not come later')

count = len(deleted())
run('keelstead', 'backup', 'unschedule', ID)
db = sqlite3.connect('file:/var/lib/keelstead/keelstead.db?mode=ro', uri=True)
assert db.execute('SELECT count(*) FROM backup_schedules').fetchone() == (0,)
db.close()
move(lambda r: 200)
run('keelstead', 'backup', 'create')
run('systemctl', 'start', SERVICE)
assert len(deleted()) == count and receipts()[again]
passed('a removed schedule deletes nothing')
agent.terminate()
agent.wait(30)
