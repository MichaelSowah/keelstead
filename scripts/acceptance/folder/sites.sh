#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.3.14 Step G. Install the current programs in disposable ARM64 guests and
# drive every site type through its folder life cycle with the real commands,
# agent, API, Docker, Caddy, PostgreSQL and systemd. No network, no host files.
# Arguments choose the parts, each in a guest of its own.
set -euo pipefail
cd "$(dirname "$0")/../../.."
src=$PWD/scripts/acceptance/folder
image=${GUEST_IMAGE:-localhost/ks0313-ci-guest:lab}
g=$(mktemp -d)
cleanup(){
  if compgen -G "$g/*.id" >/dev/null; then cat "$g"/*.id | xargs podman rm -f >/dev/null || true; fi
  rm -rf "$g"
}
trap cleanup EXIT
mkdir "$g/lab"
cp "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}" "$g/lab/nft.deb"
echo "4ac418d92c740363c948db0cf55ad85a29f450e1f7173c77532cdb4bac2b7a69  $g/lab/nft.deb" | shasum -a 256 -c - >/dev/null
export CGO_ENABLED=0 GOOS=linux GOARCH=arm64
for name in keelstead keelstead-agent keelstead-api; do go build -trimpath -o "$g/lab/$name" "./cmd/$name"; done
cp "$src/web.txt" "$g/web.go"
go build -o "$g/lab/web" "$g/web.go"
cp -R packaging internal/engine/frankenphp.txt "$src/sites.py" "$src/kill.py" "$g/lab/"

guest(){ # name, script and arguments
  local name=$1 id
  podman run -d --hostname lab --network=none --systemd=always --privileged --pull=never "$image" >"$g/$name.id"
  id=$(cat "$g/$name.id")
  for _ in {1..60}; do
    case $(podman exec "$id" systemctl is-system-running 2>/dev/null || true) in running|degraded) break ;; esac
    sleep 1
  done
  podman cp "$g/lab" "$id:/root/lab"
  if [[ -f $g/$name.tar ]]; then podman exec -i "$id" tar xf - -C /root <"$g/$name.tar"; fi
  # shellcheck disable=SC2086
  podman exec "$id" python3 -B "/root/lab/"$2
}

part(){ # Then restore the full backup of the sites on a replacement host.
  local name=${1//[^a-z]/-}
  guest "$name" "$1"
  if [[ $1 = sites.py* ]]; then
    podman exec "$(cat "$g/$name.id")" tar cf - -C /root out >"$g/$name-new.tar"
    podman rm -f "$(cat "$g/$name.id")" >/dev/null
    rm "$g/$name.id"
    guest "$name-new" 'sites.py replacement'
  fi
}

if [[ $# = 0 ]]; then set -- 'sites.py docker go' 'sites.py node php' 'sites.py static proxy' 'kill.py static' 'kill.py proxy' 'kill.py docker' 'kill.py php'; fi
pids=()
for p in "$@"; do part "$p" >"$g/${p//[^a-z]/-}.log" 2>&1 & pids+=($!); done
failed=0 n=0
for p in "$@"; do
  wait "${pids[$n]}" || failed=1
  n=$((n+1))
  echo "== $p"
  cat "$g/${p//[^a-z]/-}.log"
done
test "$failed" = 0
echo FOLDER-LAB-OK
