#!/bin/bash
# Exercise both versions on disposable labs. No worktree switch or network.
set -euo pipefail
cd "$(dirname "$0")/../../.."
lab=$(mktemp -d)
lab=$(cd "$lab" && pwd -P)
trap 'rm -rf "$lab"' EXIT
mkdir "$lab/old"
git archive c65b330 | tar -xf - -C "$lab/old"
python3 - "$lab" <<'PY'
import json, pathlib, sys
lab = pathlib.Path(sys.argv[1])
for name, base, package in [('current',pathlib.Path.cwd(),'agent'),('previous',lab/'old','host')]:
    source = pathlib.Path('scripts/acceptance/queue-five',name+'.txt').resolve()
    overlay = {str(base/'internal'/package/'compatibility_test.go'): str(source)}
    (lab/(name+'.json')).write_text(json.dumps({'Replace':overlay}))
PY
go test -overlay="$lab/current.json" -c -o "$lab/current" ./internal/agent
cd "$lab/old"
go test -overlay="$lab/previous.json" -c -o "$lab/previous" ./internal/host
KS_NEXT="$lab/current" "$lab/previous" -test.run '^TestFiveReturn$' -test.v
