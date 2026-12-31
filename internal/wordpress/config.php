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
