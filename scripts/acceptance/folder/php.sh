#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Native AMD64 only: an absolute SERVER_ROOT on both pinned FrankenPHP images,
# with the same container restrictions Keelstead applies.
set -euo pipefail
test "$(uname -sm)" = 'Linux x86_64' || { echo 'native Linux AMD64 required' >&2; exit 2; }
docker version --format 'docker {{.Server.Version}} {{.Server.Arch}}'
standard=$(cd "$(dirname "$0")/../../.." && pwd)/internal/engine/frankenphp.txt
tmp=$(mktemp -d)
tag=keelstead-folder-php
c=keelstead-folder-php
clean(){
  docker rm -f "$c" >/dev/null 2>&1 || true
  docker image rm "$tag:84" "$tag:85" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap clean EXIT
mkdir -p "$tmp"/app/{public,web/assets,empty,sub/web}
echo '<?php echo "default-page ", getcwd(), "\n";' >"$tmp/app/public/index.php"
echo '<?php echo "web-page ", $_SERVER["DOCUMENT_ROOT"], "\n";' >"$tmp/app/web/index.php"
echo '<?php echo "app-page\n";' >"$tmp/app/index.php"
echo asset-file >"$tmp/app/web/assets/a.txt"
echo private-file >"$tmp/app/private.txt"
cat >"$tmp/Dockerfile" <<'D'
ARG PHP_BASE
FROM ${PHP_BASE}
RUN setcap -r /usr/local/bin/frankenphp
ENV SERVER_NAME=:8080 XDG_DATA_HOME=/tmp/data XDG_CONFIG_HOME=/tmp/config HOME=/tmp FRANKENPHP_CONFIG="num_threads 2"
WORKDIR /app
COPY app/ /app/
USER 65532:65532
EXPOSE 8080
D

fail(){ echo "FAIL $*"; docker logs "$c" 2>&1 | tail -20; exit 1; }
start(){ # version, then extra docker options
  local v=$1; shift
  docker rm -f "$c" >/dev/null 2>&1 || true
  docker run -d --pull=never --name "$c" --user 65532:65532 --read-only --cap-drop ALL \
    --security-opt no-new-privileges=true --tmpfs /tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777 \
    --memory 256m --memory-swap 256m --cpus .5 --pids-limit 128 -p 127.0.0.1:18080:8080 "$@" "$tag:$v" >/dev/null
  for _ in {1..100}; do
    test "$(docker inspect -f '{{.State.Running}}' "$c")" = true || return 1
    curl -s -o /dev/null http://127.0.0.1:18080/ && return 0
    sleep .1
  done
  return 1
}
get(){ curl -s --path-as-is -o "$tmp/body" -w '%{http_code}' "http://127.0.0.1:18080$1"; }
page(){ # label, path, status, body text
  local code; code=$(get "$2")
  test "$code" = "$3" || fail "$1: $2 returned $code, want $3: $(head -c 200 "$tmp/body")"
  grep -qF -- "$4" "$tmp/body" || fail "$1: $2 body: $(head -c 200 "$tmp/body")"
  echo "ok   $1: $2 $code"
}
# Neither a refused start nor an error status can pass a health check.
unhealthy(){ # label, SERVER_ROOT
  if ! start "$v" -e "SERVER_ROOT=$2"; then
    test "$(docker inspect -f '{{.State.Running}}' "$c")" = false || fail "$1 hung"
    echo "ok   $1: the container stopped"
    return
  fi
  for path in / /index.php /private.txt; do
    code=$(get "$path")
    case $code in 4??|5??) echo "ok   $1: $path $code" ;; *) fail "$1: $path returned $code" ;; esac
    if grep -qE 'default-page|web-page|app-page|private-file' "$tmp/body"; then fail "$1 served application files"; fi
  done
}

for item in \
  84=docker.io/dunglas/frankenphp@sha256:94ec13e94d23904e254e9404a01a11e554c9544e8f78116f1d20c34d543c8637 \
  85=docker.io/dunglas/frankenphp@sha256:4504f907fdb59012a7ffa020a37854f707d78f380b2675e762bb7377a4ef1b23; do
  v=${item%%=*}
  docker build -q --platform linux/amd64 --build-arg "PHP_BASE=${item#*=}" -t "$tag:$v" "$tmp" >/dev/null
  docker run --rm "$tag:$v" frankenphp version
  docker run --rm "$tag:$v" sh -c 'test ! -e /etc/frankenphp/Caddyfile.d && cat /etc/frankenphp/Caddyfile' |
    sed 's/^[[:space:]]*//' | grep -vE '^(#|$)' | diff "$standard" - || fail "php$v has another server configuration"

  start "$v" || fail "php$v default start"
  page "php$v default" / 200 default-page

  start "$v" -e SERVER_ROOT=/app/web || fail "php$v folder start"
  page "php$v real folder" / 200 'web-page /app/web'
  page "php$v real folder" /assets/a.txt 200 asset-file
  for path in /private.txt /../private.txt /%2e%2e/private.txt /..%2fprivate.txt; do
    code=$(get "$path")
    if grep -q private-file "$tmp/body"; then fail "php$v served $path from outside"; fi
    echo "ok   php$v real folder: $path stays outside ($code)"
  done
  test "$(docker exec "$c" pwd)" = /app || fail "php$v commands left the application folder"
  echo "ok   php$v commands stay in /app"

  # An absolute root must not depend on the image's working directory.
  start "$v" -e SERVER_ROOT=/app/web -w /app/sub || fail "php$v other working directory"
  page "php$v other working directory" / 200 'web-page /app/web'

  start "$v" -e SERVER_ROOT=/app || fail "php$v application folder"
  page "php$v folder ." / 200 app-page

  unhealthy "php$v empty folder" /app/empty
  unhealthy "php$v missing folder" /app/missing
done
echo PHP-FOLDER-OK
