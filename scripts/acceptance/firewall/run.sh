#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# The firewall with the real UFW, the real units and a real restart. It changes
# the firewall of the machine, so it is for a throwaway Ubuntu 24.04 only, with
# UFW off and without rules, and nothing of Keelstead. Use its console, or SSH
# on port 22. Nothing is downloaded. Docker may be there, with containers.
#   run.sh build OUT   on a machine with Go. ARCH is arm64 unless set
#   OUT/run.sh first   on the throwaway machine as root. Takes five minutes
#   OUT/run.sh second  after a restart of that machine, which has to come
#                      within two minutes after the first part
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
case ${1:-} in
build)
  root=$(cd "$here/../../.." && pwd)
  mkdir -p "$2"; out=$(cd "$2" && pwd)
  cd "$root"
  export CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64}
  go build -o "$out/keelstead-agent" ./cmd/keelstead-agent
  go test -vet=off -c -o "$out/firewall.test" ./internal/firewall
  cp packaging/systemd/keelstead-firewall-undo.* "$here/run.sh" "$out/"
  exit ;;
first | second) ;;
*) sed -n '3,12p' "$0"; exit 1 ;;
esac
[[ $(id -u) = 0 ]] || { echo 'needs root' >&2; exit 1; }
# shellcheck disable=SC1091
[[ $(. /etc/os-release; echo "$ID $VERSION_ID") = 'ubuntu 24.04' ]] || { echo 'needs Ubuntu 24.04' >&2; exit 1; }
waits=/var/lib/keelstead/firewall/undo.json
t(){ echo "== $1"; KS_TEST_UFW=$1 "$here/firewall.test" -test.count=1 -test.v -test.run '^TestRealUFW$'; }
if [[ $1 = first ]]; then
  [[ ! -e /var/lib/keelstead ]] || { echo 'not a fresh machine' >&2; exit 1; }
  [[ $(ufw status) = 'Status: inactive' && $(ufw show added) = *'(None)'* ]] || { echo 'UFW is on or has rules' >&2; exit 1; }
  install -m 0755 "$here/keelstead-agent" /usr/local/bin/
  install -m 0644 "$here"/keelstead-firewall-undo.* /etc/systemd/system/
  systemctl daemon-reload
  t change
  ufw status numbered >"$here/before"
  # No agent runs here at all. Only the timer can take the change back.
  t wait
  sleep 100; [[ -e $waits ]] || { echo 'FAILED: too early'; exit 1; }
  sleep 40; [[ ! -e $waits ]] || { echo 'FAILED: not undone'; exit 1; }
  t undone
  diff "$here/before" <(ufw status numbered)
  # Once more by hand does no harm.
  /usr/local/bin/keelstead-agent firewall-undo
  t wait
  echo 'FIREWALL-FIRST-OK: restart this machine now, then run.sh second'
else
  [[ ! -e $waits ]] || { echo 'FAILED: not undone at the start'; exit 1; }
  t undone
  diff "$here/before" <(ufw status numbered)
  echo FIREWALL-OK
fi
