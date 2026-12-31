#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.5 Step E. PHP projects go online from their files, in the disposable
# offline guests of ../folder/sites.sh with real Docker, Caddy, systemd and
# PostgreSQL. Neither project is changed for Keelstead.
# The programs are built here and know the local PHP images. FILES_PACKAGE=1
# takes those of PKG instead, with the published images that they know:
#   PHP_ARCHIVES a folder with php-8.4.tar, php-8.5.tar and php-8.6.tar, each from
#                skopeo copy --all --preserve-digests docker://IMAGE oci-archive:FILE
#                IMAGE is the name with its digest in internal/engine/images.go
#   NFT_DEB (arm64 only), COMPOSER_PHAR, UV and WP_CLI, as in sites.sh
#   LAB_CADDY    the Caddy of a real installation
#   APP_IMAGE    a local image with a Laravel application in /app, with vendor
#   PHP_IMAGES   the name of the images of packaging/php, tags 8.4, 8.5 and 8.6
# Arguments: 'files.py whole', 'files.py composer', 'files.py saved', 'files.py answers', 'files.py many', 'files.py kill N',
# 'files.py promote N', 'files.py away live', 'files.py away plain', 'pushes.py steps', 'pushes.py staging', 'pushes.py kill N',
# 'pushes.py copy N', 'static.py whole', 'static.py kill N'.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# Checked before the trap: the bash of macOS ends with 0 when an input is
# missing and a trap runs, as if the lab had passed.
: "${LAB_CADDY:?Supply the Caddy of a real installation}" "${COMPOSER_PHAR:?Supply the pinned composer.phar}" "${UV:?Supply the pinned uv}" "${WP_CLI:?Supply the pinned wp-cli.phar}"
[[ ${ARCH:-arm64} != arm64 ]] || : "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}"
app=${APP_IMAGE:-localhost/ks-setup:one} php=${PHP_IMAGES:-localhost/keelstead-php}
for f in ${NFT_DEB:+"$NFT_DEB"} "$LAB_CADDY" "$COMPOSER_PHAR" "$UV" "$WP_CLI"; do [[ -f $f ]] || { echo "FAIL no file $f"; exit 1; }; done
needed=("$app")
if [[ ${FILES_PACKAGE:-} = 1 ]]; then
  : "${PKG:?Supply the package}" "${PKG_SHA256:?Supply its checksum}" "${PHP_ARCHIVES:?Supply the published PHP images}"
  for v in 8.4 8.5 8.6; do [[ -f $PHP_ARCHIVES/php-$v.tar ]] || { echo "FAIL no file $PHP_ARCHIVES/php-$v.tar"; exit 1; }; done
else
  unset PKG PKG_SHA256 # A package does not know the local images.
  needed+=("$php:8.4" "$php:8.5" "$php:8.6")
fi
for i in "${needed[@]}"; do
  podman image exists "$i" || { echo "FAIL no image $i"; exit 1; }
done
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/extra"
c=$(podman create --pull=never "$app")
podman cp "$c:/app" "$tmp/laravel"
podman rm "$c" >/dev/null
if [[ ${FILES_PACKAGE:-} = 1 ]]; then
  for v in 8.4 8.5 8.6; do cp "$PHP_ARCHIVES/php-$v.tar" "$tmp/extra/"; done
  rev=$(tar xOzf "$PKG" REVISION | head -1)
  git -C "$here" show "$rev:internal/engine/images.go" >"$tmp/images.go"
else
  for v in 8.4 8.5 8.6; do podman save -q --format oci-archive -o "$tmp/extra/php-$v.tar" "$php:$v"; done
fi
# The programs of the lab know these images. Nothing else in them is different.
python3 -I - "$here" "$tmp" "${FILES_PACKAGE:-}" <<'P'
import json, pathlib, re, shutil, sys, tarfile, zipfile
here, tmp = map(pathlib.Path, sys.argv[1:3])
source = here.parents[2] / 'internal/engine/images.go'
package = sys.argv[3] == '1'
text = (tmp / 'images.go' if package else source).read_text()
published = []
for v in ('8.4', '8.5', '8.6'):
    with tarfile.open(tmp / 'extra' / f'php-{v}.tar') as t:
        [entry] = json.load(t.extractfile('index.json'))['manifests']
    if package: # The first image of a version is the newest.
        found = re.search(r'\{PHP: "%s"[^}]*Image: "([^"@]+)@(sha256:[0-9a-f]{64})"' % re.escape(v), text)
        if not found or found[2] != entry['digest']:
            sys.exit('FAIL php-%s.tar has %s, and the package knows %s' % (v, entry['digest'], found[2] if found else 'no published image'))
        published.append(found[1].split('/')[0])
        continue
    # Its own image takes the place of the published ones of this version.
    old = re.findall(r'(?m)^\t\{PHP: "%s".*, (Support: "[0-9-]+")\},\n' % re.escape(v), text)
    own = '\t{PHP: "%s", Version: "%s.0", Built: "2026-12-20", Image: "127.0.0.1:5015/demo/app@%s", %s},\n' % (v, v, entry['digest'], old[0])
    text = re.sub(r'(?m)^\t\{PHP: "%s".*\n' % re.escape(v), lambda m, first=[own]: first.pop() if first else '', text)
    assert text.count('{PHP: "%s"' % v) == 1, v
if package:
    [host] = set(published)
    (tmp / 'extra/registry.txt').write_text(host)
else:
    (tmp / 'images.go').write_text(text)
    (tmp / 'overlay.json').write_text(json.dumps({'Replace': {str(source): str(tmp / 'images.go')}}))

# The projects, as a developer packs them: no caches and no .env.
laravel = tmp / 'laravel'
for f in (laravel / 'bootstrap/cache').glob('*.php'):
    f.unlink()
shutil.rmtree(laravel / 'tests', ignore_errors=True)
def pack(name, folder, more={}):
    with zipfile.ZipFile(tmp / 'extra' / name, 'w', zipfile.ZIP_DEFLATED, compresslevel=1) as z:
        for f in sorted(folder.rglob('*')):
            if f.is_file() and str(f.relative_to(folder)) not in more:
                z.write(f, f.relative_to(folder))
        for path, body in more.items():
            z.writestr(path, body)
pack('laravel-1.zip', laravel)
pack('laravel-2.zip', laravel, {'release.txt': '2\n', 'database/migrations/2026_01_02_000000_extra.php': """<?php
use Illuminate\\Database\\Migrations\\Migration;
use Illuminate\\Database\\Schema\\Blueprint;
use Illuminate\\Support\\Facades\\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('notes', fn (Blueprint $t) => $t->string('extra')->nullable());
    }
};
"""})
pack('glueful.zip', here / 'project')
P
cp "$here/files.py" "$here/pushes.py" "$here/static.py" "$here/project/glueful" "$tmp/extra/"
if [[ ${FILES_PACKAGE:-} != 1 ]]; then export GOFLAGS="${GOFLAGS:-} -overlay=$tmp/overlay.json"; fi
if [[ $# = 0 ]]; then set -- 'files.py whole' 'files.py composer' 'files.py saved' 'files.py answers' 'files.py many' 'files.py kill 0' 'files.py kill 1' 'files.py kill 2' 'files.py kill 3' 'files.py promote 0' 'files.py promote 1' 'files.py promote 2' 'files.py promote 3' 'files.py away live' 'files.py away plain' 'pushes.py steps' 'pushes.py kill 0' 'pushes.py kill 1' 'pushes.py kill 2' 'pushes.py kill 3' 'pushes.py copy 0' 'static.py whole' 'static.py kill 0' 'static.py kill 1' 'static.py kill 2' 'static.py kill 3'; fi
parts=()
for p in "$@"; do parts+=("extra/$p"); done
LAB_EXTRA=$tmp/extra bash "$here/../folder/sites.sh" "${parts[@]}"
echo "PASS files lab"
