# SPDX-License-Identifier: AGPL-3.0-only
# Sourced by the offline probe while both v0.3.12 sockets are live.
if grep -Fq 'stage-expire-' list; then
  test "$(grep -Fo 'expiry-v1:' list | wc -l)" -eq 4
  for cli in keelstead /fixture/cli; do
    "$cli" job list >current-list
    cmp list current-list
  done
  while read -r job; do
    keelstead job status "$job" >old-status
    /fixture/cli job status "$job" >new-status
    cmp old-status new-status
    if grep -Fq 'stage-expire-' old-status; then
      grep -Fq 'policy recorded expiry-v1:' old-status
      setpriv --reuid=61002 --regid=61002 --clear-groups curl --fail --max-time 6 -sS --unix-socket /run/keelstead-http/api.sock -H "Host: ks-$id.localhost:9443" -H "Cookie: __Host-keelstead=$(cat session)" "http://localhost/api/v1/jobs/$job" >expiry-job
      grep -Fq '"operation":"other"' expiry-job
      if grep -qE 'expiry-v1:|policy recorded' expiry-job; then exit 1; fi
    fi
  done <ids
  echo 'four expiry proofs retained by both root CLIs, omitted by the old dashboard API'
fi
