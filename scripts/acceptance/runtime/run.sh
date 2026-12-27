#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# What v0.4.3 adds and the return to it, in disposable offline guests with real
# Docker, Caddy, systemd and PostgreSQL, and with a private registry in each.
#   V042        the released ARM64 package of v0.4.2, for upgrade.py
#   V043        the ARM64 package of v0.4.3 with V043_SHA256, for back.py. A
#               release has to use the released one
#   LAB_CADDY   the Caddy of a real installation
#   NFT_DEB     as in ../folder/sites.sh
#   GUESTS      how many guests may run at a time, 3 unless set
# Arguments choose the parts, each in a guest of its own.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${LAB_CADDY:?Supply the Caddy of a real installation}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/out"
cp scripts/acceptance/runtime/*.py "$tmp/out/"
if [[ $# = 0 ]]; then
  set -- upgrade.py back.py 'access.py login' 'access.py images' 'serving.py ports' 'serving.py limits' moving.py 'stops.py 6'
  for n in 1 2 3 4; do set -- "$@" "serving.py kill runtime $n" "serving.py kill update $n"; done
fi
earlier(){ # package, checksum
  echo "$2  $1" | shasum -a 256 -c -
  rm -rf "$tmp/out/released"
  mkdir "$tmp/out/released"
  tar xzf "$1" -C "$tmp/out/released"
  # A module cannot be called return.
  cp scripts/acceptance/variables/return.py "$tmp/out/return_.py"
}
if [[ " $* " = *' back.py '* ]]; then
  earlier "${V043:?Supply the package of v0.4.3}" "${V043_SHA256:?Supply its checksum}"
  LAB_SCHEMA=32 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh extra/back.py
  for p in "$@"; do shift; if [[ $p != back.py ]]; then set -- "$@" "$p"; fi; done
fi
if [[ " $* " = *' upgrade.py '* ]]; then
  earlier "${V042:-$PWD/bin/v0.4.2/keelstead-v0.4.2-linux-arm64.tar.gz}" d795461783902304bc822f1025b441a24d9c69f4944817cf7bf159944f76df6a
fi
while [[ $# -gt 0 ]]; do
  parts=()
  for p in "${@:1:${GUESTS:-3}}"; do parts+=("extra/$p"); done
  shift ${#parts[@]}
  LAB_SCHEMA=32 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "${parts[@]}"
done
echo RUNTIME-LAB-OK
