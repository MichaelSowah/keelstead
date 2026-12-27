#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.4 Step D. Saved commands of a small PHP project and of a real Laravel, in
# the disposable offline guests of ../folder/sites.sh. It takes the finished
# images of ../setup/run.sh.
#   IMAGES       the name of those images, localhost/ks-setup or -mysql
#   DEBS         Ubuntu's MySQL packages, for ENGINE=mysql
#   LAB_CADDY    the Caddy of a real installation, for Put online
#   NFT_DEB      as in sites.sh
# Arguments: 'commands.py plain', 'commands.py laravel', 'commands.py kill N',
# 'commands.py stops', 'commands.py cron', 'commands.py registry'.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
engine=${ENGINE:-postgresql} images=${IMAGES:-localhost/ks-setup}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/extra" "$tmp/build"
if [[ $engine = mysql ]]; then
  touch "$tmp/extra/mysql"
  cp -R "${DEBS:?Supply the MySQL packages}" "$tmp/extra/debs"
fi
cp "$here/commands.py" "$here/../runtime/common.py" "$tmp/extra/"
cp "$here/tool.php" "$tmp/build/"
plain(){ # name, release, more
  printf '%s\n' "FROM $images:plain-1" 'USER 0' 'COPY tool.php /app/tool.php' "RUN echo $2 >/app/release.txt $3" 'USER 65532:65532' >"$tmp/build/Dockerfile"
  podman build -q --pull=never --network=none -t "localhost/ks044-commands:$1" "$tmp/build" >/dev/null
  podman save -q --format oci-archive -o "$tmp/extra/$1.tar" "localhost/ks044-commands:$1"
}
for n in 1 2 3; do plain "tool-$n" "$n" ''; done
plain tool-broken broken '&& touch /app/broken'
for n in one two broken; do podman save -q --format oci-archive -o "$tmp/extra/$n.tar" "$images:$n"; done
parts=()
for p in "$@"; do parts+=("extra/$p"); done
LAB_EXTRA=$tmp/extra bash "$here/../folder/sites.sh" "${parts[@]}"
