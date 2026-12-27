#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.4.1 Step D. Create a default Laravel application from the dashboard form,
# on schema 29, in disposable offline ARM64 guests with real Docker, Caddy,
# systemd and PostgreSQL. Its configuration files are never edited.
#   PHP_IMAGE   a local image with PHP 8.4, pcntl and pdo_pgsql
#   APP_IMAGE   a local image with a Laravel application in /app
#   APP_DIR     the new application of another Laravel version, instead of the
#               one in APP_IMAGE
#   ENGINE=mysql  the same with MySQL: PHP_IMAGE then needs pdo_mysql
#   OUT         keep the finished images here and run nothing
#   ARCH=amd64  needs a native host, as in folder/sites.sh
#   REAL=1      PHP_IMAGE is FrankenPHP itself, from Containerfile.frankenphp.
#               For setup.py whole and plain.
# Otherwise PHP's own web server stands in for it, as in folder/laravel.sh.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
php=${PHP_IMAGE:?Supply a local PHP image with pdo_pgsql} app=${APP_IMAGE:-localhost/ks-php-pkg:latest}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
out=${OUT:-$tmp/out} name=localhost/ks-setup discover= cache=
engine=${ENGINE:-postgresql} claimed=pdo_pgsql
# Where another database of the same server is, as a developer would write it.
other="DB_CONNECTION=pgsql DB_HOST=/var/run/postgresql"
second="'driver' => 'pgsql', 'host' => '/var/run/postgresql', 'port' => 5432, 'charset' => 'utf8', 'search_path' => 'public'"
if [[ $engine = mysql ]]; then
  claimed=pdo_mysql name+=-mysql
  other="DB_CONNECTION=mysql DB_HOST=localhost DB_SOCKET=/var/run/mysqld/mysqld.sock"
  second="'driver' => 'mysql', 'unix_socket' => '/var/run/mysqld/mysqld.sock', 'charset' => 'utf8mb4', 'collation' => 'utf8mb4_unicode_ci'"
fi
mkdir -p "$out"
if [[ $engine = mysql ]]; then touch "$out/mysql"; fi
if [[ -n ${APP_DIR:-} ]]; then
  cp -R "$APP_DIR" "$tmp/app"
  name+=-$(basename "$(dirname "$APP_DIR")")
  # Composer runs this at the end of an ordinary install.
  discover='RUN php artisan package:discover'
else
  c=$(podman create "$app")
  podman cp "$c:/app" "$tmp/app"
  podman rm "$c" >/dev/null
fi
rm -f "$tmp/app/.env"
mkdir -p "$tmp/app/app/Jobs"
cat >"$tmp/app/routes/web.php" <<'P'
<?php
use App\Jobs\Note;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Schema;

Route::get('/', fn () => view('welcome'));
Route::get('/ks', fn () => [
    'release' => trim(file_get_contents(base_path('release.txt'))),
    'laravel' => app()->version(),
    'php' => PHP_VERSION,
    'env' => config('app.env'),
    'url' => config('app.url'),
    'key' => hash('sha256', config('app.key')),
    'mail' => hash('sha256', (string) getenv('MAIL_PASSWORD')),
    'user' => DB::selectOne('select current_user as u, '.(DB::connection()->getDriverName() === 'mysql' ? 'database()' : 'current_database()').' as d'),
    'driver' => DB::connection()->getDriverName(),
    'extra' => Schema::hasColumn('notes', 'extra'),
    'migrations' => DB::table('migrations')->count(),
    'notes' => DB::table('notes')->orderBy('id')->pluck('kind'),
]);
Route::get('/ks/queue', function () {
    Note::dispatch();
    return response('queued', 202);
});
P
cat >"$tmp/app/app/Jobs/Note.php" <<'P'
<?php
namespace App\Jobs;

use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Support\Facades\DB;

class Note implements ShouldQueue
{
    use Dispatchable, Queueable;

    public function handle(): void
    {
        DB::table('notes')->insert(['kind' => 'job']);
    }
}
P
cat >"$tmp/app/routes/console.php" <<'P'
<?php
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schedule;

Schedule::call(fn () => DB::table('notes')->insert(['kind' => 'tick']))->everyMinute();
P
if [[ ! -f $tmp/app/bootstrap/providers.php ]]; then
  # Laravel 10 has no /up and keeps its schedule in a class. Sessions and the
  # cache are files unless the developer says otherwise.
  echo '<?php' >"$tmp/app/routes/console.php"
  tick="\$schedule->call(fn () => \\Illuminate\\Support\\Facades\\DB::table('notes')->insert(['kind' => 'tick']))->everyMinute();"
  T=$tick perl -pi -e 's|// \$schedule->command.*|$ENV{T}|' "$tmp/app/app/Console/Kernel.php"
  grep -q "'tick'" "$tmp/app/app/Console/Kernel.php"
  cat >"$out/form.json" <<'J'
{"healthPath": "/", "variables": [{"name": "SESSION_DRIVER", "value": "cookie", "secret": false}, {"name": "CACHE_DRIVER", "value": "array", "secret": false}]}
J
fi
migration(){ # name, body
  cat >"$tmp/app/database/migrations/2026_01_0$1.php" <<P
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public \$withinTransaction = false;

    public function up(): void
    {
        $2
    }
};
P
}
migration 1_000000_notes "Schema::create('notes', function (Blueprint \$t) { \$t->id(); \$t->string('kind'); });"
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
printf '#!/bin/sh\nexec frankenphp run "$@"\n' >"$tmp/docker-php-entrypoint"
cp "$root/scripts/acceptance/update/front.txt" "$tmp/front.go"
CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH:-arm64} go build -trimpath -o "$tmp/front" "$tmp/front.go"
chmod 0755 "$tmp/frankenphp" "$tmp/docker-php-entrypoint"
image(){ # name, base, more programs
  if [[ -n ${REAL:-} ]]; then
    # The other base has no FrankenPHP. Only setup.py stops needs it.
    if [[ $2 != "$php" ]]; then return; fi
    printf '%s\n' "FROM $php" 'WORKDIR /app' 'RUN rm -rf /app/*' 'COPY app/ /app/' "$discover" "$cache" 'USER 65532:65532' >"$tmp/Dockerfile"
  else
    cat >"$tmp/Dockerfile" <<D
FROM $2
RUN rm -rf /app
COPY Caddyfile /etc/frankenphp/Caddyfile
COPY ${3:-} front frankenphp docker-php-entrypoint /usr/local/bin/
ENV SERVER_NAME=:8080 HOME=/tmp FRANKENPHP_CONFIG="num_threads 2"
WORKDIR /app
COPY app/ /app/
$discover
$cache
USER 65532:65532
ENTRYPOINT ["docker-php-entrypoint"]
CMD ["--config","/etc/frankenphp/Caddyfile","--adapter","caddyfile"]
D
  fi
  podman build -q --pull=never --network=none -t "$name:$1" "$tmp" >/dev/null
  podman save -q --format oci-archive -o "$out/$1.tar" "$name:$1"
}
echo 1 >"$tmp/app/release.txt"
image one "$php"
image nopg "$app"
echo 2 >"$tmp/app/release.txt"
migration 2_000000_extra "Schema::table('notes', fn (Blueprint \$t) => \$t->string('extra')->nullable());"
image two "$php"
# Its configuration was cached during the build, for another database of the
# same server, that already has tables. These values exist only in the guest.
cache="RUN APP_KEY=base64:$(head -c32 /dev/urandom | base64) SESSION_DRIVER=cookie QUEUE_CONNECTION=sync CACHE_DRIVER=array CACHE_STORE=array VIEW_COMPILED_PATH=/tmp \\
  $other DB_DATABASE=other DB_USERNAME=other DB_PASSWORD=other php artisan config:cache"
image cached "$php"
cache=
# One migration names a second connection, in its body or as a property.
cp "$tmp/app/config/database.php" "$tmp/database.php"
perl -pi -e "s|^    'connections' => \\[|\$&\n        'second' => [$second, 'database' => 'other', 'username' => 'other', 'password' => 'other', 'prefix' => ''],|" "$tmp/app/config/database.php"
grep -q "'second'" "$tmp/app/config/database.php"
migration 4_000000_second "Schema::connection (name: 'second')->create('strays', fn (Blueprint \$t) => \$t->id());"
image second "$php"
migration 4_000000_second "Schema::create('strays', fn (Blueprint \$t) => \$t->id());"
perl -pi -e 's|^    public \$withinTransaction.*|$&\n    protected \$connection = "second";|' "$tmp/app/database/migrations/2026_01_04_000000_second.php"
grep -q '$connection' "$tmp/app/database/migrations/2026_01_04_000000_second.php"
image owned "$php"
rm "$tmp/app/database/migrations/2026_01_04_000000_second.php"
mv "$tmp/database.php" "$tmp/app/config/database.php"
# Creates a table, then fails: the database is left half changed.
echo 3 >"$tmp/app/release.txt"
migration 3_000000_broken "Schema::create('half', fn (Blueprint \$t) => \$t->id()); throw new RuntimeException('broken on purpose');"
image broken "$php"
# Its configuration names a database of its own, as a cached one can. Only the
# base image without PostgreSQL has SQLite, so claim the driver there, in both
# answers.
echo 4 >"$tmp/app/release.txt"
rm "$tmp/app/database/migrations/2026_01_03_000000_broken.php"
cat >"$tmp/app/config/database.php" <<'P'
<?php
return ['default' => 'own', 'migrations' => 'migrations', 'connections' => ['own' => ['driver' => 'sqlite', 'database' => '/tmp/own.sqlite']]];
P
cat >"$tmp/php" <<S
#!/bin/sh
case "\$1 \$2" in
"-r echo json_encode([PHP_VERSION,get_loaded_extensions()]);")
  exec /usr/bin/php -r 'echo json_encode([PHP_VERSION, [...get_loaded_extensions(), "$claimed"]]);' ;;
"-r echo PHP_EOL, extension_loaded"*)
  exec /usr/bin/php -r 'echo PHP_EOL, hash("sha256", \$argv[1]), PHP_EOL;' -- "\$4" ;;
esac
exec /usr/bin/php "\$@"
S
chmod 0755 "$tmp/php"
image elsewhere "$app" php
discover=
# PHP without a framework. It reads the supplied names itself.
rm -rf "$tmp/app"
mkdir -p "$tmp/app/public"
cat >"$tmp/app/database.php" <<'P'
<?php
function database(): PDO
{
    $dsn = getenv('DB_CONNECTION') === 'mysql'
        ? sprintf('mysql:unix_socket=%s;dbname=%s', getenv('DB_SOCKET'), getenv('DB_DATABASE'))
        : sprintf('pgsql:host=%s;port=%s;dbname=%s', getenv('DB_HOST'), getenv('DB_PORT'), getenv('DB_DATABASE'));
    return new PDO($dsn, getenv('DB_USERNAME'), getenv('DB_PASSWORD'), [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
}
P
echo '<?php require "/app/database.php"; database()->exec("create table visits(id '"$([[ $engine = mysql ]] && echo int auto_increment || echo serial)"' primary key)");' >"$tmp/app/migrate.php"
cat >"$tmp/app/public/index.php" <<'P'
<?php
require __DIR__ . '/../database.php';
$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
if ($path === '/health') {
    exit('ok');
}
$db = database();
if ($path === '/visit') {
    $db->exec(getenv('DB_CONNECTION') === 'mysql' ? 'insert into visits values ()' : 'insert into visits default values');
}
$names = array_filter(['APP_KEY', 'APP_ENV', 'APP_URL', 'LOG_CHANNEL'], fn ($name) => getenv($name) !== false);
echo json_encode([
    'release' => trim(file_get_contents(__DIR__ . '/../release.txt')),
    'user' => $db->query('select current_user')->fetchColumn(),
    'mail' => hash('sha256', (string) getenv('MAIL_PASSWORD')),
    'url' => getenv('DATABASE_URL') !== false && getenv('DATABASE_URL') === getenv('DB_URL'),
    'laravel' => array_values($names),
    'visits' => $path === '/visit' ? $db->query('select count(*) from visits')->fetchColumn() : null,
]);
P
echo 1 >"$tmp/app/release.txt"
image plain-1 "$php"
echo 2 >"$tmp/app/release.txt"
image plain-2 "$php"
if [[ -n ${OUT:-} ]]; then exit; fi
if [[ $# = 0 ]]; then set -- 'setup.py whole' 'setup.py plain' 'setup.py stops' 'setup.py kill 0' 'setup.py kill 1' 'setup.py kill 2' 'setup.py kill 3'; fi
LAB_EXTRA=$out bash "$root/scripts/acceptance/folder/sites.sh" "$@"
