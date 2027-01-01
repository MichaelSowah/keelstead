# Only invoked by run.sh inside its disposable offline Podman guest.
set -eu
test -f /run/.containerenv && test -x /lab/fixture || exit 1
export HOME=/tmp/local XDG_DATA_HOME=/tmp/data
mkdir -p /run/keelstead-http "$HOME" /etc/caddy/keelstead/{site-3f9a1c20.localhost,stage.northline.test}
touch /etc/caddy/keelstead/{site-3f9a1c20.localhost,stage.northline.test}/30002-1.live
node /lab/private-app.cjs &
cd /lab
./fixture -test.run '^TestLocalDashboard$' -test.timeout 25m >/tmp/go 2>&1 &
/usr/bin/caddy run --config Caddyfile --adapter caddyfile >/tmp/caddy 2>&1 &
mkdir -m 700 /run/lab-keys
ssh-keygen -A >/dev/null
ssh-keygen -q -t ed25519 -N '' -f /tmp/client
cp /tmp/client.pub /run/lab-keys/authorized_keys
/usr/sbin/sshd -o AuthorizedKeysFile=/run/lab-keys/authorized_keys -o ListenAddress=127.0.0.1 -o PasswordAuthentication=no -o PermitRootLogin=prohibit-password
echo "127.0.0.1 $(cat /etc/ssh/ssh_host_ed25519_key.pub)" >/tmp/hosts
ssh -o UserKnownHostsFile=/tmp/hosts -o ExitOnForwardFailure=yes -o IdentitiesOnly=yes -i /tmp/client -f -N -L 127.0.0.1:9443:127.0.0.1:10443 root@127.0.0.1
for n in {1..50}; do
  if test -S /run/keelstead-http/api.sock && test -s /tmp/data/caddy/pki/authorities/local/root.crt; then break; fi
  sleep 0.1
done
test -S /run/keelstead-http/api.sock || { cat /tmp/go;exit 1; }
for profile in /tmp/firefox /tmp/firefox-closed /tmp/firefox-viewer "$HOME/.pki/nssdb" "$HOME/.local/share/pki/nssdb"; do
 mkdir -p "$profile"
 certutil -N -d "sql:$profile" --empty-password
 certutil -A -d "sql:$profile" -n KS-local -t 'C,,' -i /tmp/data/caddy/pki/authorities/local/root.crt
done
node browser.cjs || { grep -m1 '^panic' /tmp/go;tail -c 240 /tmp/go;tail -c 320 /tmp/caddy;exit 1; }
