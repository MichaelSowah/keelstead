#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.2 Step C. Install MySQL with the real command in disposable offline
# guests, then repeat the setup checks with MySQL databases.
#   MYSQL_DEBS  a folder with Ubuntu's packages of mysql-server-8.0, those it
#               needs, and their Packages file
#   IMAGES      what ../setup/run.sh with ENGINE=mysql and OUT left there
#   LAB_CADDY   the Caddy of a real installation
#   NFT_DEB     as in ../folder/sites.sh
# Arguments choose the parts, each in a guest of its own, three at a time.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${MYSQL_DEBS:?Supply the MySQL packages}" "${IMAGES:?Supply the images}" "${LAB_CADDY:?Supply the Caddy of a real installation}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R "$IMAGES" "$tmp/out"
cp -R "$MYSQL_DEBS" "$tmp/out/debs"
cp scripts/acceptance/mysql/mysql.py "$tmp/out/"
if [[ $# = 0 ]]; then
  set -- 'extra/mysql.py' 'extra/mysql.py cut' 'setup.py whole' 'setup.py plain' 'setup.py stops' 'setup.py databases' 'setup.py private' 'setup.py kill 0' 'setup.py kill 1' 'setup.py kill 2' 'setup.py kill 3'
fi
while [[ $# -gt 0 ]]; do
  parts=("${@:1:3}")
  shift ${#parts[@]}
  LAB_SCHEMA=38 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "${parts[@]}"
done
echo MYSQL-LAB-OK
