#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Files and SFTP with the real units, a real kernel and a real SSH client. It
# makes users and services, so it is for a throwaway Ubuntu 24.04 only, with
# openssh-server and openssh-client and nothing of Keelstead. Nothing is
# downloaded on the machine.
#   run.sh build OUT   on a machine with Go. ARCH is arm64 unless set
#   OUT/run.sh first   on the throwaway machine as root
#   OUT/run.sh second  after a restart of that machine
# COUNT is how many files of 16 KiB the measurement uses, 9999 unless set.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
case ${1:-} in
build)
  root=$(cd "$here/../../.." && pwd)
  mkdir -p "$2"; out=$(cd "$2" && pwd)
  cd "$root"
  export CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64}
  go build -o "$out/keelstead-agent" ./cmd/keelstead-agent
  for p in sitefiles sftp host; do go test -vet=off -c -o "$out/$p.test" "./internal/$p"; done
  cp packaging/systemd/keelstead-files.socket packaging/systemd/keelstead-files@.service packaging/systemd/keelstead-sftp.service "$out/"
  cp packaging/sysusers.d/keelstead-api.conf "$out/sysusers.conf"
  cp "$here/run.sh" "$out/"
  exit ;;
first | second) ;;
*) sed -n '3,11p' "$0"; exit 1 ;;
esac
[[ $(id -u) = 0 ]] || { echo 'needs root' >&2; exit 1; }
# shellcheck disable=SC1091
[[ $(. /etc/os-release; echo "$ID $VERSION_ID") = 'ubuntu 24.04' ]] || { echo 'needs Ubuntu 24.04' >&2; exit 1; }
export TMPDIR=/root KS_TEST_SFTP=1 KS_TEST_FILES_UNIT=1 KS_TEST_FILES_COUNT=${COUNT:-9999}
state=/var/lib/ks-sftp-lab
t(){ # program, tests. The last line of a run says PASS, also if all were skipped.
  local log mask=0077; log=$(mktemp) # The umask of the unit of the agent.
  [[ $1 != sitefiles ]] || mask=0022  # The file helper sets its own.
  echo "== $1 $2"
  (umask $mask; exec timeout 900 "$here/$1.test" -test.count=1 -test.v -test.run "$2") >"$log" 2>&1 || { cat "$log"; accounts; exit 1; }
  # That one is a part of TestInstalledHelper and runs inside the unit.
  if grep -- '^--- SKIP' "$log" | grep -v TestInsideTheHelper; then echo 'FAILED: a test was left out'; exit 1; fi
  grep -E '^--- PASS| ms for |^PASS' "$log"; rm -f "$log"
}
accounts(){ # which users and groups there are, and who made them
  echo '-- accounts'; grep -H '^ks-' /etc/passwd /etc/group || true
  journalctl --no-pager -o short-precise -t useradd -t userdel -t groupadd -t groupdel | tail -40
}
normal(){ find /etc/ssh -type f -exec sha256sum {} + | sort; }
if [[ $1 = first ]]; then
  for f in /srv/keelstead /etc/keelstead /etc/keelstead-sftp; do [[ ! -e $f ]] || { echo "not a fresh machine: $f" >&2; exit 1; }; done
  uname -srm; ssh -V 2>&1; systemctl --version | head -1
  mkdir -p "$state"; normal >"$state/normal"; cat /proc/sys/kernel/random/boot_id >"$state/boot"
  install -m 0755 "$here/keelstead-agent" /usr/local/bin/
  install -m 0644 "$here"/keelstead-*.s* /etc/systemd/system/
  install -D -m 0644 "$here/sysusers.conf" /etc/sysusers.d/keelstead-api.conf
  systemd-sysusers /etc/sysusers.d/keelstead-api.conf
  systemctl daemon-reload; systemctl enable --now keelstead-files.socket
  t sitefiles .
  t sftp '^Test(Account|Changes|Names|Port)$'
  t host '^Test(Disk|SFTP|FilesHealth|PurgeTrash)'
  KS_TEST_SFTP_REBOOT=before t sftp '^TestReboot$'
  systemctl is-active --quiet keelstead-sftp
  echo 'SFTP-FIRST-OK: restart this machine, then run.sh second'
else
  [[ $(cat /proc/sys/kernel/random/boot_id) != "$(cat "$state/boot")" ]] || { echo 'the machine was not restarted' >&2; exit 1; }
  if systemctl is-active --quiet keelstead-sftp; then echo 'FAILED: it started without its folders'; exit 1; fi
  accounts | sed '/^[A-Z]/d'
  KS_TEST_SFTP_REBOOT=after t sftp '^TestReboot$'
  t sftp '^TestAccount$'
  t host '^TestSFTP(Working)?Server$'
  diff "$state/normal" <(normal)
  echo SFTP-OK
fi
