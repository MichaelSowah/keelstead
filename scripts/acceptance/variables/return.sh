#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# A server on inventory 29 must be able to go back from the current programs
# to the released v0.4.1 at any settled moment. The released programs do the
# reading, never a build of their source.
#   V041         the released ARM64 package
#   LAB_CADDY    the Caddy of a real installation
#   NFT_DEB      as in ../folder/sites.sh
# Arguments choose the parts of return.py, each in a guest of its own.
#   return.sh older  a site and backups of v0.4.1 with a database, upgraded and
#                    restored. Needs IMAGES, what ../setup/run.sh left in OUT.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${LAB_CADDY:?Supply the Caddy of a real installation}"
archive=${V041:-$PWD/bin/v0.4.1/keelstead-v0.4.1-linux-arm64.tar.gz}
echo "3df6b837fb48d7d5758d291b750c9838222978cd135dcaee75b941f2eca2b838  $archive" | shasum -a 256 -c -
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/out/released"
tar xzf "$archive" -C "$tmp/out/released"
cp scripts/acceptance/variables/return.py "$tmp/out/"
if [[ ${1:-} = older ]]; then
  cp "${IMAGES:?Supply the images}"/{one,two}.tar "$tmp/out/"
  # A module cannot be called return.
  cp scripts/acceptance/variables/return.py "$tmp/out/return_.py"
  cp scripts/acceptance/variables/older.py "$tmp/out/"
  LAB_SCHEMA=29 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh 'extra/older.py'
  echo OLDER-LAB-OK
  exit
fi
if [[ $# = 0 ]]; then
  set -- plain changes rollback waiting 'kill 0 save' 'kill 1 saved' 'kill 2 start' 'kill 3 switch' 'kill 4 cleanup' 'kill 5 start'
fi
# Four guests at a time.
while [[ $# -gt 0 ]]; do
  parts=()
  for p in "${@:1:4}"; do parts+=("extra/return.py $p"); done
  shift ${#parts[@]}
  LAB_SCHEMA=29 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "${parts[@]}"
done
echo RETURN-LAB-OK
