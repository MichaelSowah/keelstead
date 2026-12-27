#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Prints the path of the released v0.4.2 package once its checksum is right.
#   V042  the package, bin/v0.4.2 of this folder unless set
#   ARCH  arm64 unless set
set -euo pipefail
cd "$(dirname "$0")/../../.."
arch=${ARCH:-arm64}
case $arch in
arm64) sum=d795461783902304bc822f1025b441a24d9c69f4944817cf7bf159944f76df6a ;;
amd64) sum=8f4702e61f4c7cbddff5db3e09ca3d5b8d49e3643efb5f9befe4c0505f598de2 ;;
esac
archive=${V042:-$PWD/bin/v0.4.2/keelstead-v0.4.2-linux-$arch.tar.gz}
echo "$sum  $archive" | shasum -a 256 -c - >&2
echo "$archive"
