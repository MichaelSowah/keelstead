#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Drive a real Laravel application through its folder life cycle with the
# installed programs in a disposable guest. Two ways to get the images:
#   laravel.sh php84 php85     native AMD64, FrankenPHP and PostgreSQL. Needs
#                              Composer, Docker and network for the build only.
#   laravel.sh standin         offline ARM64 rehearsal: the lab image with
#                              Laravel, PHP's own web server and SQLite.
# LAB_SCHEMA as in sites.sh. From 31 on, laravel.py also changes the limits.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/out"

overlay(){ # application directory
  mkdir -p "$1/config" "$1/app/Jobs"
  cat >"$1/routes/web.php" <<'P'
<?php
use App\Jobs\Note;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Schema;

Route::get('/', fn () => view('welcome'));
Route::get('/ks', fn () => [
    'release' => trim(file_get_contents(base_path('release.txt'))),
    'root' => $_SERVER['DOCUMENT_ROOT'],
    'base' => base_path(),
    'laravel' => app()->version(),
    'php' => PHP_VERSION,
    'server' => PHP_SAPI,
    'database' => DB::connection()->getDriverName(),
    'expanded' => Schema::hasColumn('notes', 'extra'),
    'notes' => DB::table('notes')->orderBy('id')->get(['kind', 'cwd', 'release']),
]);
Route::get('/ks/queue', function () {
    Note::dispatch();
    return response('queued', 202);
});
P
  cat >"$1/app/Jobs/Note.php" <<'P'
<?php
namespace App\Jobs;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\DB;

class Note implements ShouldQueue
{
    use Queueable;

    public static function write(string $kind): void
    {
        DB::table('notes')->insert(['kind' => $kind, 'cwd' => getcwd(), 'release' => trim(file_get_contents(base_path('release.txt')))]);
    }

    public function handle(): void
    {
        self::write('job');
    }
}
P
  cat >"$1/routes/console.php" <<'P'
<?php
use App\Jobs\Note;
use Illuminate\Support\Facades\Schedule;

Schedule::call(fn () => Note::write('tick'))->everyMinute();
P
  # The container's own files are read-only.
  cat >"$1/config/view.php" <<'P'
<?php
return ['paths' => [resource_path('views')], 'compiled' => env('VIEW_COMPILED_PATH', '/tmp/views')];
P
  cat >"$1/database/migrations/2026_01_01_000000_notes.php" <<'P'
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('notes', function (Blueprint $t) {
            $t->id();
            $t->string('kind');
            $t->string('cwd');
            $t->string('release');
        });
    }
};
P
  # Use the names that Keelstead gives to a site with its database.
  sed -i.old -e "s/env('DB_HOST', '127.0.0.1')/env('DB_HOST', env('PGHOST', '127.0.0.1'))/" \
    -e "s/env('DB_DATABASE', 'laravel')/env('DB_DATABASE', env('PGDATABASE', 'laravel'))/" \
    -e "s/env('DB_USERNAME', 'root')/env('DB_USERNAME', env('PGUSER', 'root'))/" \
    -e "s/env('DB_PASSWORD', '')/env('DB_PASSWORD', env('PGPASSWORD', ''))/" "$1/config/database.php"
  rm "$1/config/database.php.old"
  grep -q PGPASSWORD "$1/config/database.php"
  echo public >"$1/public/marker.txt"
  cp -R "$1/public" "$1/site"
  echo site >"$1/site/marker.txt"
  echo 1 >"$1/release.txt"
}
second(){ # The next release adds a column.
  echo 2 >"$1/release.txt"
  cat >"$1/database/migrations/2026_01_02_000000_extra.php" <<'P'
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('notes', fn (Blueprint $t) => $t->string('extra')->nullable());
    }
};
P
}

parts=()
if [[ ${1:-} = standin ]]; then
  arch=arm64
  c=$(podman create localhost/ks-php-pkg:latest)
  podman cp "$c:/app" "$tmp/app"
  podman rm "$c" >/dev/null
  overlay "$tmp/app"
  cp "$root/internal/engine/frankenphp.txt" "$tmp/Caddyfile"
  cat >"$tmp/frankenphp" <<'S'
#!/bin/sh
case $1 in
version) exec php -r 'echo "FrankenPHP v1.0.0 PHP ", explode("-", PHP_VERSION)[0], " Caddy v2.0.0\n";' ;;
php-cli) shift; exec php "$@" ;;
run) exec front ;;
esac
exit 2
S
  # The image has no PostgreSQL driver. Claim one in the runtime check, so that
  # the managed migration path runs, and keep the rows in SQLite.
  cat >"$tmp/php" <<'S'
#!/bin/sh
case "$1 $2" in
"-r echo json_encode([PHP_VERSION,get_loaded_extensions()]);")
  exec /usr/bin/php -r 'echo json_encode([PHP_VERSION, [...get_loaded_extensions(), "pdo_pgsql"]]);' ;;
esac
exec /usr/bin/php "$@"
S
  printf '#!/bin/sh\nexec frankenphp run "$@"\n' >"$tmp/docker-php-entrypoint"
  # PHP's own server cannot keep a connection open or finish its requests
  # before it stops, as FrankenPHP does. A small server in front of it can.
  cp "$root/scripts/acceptance/update/front.txt" "$tmp/front.go"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$tmp/front" "$tmp/front.go"
  chmod 0755 "$tmp/php" "$tmp/frankenphp" "$tmp/docker-php-entrypoint"
  cat >"$tmp/Dockerfile" <<'D'
FROM localhost/ks-php-pkg:latest
RUN rm -rf /app
COPY Caddyfile /etc/frankenphp/Caddyfile
COPY php front frankenphp docker-php-entrypoint /usr/local/bin/
ENV SERVER_NAME=:8080 HOME=/tmp FRANKENPHP_CONFIG="num_threads 2"
WORKDIR /app
COPY app/ /app/
USER 65532:65532
ENTRYPOINT ["docker-php-entrypoint"]
CMD ["--config","/etc/frankenphp/Caddyfile","--adapter","caddyfile"]
D
  for n in 1 2; do
    if [[ $n = 2 ]]; then second "$tmp/app"; fi
    podman build -q --pull=never --network=none -t "localhost/ks-laravel-standin:$n" "$tmp" >/dev/null
    podman save -q --format oci-archive -o "$tmp/out/standin-$n.tar" "localhost/ks-laravel-standin:$n"
  done
  parts=("${LAB_PART:-laravel.py} standin sqlite")
else
  test "$(uname -m)" = x86_64 || { echo 'native AMD64 required, or use: laravel.sh standin' >&2; exit 2; }
  arch=amd64
  for runtime in "$@"; do [[ $runtime = php84 || $runtime = php85 ]] || { echo "unknown runtime $runtime" >&2; exit 2; }; done
  composer create-project laravel/laravel "$tmp/app" 12.12.2 --no-interaction --no-plugins --no-scripts --no-dev --prefer-dist --no-audit --ignore-platform-reqs
  rm -rf "$tmp/app/vendor" "$tmp/app/.env"
  overlay "$tmp/app"
  # The template runs the application's own tests, which need a key.
  sed -i "s|<env name=\"APP_ENV\" value=\"testing\"/>|&<env name=\"APP_KEY\" value=\"base64:$(openssl rand -base64 32)\"/>|" "$tmp/app/phpunit.xml"
  grep -q APP_KEY "$tmp/app/phpunit.xml"
  # Laravel's workers need pcntl to stop. Everything else is the template.
  cp -R "$root/templates/ci" "$tmp/ci"
  sed -i 's/install-php-extensions pdo_pgsql$/& pcntl/' "$tmp/ci/php.Dockerfile"
  grep -q 'pdo_pgsql pcntl$' "$tmp/ci/php.Dockerfile"
  cd "$tmp/app"
  git init -q
  git config user.name lab
  git config user.email lab@example.invalid
  for n in 1 2; do
    if [[ $n = 2 ]]; then second "$tmp/app"; fi
    git add -A
    git commit -qm "release $n"
    for runtime in "$@"; do
      TAG="ks-laravel-$runtime:$n" RUNTIME=$runtime HEALTH=/up METADATA="$tmp/$runtime-$n.json" "$tmp/ci/build.sh"
      docker save -o "$tmp/out/$runtime-$n.tar" "ks-laravel-$runtime:$n"
    done
  done
  cd "$root"
  for runtime in "$@"; do
    jq -c '{php,frankenphp,parent}' "$tmp/$runtime-1.json"
    parts+=("${LAB_PART:-laravel.py} $runtime pgsql")
  done
fi
ARCH=$arch LAB_EXTRA=$tmp/out bash "$root/scripts/acceptance/folder/sites.sh" "${parts[@]}"
