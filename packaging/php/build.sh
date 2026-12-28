#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Builds and tests one of Keelstead's PHP images for the processor of this
# machine: packaging/php/build.sh 8.5
# It publishes nothing. The result is the local image keelstead-php:8.5.
# SOURCE and REVISION go into its labels: the repository and its commit. Without
# them images.py does not publish the image.
set -euo pipefail
cd "$(dirname "$0")/../.."
php=${1:?expected a PHP version such as 8.5}
case $(uname -m) in
  x86_64) processor=amd64 ;;
  aarch64 | arm64) processor=arm64 ;;
  *) echo "no image for this processor" >&2; exit 1 ;;
esac
digest=$(awk -v p="$php" -v a="$processor" '$1 == p && $2 == a { print $3 }' packaging/php/bases.txt)
if ! [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "packaging/php/bases.txt has no digest for PHP $php on $processor" >&2
  exit 1
fi
extensions="pdo_pgsql pgsql pdo_mysql mysqli redis-6.4.0 intl gd zip bcmath pcntl exif"
# The official image of 8.6 comes without it.
[ "$php" != 8.6 ] || extensions="$extensions mbstring"
# The licences of Keelstead's files, FrankenPHP and PHP. The packages of the
# system have their own in /usr/share/doc. PHP has another licence since 8.6
# (LICENSE in /usr/src/php.tar.xz), but its extension redis keeps the old one.
licenses="AGPL-3.0-only AND MIT AND PHP-3.01"
[ "$php" != 8.6 ] || licenses="AGPL-3.0-only AND MIT AND BSD-3-Clause AND PHP-3.01"
docker build --file packaging/php/Dockerfile --tag "keelstead-php:$php" \
  --label "org.opencontainers.image.source=${SOURCE:-}" --label "org.opencontainers.image.revision=${REVISION:-}" \
  --label "org.opencontainers.image.licenses=$licenses" \
  --build-arg "BASE=docker.io/dunglas/frankenphp@$digest" --build-arg "EXTENSIONS=$extensions" .
packaging/php/test.sh "keelstead-php:$php" "$php"
