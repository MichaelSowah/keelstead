#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Proves on the kernel of a real Ubuntu 24.04 what Files and SFTP build on: a
# folder mount that translates user numbers, for an SSH service of its own and
# for a program that gets the folder handed over. For a throwaway machine only.
#   kernel.sh prepare HANDOVER   HANDOVER is the built program of handover/
#   kernel.sh check              also after a reboot, or after kernel.sh again
#   kernel.sh again              takes everything in /run away and starts anew,
#                                where a machine cannot be restarted
set -euo pipefail
[[ $(id -u) = 0 ]] || { echo 'needs root' >&2; exit 1; }
# shellcheck disable=SC1091
[[ $(. /etc/os-release; echo "$ID $VERSION_ID") = 'ubuntu 24.04' ]] || { echo 'needs Ubuntu 24.04' >&2; exit 1; }
D=/var/lib/ks-proof R=/run/ks-proof PORT=2222
case ${1:-} in
prepare)
  install -d -m 0755 "$D" "$D/home" "$D/keys"; install -d -m 0700 "$D/client"
  install -m 0755 "$2" "$D/handover"
  sha256sum /etc/ssh/sshd_config /etc/ssh/sshd_config.d/* > "$D/normal-ssh" 2>/dev/null || true
  ssh-keygen -q -t ed25519 -N '' -f "$D/client/key"; ssh-keygen -q -t ed25519 -N '' -f "$D/host"
  for a in a:70001 b:70002; do
    n=${a%:*} id=${a#*:}
    groupadd -g "$id" "ks-proof-$n"
    useradd -u "$id" -g "$id" -d "$D/home" -M -N -s /usr/sbin/nologin -p '*' "ks-proof-$n"
    install -d -m 0700 "$D/site-$n"; install -d -m 0700 -o 65532 -g 65532 "$D/site-$n/uploads"
    echo "of $n" > "$D/site-$n/uploads/own.txt"; chown 65532:65532 "$D/site-$n/uploads/own.txt"; chmod 0600 "$D/site-$n/uploads/own.txt"
    ln -s /etc/passwd "$D/site-$n/uploads/link"; chown -h 65532:65532 "$D/site-$n/uploads/link"
    { echo -n 'restrict '; cat "$D/client/key.pub"; } > "$D/keys/ks-proof-$n"
  done
  cat > "$D/mount.sh" <<'S'
#!/bin/bash
set -eu
for a in a:70001 b:70002; do
  n=${a%:*} id=${a#*:} to=/run/ks-proof/ks-proof-${a%:*}
  mkdir -p "$to/uploads"; chmod 0700 /run/ks-proof; chmod 0755 "$to"
  mountpoint -q "$to/uploads" || mount --bind -o "nosuid,nodev,noexec,X-mount.idmap=b:65532:$id:1" "/var/lib/ks-proof/site-$n/uploads" "$to/uploads"
done
S
  cat > "$D/config" <<S
Port $PORT
HostKey $D/host
PidFile none
AuthorizedKeysFile $D/keys/%u
AuthenticationMethods publickey
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
PermitRootLogin no
AllowUsers ks-proof-a ks-proof-b
ChrootDirectory $R/%u
ForceCommand internal-sftp -d /uploads -u 0027 -P symlink,hardlink
Subsystem sftp internal-sftp
DisableForwarding yes
PermitTTY no
PermitUserRC no
S
  # The mounts belong to the server, not to the service, so another unit makes
  # them. In Keelstead the agent does.
  cat > /etc/systemd/system/ks-proof-folders.service <<S
[Unit]
After=local-fs.target
[Service]
Type=oneshot
ExecStart=/bin/bash $D/mount.sh
S
  cat > /etc/systemd/system/ks-proof.service <<S
[Unit]
Requires=ks-proof-folders.service
After=ks-proof-folders.service
[Service]
Type=notify
ExecStart=/usr/sbin/sshd -D -e -f $D/config
# sshd needs /run/sshd. The normal SSH takes that folder away when it stops, and
# would lose it if this service did the same. So this one has a /run of its own.
TemporaryFileSystem=/run:mode=0755 /run/sshd:mode=0755
BindPaths=$R
BindReadOnlyPaths=/run/systemd/notify
[Install]
WantedBy=multi-user.target
S
  systemctl daemon-reload; systemctl enable -q ks-proof; systemctl start ks-proof ;;
again)
  systemctl stop ks-proof
  for n in a b; do umount "$R/ks-proof-$n/uploads"; done
  rmdir "$R"/*/uploads "$R"/*; systemctl start ks-proof ;;
check)
  failed=0
  ok(){ local name=$1; shift; if "$@" >/tmp/ks-proof.out 2>&1; then echo "ok      $name"; else echo "FAILED  $name"; cat /tmp/ks-proof.out; failed=1; fi; }
  no(){ local name=$1; shift; if timeout 10 "$@" >/tmp/ks-proof.out 2>&1; then echo "FAILED  $name"; cat /tmp/ks-proof.out; failed=1; else echo "ok      $name"; fi; }
  o=(-F /dev/null -i "$D/client/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o BatchMode=yes -o LogLevel=ERROR)
  put(){ printf '%s\n' "${@:2}" | sftp -b - "${o[@]}" -P "$PORT" "$1@127.0.0.1"; }
  uname -srm; sshd -V 2>&1 || true; mount --version; findmnt -no FSTYPE,SOURCE -T "$D"
  systemctl is-active ks-proof
  s=$D/site-a/uploads n=$(date +%s%N); echo hello > /tmp/ks-proof.txt
  findmnt -no OPTIONS "$R/ks-proof-a/uploads" | grep -q idmapped && echo 'ok      the kernel says idmapped'
  ok 'upload, folder, rename, delete' put ks-proof-a "put /tmp/ks-proof.txt up-$n" "mkdir dir-$n" "rename up-$n dir-$n/file" "get own.txt /dev/null" "put /tmp/ks-proof.txt gone-$n" "rm gone-$n"
  ok 'on the disk it belongs to the site' test "$(stat -c %u:%g:%a "$s/dir-$n/file")" = 65532:65532:640
  ok 'through the mount it belongs to the account' test "$(stat -c %u:%g "$R/ks-proof-a/uploads/dir-$n/file")" = 70001:70001
  no 'a link' put ks-proof-a "ln -s /etc/passwd link-$n"
  no 'a hard link' put ks-proof-a "ln own.txt hard-$n"
  no 'through a link that is there already' put ks-proof-a 'get link /dev/null'
  no 'a file outside' put ks-proof-a 'get /etc/passwd /dev/null'
  no 'a file above' put ks-proof-a 'get ../../../etc/passwd /dev/null'
  no 'a file beside the folders' put ks-proof-a 'put /tmp/ks-proof.txt /beside'
  ok 'only its own folder is there' test "$(put ks-proof-a 'ls -1 /' | grep -v '^sftp>' | tr -d ' /')" = uploads
  no 'a shell' ssh "${o[@]}" -p "$PORT" ks-proof-a@127.0.0.1 true
  ssh "${o[@]}" -p "$PORT" -o ExitOnForwardFailure=yes -N -L 127.0.0.1:2299:127.0.0.1:22 ks-proof-a@127.0.0.1 >/dev/null 2>&1 & p=$!
  sleep 2; no 'a tunnel to the server' bash -c 'exec 3<>/dev/tcp/127.0.0.1/2299; read -t 3 -r x <&3; [[ $x = SSH* ]]'; kill "$p" 2>/dev/null || true
  no 'a tunnel from the server' ssh "${o[@]}" -p "$PORT" -o ExitOnForwardFailure=yes -N -R 127.0.0.1:2298:127.0.0.1:22 ks-proof-a@127.0.0.1
  ok 'the key in .ssh of the folder' put ks-proof-a '-mkdir .ssh' "put $D/client/key.pub .ssh/authorized_keys"
  no 'the normal SSH' ssh "${o[@]}" -p 22 ks-proof-a@127.0.0.1 true
  no 'the normal SSH, only for a tunnel' ssh "${o[@]}" -p 22 -o ExitOnForwardFailure=yes -N -L 127.0.0.1:2297:127.0.0.1:22 ks-proof-a@127.0.0.1
  grep -q 'Permission denied' /tmp/ks-proof.out && echo 'ok      it says Permission denied'
  no 'root at the second service' ssh "${o[@]}" -p "$PORT" root@127.0.0.1 true
  # Neither service may need the other one.
  systemctl stop ssh.socket ssh.service
  no 'the normal SSH is stopped' bash -c 'exec 3<>/dev/tcp/127.0.0.1/22'
  ok 'SFTP without the normal SSH' put ks-proof-a 'ls /uploads'
  systemctl start ssh.socket
  systemctl stop ks-proof
  ok 'the normal SSH without SFTP' bash -c 'exec 3<>/dev/tcp/127.0.0.1/22; read -t 5 -r x <&3; [[ $x = SSH* ]]'
  ok 'and it answers a key' bash -c "ssh ${o[*]} -p 22 ks-proof-a@127.0.0.1 true 2>&1 | grep -q 'Permission denied'"
  systemctl start ks-proof
  # A folder that is taken away and shown again while the service runs.
  umount "$R/ks-proof-a/uploads"; no 'a folder that was taken away' put ks-proof-a 'get /uploads/own.txt /dev/null'
  bash "$D/mount.sh"; ok 'the same folder shown again' put ks-proof-a 'get /uploads/own.txt /dev/null'
  # The number of one account must open nothing of the other one, even without the chroot.
  no 'the system user a in the folder of b' setpriv --reuid 70001 --regid 70001 --clear-groups cat "$D/site-b/uploads/own.txt"
  chmod 0755 "$R"
  no 'and through the mount of b' setpriv --reuid 70001 --regid 70001 --clear-groups cat "$R/ks-proof-b/uploads/own.txt"
  no 'the normal number of a site through a mount' setpriv --reuid 65532 --regid 65532 --clear-groups cat "$R/ks-proof-b/uploads/own.txt"
  chmod 0700 "$R"
  ok 'a folder handed over to a program without any right' "$D/handover" "$s" 65532 70002
  ok 'the normal SSH settings are the same' sha256sum -c --quiet "$D/normal-ssh"
  if [[ $failed = 0 ]]; then echo KERNEL-PROOF-OK; else echo KERNEL-PROOF-FAILED; exit 1; fi ;;
*) sed -n '3,10p' "$0"; exit 1 ;;
esac
