#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Disposable, offline Ubuntu container only. Mount matching binaries and a
# throwaway public age recipient under /build. No host volumes for state.
set -euo pipefail
[[ ${KEELSTEAD_AGENT_LAB:-} == 1 && $EUID == 0 && ( -f /run/.containerenv || -f /.dockerenv ) ]] || exit 1
for dir in /etc/keelstead /var/lib/keelstead /srv/keelstead /etc/postgresql /run/keelstead; do
    [[ ! -e "$dir" ]] || { echo "$dir exists" >&2; exit 1; }
done
export PATH=/build:$PATH
umask 077
keelstead version
keelstead-agent version
keelstead init --recipient "$(cat /build/public)" >/tmp/setup 2>&1 || {
    if [[ $? != 3 ]]; then
        cat /tmp/setup
        exit 1
    fi
}
keelstead recovery export >/tmp/fixture.age
keelstead recovery confirm --sha256 "$(sha256sum /tmp/fixture.age | cut -d' ' -f1)"
mkdir -p /etc/postgresql/16/main
echo '# disposable test' > /etc/postgresql/16/main/pg_hba.conf
keelstead site create sample.test --type=docker --port=8080 --health=/
keelstead site uploads sample.test --enable
uuid=$(keelstead site status sample.test | awk '/^ID:/{print $2}')
test -n "$uuid"
up=/srv/keelstead/sites/$uuid/$uuid/uploads
mkdir -p "$up"
dd if=/dev/zero of="$up/work" bs=1M count=64 status=none

start_agent() {
    keelstead-agent >/tmp/agent.log 2>&1 &
    pid=$!
    for x in {1..150}; do
        if keelstead agent status >/dev/null 2>&1; then return; fi
        sleep .03
    done
    cat /tmp/agent.log
    exit 1
}
submit() {
    id=$(cat /proc/sys/kernel/random/uuid)
    printf '{"ID":"%s","Domain":"sample.test","Operation":"backup"}' "$id" | keelstead job submit
}
expect() {
    for x in {1..250}; do
        out=$(keelstead job status "$id")
        if [[ "$out" = *\"State\":\"$1\"* ]]; then
            echo "$out"
            return
        fi
        sleep .02
    done
    echo "$out"
    cat /tmp/agent.log
    exit 1
}
capture_started() {
    expect running
    for x in {1..250}; do
        if compgen -G '/var/lib/keelstead/backups/.capture-*' >/dev/null; then return; fi
        sleep .01
    done
    echo "Missed active capture" >&2
    exit 1
}

start_agent
keelstead agent pause
submit
expect queued
keelstead agent resume
capture_started
kill -HUP "$pid"
keelstead agent status
kill -TERM "$pid"
wait "$pid"
start_agent
expect succeeded
archive=$(echo "$out" | sed -n 's/.*"Result":"\([^"]*\)".*/\1/p')
keelstead backup verify "$archive"

submit
capture_started
keelstead job cancel "$id"
expect cancelled
if compgen -G '/var/lib/keelstead/backups/.capture-*' >/dev/null; then exit 1; fi

submit
capture_started
kill -KILL "$pid"
wait "$pid" || test $? -eq 137
start_agent
expect review
keelstead agent status | grep '"Paused":false' | grep "$id"
keelstead job journal "$id" | grep '"State":"started"' | grep '"State":"unfinished"'
keelstead site reconcile
keelstead site reconcile
keelstead job ack "$id"
keelstead agent status | grep '"Paused":false'
kill -TERM "$pid"
wait "$pid"
keelstead site list
echo LAB-PASSED
