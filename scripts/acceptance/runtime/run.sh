#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# What v0.4.3 adds, in disposable offline guests with real Docker, Caddy,
# systemd and PostgreSQL, and with a private registry inside of each guest.
#   V042        the released package of v0.4.2 for ARCH, for upgrade.py
#   LAB_CADDY   the Caddy of a real installation
#   NFT_DEB     as in ../folder/sites.sh
#   REHEARSAL   a folder with rehearsal-1.tar and rehearsal-2.tar, the images
#               of the v0.4.3 rehearsal guide, for rehearsal.py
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
  archive=$(bash scripts/acceptance/variables/released.sh)
  mkdir "$tmp/out/released"
  tar xzf "$archive" -C "$tmp/out/released"
  # A module cannot be called return.
  cp scripts/acceptance/variables/return.py "$tmp/out/return_.py"
fi
if [[ " $* " = *' rehearsal.py '* ]]; then
  cp "${REHEARSAL:?Supply the folder with the two images}"/rehearsal-[12].tar "$tmp/out/"
fi
while [[ $# -gt 0 ]]; do
  parts=()
  for p in "${@:1:${GUESTS:-3}}"; do parts+=("extra/$p"); done
  shift ${#parts[@]}
  LAB_SCHEMA=31 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "${parts[@]}"
done
echo RUNTIME-LAB-OK
