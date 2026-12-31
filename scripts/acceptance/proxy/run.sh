#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# v0.7.1: a reverse proxy with the installed programs, Caddy and Docker in one
# disposable guest without a network. The services that it leads to live in a
# second network inside the guest, with a DNS server and a certificate authority
# of their own. It takes about 15 minutes, because the agent asks DNS every 5.
# NFT_DEB, COMPOSER_PHAR, UV, WP_CLI, PKG and LAB_CADDY are as in ../folder/sites.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
: "${LAB_CADDY:?Supply the Caddy of a real installation}"
LAB_SCHEMA=38 LAB_EXTRA=$here LAB_NAME=${LAB_NAME:-ksp-lab-$$} bash "$here/../folder/sites.sh" 'extra/proxy.py'
