#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Run from the checkout. Use a disposable registry and a new, private output directory.
set -euo pipefail
if [[ $# != 2 || $1 != 127.0.0.1:5015/* || $2 != /* ]]; then
    echo "usage: hotfix-ci.sh 127.0.0.1:5015/REPOSITORY /absolute/new-lab-directory" >&2
    exit 2
fi
repo=$1
lab=$2
mkdir -m 0700 "$lab"
git init -q --bare "$lab/ci.git"
git init -q -b main "$lab/source"
cp -R templates/examples/php/. "$lab/source/"
cp -R templates/ci "$lab/source/.keelstead"
printf '%s\n' "$repo" > "$lab/repo"
cat > "$lab/ci.git/hooks/post-receive" <<'HOOK'
#!/usr/bin/env bash
set -euo pipefail
lab=$(cd .. && pwd)
while read -r old revision ref; do
    [[ $ref == refs/heads/main ]] || continue
    unset $(git rev-parse --local-env-vars)
    git clone -q --no-local --branch main "$lab/ci.git" "$lab/build-$revision"
    cd "$lab/build-$revision"
    test "$(git rev-parse HEAD)" = "$revision"
    export ENGINE=podman HEALTH=/ ARCH=amd64
    for RUNTIME in php84 php85; do
        export RUNTIME TAG="$(cat "$lab/repo"):$RUNTIME-$revision"
        export METADATA="$lab/$revision-$RUNTIME.json"
        bash .keelstead/build.sh
        bash .keelstead/publish.sh
        jq -e --arg rev "$revision" '.revision==$rev and (.image|contains("@sha256:"))' "$METADATA" >/dev/null
    done
    cd "$lab/ci.git"
done
HOOK
chmod 0700 "$lab/ci.git/hooks/post-receive"
cd "$lab/source"
git config user.name 'Keelstead fixture'
git config user.email fixture@example.test
git remote add ci "$lab/ci.git"
publish() {
    git add .
    git commit -qm "$1"
    git push -q ci main
    revision=$(git rev-parse HEAD)
    for runtime in php84 php85; do
        jq -er --arg rev "$revision" 'select(.revision==$rev) | .image' "$lab/$revision-$runtime.json" >>"$lab/images"
    done
}
publish baseline
# A source change with its own regression assertion, independent of environment variables.
echo "echo 'source-hotfix-B' . PHP_EOL;" >> public/index.php
sed "s/PHP_VERSION)/PHP_VERSION . PHP_EOL . 'source-hotfix-B')/" test.php > test.new
mv test.new test.php
grep -q source-hotfix-B test.php
publish hotfix
test "$(sort -u "$lab/images" | wc -l)" -eq 4
echo "Images in baseline 8.4, baseline 8.5, hotfix 8.4 and hotfix 8.5 order"
cat "$lab/images"
