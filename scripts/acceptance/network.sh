#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Pass a file produced by "keelstead network protect". All endpoints are local
# fixtures in anonymous Linux network namespaces, including the mock metadata IP.
set -euo pipefail
if [[ $# != 1 ]]; then echo "usage: network.sh RULES_FILE" >&2; exit 2; fi
exec unshare --net bash -seu -- "$1" <<'FIXTURE'
set -o pipefail
[[ $(ip -o link show | awk -F': ' '{print $2}') == lo ]] || exit 1
ip link set lo up
echo 1 > /proc/sys/net/ipv4/ip_forward
pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true' EXIT
peer() {
    local name=$1 net=$2 pid
    unshare --net sleep 120 &
    pid=$!
    pids+=("$pid")
    for _ in {1..100}; do
        [[ $(readlink "/proc/$pid/ns/net") != $(readlink /proc/self/ns/net) ]] && break
        sleep 0.01
    done
    ip link add "$name" type veth peer name eth0 netns "$pid"
    ip addr add "$net.1/24" dev "$name"
    ip link set "$name" up
    nsenter -t "$pid" -n ip link set lo up
    nsenter -t "$pid" -n ip addr add "$net.2/24" dev eth0
    nsenter -t "$pid" -n ip link set eth0 up
    nsenter -t "$pid" -n ip route add default via "$net.1"
}
peer ks-app-test 192.0.2
peer fixture 198.51.100
peer ks-app-s0123456 203.0.113
stage=${pids[2]}
app=${pids[0]}
upstream=${pids[1]}
nsenter -t "$upstream" -n ip addr add 198.51.100.3/24 dev eth0
python3 -m http.server 2222 --bind 192.0.2.1 >/dev/null 2>&1 &
pids+=("$!")
nsenter -t "$upstream" -n python3 -m http.server 8080 --bind 0.0.0.0 >/dev/null 2>&1 &
pids+=("$!")
request() {
    nsenter -t "$1" -n curl --noproxy '*' --silent --max-time 2 --output /dev/null "http://$2/"
}
ready=0
# On emulated hosts Python can take several seconds to bind.
for _ in {1..30}; do
    if request "$app" 192.0.2.1:2222 && request "$app" 198.51.100.3:8080 && request "$stage" 198.51.100.2:8080; then
        ready=1
        break
    fi
    sleep 0.25
done
[[ $ready == 1 ]] || { echo "fixtures unavailable" >&2; exit 1; }
echo "Fixtures ready"
for _ in 1 2; do
    sed 's|169.254.0.0/16|198.51.100.3/32|' "$1" | nft -f -
done
if request "$app" 192.0.2.1:2222 || request "$app" 198.51.100.3:8080; then
    echo "unexpected fixture access" >&2
    exit 1
fi
if request "$stage" 198.51.100.2:8080 || request "$stage" 203.0.113.1:2222; then
    echo "unexpected staging fixture access" >&2
    exit 1
fi
request "$upstream" 192.0.2.1:2222
request "$app" 198.51.100.2:8080
echo "PASS: isolated app denied host and mock metadata, staging egress denied, operator and production egress preserved"
FIXTURE
