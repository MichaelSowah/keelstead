#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 Step G. Install the current programs in disposable ARM64 guests and
# drive every site type through its folder life cycle with the real commands,
# agent, API, Docker, Caddy, PostgreSQL and systemd. No network, no host files.
# Arguments choose the parts, each in a guest of its own. ARCH=amd64 needs a
# native host and a GUEST_IMAGE that already contains nftables.
# PKG and PKG_SHA256 choose a release package. Otherwise the source is built, and
# COMPOSER_PHAR is the pinned composer.phar, UV the pinned uv for ARCH and WP_CLI
# the pinned wp-cli.phar. A package contains all three.
set -euo pipefail
cd "$(dirname "$0")/../../.."
src=$PWD/scripts/acceptance/folder
image=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
g=$(mktemp -d)
cleanup(){
  if compgen -G "$g/*.id" >/dev/null; then cat "$g"/*.id | xargs podman rm -f -v >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
mkdir "$g/lab"
arch=${ARCH:-arm64}
if [[ $arch = arm64 ]]; then
  cp "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}" "$g/lab/nft.deb"
  echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
fi
export CGO_ENABLED=0 GOOS=linux GOARCH=$arch
if [[ -n ${PKG:-} ]]; then
  echo "${PKG_SHA256:?Supply the checksum of the package}  $PKG" | shasum -a 256 -c - >/dev/null
  mkdir "$g/pkg"
  tar xzf "$PKG" -C "$g/pkg"
  (cd "$g/pkg" && shasum -a 256 -c SHA256SUMS >/dev/null)
  echo "package $(head -1 "$g/pkg/REVISION")"
  for name in keelstead keelstead-agent keelstead-api; do cp "$g/pkg/$name" "$g/lab/$name"; done
  for name in composer.phar uv wp-cli.phar; do
    if [[ -f $g/pkg/$name ]]; then cp "$g/pkg/$name" "$g/lab/"; fi
  done
  # The units come from packaging/, so they must be those of the package.
  for f in "$g"/pkg/*.service "$g"/pkg/*.socket; do cmp "$f" "packaging/systemd/${f##*/}"; done
  for kind in sysusers tmpfiles; do cmp "$g/pkg/keelstead-api.$kind" "packaging/$kind.d/keelstead-api.conf"; done
else
  cp "${COMPOSER_PHAR:?Supply the pinned composer.phar}" "$g/lab/composer.phar"
  cp "${UV:?Supply the pinned uv}" "$g/lab/uv"
  cp "${WP_CLI:?Supply the pinned wp-cli.phar}" "$g/lab/wp-cli.phar"
  for name in keelstead keelstead-agent keelstead-api; do go build -trimpath -o "$g/lab/$name" "./cmd/$name"; done
fi
cp "$src/web.txt" "$g/web.go"
go build -o "$g/lab/web" "$g/web.go"
cp "$src/../update/visit.txt" "$g/visit.go"
go build -o "$g/lab/visit" "$g/visit.go"
cp -R packaging internal/engine/frankenphp.txt internal/host/testdata/inventory-v1.sql "$src/sites.py" "$src/kill.py" "$src/laravel.py" "$src/../update/continuity.py" "$src/../update/reboot.py" "$src/../setup/setup.py" "$src/../setup/changes.py" "$g/lab/"
# LAB_NAME begins the names of the guests.
# LAB_SCHEMA=29 to 40 repeats the same checks after the next upgrades.
for v in 29 30 31 32 33 34 35 36 37 38 39 40; do
  if [[ ${LAB_SCHEMA:-28} -ge $v ]]; then touch "$g/lab/schema-$v"; fi
done
# Private sites need the Caddy of a real installation, newer than the image's.
if [[ -n ${LAB_CADDY:-} ]]; then cp "$LAB_CADDY" "$g/lab/caddy"; fi
if [[ -n ${LAB_EXTRA:-} ]]; then cp -R "$LAB_EXTRA" "$g/lab/extra"; fi

booted(){
  for _ in {1..60}; do
    case $(timeout -k 10 20 podman exec "$1" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
    sleep 1
  done
}

# Say what was still running, then fail. Without this a hang shows nothing.
stuck(){ # container, where
  echo "FAIL stuck: $2"
  timeout -k 10 20 podman ps -a || true
  pgrep -fl podman || true
  timeout -k 10 40 podman exec "$1" bash -c 'ps -eo pid,ppid,stat,etimes,wchan:24,args --sort=etimes | head -70; systemctl list-jobs --no-pager; journalctl -n 80 --no-pager -o short-precise' || true
  return 1
}

# What a check leaves behind when it fails.
evidence(){
  echo '-- the server after the failure'
  timeout -k 10 90 podman exec "$1" bash -c '
    systemctl --failed --no-pager --plain
    docker ps -a --format "{{.Names}} {{.Image}} {{.Status}}"
    df -h / /var/lib/docker; free -m
    keelstead agent status; keelstead site list; keelstead job list | tail -20
    # Caddy says so much that the others would be lost between it.
    journalctl -n 40 --no-pager -o short-precise -u caddy | cut -c1-500
    journalctl -n 120 --no-pager -o short-precise -u keelstead-agent -u keelstead-api -u docker | cut -c1-500' 2>&1 || true
}

# Stop and start the whole guest each time the script inside asks for it.
reboots(){ # name, script, first write to stop at
  local id limit log=$g/$1-turn.log
  guest "$1" "$2 first $3"
  id=$(cat "$g/$1.id")
  while :; do
    # Empty it first, or the loop below can still read the last turn's answer.
    : >"$log"
    podman exec "$id" python3 -B "/root/lab/$2" turn >"$log" 2>&1 &
    local turn=$!
    limit=$((SECONDS+${LAB_LIMIT:-240}))
    while kill -0 "$turn" 2>/dev/null && ! grep -q '^STOP-' "$log"; do
      if ((SECONDS > limit)); then cat "$log"; stuck "$id" 'a change or the check after a start'; return; fi
      sleep .1
    done
    case $(grep -m1 '^STOP-' "$log" || true) in
    STOP-HARD) timeout -k 10 60 podman kill "$id" >/dev/null || { stuck "$id" 'the hard stop'; return; } ;;
    STOP-CLEAN) timeout -k 10 150 podman stop -t 90 "$id" >/dev/null || { stuck "$id" 'the clean stop'; return; } ;;
    *) local result=0; wait "$turn" || result=$?; cat "$log"; [[ $result = 0 ]] || evidence "$id"; return "$result" ;;
    esac
    limit=$((SECONDS+60))
    while kill -0 "$turn" 2>/dev/null; do
      if ((SECONDS > limit)); then stuck "$id" 'podman exec, after the guest had stopped'; return; fi
      sleep .1
    done
    wait "$turn" || true
    grep -v '^STOP-' "$log" || true
    timeout -k 10 90 podman start "$id" >/dev/null || { stuck "$id" 'the start'; return; }
    booted "$id"
  done
}

guest(){ # name, script and arguments
  local name=$1 id
  # Real images are too large for the copying storage driver.
  podman run -d ${LAB_NAME:+--name "$LAB_NAME-$name"} -v /var/lib/docker --hostname lab --network=none --systemd=always --privileged --pull=never "$image" >"$g/$name.id"
  id=$(cat "$g/$name.id")
  booted "$id"
  podman cp "$g/lab" "$id:/root/lab"
  if [[ -f $g/$name.tar ]]; then podman exec -i "$id" tar xf - -C /root <"$g/$name.tar"; fi
  # shellcheck disable=SC2086
  podman exec "$id" python3 -B "/root/lab/"$2 || { local result=$?; evidence "$id"; return "$result"; }
}

part(){ # Then restore the full backup of the sites on a replacement host.
  local name=${1//[^a-z0-9]/-}
  if [[ $1 = reboot.py* ]]; then reboots "$name" reboot.py "${1#* }"; return; fi
  if [[ $1 = 'extra/stops.py '* ]]; then reboots "$name" extra/stops.py "${1##* }"; return; fi
  if [[ $1 = 'changes.py stop '* ]]; then reboots "$name" changes.py "${1##* }"; return; fi
  guest "$name" "$1"
  if [[ $1 = sites.py* || $1 = 'setup.py private' || $1 = extra/older.py || $1 = extra/moving.py ]]; then
    podman exec "$(cat "$g/$name.id")" tar cf - -C /root out >"$g/$name-new.tar"
    podman rm -f -v "$(cat "$g/$name.id")" >/dev/null
    rm "$g/$name.id"
    guest "$name-new" "${1%% *} replacement"
  fi
}

if [[ $# = 0 ]]; then set -- 'sites.py docker go' 'sites.py node php' 'sites.py static proxy' 'kill.py static' 'kill.py proxy' 'kill.py docker' 'kill.py php'; fi
pids=()
for p in "$@"; do part "$p" >"$g/${p//[^a-z0-9]/-}.log" 2>&1 & pids+=($!); done
failed=0 n=0
for p in "$@"; do
  wait "${pids[$n]}" || failed=1
  n=$((n+1))
  echo "== $p"
  cat "$g/${p//[^a-z0-9]/-}.log"
done
test "$failed" = 0
echo FOLDER-LAB-OK
