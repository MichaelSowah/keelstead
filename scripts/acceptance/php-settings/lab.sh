#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Read every PHP setting back from the real server in Keelstead's PHP images,
# on the web and on the command line. The containers get what Keelstead gives
# them, have no network and are removed at the end.
#
#   ENGINE=podman IMAGES="localhost/keelstead-php:8.4 localhost/keelstead-php:8.5" scripts/acceptance/php-settings/lab.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
engine=${ENGINE:-docker}
name=${NAME:-ks-php-settings-$$}

# Before the trap: the bash of macOS ends with 0 if a missing input stops the
# script after one is set.
stop() { echo "$*" >&2; exit 2; }
[ -n "${IMAGES:-}" ] || stop "name the PHP images in IMAGES"
command -v go > /dev/null || stop "this needs Go"
command -v "$engine" > /dev/null || stop "this needs $engine"
for image in $IMAGES; do
  "$engine" image inspect "$image" > /dev/null 2>&1 || stop "$image is not on this machine"
done
"$engine" container inspect "$name" > /dev/null 2>&1 && stop "a container $name exists already"
for file in main.go full.txt facts.php page.php; do
  [ -s "$here/$file" ] || stop "$file is missing"
done
work=$(mktemp -d) || stop "no temporary folder"
work=$(cd "$work" && pwd -P)

end() {
  status=$?
  "$engine" rm -f "$name" > /dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap end EXIT
trap 'exit 130' INT TERM

checks=0 failed=0 starts=0
is() { # what, got, want
  checks=$((checks + 1))
  if [ "$2" != "$3" ]; then
    failed=$((failed + 1))
    printf 'FAILED: %s\n  got:  %s\n  want: %s\n' "$1" "${2:0:600}" "${3:0:600}" >&2
  fi
}

(cd "$here/../../.." && CGO_ENABLED=0 go build -o "$work/settings" ./scripts/acceptance/php-settings)

mkdir -p "$work/app/public" "$work/defaults.d" "$work/data"
cp "$here/facts.php" "$here/page.php" "$work/app/public/"
echo '<?php echo "ok";' > "$work/app/public/index.php"
for size in 19 20 21 23; do dd if=/dev/zero of="$work/data/$size" bs=1048576 count="$size" 2> /dev/null; done
{ cat "$work/data/20"; printf x; } > "$work/data/20+1"
chmod -R go+rX "$work"

# start SETTINGS MEMORY [arguments of the engine]
start() {
  local set=$1 memory=$2 line extra=()
  shift 2
  "$engine" rm -f "$name" > /dev/null 2>&1 || true
  # New folders each time: a virtual machine can still show the old ones.
  starts=$((starts + 1))
  php=$work/php-$starts tmp=$work/tmp-$starts
  mkdir -m 0755 "$php" && mkdir "$tmp" && chmod 0777 "$tmp"
  if [ "$set" != none ]; then
    while IFS= read -r line; do
      case $line in /keelstead/tmp) extra+=(-v "$tmp:$line:rw") ;; *) extra+=("$line") ;; esac
    done < <("$work/settings" "$set" "$php")
    [ "${#extra[@]}" -eq 8 ] || { echo "unexpected list for $set" >&2; exit 1; }
  fi
  "$engine" run -d --name "$name" --pull=never --network none --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges \
    --read-only --tmpfs /tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777 --memory "$memory" --memory-swap "$memory" --cpus 0.5 --pids-limit 128 \
    -v "$work/app:/app:ro" -v "$work/data:/data:ro" -w /app -e SERVER_ROOT=/app/public ${extra[@]+"${extra[@]}"} "$@" "$image" > /dev/null
}
inside() { "$engine" exec "$name" "$@"; }
up() {
  for _ in $(seq 60); do
    [ "$(inside curl -s -m 2 http://127.0.0.1:8080/ 2> /dev/null)" = ok ] && return 0
    sleep 0.25
  done
  echo "the server does not answer" >&2
  "$engine" logs "$name" 2>&1 | tail -5 >&2
  return 1
}
page() { inside curl -s -m 60 "$@"; }
# answers WHAT FILE asks the web and the command line for the names in FILE. PHP
# itself has no time limits and no buffer for output on the command line.
answers() {
  local what=$1 file=$2
  cut -d= -f1 "$file" > "$work/app/public/names"
  is "$what, web" "$(page http://127.0.0.1:8080/facts.php)" "$(cat "$file")"
  is "$what, command line" "$(inside php public/facts.php)" "$(sed 's/^max_execution_time=.*/max_execution_time=0/; s/^max_input_time=.*/max_input_time=-1/; s/^output_buffering=.*/output_buffering=0/' "$file")"
}
# parallel COUNT prints the seconds that COUNT pages of one second take.
parallel() {
  inside sh -c 's=$(date +%s%N); i=0; while [ $i -lt '"$1"' ]; do curl -s -m 30 "http://127.0.0.1:8080/page.php?do=sleep" & i=$((i+1)); done; wait; echo $(( ($(date +%s%N) - s) / 1000000000 ))'
}

for image in $IMAGES; do
  echo "== $image"
  rm -f "$work"/app/php.ini "$work"/app/.user.ini "$work"/app/public/{php.ini,.user.ini,.htaccess}

  # Without saved settings the image has the defaults that the form shows.
  rm -f "$work/defaults.d/keelstead.ini"
  "$work/settings" defaults "$work/defaults.d" > /dev/null
  start none 256m
  up
  cp "$work/answers" "$work/defaults"
  cut -d= -f1 "$work/defaults" > "$work/app/public/names"
  is "defaults of the image" "$(page http://127.0.0.1:8080/facts.php)" "$(cat "$work/defaults")"
  is "2 threads" "$(parallel 2) $(parallel 3)" "1 2"
  "$work/settings" directives - > "$work/app/public/names"
  is "unknown directives" "$(inside php public/facts.php | grep -c '(unknown)' || true)" 0
  is "time zones" "$(inside php -r 'echo implode("\n", DateTimeZone::listIdentifiers());' | sort)" "$("$work/settings" zones - | sort)"

  # The project tries to set the same values in every file that PHP or another
  # web server knows.
  sed 's/=.*/=1/; s/^memory_limit=.*/memory_limit=512M/' "$here/full.txt" > "$work/app/php.ini"
  printf '[PATH=/app/public]\nmemory_limit=512M\n[HOST=127.0.0.1]\nmemory_limit=512M\n' >> "$work/app/php.ini"
  cp "$work/app/php.ini" "$work/app/public/php.ini"
  cp "$work/app/php.ini" "$work/app/.user.ini"
  cp "$work/app/php.ini" "$work/app/public/.user.ini"
  printf 'php_value memory_limit 512M\nphp_value precision 1\n' > "$work/app/public/.htaccess"
  chmod -R go+rX "$work/app"
  start full 256m
  up
  answers "all settings" "$here/full.txt"
  is "4 threads" "$(parallel 4) $(parallel 5)" "1 2"
  is "script below its memory" "$(page 'http://127.0.0.1:8080/page.php?do=memory&mib=80')" 83886080
  is "script above its memory" "$(page 'http://127.0.0.1:8080/page.php?do=memory&mib=100' | grep -c 'Allowed memory size of 100663296 bytes')" 1
  is "the settings are read-only" "$(inside sh -c 'echo x 2>/dev/null > /keelstead/php/keelstead.ini || echo refused')" refused

  # Uploads: the limit itself, one byte more, and more than a request may have.
  send() { page -F "file=@/data/$1" http://127.0.0.1:8080/page.php; }
  is "upload below the limit" "$(send 19)" "0 19922944 /keelstead/tmp tmp=0 disk=1 raw=0 fields=0"
  is "upload at the limit" "$(send 20)" "0 20971520 /keelstead/tmp tmp=0 disk=1 raw=0 fields=0"
  is "upload one byte above" "$(send 20+1)" "1 0 /- tmp=0 disk=0 raw=0 fields=0"
  is "request above the POST limit" "$(send 23 | grep -o 'exceeds the limit of 23068672 bytes\|none 0.*' | tr '\n' ' ')" "exceeds the limit of 23068672 bytes none 0 - tmp=0 disk=0 raw=0 fields=0 "
  is "a large request without a form" "$(page -H 'Content-Type: application/octet-stream' --data-binary @/data/21 'http://127.0.0.1:8080/page.php?do=raw')" "none 0 - tmp=0 disk=1 raw=22020096 fields=0"
  is "nothing stays on the disk" "$(ls -A "$tmp")" ""
  inside curl -s -m 60 --limit-rate 6M -o /dev/null -F file=@/data/20 http://127.0.0.1:8080/page.php &
  sending=$!
  sleep 1.5
  is "an upload under way is on the disk" "$(inside sh -c 'ls /keelstead/tmp | wc -l; ls /tmp | grep -c ^php' | tr -d ' ' | tr '\n' ' ')" "1 0 "
  wait "$sending"

  # A crash in the middle of an upload. The engine starts the container again by
  # itself, with what the upload left. The agent removes what did not change
  # since that start, so the times of both must tell them apart.
  start full 256m --restart unless-stopped
  up
  changes() { inside sh -c 'stat -c "%.9Z" /keelstead/tmp/* 2>/dev/null' || true; }
  began() { inside date -d "$("$engine" inspect "$name" --format '{{json .State.StartedAt}}' | tr -d '"')" +%s.%N; }
  inside curl -s -m 60 --limit-rate 6M -o /dev/null -F file=@/data/20 http://127.0.0.1:8080/page.php > /dev/null 2>&1 &
  sending=$!
  sleep 1.5
  is "an upload is newer than the start" "$(awk -v a="$(changes)" -v b="$(began)" 'BEGIN { print (a + 0 > b + 0) }')" 1
  inside sh -c 'kill -ABRT 1' || true
  wait "$sending" 2> /dev/null || true
  sleep 1
  up
  is "a crash leaves the upload" "$(changes | grep -c .)" 1
  is "what a crash left is older than the new start" "$(awk -v a="$(changes)" -v b="$(began)" 'BEGIN { print (a + 0 > 0 && a + 0 < b + 0) }')" 1

  # A php.ini of the project counts only if the image does not say with PHPRC
  # where its own is. Then the web reads it and the command line does not.
  echo 'user_agent=project' > "$work/app/php.ini"
  chmod go+r "$work/app/php.ini"
  echo user_agent > "$work/app/public/names"
  both() { echo "web '$(page http://127.0.0.1:8080/facts.php)' command '$(inside php public/facts.php)'"; }
  if [ -n "$("$engine" image inspect "$image" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep '^PHPRC=.')" ]; then
    start none 256m
    up
  else
    echo "NOTE: $image has no PHPRC, so the web reads /app/php.ini of a project and commands do not"
    start none 256m
    up
    is "a php.ini of the project, image without PHPRC" "$(both)" "web 'user_agent=project' command 'user_agent='"
    # The same image with it.
    start full 256m -e PHPRC=/usr/local/etc/php
    up
    answers "all settings with PHPRC" "$here/full.txt"
    echo user_agent > "$work/app/public/names"
    start none 256m -e PHPRC=/usr/local/etc/php
    up
  fi
  is "a php.ini of the project with PHPRC" "$(both)" "web 'user_agent=' command 'user_agent='"

  # A value of its own cannot come from the project, but the ends of each range
  # must work.
  rm -f "$work"/app/php.ini "$work"/app/.user.ini "$work"/app/public/{php.ini,.user.ini,.htaccess}
  start lowest 128m
  up
  answers "lowest values" "$work/answers"
  start highest 2g
  up
  answers "highest values" "$work/answers"
  used=$(inside awk '$1 == "anon" || $1 == "kernel" { n += $2 } END { print int(n / 1048576) }' /sys/fs/cgroup/memory.stat)
  echo "the server with 32 threads uses $used MiB"
  is "the server itself within the 48 MiB of the estimate" "$([ "$used" -gt 10 ] && [ "$used" -le 48 ] && echo yes || echo "$used")" yes
  threads=$(inside cat /sys/fs/cgroup/pids.current)
  is "32 threads within the limit of 128" "$([ "$threads" -lt 100 ] && echo yes || echo "$threads")" yes
  is "32 threads" "$(parallel 32)" 1

  # Two allowed values that do not fit together. The server ends, so Keelstead
  # leaves the old version online.
  start stops 256m
  for _ in $(seq 40); do
    state=$("$engine" inspect "$name" --format '{{.State.Status}}')
    [ "$state" = exited ] && break
    sleep 0.25
  done
  is "a value that stops the start" "$state $("$engine" logs "$name" 2>&1 | grep -c 'Insufficient shared memory')" "exited 1"
done

[ "$failed" -eq 0 ] || { echo "$failed of $checks checks failed" >&2; exit 1; }
echo "$checks checks passed"
