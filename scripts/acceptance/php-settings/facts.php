<?php
// Answers one line for each name in the file "names", from the web and from the
// command line.
foreach (file(__DIR__ . '/names', FILE_IGNORE_NEW_LINES) as $name) {
    $value = ini_get($name);
    echo $name, '=', $value === false ? '(unknown)' : $value, "\n";
}
