#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Prepares the guest of lab.sh. Never run it anywhere else.
set -euo pipefail
[[ $(hostname) = lab && -d /root/lab ]] || exit 1
cd /root/lab
if [[ -f nft.deb ]]; then dpkg -i nft.deb >/dev/null; fi
docker load -q -i php.tar
if [[ -f python.tar ]]; then docker load -q -i python.tar; fi

# The internet: public, private and special addresses behind one cable.
ip netns add world
ip link add cable type veth peer name cable netns world
ip addr add 151.101.0.1/24 dev cable
ip -6 addr add 2606:4700:1::1/64 dev cable nodad
ip link set cable up
ip -n world link set lo up
ip -n world link set cable up
ip -n world addr add 151.101.0.2/24 dev cable
ip -n world -6 addr add 2606:4700:1::2/64 dev cable nodad
for a in 93.184.215.{10..19} 140.82.121.3 169.254.169.254 10.9.9.9 192.168.77.7; do ip -n world addr add "$a/32" dev lo; done
ip -n world -6 addr add 2606:4700::50/128 dev lo nodad
ip -n world -6 route add default via 2606:4700:1::1
ip route add default via 151.101.0.2
ip -6 route add default via 2606:4700:1::2
sysctl -qw net.ipv6.conf.all.forwarding=1
cat >>/etc/hosts <<'H'
93.184.215.10 files.example.com
93.184.215.11 private.example.com
93.184.215.12 redirect.example.com port.example.com number.example.com
93.184.215.13 cdn.example.net
93.184.215.14 slow.example.com
93.184.215.15 other.example.com
93.184.215.17 repo.packagist.org
93.184.215.18 pypi.org
93.184.215.19 files.pythonhosted.org
140.82.121.3 github.com api.github.com codeload.github.com objects.githubusercontent.com raw.githubusercontent.com release-assets.githubusercontent.com
10.9.9.9 inside.example.com
169.254.169.254 meta.example.com
2606:4700::50 six.example.com
::ffff:10.9.9.9 mapped.example.com
93.184.215.16 both.example.com
192.168.77.7 both.example.com
151.101.0.1 self.example.com
H

# An authority of the lab. The derived image trusts it, and nothing else does.
cd /root
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=lab" -keyout ca.key -out ca.crt 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=world" -keyout world.key -out world.csr 2>/dev/null
openssl x509 -req -in world.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -out world.crt \
  -extfile <(echo "subjectAltName=DNS:*.example.com,DNS:*.example.net,DNS:github.com,DNS:*.github.com,DNS:*.githubusercontent.com,DNS:repo.packagist.org,DNS:pypi.org,DNS:files.pythonhosted.org,IP:10.9.9.9") 2>/dev/null
trust(){
  docker create --name trust --network none --user 0 --entrypoint /bin/sh "$1" -c 'cat /ca.crt >>/etc/ssl/certs/ca-certificates.crt && rm /ca.crt' >/dev/null
  docker cp -q ca.crt trust:/ca.crt
  docker start -a trust
  docker commit trust "$2" >/dev/null
  docker rm trust >/dev/null
}
trust "$1" localhost/keelstead-composer:lab
if [[ -n ${2:-} ]]; then
  trust "$2" localhost/keelstead-python:lab
  install -D -m 0755 lab/uv /usr/local/lib/keelstead/uv
fi
echo evil >evil.zip
: >world.log
KEELSTEAD_TEST_WORLD=/root/world.log setsid ip netns exec world /root/lab/host.test -test.run '^TestPackageWorld$' -test.timeout 0 >world.out 2>&1 &

# Another site, and services of this server on all of its addresses.
docker network create -o com.docker.network.bridge.name=ks-app-other keelstead-other >/dev/null
docker run -d --name other --network keelstead-other --entrypoint php localhost/keelstead-composer:lab -S 0.0.0.0:8080 -t /tmp >/dev/null
docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' other >other-site
mkdir -p /var/empty
for p in 22 443; do setsid python3 -m http.server "$p" --bind :: --directory /var/empty >/dev/null 2>&1 & done
for _ in {1..100}; do curl -fsS -m 2 --cacert ca.crt https://other.example.com/ready -o /dev/null 2>/dev/null && break; sleep .2; done
for u in https://files.example.com/ https://inside.example.com/ http://169.254.169.254/ "http://$(cat other-site):8080/none"; do
  curl -sS -m 3 -o /dev/null --cacert ca.crt "$u" || [[ $u = https://inside* ]] || exit 1
done

install -D -m 0644 lab/composer.phar /usr/local/lib/keelstead/composer.phar
install -m 0755 lab/keelstead /usr/local/bin/keelstead
keelstead network protect | nft --check -f -
keelstead network protect --apply
systemctl is-active keelstead-composer.service
systemctl is-enabled keelstead-composer.service
nft list table inet keelstead_composer >/dev/null
echo "guest ready"
