#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Backups that a released version writes must restore with the code of this
# folder. The tests of the old version write the archives. Then the old and the
# new code restore every one of them, in temporary folders on this computer.
# Nothing is downloaded: Go needs the modules of both versions already.
#   OLD           the tag of the released version, such as v0.4.4
#   OLD_SCHEMA    its inventory, such as 32
#   NEW_SCHEMA    the inventory of this code, such as 33
#   KEEP          an empty or new folder for the archives and both logs, if they
#                 should stay
# Ends with 1 if any archive fails or is skipped. KS_FIXED_RUNTIME=1 shows that:
# then the test Docker does not answer with the runtime of the backup, and the
# restore of some archives must be refused.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${OLD:?Supply the tag of the released version}" "${OLD_SCHEMA:?Supply its inventory}" "${NEW_SCHEMA:?Supply the inventory of this code}"
git rev-parse -q --verify "$OLD^{commit}" >/dev/null || { echo "FAIL no version $OLD here"; exit 1; }
if [[ -n ${KEEP:-} ]]; then
  mkdir -p "$KEEP"
  [[ -z $(ls -A "$KEEP") ]] || { echo "FAIL $KEEP is not empty"; exit 1; }
  tmp=$(cd "$KEEP" && pwd)
else
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
fi
mkdir "$tmp/old" "$tmp/new" "$tmp/archives"
git archive "$OLD" | tar -x -C "$tmp/old"
# This folder as it is, with changes that are not committed.
git ls-files -z -co --exclude-standard | python3 -I -c '
import os, shutil, sys
for name in sys.stdin.buffer.read().split(b"\0"):
    if name and os.path.isfile(name):
        to = os.path.join(os.fsencode(sys.argv[1]), name)
        os.makedirs(os.path.dirname(to), exist_ok=True)
        shutil.copy(name, to)' "$tmp/new"
# The old tests read back every backup they make. There they also keep it.
python3 -I - "$tmp/old/internal/host/backup_test.go" <<'P'
import sys
path = sys.argv[1]
text = open(path).read()
end = '\treturn r, manifest, plain\n}'
assert text.count(end) == 1, 'the tests of this version keep no archives'
open(path, 'w').write(text.replace(end, '''\tif dir := os.Getenv("KS_KEEP_ARCHIVES"); dir != "" {
\t\tname := filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_")+"-"+r.Scope[:4]+"-"+r.ID)
\t\tmust(t, os.WriteFile(name+".tar", plain, 0600))
\t\tmust(t, os.WriteFile(name+".key", read(t, m.host.key()), 0600))
\t}
''' + end))
P
tests='TestRestoreNamesOnNewServer|TestRestoreOneSiteWithNames|TestRestoredCommandsWait|TestRestoreTwoPorts|TestFreshContainerRestore|TestFreshStaticRestore|TestCredentialBackupAndRestore|TestSetupBackup|TestSeveralDatabase|TestFolder'
(cd "$tmp/old" && KS_KEEP_ARCHIVES=$tmp/archives go test -count=1 -vet=off -run "$tests" ./internal/host)
python3 -I - "$tmp/archives" <<'P'
import glob, json, os, sys, tarfile
for f in glob.glob(sys.argv[1] + '/*.tar'):  # Without a site there is nothing to restore.
    with tarfile.open(f) as t:
        empty = not json.load(t.extractfile('manifest.json'))['Environments']
    if empty:
        os.remove(f)
        os.remove(f[:-4] + '.key')
P
count=$(find "$tmp/archives" -name '*.tar' | wc -l | tr -d ' ')
[[ $count != 0 ]] || { echo 'FAIL the old version wrote no archives'; exit 1; }
bad=0
for v in old new; do
  if [[ $v = old ]]; then schema=$OLD_SCHEMA; else schema=$NEW_SCHEMA; fi
  sed "s/SCHEMA/$schema/" scripts/acceptance/archives/restore_test.txt >"$tmp/$v/internal/host/old_archives_test.go"
  (cd "$tmp/$v" && KS_ARCHIVES=$tmp/archives go test -count=1 -vet=off -v -run '^TestOldArchives$' ./internal/host) >"$tmp/$v.log" 2>&1 || bad=1
  passed=$(grep -c '^ *--- PASS: TestOldArchives/' "$tmp/$v.log" || true)
  echo "$v code restored $passed of $count archives"
  if [[ $passed != "$count" ]] || grep -qE -- '--- (FAIL|SKIP)' "$tmp/$v.log"; then
    grep -E '^ *(--- (FAIL|SKIP)|old_archives_test\.go)|^(FAIL|panic)' "$tmp/$v.log" || tail -5 "$tmp/$v.log"
    bad=1
  fi
done
if [[ $bad != 0 ]]; then
  echo 'FAIL old archives'
  exit 1
fi
echo 'PASS old archives'
