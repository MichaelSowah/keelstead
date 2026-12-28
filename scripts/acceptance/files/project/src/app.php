<?php
// A small framework in the style of Glueful: a program of its own, migrations
// and a compiled cache, without any artisan.
function database(): PDO
{
    return new PDO(sprintf('pgsql:host=%s;port=%s;dbname=%s', getenv('DB_HOST'), getenv('DB_PORT'), getenv('DB_DATABASE')),
        getenv('DB_USERNAME'), getenv('DB_PASSWORD'), [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
}

function release(): string
{
    return trim(file_get_contents(__DIR__ . '/../release.txt'));
}
