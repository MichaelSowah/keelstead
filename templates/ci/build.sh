#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Build one Linux image from a Git tree. No registry or deployment credentials required.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
engine=${ENGINE:-docker}
arch=${ARCH:-amd64}
app=${APP_DIR:-.}
port=${PORT:-8080}
health=${HEALTH:-/health}
runtime=${RUNTIME:?choose go, php84 or php85}
tag=${TAG:?set a unique build tag}
[[ $arch == amd64 || $arch == arm64 ]]
[[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 && $health =~ ^/[A-Za-z0-9._~/-]*$ ]]
[[ $app =~ ^[A-Za-z0-9_./-]+$ && $app != /* && $app != *..* ]]
rev=$(git rev-parse --verify HEAD)
tmp=$(mktemp -d)
cid=
cleanup() {
  if [[ -n $cid ]]; then "$engine" rm -f "$cid" >/dev/null || true; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
# The recovery guide uses umask 077. Keep the outer mktemp directory
# private, but let the image's unprivileged user read its build inputs.
caller_mask=$(umask)
umask 022
mkdir "$tmp/app" "$tmp/image"
tree=$rev
if [[ $app != . ]]; then tree="$rev:${app%/}"; fi
git archive "$tree" | tar -xf - -C "$tmp/app"
if [[ -n $(find "$tmp/app" -type l -print -quit) ]]; then
  echo "Build inputs must not contain symbolic links" >&2
  exit 1
fi
# Only committed application files enter the builder. Never copy CI credentials.
if find "$tmp/app" \( -name '.env*' ! -name '.env.example' -o -name '*.key' -o -name '*.pem' -o -name '.npmrc' -o -name auth.json \) -print -quit | grep -q .; then
  echo "Remove private configuration from the application tree" >&2
  exit 1
fi
build=(build --platform "linux/$arch" --label "org.opencontainers.image.revision=$rev" --label "dev.keelstead.runtime=$runtime" -t "$tag")
case "$runtime" in
  go)
    main=${GO_MAIN:-./cmd/api}
    [[ $main == . || $main == ./* ]]
    (
      cd "$tmp/app"
      test -f go.mod
      export GOWORK=off GOTOOLCHAIN=auto CGO_ENABLED=0
      go env GOVERSION > "$tmp/compiler"
      go mod download
      go mod verify
      go test -mod=readonly ./...
      GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false -o "$tmp/image/service" "$main"
      go version -m "$tmp/image/service" | tail -n +2 > "$tmp/modules"
    )
    install -m 0444 "${CA_BUNDLE:-/etc/ssl/certs/ca-certificates.crt}" "$tmp/image/ca-certificates.crt"
    "$engine" "${build[@]}" --label "dev.keelstead.compiler=$(cat "$tmp/compiler")" -f "$here/go.Dockerfile" "$tmp/image"
    jq -n --arg compiler "$(cat "$tmp/compiler")" --arg main "$main" --rawfile modules "$tmp/modules" \
      '{compiler:$compiler,main:$main,modules:$modules,cgo:false}' > "$tmp/meta"
    ;;
  php84|php85)
    [[ $arch == amd64 && $port == 8080 ]] || { echo "Bundled PHP parents require linux/amd64 and port 8080" >&2; exit 1; }
    case "$runtime" in
      php84) base=docker.io/dunglas/frankenphp@sha256:94ec13e94d23904e254e9404a01a11e554c9544e8f78116f1d20c34d543c8637 ;;
      php85) base=docker.io/dunglas/frankenphp@sha256:4504f907fdb59012a7ffa020a37854f707d78f380b2675e762bb7377a4ef1b23 ;;
    esac
    rm -rf "$tmp/app/vendor" "$tmp/app/.github" "$tmp/app/.keelstead"
    "$engine" "${build[@]}" --build-arg "PHP_BASE=$base" --label "org.opencontainers.image.base.digest=${base##*@}" -f "$here/php.Dockerfile" "$tmp"
    ;;
  *) echo 'Unknown runtime' >&2; exit 2 ;;
esac
umask "$caller_mask"

cid=$("$engine" run --platform "linux/$arch" -d --read-only --cap-drop=ALL --security-opt=no-new-privileges --user 65532:65532 \
  --tmpfs /tmp:rw,nosuid,nodev,size=32m --memory 256m --pids-limit 128 -p "127.0.0.1::$port" "$tag")
binding=$("$engine" port "$cid" "$port/tcp")
[[ $binding =~ ^127\.0\.0\.1:[0-9]+$ ]]
for attempt in {1..30}; do
  if [[ $(curl --noproxy '*' -s --max-time 2 -o /dev/null -w '%{http_code}' "http://$binding$health") == 200 ]]; then break; fi
  if [[ $attempt == 30 ]]; then echo "Readiness failed" >&2; exit 1; fi
  sleep 1
done
if [[ $runtime == php* ]]; then
  probe='echo json_encode(["version"=>PHP_VERSION,"extensions"=>get_loaded_extensions()]);'
  cli=$("$engine" exec "$cid" php -r "$probe")
  web=$("$engine" exec "$cid" frankenphp php-cli -r "$probe")
  fp=$("$engine" exec "$cid" frankenphp version)
  jq -en --argjson cli "$cli" --argjson web "$web" --arg parent "$base" --arg fp "$fp" --arg major "8.${runtime:4}." \
    'select($cli.version==$web.version and ($web.version|startswith($major)) and ($fp|contains($web.version))
      and ($cli.extensions|index("pdo_pgsql")) and ($web.extensions|index("pdo_pgsql"))) |
      {php:$web.version,extensions:$web.extensions,cli_extensions:$cli.extensions,parent:$parent,frankenphp:$fp}' > "$tmp/meta"
fi
id=$("$engine" image inspect "$tag" --format '{{.Id}}')
jq --arg id "$id" --arg rev "$rev" --arg target "linux/$arch" --arg tag "$tag" --arg health "$health" --argjson port "$port" \
  '.+{id:$id,revision:$rev,platform:$target,tag:$tag,health:$health,port:$port}' "$tmp/meta" > "${METADATA:-build.json}"
