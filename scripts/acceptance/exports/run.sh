#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.2 Step D. Export databases of an installed server through its real web
# service and Caddy, in disposable offline guests.
#   IMAGES      what ../setup/run.sh with OUT left there. With ENGINE=mysql the
#               databases are MySQL's, and MYSQL_DEBS is needed
#   MYSQL_DEBS  as in ../mysql/run.sh
#   LAB_CADDY   the Caddy of a real installation
#   NFT_DEB     as in ../folder/sites.sh
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${IMAGES:?Supply the images}" "${LAB_CADDY:?Supply the Caddy of a real installation}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/out"
cp "$IMAGES"/{one,two}.tar scripts/acceptance/exports/exports.py "$tmp/out/"
if [[ -e $IMAGES/mysql ]]; then
  touch "$tmp/out/mysql"
  cp -R "${MYSQL_DEBS:?Supply the MySQL packages}" "$tmp/out/debs"
fi
if [[ $# = 0 ]]; then set -- 'extra/exports.py slow' 'extra/exports.py ends'; fi
LAB_SCHEMA=30 LAB_EXTRA=$tmp/out bash scripts/acceptance/folder/sites.sh "$@"
echo EXPORTS-LAB-OK
