#!/bin/bash
# Offline Ubuntu smoke test with the shipped ARM64 executables. Run after
# verifying both archives. Only the systemd off-state check is simulated.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=$PWD/scripts/acceptance/queue-five
scratch=$(mktemp -d)
scratch=$(cd "$scratch" && pwd -P)
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch"/{old,new}
tar xzf bin/v0.3.9/keelstead-v0.3.9-linux-arm64.tar.gz -C "$scratch/old"
tar xzf "${1:?supply candidate linux-arm64 archive}" -C "$scratch/new"
export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
# Produce real schema-5 requests and signatures before starting either agent.
mkdir "$scratch/legacy"
git archive c65b330 | tar -xf - -C "$scratch/legacy"
(
  cd "$scratch/legacy"
  printf '{"Replace":{"%s/internal/agent/seed_test.go":"%s/legacy.txt"}}\n' "$PWD" "$base" >"$scratch/legacy.json"
  go test -c -overlay="$scratch/legacy.json" -o "$scratch/seed" ./internal/agent
)
for pkg in host agent; do
  printf '{"Replace":{"%s/internal/%s/seed_test.go":"%s/%s.txt"}}\n' "$PWD" "$pkg" "$base" "$pkg" >"$scratch/$pkg.json"
  go test -c -overlay="$scratch/$pkg.json" -o "$scratch/$pkg" ./internal/"$pkg"
done
podman run -i --rm --pull=never --network=none -v "$scratch:/fixture:ro" --entrypoint bash docker.io/library/ubuntu:24.04 -seu <<'IN_GUEST'
test -f /run/.containerenv
set -o pipefail
umask 077
mkdir -m700 -p /etc/keelstead /var/lib/keelstead /var/log/keelstead /run/keelstead /srv/keelstead/sites /work
chmod 700 /srv/keelstead
cd /work
for v in old new; do (cd /fixture/$v; sha256sum -c SHA256SUMS >/dev/null; ./keelstead version); done
printf '%s\n' '#!/bin/sh' 'echo ActiveState=inactive' 'echo UnitFileState=disabled' > /usr/bin/systemctl
chmod 755 /usr/bin/systemctl
/fixture/host -test.run '^TestSeedInventory$'
/fixture/seed -test.run '^TestSeedQueue$' -test.v
queue=/var/lib/keelstead/queue.db
boot(){
  /fixture/$1/keelstead-agent &
  pid=$!
  for ((i=0;i<60;i++)); do
    if /fixture/$1/keelstead agent status >/work/status 2>/dev/null; then break;fi
    sleep .1
  done
  grep -iE '"paused": *true' status
  /fixture/$1/keelstead job list | sed -E 's/^([^{]*\{"Protocol":1,)"Version":"[^"]+"/\1"Version":"compared"/' >"$2"
  kill -TERM "$pid"
  wait "$pid"
}
boot old baseline
grep -q register baseline
grep -q rollback baseline
boot new upgraded
cmp baseline upgraded
/fixture/agent -test.run '^TestSeedHistory$'
if timeout 3 /fixture/old/keelstead-agent >refused 2>&1; then exit 1;fi
grep 'unsupported queue.db schema 6' refused
/fixture/new/keelstead queue export --to=5 --output=/work/five
cp five/queue.db "$queue"
boot old returned
grep -q launch returned
if /fixture/old/keelstead queue export --to=4 --output=/work/four >blocked 2>&1;then exit 1;fi
grep 'inconsistent or unverified dashboard action history' blocked
test ! -e /work/four
boot new restored
cmp returned restored
/fixture/new/keelstead queue export --to=5 --output=/work/again
cmp five/api_actions.jsonl again/api_actions.jsonl
echo 'PASS packaged agent and CLI 5 to 6 to 5 to 6'
IN_GUEST
