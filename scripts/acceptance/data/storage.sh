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
    ('snapshot.go', [('if err = live.Snapshot(ctx, p.path);', 'snapshot')]),
    ('backup.go', [('capture, stop := watchCapture(ctx)', 'claim'),
                   ('if err = checkArchive(ctx, path, r);', 'verification'),
                   ('if err = parent.Sync();', 'publish-sync')]),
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
go test -count=1 -overlay="$tmp/overlay.json" -run '^TestDataStorage' -v ./internal/host
