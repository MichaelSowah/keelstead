#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Build real Go images with templates/ci and check the application folder.
# Uses local Podman, a temporary repository and no registry. ARCH must be
# native to this machine.
set -euo pipefail
cd "$(dirname "$0")/../../.."
root=$PWD
work=$(mktemp -d)
prefix="localhost/keelstead-folder-$$"
cleanup(){
  podman images --format '{{.Repository}}:{{.Tag}}' | { grep "^$prefix:" || true; } | while read -r image; do podman rmi -f "$image" >/dev/null; done
  rm -rf "$work"
}
trap cleanup EXIT
fail(){ echo "FAILED: $*" >&2; exit 1; }
count=0
ok(){ count=$((count+1)); echo "ok $*"; }

repo=$work/repo
mkdir "$repo"
cp -R templates/examples/go/. "$repo"
mkdir -p "$repo/web/en" "$repo/templates" "$repo/outside"
echo home > "$repo/web/index.html"
echo english > "$repo/web/en/index.html"
echo page > "$repo/templates/page.html"
echo skip > "$repo/outside/skip.txt"
# A test that writes into a listed folder. Only committed files may ship.
cat > "$repo/cmd/api/write_test.go" <<'GO'
package main

import (
	"os"
	"testing"
)

func TestWrite(t *testing.T) {
	if err := os.WriteFile("../../web/generated.txt", []byte("no"), 0600); err != nil {
		t.Fatal(err)
	}
}
GO
g(){ git -C "$repo" -c user.name=lab -c user.email=lab@example.org -c commit.gpgsign=false "$@"; }
g init -q
commit(){ g add -A && g commit -qm "$1"; }
commit base

arch=$(podman info --format '{{.Host.Arch}}')
build(){ # name, folders
  (cd "$repo" && env ENGINE=podman ARCH="$arch" RUNTIME=go TAG="$prefix:$1" GO_FILES="$2" METADATA="$work/$1.json" \
    CA_BUNDLE="${CA_BUNDLE:-/etc/ssl/cert.pem}" bash "$root/templates/ci/build.sh") > "$work/$1.log" 2>&1
}
contents(){
  local id
  id=$(podman create "$prefix:$1")
  podman export "$id" | tar -tvf - > "$work/$1.list"
  podman rm "$id" >/dev/null
}
config(){ podman image inspect "$prefix:$1" --format "$2"; }

build none '' || { tail -20 "$work/none.log" >&2; fail 'build without folders'; }
contents none
[[ $(config none '{{.Config.WorkingDir}}') == /app ]] || fail 'working directory'
[[ $(config none '{{json .Config.Entrypoint}}') == '["/service"]' ]] || fail 'entry point'
[[ $(config none '{{.Config.User}}') == 65532:65532 ]] || fail user
if grep -E ' app/.' "$work/none.list"; then fail 'unexpected application files'; fi
[[ $(jq -c .files "$work/none.json") == '[]' ]] || fail 'empty receipt'
ok 'default image works in /app and has no extra files'

build two $'web\n  templates ' || { tail -20 "$work/two.log" >&2; fail 'build with two folders'; }
contents two
for f in app/web/index.html app/web/en/index.html app/templates/page.html; do
  grep -Eq "^-rw-r--r-- .* $f$" "$work/two.list" || fail "missing or unreadable $f"
done
for d in app app/web app/web/en; do
  grep -Eq "^drwxr-xr-x .* $d/$" "$work/two.list" || fail "folder $d"
done
if grep -E 'outside|generated|go\.mod| app/service' "$work/two.list"; then fail 'copied more than the listed folders'; fi
[[ $(jq -c .files "$work/two.json") == '["web","templates"]' ]] || fail receipt
ok 'two folders keep their names and only committed files'

build nested 'web/en web' || { tail -20 "$work/nested.log" >&2; fail 'nested folder'; }
contents nested
grep -q ' app/web/en/index.html$' "$work/nested.list" && ! grep -q 'en/en' "$work/nested.list" || fail 'nested names'
ok 'overlapping folders'

refuse(){ # name, folders, message
  if build "$1" "$2"; then fail "accepted $1"; fi
  grep -q "$3" "$work/$1.log" || { cat "$work/$1.log" >&2; fail "wrong reason for $1"; }
  [[ ! -e $work/$1.json ]] || fail "receipt for $1"
  ok "refused $1"
}
refuse missing 'web absent' 'absent'
refuse file 'go.mod' 'go.mod'
refuse absolute '/web' 'GO_FILES'
refuse parent 'web/../outside' 'GO_FILES'
refuse up '..' 'GO_FILES'
refuse whole '.' 'GO_FILES'
refuse hidden '.git' 'GO_FILES'
refuse trailing 'web/' 'GO_FILES'
refuse glob 'w*' 'GO_FILES'
ln -s ../outside "$repo/web/link"
commit link
refuse link web 'symbolic links'
rm "$repo/web/link"
echo x > "$repo/web/private.key"
commit secret
refuse secret web 'private configuration'
echo "PASS: $count checks"
