#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.5 Step E. PHP projects go online from their files, in the disposable
# offline guests of ../folder/sites.sh with real Docker, Caddy, systemd and
# PostgreSQL. Neither project is changed for Keelstead.
#   NFT_DEB (arm64 only) and COMPOSER_PHAR, as in sites.sh
#   LAB_CADDY    the Caddy of a real installation
#   APP_IMAGE    a local image with a Laravel application in /app, with vendor
#   PHP_IMAGES   the name of the images of packaging/php, tags 8.4, 8.5 and 8.6
# Arguments: 'files.py whole', 'files.py composer', 'files.py saved', 'files.py answers', 'files.py many', 'files.py kill N',
# 'files.py promote N', 'files.py away live', 'files.py away plain'.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# Checked before the trap: the bash of macOS ends with 0 when an input is
# missing and a trap runs, as if the lab had passed.
: "${LAB_CADDY:?Supply the Caddy of a real installation}" "${COMPOSER_PHAR:?Supply the pinned composer.phar}"
[[ ${ARCH:-arm64} != arm64 ]] || : "${NFT_DEB:?Supply the lab Ubuntu ARM64 nftables package}"
app=${APP_IMAGE:-localhost/ks-setup:one} php=${PHP_IMAGES:-localhost/keelstead-php}
for f in ${NFT_DEB:+"$NFT_DEB"} "$LAB_CADDY" "$COMPOSER_PHAR"; do [[ -f $f ]] || { echo "FAIL no file $f"; exit 1; }; done
for i in "$app" "$php:8.4" "$php:8.5" "$php:8.6"; do
  podman image exists "$i" || { echo "FAIL no image $i"; exit 1; }
done
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/extra"
c=$(podman create --pull=never "$app")
podman cp "$c:/app" "$tmp/laravel"
podman rm "$c" >/dev/null
for v in 8.4 8.5 8.6; do podman save -q --format oci-archive -o "$tmp/extra/php-$v.tar" "$php:$v"; done
# The programs of the lab know these images. Nothing else in them is different.
python3 -I - "$here" "$tmp" <<'P'
import json, pathlib, re, shutil, sys, tarfile, zipfile
here, tmp = map(pathlib.Path, sys.argv[1:])
source = here.parents[2] / 'internal/engine/images.go'
text = source.read_text()
for v in ('8.4', '8.5', '8.6'):
    with tarfile.open(tmp / 'extra' / f'php-{v}.tar') as t:
        [entry] = json.load(t.extractfile('index.json'))['manifests']
    text, n = re.subn(r'\{PHP: "%s"' % re.escape(v), '{PHP: "%s", Version: "%s.0", Built: "2026-12-20", Image: "127.0.0.1:5015/demo/app@%s"' % (v, v, entry['digest']), text)
    assert n == 1, v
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
cp "$here/files.py" "$here/project/glueful" "$tmp/extra/"
export GOFLAGS="${GOFLAGS:-} -overlay=$tmp/overlay.json"
if [[ $# = 0 ]]; then set -- 'files.py whole' 'files.py composer' 'files.py saved' 'files.py answers' 'files.py many' 'files.py kill 0' 'files.py kill 1' 'files.py kill 2' 'files.py kill 3' 'files.py promote 0' 'files.py promote 1' 'files.py promote 2' 'files.py promote 3' 'files.py away live' 'files.py away plain'; fi
parts=()
for p in "$@"; do parts+=("extra/$p"); done
LAB_EXTRA=$tmp/extra bash "$here/../folder/sites.sh" "${parts[@]}"
echo "PASS files lab"
