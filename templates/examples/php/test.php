<?php
// SPDX-License-Identifier: AGPL-3.0-only
ob_start();
require __DIR__ . '/public/index.php';
if (!extension_loaded('pdo_pgsql') || trim(ob_get_clean()) !== 'Keelstead PHP ' . PHP_VERSION) {
    exit(1);
}
