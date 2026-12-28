<?php
switch ($_GET['do'] ?? '') {
    case 'sleep':
        sleep(1);
        exit;
    case 'memory':
        echo strlen(str_repeat('x', (int) $_GET['mib'] << 20));
        exit;
}
$raw = 0;
if (($_GET['do'] ?? '') === 'raw') {
    $input = fopen('php://input', 'rb');
    while (!feof($input)) $raw += strlen(fread($input, 65536));
}
$file = $_FILES['file'] ?? null;
$seen = fn($dir) => count(glob("$dir/php*"));
// How the upload ended, its size, its folder, and what each folder holds now.
echo implode(' ', [$file ? $file['error'] : 'none', $file ? $file['size'] : 0, $file ? dirname($file['tmp_name'] ?: '/-/-') : '-',
    'tmp=' . $seen('/tmp'), 'disk=' . $seen('/keelstead/tmp'), "raw=$raw", 'fields=' . count($_POST)]);
