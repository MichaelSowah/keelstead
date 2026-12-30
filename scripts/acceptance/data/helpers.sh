#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Linux ARM64, root in disposable guests, no external network or services.
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
guest=
cleanup(){
  if [[ -n "$guest" ]]; then podman rm -f "$guest" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
python3 - "$tmp" <<'PY'
import json, pathlib, sys
out = pathlib.Path(sys.argv[1])
host = pathlib.Path.cwd() / 'internal/host'
files = {str(host/'stalled_test.go'):str(pathlib.Path.cwd()/'scripts/acceptance/data/helpers.txt')}
for path, needle, event in [
 ('data_database.go','return m.tools.on(d.Engine).Provision','provision'),
 ('data_timer.go','observed, e := t.read(ctx)','systemd'),
 ('upload_copy.go','uploadCheckpoint("copy")','copy'),
 ('data_archive.go','if e = checkArchive(ctx, filepath.Join(x.host.host.backups()', 'verify'),
 ('data_database_linux_test.go','m, _ := deploymentLab(t)',''),
 ('data_timer_test.go','m, _ := backupFixture(t)',''),
 ('upload_copy_linux_test.go','m, d := deploymentLab(t)',''),
 ('data_archive_test.go','m, _ := backupFixture(t)','')]:
    text=(host/path).read_text()
    assert text.count(needle)==1,path
    call='stalled("'+event+'")\n'+needle if event else needle.replace('backupFixture','deploymentLab')+'\nprepareHelper(t,m)'
    (out/path).write_text(text.replace(needle,call))
    files[str(host/path)]=str(out/path)
(out/'overlay.json').write_text(json.dumps({'Replace':files}))
PY
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -overlay="$tmp/overlay.json" -o "$tmp/lab" ./internal/host
for caller in direct queued; do
  guest=$(podman run -d --rm --network=none --systemd=always --pull=never localhost/keelstead-step-a:lab)
  podman cp "$tmp/lab" "$guest:/tmp/lab"
  for pair in 'systemd DashboardSystemTimer' 'copy PrivateUploads$/^success' 'verify DashboardArchive' 'send TransferWriter' 'readback TransferWriter'; do
    podman exec -e KS_ISOLATED_GUEST=1 -e KS_PHASE="${pair% *}" -e KS_CALLER="$caller" "$guest" /tmp/lab -test.run "^Test${pair#* }$" -test.v -test.timeout=60s | tee "$tmp/result"
    grep -q "rollback $caller during ${pair% *} in " "$tmp/result"
  done
  podman rm -f "$guest" >/dev/null
  guest=
  podman run --rm --network=none --pull=never --user root -e KS_PHASE=provision -e KS_CALLER="$caller" -e KEELSTEAD_TEST_BACKUP_LAB=1 -v "$tmp:/build:ro" --entrypoint bash docker.io/library/postgres:16 -ce '
    test "$(ls /sys/class/net)" = lo
    export PATH=/usr/lib/postgresql/16/bin:$PATH
    runuser -u postgres -- initdb -A trust -D /tmp/cluster >/dev/null
    mkdir -p /etc/postgresql/16/main
    cp -p /tmp/cluster/pg_hba.conf /etc/postgresql/16/main/
    runuser -u postgres -- pg_ctl -D /tmp/cluster -l /tmp/pg.log -o "-c hba_file=/etc/postgresql/16/main/pg_hba.conf -c listen_addresses= " -w start
    /build/lab -test.run "^TestDashboardProvisionDatabase$" -test.v -test.timeout=60s
  ' | tee "$tmp/result"
  grep -q "rollback $caller during provision in " "$tmp/result"
done
