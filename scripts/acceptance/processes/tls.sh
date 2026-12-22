#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Caddy listener experiment in an isolated guest with no host mounts.
set -euo pipefail
cd "$(dirname "$0")"
guest=$(podman run -d --rm --network=none --systemd=always --pull=never localhost/keelstead-step-a:lab)
trap 'podman rm -f "$guest" >/dev/null' EXIT
podman cp tls.py "$guest:/tmp/tls.py"
podman exec -i "$guest" bash -se <<'LAB'
test -f /run/.containerenv
test "$(ls /sys/class/net)" = lo
caddy version
mkdir -p /etc/caddy
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=stable.test -keyout /etc/caddy/key -out /etc/caddy/cert 2>/dev/null
chown caddy /etc/caddy/key
cat >/etc/systemd/system/caddy.service <<'UNIT'
[Service]
User=caddy
ExecStart=/usr/bin/caddy run --config /etc/caddy/Caddyfile
ExecReload=/usr/bin/caddy reload --config /etc/caddy/Caddyfile
UNIT
systemctl daemon-reload
python3 /tmp/tls.py
LAB
