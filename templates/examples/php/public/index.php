<?php
// SPDX-License-Identifier: AGPL-3.0-only
if (getenv('PGDATABASE')) {
    $dsn = 'pgsql:host=' . getenv('PGHOST') . ';dbname=' . getenv('PGDATABASE');
    $db = new PDO($dsn, getenv('PGUSER'), getenv('PGPASSWORD'));
    if (!$db->query('SELECT 1')->fetchColumn()) {
        http_response_code(503);
        exit;
    }
}
echo 'Keelstead PHP ' . PHP_VERSION . "\n";
