#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Every lab of a release, with its packaged programs, in disposable offline
# guests. Nothing is downloaded. The labs named source, files, composer, folders
# and node build their programs from this folder, so check out the commit of the
# package first.
#   ARCH             arm64 unless set. amd64 needs a native host and a
#                    GUEST_IMAGE that already contains nftables
#   PKG, PKG_SHA256  the package and its checksum
#   V042             the released package of v0.4.2
#   V043             the package of v0.4.3, for the return on inventory 31
#   V043_SHA256      its checksum
#   NFT_DEB          as in folder/sites.sh, for arm64 only. Files, composer and
#                    folders need it too
#   LAB_CADDY        the Caddy of a real installation
#   IMAGES           what setup/run.sh left in OUT
#   MYSQL_IMAGES     the same with ENGINE=mysql
#   MYSQL_DEBS       as in mysql/run.sh
#   COMPOSER_PHAR    the pinned composer.phar, for files and composer
#   PHP_IMAGES       the name of the local images of packaging/php, tags 8.4,
#                    8.5 and 8.6, for files, composer and folders, if not
#                    localhost/keelstead-php
#   NODE_DRIVER, NODE_NEXT
#                    as in node/lab.sh
#   PYTHON_PACKAGES, GO_PROGRAMS
#                    as in programs/lab.sh
#   UV               the pinned program, as in composer/lab.sh
#   WP_CLI           the pinned wp-cli.phar
#   WP_PACKAGES      as in wordpress/lab.sh
#   APP_IMAGES       as in apps/lab.sh, if not the six applications there
#   NODE_IMAGES      the same, if not the local images of packaging/node
#   FILES_PACKAGE=1  after the PHP images are published: the labs named files
#                    take the programs of the package and the published images
#                    in PHP_ARCHIVES, as in files/lab.sh. Without it they build
#                    their programs, and this script says what is still missing
#   APP_IMAGE        the Laravel of files, as in files/lab.sh
#   GUEST_IMAGE      the guest, if not localhost/ks0313-ci-guest:lab
#   LOGS             a folder for one log of each lab
#   GUESTS           how many guests may run at a time, 3 unless set
# Arguments choose labs by their number, or a kind such as files. Without any,
# all of them run. A missing file or image of the list above ends this script
# before the first lab.
set -uo pipefail
cd "$(dirname "$0")/../.."
: "${PKG:?}" "${PKG_SHA256:?}" "${V042:?}" "${V043:?}" "${V043_SHA256:?}" "${LAB_CADDY:?}" "${IMAGES:?}" "${MYSQL_IMAGES:?}" "${MYSQL_DEBS:?}" "${COMPOSER_PHAR:?}" "${NODE_DRIVER:?}" "${NODE_NEXT:?}" "${PYTHON_PACKAGES:?}" "${GO_PROGRAMS:?}" "${UV:?}" "${WP_CLI:?}" "${WP_PACKAGES:?}" "${LOGS:?}"
if [[ ${ARCH:-arm64} = arm64 ]]; then : "${NFT_DEB:?}"; fi
export PKG PKG_SHA256 V042 V043 V043_SHA256 LAB_CADDY MYSQL_DEBS COMPOSER_PHAR NODE_DRIVER NODE_NEXT PYTHON_PACKAGES GO_PROGRAMS UV WP_CLI WP_PACKAGES
php=${PHP_IMAGES:-localhost/keelstead-php}
labs=(
  'postgresql setup.py whole' 'mysql setup.py whole'
  'postgresql setup.py databases' 'mysql setup.py databases'
  'postgresql setup.py private' 'mysql setup.py private'
  'mysql setup.py plain' 'postgresql setup.py journey'
  'mysql extra/mysql.py cut' 'postgresql continuity.py restarts'
  'return changes' 'return older'
  'runtime upgrade.py' 'runtime access.py login' 'runtime access.py images'
  'runtime serving.py ports' 'runtime serving.py limits' 'runtime moving.py' 'runtime stops.py 6'
  'runtime serving.py kill runtime 1' 'runtime serving.py kill runtime 2'
  'runtime serving.py kill runtime 3' 'runtime serving.py kill runtime 4'
  'runtime serving.py kill update 1' 'runtime serving.py kill update 2'
  'runtime serving.py kill update 3' 'runtime serving.py kill update 4'
  'commands commands.py plain' 'commands commands.py laravel' 'commands commands.py stops' 'commands commands.py cron'
  'commands commands.py registry' 'runtime back.py'
  'files files.py whole' 'files files.py composer' 'files files.py many' 'files files.py kill 0' 'files files.py kill 1'
  'files files.py kill 2' 'files files.py kill 3'
  'source staging/run.sh' 'source registry.sh' 'source update/run.sh'
  'files files.py saved' 'files files.py promote 0' 'files files.py promote 1' 'files files.py promote 2'
  'files files.py promote 3' 'composer TestPackageLab' 'folders TestFoldersDocker'
  'files files.py away live' 'files files.py away plain' 'files files.py answers'
  'files pushes.py steps' 'files pushes.py kill 0' 'files pushes.py kill 1' 'files pushes.py kill 2' 'files pushes.py kill 3' 'files pushes.py copy 0'
  'files static.py whole' 'files static.py kill 0' 'files static.py kill 1' 'files static.py kill 2' 'files static.py kill 3'
  'node TestNodeDocker' 'programs TestProgramsDocker'
  'composer TestPythonLabInstall' 'composer TestPythonLabRefusals'
  'proxy proxy.py' 'apps TestAppsDocker' 'wordpress TestWordPressDocker'
)
one(){ # number of the lab
  local lab=${labs[$1-1]} kind part log status=0 begun=$SECONDS
  kind=${lab%% *} part=${lab#* }
  log=$LOGS/$(printf %02d "$1")-$kind-${part//[^a-z0-9]/-}.log
  case $kind in
  postgresql) LAB_SCHEMA=40 LAB_EXTRA=$IMAGES bash scripts/acceptance/folder/sites.sh "$part" ;;
  mysql) IMAGES=$MYSQL_IMAGES bash scripts/acceptance/mysql/run.sh "$part" ;;
  runtime) bash scripts/acceptance/runtime/run.sh "$part" ;;
  # This one takes the images that setup/run.sh left in podman.
  commands) env -u IMAGES bash scripts/acceptance/commands/run.sh "$part" ;;
  files) PHP_IMAGES="$php" bash scripts/acceptance/files/lab.sh "$part" ;;
  composer) PYTHON_IMAGE=${PYTHON_IMAGE:-localhost/keelstead-python:3.14} PHP_IMAGE=$php:8.5 LAB_NAME=keelstead-composer-$$ bash scripts/acceptance/composer/lab.sh "$part" ;;
  folders) PHP_IMAGES="$php:8.4 $php:8.5 $php:8.6" LAB_NAME=keelstead-folders-$$ bash scripts/acceptance/folders/lab.sh ;;
  node) LAB_NAME=keelstead-node-$$ bash scripts/acceptance/node/lab.sh ;;
  programs) LAB_NAME=keelstead-programs-$$ bash scripts/acceptance/programs/lab.sh ;;
  proxy) bash scripts/acceptance/proxy/run.sh ;;
  wordpress) PHP_IMAGE=$php:8.5 LAB_NAME=keelstead-wordpress-$$ bash scripts/acceptance/wordpress/lab.sh ;;
  apps) LAB_NAME=keelstead-apps-$$ bash scripts/acceptance/apps/lab.sh ;;
  source) NAME=keelstead-lab-$$ bash "scripts/acceptance/$part" ;;
  return) IMAGES=$IMAGES bash scripts/acceptance/variables/return.sh "$part" ;;
  esac >"$log" 2>&1 || status=$?
  # The bash of macOS ends with 0 when an input is missing and a trap runs.
  if grep -qE '\.sh: line [0-9]+: [A-Za-z0-9_]+: ' "$log"; then status=1; fi
  echo "$([[ $status = 0 ]] && echo passed || echo FAILED)  $((SECONDS-begun)) s  $1  $lab"
  return "$status"
}
if [[ ${1:-} = --one ]]; then one "$2"; exit; fi
missing=
for f in "$PKG" "$V042" "$V043" "$LAB_CADDY" "$COMPOSER_PHAR" "$IMAGES" "$MYSQL_IMAGES" "$MYSQL_DEBS" "$NODE_DRIVER" "$NODE_NEXT" "$PYTHON_PACKAGES" "$GO_PROGRAMS" "$UV" "$WP_CLI" "$WP_PACKAGES" ${NFT_DEB:+"$NFT_DEB"}; do
  [[ -e $f ]] || { echo "missing: $f" >&2; missing=1; }
done
for i in "$php:8.4" "$php:8.5" "$php:8.6" ${NODE_IMAGES-localhost/keelstead-node:24 localhost/keelstead-node:26} ${PYTHON_IMAGES-localhost/keelstead-python:3.13 localhost/keelstead-python:3.14} "${GO_IMAGE:-localhost/keelstead-go:13}" "${APP_IMAGE:-localhost/ks-setup:one}" "${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}"; do
  podman image exists "$i" || { echo "missing image: $i" >&2; missing=1; }
done
if [[ ${FILES_PACKAGE:-} = 1 ]]; then
  for v in 8.4 8.5 8.6; do [[ -f ${PHP_ARCHIVES:-}/php-$v.tar ]] || { echo "missing: PHP_ARCHIVES with php-$v.tar" >&2; missing=1; }; done
fi
[[ -z $missing ]] || exit 1
mkdir -p "$LOGS"
if [[ $# = 0 ]]; then
  # shellcheck disable=SC2046
  set -- $(seq ${#labs[@]})
fi
chosen=()
for a; do
  if [[ $a =~ ^[0-9]+$ ]]; then chosen+=("$a"); continue; fi
  found=
  for i in "${!labs[@]}"; do if [[ ${labs[$i]%% *} = "$a" ]]; then chosen+=($((i+1))); found=1; fi; done
  [[ -n $found ]] || { echo "no labs named $a" >&2; exit 1; }
done
export IMAGES MYSQL_IMAGES LOGS
status=0
if printf '%s\n' "${chosen[@]}" | xargs -n1 -P"${GUESTS:-3}" bash scripts/acceptance/all.sh --one; then
  echo ALL-LABS-OK
else
  echo 'FAILED, see the logs in '"$LOGS"
  status=1
fi
if [[ ${FILES_PACKAGE:-} != 1 ]]; then
  echo 'STILL MISSING before a tag: the labs named files with the package and the published PHP images, FILES_PACKAGE=1.'
fi
exit "$status"
