#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Compare what the tagged and current programs report for the same files.
set -euo pipefail
test -f /run/.containerenv
view(){
  "$1/keelstead-agent" >"/work/$2.agent" 2>&1 &
  pid=$!
  for _ in {1..80}; do "$1/keelstead" agent status >"/work/$2.status" 2>/dev/null && break; sleep .1; done
  "$1/keelstead" job list >"/work/$2.jobs"
  "$1/keelstead" site list >"/work/$2.sites"
  kill -TERM "$pid"
  wait "$pid" || true
}
sha256sum /var/lib/keelstead/keelstead.db >/work/before
view /fixture/release old
view /fixture/new new
# The first line starts with the version of the program that answers.
sed -i '1s/^{"Protocol":1,"Version":"[^"]*",/{/' /work/old.jobs /work/new.jobs
cmp /work/old.jobs /work/new.jobs
cmp /work/old.sites /work/new.sites
sha256sum -c /work/before
wc -l </work/old.jobs
echo 'packaged and current programs list the same jobs and sites'
