<?php
// Written by Keelstead. It holds no secret: every value comes from the variables of this site.
// Keelstead replaces this file with each version, so change the variables instead.
$keelstead = static fn(string $name, string $else = ''): string => ($value = getenv($name)) === false ? $else : $value;

define('DB_NAME', $keelstead('DB_DATABASE'));
define('DB_USER', $keelstead('DB_USERNAME'));
define('DB_PASSWORD', $keelstead('DB_PASSWORD'));
define('DB_HOST', 'localhost:' . $keelstead('DB_SOCKET'));
define('DB_CHARSET', 'utf8mb4');
define('DB_COLLATE', '');
$table_prefix = preg_replace('/\W/', '', $keelstead('WORDPRESS_PREFIX')) ?: 'wp_';

// Without its key WordPress would sign logins with something that anybody can compute.
if (strlen($keelstead('WORDPRESS_KEY')) < 32) {
    http_response_code(503);
    exit("The variable WORDPRESS_KEY is missing or too short.\n");
}
foreach (['AUTH', 'SECURE_AUTH', 'LOGGED_IN', 'NONCE'] as $name) {
    define($name . '_KEY', hash_hmac('sha256', $name . '_KEY', $keelstead('WORDPRESS_KEY')));
    define($name . '_SALT', hash_hmac('sha256', $name . '_SALT', $keelstead('WORDPRESS_KEY')));
}

define('WP_HOME', rtrim($keelstead('APP_URL'), '/'));
if (str_starts_with(WP_HOME, 'https://')) {
    $_SERVER['HTTPS'] = 'on';
}

// A private site opens below the panel domain too, if the server has one. WordPress
// knows only its own address and saves it in the database. So whatever names the
// other one is changed on its way in, and changed back on its way out. Caddy lets
// no name through but these two.
(static function (string $own, string $asked): void {
    [$name] = explode('.', $own, 2);
    if ($own !== $name . '.localhost:9443' || !preg_match('~^' . $name . '(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$~D', $asked) || str_ends_with($asked, '.localhost')) {
        return;
    }
    $in = static function (string $text) use ($own, $asked): string {
        // Inside an address the colon of the port is encoded as often as the slashes before it.
        return !str_contains($text, $asked) ? $text : preg_replace_callback('~(?:(%(?:25)*2F%(?:25)*2F)|(?<![\w.-]))' . preg_quote($asked, '~') . '(?![\w-]|\.\w)~i',
            static fn(array $m): string => ($m[1] ?? '') . (($m[1] ?? '') === '' ? $own : str_replace(':', substr($m[1], 0, intdiv(strlen($m[1]), 2) - 2) . '3A', $own)), $text) ?? $text;
    };
    // Some plugins forget the port. At the end of a part it may still come.
    $out = static function (string $text, bool $more = false) use ($name, $asked): string {
        return !str_contains($text, $name . '.localhost') ? $text : preg_replace('~' . $name . '\.localhost(?:(?::|%(?:25)*3A)9443(?!\d)|(?!:|%(?:25)*3A|[\w-]|\.\w)' . ($more ? '(?=.{16})' : '') . ')~is', $asked, $text) ?? $text;
    };
    foreach (['HTTP_HOST', 'HTTP_X_FORWARDED_HOST', 'HTTP_REFERER', 'HTTP_ORIGIN', 'REQUEST_URI', 'QUERY_STRING'] as $key) {
        if (is_string($_SERVER[$key] ?? null)) {
            $_SERVER[$key] = $in($_SERVER[$key]);
        }
    }
    $_SERVER['SERVER_NAME'] = $name . '.localhost';
    $_SERVER['SERVER_PORT'] = '9443';
    $each = static function (mixed &$value) use ($in): void {
        if (is_string($value)) {
            $value = $in($value);
        }
    };
    array_walk_recursive($_GET, $each);
    array_walk_recursive($_POST, $each);
    array_walk_recursive($_REQUEST, $each);
    if (preg_match('~^application/(?:[\w.-]+\+)?json\b~i', (string) ($_SERVER['CONTENT_TYPE'] ?? ''))) {
        $GLOBALS['HTTP_RAW_POST_DATA'] = $in((string) file_get_contents('php://input')); // WordPress looks here first.
    }

    header_register_callback(static function () use ($out): void {
        $changed = [];
        foreach (headers_list() as $line) {
            $key = strtolower(strstr($line, ':', true) ?: '');
            if ($key !== 'set-cookie' && $out($line) !== $line) {
                $changed[$key] = true;
            }
        }
        $code = (int) http_response_code();
        foreach (array_filter(headers_list(), static fn(string $line): bool => isset($changed[strtolower(strstr($line, ':', true) ?: '')])) as $line) {
            header_remove((string) strstr($line, ':', true));
            $again[] = $out($line);
        }
        foreach ($again ?? [] as $line) {
            header($line, false, $code);
        }
    });
    // Long answers go out in parts. The end of a part waits for the next one,
    // because the address may be cut there. A file to download stays as it is.
    $kept = '';
    $page = null;
    ob_start(static function (string $part, int $phase) use ($out, $own, &$kept, &$page): string {
        if ($phase & PHP_OUTPUT_HANDLER_CLEAN) {
            $kept = '';
            return '';
        }
        if ($page === null) {
            $type = 'text/html';
            $page = true;
            foreach (headers_list() as $line) {
                if (preg_match('~^content-type:\s*([^;\s]+)~i', $line, $m)) {
                    $type = strtolower($m[1]);
                }
                $page = $page && !preg_match('~^content-(?:disposition:\s*attachment|encoding:)~i', $line);
            }
            $page = $page && preg_match('~^(?:text/(?:html|css|javascript|xml|plain)|application/(?:[\w.-]+\+)?(?:json|javascript|xml))$~', $type);
            if ($page && !headers_sent()) {
                header_remove('Content-Length');
            }
        }
        if (!$page) {
            return $part;
        }
        $last = (bool) ($phase & PHP_OUTPUT_HANDLER_FINAL);
        $part = $out($kept . $part, !$last);
        $kept = $last ? '' : substr($part, -strlen($own) - 16);
        return $kept === '' ? $part : substr($part, 0, -strlen($kept));
    }, 1 << 20);
})((string) preg_replace('~^https://~', '', WP_HOME), strtolower((string) ($_SERVER['HTTP_HOST'] ?? '')));

if ($keelstead('KEELSTEAD_WORDPRESS_NETWORK') === '1') {
    define('WP_ALLOW_MULTISITE', true);
    define('MULTISITE', true);
    define('SUBDOMAIN_INSTALL', false);
    // With its port, because the address of a copy has one.
    define('DOMAIN_CURRENT_SITE', (string) preg_replace('~^https?://~i', '', WP_HOME));
    define('PATH_CURRENT_SITE', '/');
    define('SITE_ID_CURRENT_SITE', 1);
    define('BLOG_ID_CURRENT_SITE', 1);
} else {
    define('WP_SITEURL', WP_HOME);
}

// Keelstead runs the scheduled tasks and updates WordPress itself.
define('DISABLE_WP_CRON', true);
define('WP_AUTO_UPDATE_CORE', false);
define('DISALLOW_FILE_EDIT', true);
if ($keelstead('KEELSTEAD_WORDPRESS') !== 'standard') {
    define('DISALLOW_FILE_MODS', true);
}
define('FS_METHOD', 'direct');
define('WP_TEMP_DIR', '/keelstead/tmp');

// A copy cannot reach the internet. So WordPress need not wait for it.
if ($keelstead('KEELSTEAD_ENVIRONMENT') === 'staging') {
    define('WP_ENVIRONMENT_TYPE', 'staging');
    define('WP_HTTP_BLOCK_EXTERNAL', true);
}
unset($keelstead, $name);

defined('ABSPATH') || define('ABSPATH', __DIR__ . '/');
require_once ABSPATH . 'wp-settings.php';
