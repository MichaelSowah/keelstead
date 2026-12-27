#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# What v0.4.3 adds, in disposable offline guests with real Docker, Caddy,
# systemd and PostgreSQL, and with a private registry inside of each guest.
#   V042        the released ARM64 package of v0.4.2, for upgrade.py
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
  set -- upgrade.py 'access.py login' 'access.py images' 'serving.py ports' 'serving.py limits' moving.py 'stops.py 6'
  for n in 1 2 3 4; do set -- "$@" "serving.py kill runtime $n" "serving.py kill update $n"; done
fi
if [[ " $* " = *' upgrade.py '* ]]; then
  archive=${V042:-$PWD/bin/v0.4.2/keelstead-v0.4.2-linux-arm64.tar.gz}
  echo "d795461783902304bc822f1025b441a24d9c69f4944817cf7bf159944f76df6a  $archive" | shasum -a 256 -c -
  mkdir "$tmp/out/released"
  tar xzf "$archive" -C "$tmp/out/released"
  # A module cannot be called return.
  cp scripts/acceptance/variables/return.py "$tmp/out/return_.py"
fi
while [[ $# -gt 0 ]]; do
  parts=()
  for p in "${@:1:${GUESTS:-3}}"; do parts+=("extra/$p"); done
  shift ${#parts[@]}
  LAB_SCHEMA=31 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "${parts[@]}"
done
echo RUNTIME-LAB-OK
