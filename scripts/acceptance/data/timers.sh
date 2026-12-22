#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
guest=
cleanup(){
  if [[ -n "$guest" ]]; then podman rm -f "$guest" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
# Add test-only interruption points without shipping a systemd hook.
python3 - "$tmp" <<'PYTHON'
import json,pathlib,sys
root=pathlib.Path.cwd()
base=root/'scripts/acceptance/data'
out=pathlib.Path(sys.argv[1])
timer=root/'internal/host/data_timer.go'
src=timer.read_text()
for needle,call in [('if t.control(ctx, "daemon-reload") != nil ||', 'removing'),('if t.control(ctx, "restart",', 'reloaded'),('end, e := t.read(ctx)','restarted')]:
    assert src.count(needle)==1
    src=src.replace(needle, 'timerProbe("'+call+'")\n'+needle)
(out/'timer.go').write_text(src)
(out/'files.json').write_text(json.dumps({'Replace':{
    str(timer):str(out/'timer.go'),
    str(root/'internal/agent/data_lab.go'):str(base/'bridge.txt'),
    str(root/'internal/host/timers_linux_test.go'):str(base/'timers.txt')}}))
PYTHON
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -overlay="$tmp/files.json" -c ./internal/host -o "$tmp/lab"
guest=$(podman run -d --rm --network=none --systemd=always --pull=never localhost/keelstead-step-a:lab)
podman cp "$tmp/lab" "$guest:/tmp/lab"
podman exec -e KS_ISOLATED_GUEST=1 "$guest" /tmp/lab -test.v -test.run '^Test(DashboardSystemTimer|PersistentSchedules|PrivateUploads|UploadWalkLimits)$' -test.timeout=2m
