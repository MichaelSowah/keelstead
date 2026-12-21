#!/bin/bash
set -euo pipefail
test -f /run/.containerenv
cd /work
sha256sum /var/lib/keelstead/{keelstead,queue}.db
umask 077
id=11111111-2222-4333-8444-555555555555
printf %s "$id" >/etc/keelstead/api.state
keelstead-agent &
agent=$!
lab &
api=$!
for i in {1..80}; do
 if test -S /run/keelstead-control/api.sock && test -s api.pid && keelstead agent status >status;then break;fi
 sleep .1
done
grep -iE '"paused": *true' status
keelstead job list >list
while read -r job; do
 grep -Fq "$job" list
 setpriv --reuid=61002 --regid=61002 --clear-groups curl --fail-with-body --max-time 6 -sS --unix-socket /run/keelstead-http/api.sock -H "Host: ks-$id.localhost:9443" -H "Cookie: __Host-keelstead=$(cat session)" "http://localhost/api/v1/jobs/$job" >response || { cat response; exit 1; }
 grep -Fq "$job" response
 grep -Fq '"operation":"other"' response
 if grep -qE 'fixture-only|stage-' response;then exit 1;fi
done <ids
kill -TERM "$(cat api.pid)"
wait "$api"
kill -TERM "$agent"
wait "$agent"
echo 'old packaged readers preserved all IDs and reported Other'
