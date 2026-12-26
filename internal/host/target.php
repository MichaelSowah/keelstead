<?php
// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only
// Runs inside the application's own image right before its migrations, as the
// same database user. It changes nothing and answers only when every pending
// migration starts on the database that Keelstead created and backed up.
define('LARAVEL_START', microtime(true));
try {
    [, $token, $database, $user, $engine] = $argv;
    require 'vendor/autoload.php';
    $app = require 'bootstrap/app.php';
    // A cached configuration ignores the variables Keelstead supplies.
    if ($app->configurationIsCached()) {
        exit(3);
    }
    $app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
    $check = function ($name) use ($app, $database, $user, $engine) {
        $connection = $app['db']->connection($name);
        // Never contact another server, not even to ask who it is.
        [$driver, $option, $place, $query, $want] = $engine === 'mysql'
            // MySQL uses a socket before any host.
            ? ['mysql', 'unix_socket', '/var/run/mysqld/mysqld.sock', 'SELECT DATABASE(), CURRENT_USER(), @@socket', [$database, $user.'@localhost', '/var/run/mysqld/mysqld.sock']]
            : ['pgsql', 'host', '/var/run/postgresql', 'SELECT current_database(), current_user, inet_server_addr()', [$database, $user, null]];
        if ($connection->getDriverName() !== $driver || $connection->getConfig($option) !== $place) {
            exit(4);
        }
        if ($connection->getPdo()->query($query)->fetch(PDO::FETCH_NUM) !== $want) {
            exit(4);
        }
    };
    // Collects the connections that a migration names, read as PHP reads it.
    // An expression that is not understood here ends the check without an answer.
    $named = function ($code, $migration) use ($app) {
        $tokens = array_values(array_filter(PhpToken::tokenize($code), fn ($t) => ! $t->isIgnorable()));
        $is = function ($at, ...$words) use ($tokens) {
            foreach ($words as $i => $word) {
                if (strcasecmp($tokens[$at + $i]->text ?? '', $word) !== 0) {
                    return false;
                }
            }
            return true;
        };
        // One plain string: no escapes, no variables.
        $text = fn ($at) => ($tokens[$at] ?? null)?->is(T_CONSTANT_ENCAPSED_STRING)
            && preg_match('/^([\'"])([^\\\\]*)\1$/', $tokens[$at]->text, $m) ? $m[2] : null;
        $ends = fn ($at) => $is($at, ',') || $is($at, ')');
        $value = function ($at) use ($tokens, $is, $text, $ends, $migration, $app) {
            if ($text($at) !== null && $ends($at + 1)) {
                return $text($at);
            }
            if ($is($at, ')') || $is($at, 'null') && $ends($at + 1)) {
                return null;
            }
            if ($is($at, 'config', '(') && $text($at + 2) !== null && $is($at + 3, ')') && $ends($at + 4)) {
                return $app['config']->get($text($at + 2));
            }
            if ($is($at, '$this', '->', 'getConnection', '(', ')') && $ends($at + 5)) {
                return $migration->getConnection();
            }
            if ($is($at, '$this', '->', 'connection') && $ends($at + 3)) {
                return (fn () => $this->connection)->call($migration);
            }
            throw new RuntimeException;
        };
        $methods = ['connection', 'usingconnection', 'setdefaultconnection', 'setconnection', 'resolveconnection', 'reconnect'];
        $names = [];
        foreach ($tokens as $i => $token) {
            if ($token->is(T_VARIABLE) && $is($i, '$connection', '=') && $text($i + 2) !== null) {
                $names[] = $text($i + 2);
            }
            $static = $is($i, '::');
            if (! $static && ! $token->is([T_OBJECT_OPERATOR, T_NULLSAFE_OBJECT_OPERATOR]) || ! $is($i + 2, '(')) {
                continue;
            }
            $method = strtolower($tokens[$i + 1]->text);
            // A model starts a query with on(). Foreign keys use ->on().
            if (in_array($method, $methods, true) || $static && $method === 'on') {
                $label = $is($i + 4, ':') && ($is($i + 3, 'name') || $is($i + 3, 'connection'));
                $names[] = $value($i + ($label ? 5 : 3));
            }
        }
        return $names;
    };
    $check(null);
    $migrator = $app['migrator'];
    $done = $migrator->repositoryExists() ? $migrator->getRepository()->getRan() : [];
    $files = $migrator->getMigrationFiles([...$migrator->paths(), $app->databasePath('migrations')]);
    foreach (array_diff_key($files, array_flip($done)) as $name => $file) {
        $migration = $app['files']->getRequire($file);
        if (! is_object($migration)) {
            $class = Illuminate\Support\Str::studly(implode('_', array_slice(explode('_', $name), 4)));
            $migration = new $class;
        }
        $check($migration->getConnection());
        array_map($check, array_unique($named(file_get_contents($file), $migration)));
    }
    echo PHP_EOL, hash('sha256', $token), PHP_EOL;
} catch (Throwable) {
    exit(5);
}
