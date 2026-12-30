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
for needle,call in [('if t.control(ctx, "daemon-reload") != nil ||', 'removing'),('loaded, e := t.read(ctx)','reloaded'),('end, e := t.read(ctx)','restarted')]:
    assert src.count(needle)==1
    src=src.replace(needle, 'timerProbe("'+call+'")\n'+needle)
(out/'timer.go').write_text(src)
(out/'files.json').write_text(json.dumps({'Replace':{
    str(timer):str(out/'timer.go'),
    str(root/'internal/agent/data_lab.go'):str(base/'bridge.txt'),
    str(root/'internal/host/timers_linux_test.go'):str(base/'timers.txt')}}))
PYTHON
CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64} go test -overlay="$tmp/files.json" -c ./internal/host -o "$tmp/lab"
guest=$(podman run -d --rm ${GUEST_NAME:+--name "$GUEST_NAME"} --network=none --systemd=always --pull=never "${GUEST_IMAGE:-localhost/keelstead-step-a:lab}")
# systemd mounts and cleans /tmp while it starts.
for _ in {1..60}; do
  state=$(podman exec "$guest" systemctl is-system-running 2>/dev/null || true)
  [[ $state == running || $state == degraded ]] && break
  sleep 1
done
[[ $state == running || $state == degraded ]] || { echo "the guest did not start: $state" >&2; exit 1; }
podman cp "$tmp/lab" "$guest:/tmp/lab"
podman exec -e KS_ISOLATED_GUEST=1 "$guest" /tmp/lab -test.v -test.run '^Test(DashboardSystemTimer|PersistentSchedules|ScheduleKinds|ScheduleDeletesItsOld|ScheduleNeverDeletes|ScheduleCutWhileDeleting|SchedulePins|ScheduledRun|PrivateUploads|UploadWalkLimits)$' -test.timeout=8m
