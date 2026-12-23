#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Delay individual I/O boundaries only in a disposable Go test build.
set -euo pipefail
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
python3 - "$tmp" <<'PY'
import json, pathlib, sys
out = pathlib.Path(sys.argv[1])
host = pathlib.Path.cwd() / 'internal/host'
files = {str(host / 'a2_storage_test.go'): str(pathlib.Path.cwd() / 'scripts/acceptance/data/storage.txt')}
base = pathlib.Path.cwd() / 'scripts/acceptance/data'
files[str(host.parent/'agent/data_lab.go')] = str(base/'bridge.txt')
files[str(host/'a2_writer_test.go')] = str(base/'writer.txt')
for source, hooks in [
    ('snapshot.go', [('// The live file and VACUUM INTO snapshot', 'snapshot')]),
    ('backup.go', [('capture, stop := watchCapture(ctx)', 'claim'),
                   ('if err = checkArchive(ctx, path, r);', 'verification'),
                   ('if err = parent.Sync();', 'publish-sync'),
                   ('return l.publishCoverage(ctx, m, published, r)', 'records')]),
    ('routes.go', [('if s.Direct() && op == "site.restart" {', 'writer')]),
]:
    text = (host/source).read_text()
    for needle, phase in hooks:
        assert text.count(needle) == 1, (source, needle)
        invoke = 'labIO(ctx, "'+phase+'")'
        if phase == 'writer':
            invoke = 'if op == "site.rollback" { '+invoke+' }'
        text = text.replace(needle, invoke+'\n\t'+needle)
    (out/source).write_text(text)
    files[str(host/source)] = str(out/source)
(out/'overlay.json').write_text(json.dumps({'Replace':files}))
PY
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -overlay="$tmp/overlay.json" -o "$tmp/storage" ./internal/host
# Put the inventory, load file and backup root on the guest filesystem,
# never in Podman's temporary memory filesystem or the Mac fixture mount.
podman run --rm -i --pull=never --network=none -v "$tmp:/fixture:ro" --entrypoint bash localhost/keelstead-dashboard-lab -seu <<'LAB'
mkdir -m700 /disk
export TMPDIR=/disk
uname -sm
df -T "$TMPDIR"
test "$(stat -f -c %T "$TMPDIR")" != tmpfs
/fixture/storage -test.run '^TestDataStorage$' -test.v -test.timeout 20m
LAB
