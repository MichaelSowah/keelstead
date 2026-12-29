#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Runs inside the image, started by test.sh.
set -uo pipefail
failed=0
fail() { echo "FAILED: $*" >&2; failed=1; }

# Not /app: some of the official image is still there.
mkdir -p /tmp/site/public /tmp/extra
cd /tmp/site || exit 1

# What PHP says about itself, on the command line and in a page.
cat > /tmp/site/facts.php <<'P'
<?php
foreach (['pdo_pgsql', 'pgsql', 'pdo_mysql', 'mysqli', 'redis', 'intl', 'gd', 'zip', 'bcmath', 'mbstring', 'Zend OPcache', 'pcntl', 'sodium', 'exif'] as $name) {
    if (!extension_loaded($name)) echo "missing $name\n";
}
echo PHP_MAJOR_VERSION, '.', PHP_MINOR_VERSION;
foreach (['display_errors', 'log_errors', 'memory_limit', 'upload_tmp_dir', 'user_agent'] as $name) echo " $name=", (string) ini_get($name);
echo PHP_SAPI === 'cli' ? '' : ' max_input_time=' . ini_get('max_input_time'), "\n";
P
cp /tmp/site/facts.php /tmp/site/public/facts.php
# A php.ini of the project would replace the one of the image: without PHPRC, PHP
# also looks in the folder that a program starts in.
echo 'user_agent=project' > /tmp/site/php.ini
echo '<?php echo "PAGE "; echo $secret_name;' > /tmp/site/public/warning.php
printf 'memory_limit=48M\nupload_tmp_dir=/tmp/extra\n' > /tmp/extra/site.ini
facts() { # what, got, want
  [ "$2" = "$3" ] || fail "$1: got '${2:0:200}', expected '$3'"
}
facts "command line" "$(php /tmp/site/facts.php)" "$1 display_errors= log_errors=1 memory_limit=64M upload_tmp_dir= user_agent="
facts "command line with a settings folder" "$(PHP_INI_SCAN_DIR=:/tmp/extra php /tmp/site/facts.php)" "$1 display_errors= log_errors=1 memory_limit=48M upload_tmp_dir=/tmp/extra user_agent="

server=
start() { # name, server file
  frankenphp run --adapter caddyfile --config "$2" > "/tmp/$1.log" 2>&1 &
  server=$!
  for _ in $(seq 50); do
    curl -s -o /dev/null -m 1 http://127.0.0.1:8080/facts.php && return
    sleep 0.2
  done
  fail "the server does not start with $1"
  cat "/tmp/$1.log" >&2
}
stop() { kill "$server"; wait "$server"; }
page() { curl -s -m 5 "http://127.0.0.1:8080$1"; }
ours=/etc/frankenphp/Caddyfile
cmp -s "$ours" /engine/keelstead-php.txt || fail "the server file is not Keelstead's"
export SERVER_ROOT=/tmp/site/public

start facts "$ours"
facts "page" "$(page /facts.php)" "$1 display_errors= log_errors=1 memory_limit=64M upload_tmp_dir= user_agent= max_input_time=60"
facts "page with a warning" "$(page /warning.php)" "PAGE "
grep -q secret_name /tmp/facts.log || fail "the warning is not in the log"
stop
export PHP_INI_SCAN_DIR=:/tmp/extra
start settings "$ours"
facts "page with a settings folder" "$(page /facts.php)" "$1 display_errors= log_errors=1 memory_limit=48M upload_tmp_dir=/tmp/extra user_agent= max_input_time=60"
stop
unset PHP_INI_SCAN_DIR

# A visitor uploaded PHP files under every name, into a folder that is reached
# by a link. None may run, whatever the address looks like.
rm public/facts.php public/warning.php
echo '<?php echo "FRONT ".$_SERVER["REQUEST_URI"];' > public/index.php
for folder in uploads storage/app/public; do
  mkdir -p "$folder/dir" "$folder/a.php"
  for file in x.php X.PHP dir/index.php x.phtml x.php.jpg a.php/index.php x.jpg; do
    echo '<?php echo "PWNED".(1+1);' > "$folder/$file"
  done
  echo plain > "$folder/ok.txt"
done
ln -s ../uploads public/uploads
ln -s ../storage/app/public public/storage
answers() { # name, server file
  start "$1" "$2"
  while read -r address; do
    printf '%s\t%s\n' "$address" "$(curl -s --path-as-is -m 5 -w '|%{http_code}' "http://127.0.0.1:8080$address" | tr -d '\0\r' | tr '\n' ' ')"
  done < /test/addresses.txt > "/tmp/$1.txt"
  stop
}
answers own /engine/frankenphp.txt
answers ours "$ours"
KEELSTEAD_VISITOR_FILES='/storage /storage/* /uploads /uploads/*' answers kept "$ours"
total=$(wc -l < /test/addresses.txt)
[ "$total" -eq 39 ] && [ "$(wc -l < /tmp/kept.txt)" -eq 39 ] || fail "expected 39 addresses"
# The test itself must be able to see a file that runs.
grep -q PWNED2 /tmp/own.txt || fail "no uploaded file ran in the official server: the test sees nothing"
if grep PWNED2 /tmp/kept.txt >&2; then fail "uploaded files ran"; fi
grep -q $'^/uploads/ok.txt\tplain |200$' /tmp/kept.txt || fail "an uploaded text is not served"
grep -q $'^/normal/page\tFRONT /normal/page|200$' /tmp/kept.txt || fail "the application does not answer"
# Without such a folder nothing changes.
diff /tmp/own.txt /tmp/ours.txt >&2 || fail "the server differs from the official one"
echo "PHP $1: $(grep -c PWNED2 /tmp/own.txt) of $total uploaded files ran in the official server, $(grep -c PWNED2 /tmp/kept.txt) in Keelstead's"
exit "$failed"
