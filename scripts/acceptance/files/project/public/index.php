<?php
require __DIR__ . '/../vendor/autoload.php';

$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
if ($path === '/health') {
    exit('ok');
}
if ($path === '/visit') {
    database()->prepare('insert into visits(release) values(?)')->execute([release()]);
    file_put_contents(__DIR__ . '/../storage/logs/visits.log', release() . PHP_EOL, FILE_APPEND);
}
$root = dirname(__DIR__);
header('Content-Type: application/json');
echo json_encode([
    'release' => release(),
    'php' => PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION,
    'tool' => tool(),
    'visits' => (int) database()->query('select count(*) from visits')->fetchColumn(),
    'logged' => count(@file("$root/storage/logs/visits.log") ?: []),
    'templates' => @file("$root/storage/templates.txt", FILE_IGNORE_NEW_LINES) ?: [],
    'cached' => (string) @include "$root/bootstrap/cache/extensions.php",
    'note' => (string) getenv('NOTE'),
    'long' => (string) @file_get_contents("$root/storage/long.txt"),
    'code' => @file_put_contents("$root/src/changed.php", 'x') === false ? 'closed' : 'open',
]);
