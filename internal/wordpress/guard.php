<?php
/**
 * Plugin Name: Keelstead
 * Description: Hides updates of WordPress itself, which Keelstead installs.
 * License: AGPL-3.0-only
 */

defined('ABSPATH') || exit;

// WordPress is locked on this server, so its own update could only fail.
add_filter('map_meta_cap', static function (array $caps, string $cap): array {
    return $cap === 'update_core' ? ['do_not_allow'] : $caps;
}, 10, 2);
add_filter('pre_site_transient_update_core', static function (): object {
    return (object) ['updates' => [], 'version_checked' => wp_get_wp_version(), 'last_checked' => time()];
});
// Its test for automatic updates always fails here and would alarm for nothing.
add_filter('site_status_tests', static function (array $tests): array {
    unset($tests['async']['background_updates'], $tests['direct']['update_temp_backup_writable']);
    return $tests;
});

// Managed locks the folders of plugins and themes. A plugin that writes there
// mostly fails without a word, so this names the folder and the way out.
if (getenv('KEELSTEAD_WORDPRESS') === 'managed') {
    $locked = [];
    $before = set_error_handler(static function (int $level, string $text, string $file = '', int $line = 0) use (&$before, &$locked): bool {
        if (str_contains($text, 'Read-only file system') || str_contains($text, 'Permission denied')) {
            // Not every such warning has the path in its text.
            foreach (array_slice(debug_backtrace(0, 2)[1]['args'] ?? [], 0, 2) as $path) {
                if (is_string($path) && str_starts_with($path, WP_CONTENT_DIR . '/') &&
                    preg_match('~^/(plugins|themes)(?:/([\w.-]+))?~', substr($path, strlen(WP_CONTENT_DIR)), $part)) {
                    $name = $part[2] ?? '';
                    $locked['wp-content/' . $part[1] . (trim($name, '.') !== '' && is_dir(WP_CONTENT_DIR . $part[0]) ? '/' . $name : '')] = true;
                }
            }
        }
        return $before ? (bool) $before($level, $text, $file, $line) : false;
    }, E_WARNING);
    add_action('shutdown', static function () use (&$locked): void {
        $known = (array) (get_transient('keelstead_locked') ?: []);
        if (count($known) < 20 && array_diff_key($locked, $known)) {
            set_transient('keelstead_locked', $known + $locked, DAY_IN_SECONDS);
        }
    });
    $tell = static function () use (&$locked): void {
        $folders = array_keys($locked + (array) (get_transient('keelstead_locked') ?: []));
        if ($folders && current_user_can('activate_plugins')) {
            echo '<div class="notice notice-warning"><p>', esc_html('A plugin or theme tried to write into ' . implode(', ', $folders) .
                ', but plugins and themes of this site are locked and change only in Keelstead. If it must write there, change the site to Standard in Keelstead, under Settings, WordPress.'), '</p></div>';
        }
    };
    add_action('admin_notices', $tell);
    add_action('network_admin_notices', $tell);
}

// Log in to WordPress, from the dashboard. This page comes before any plugin. It
// makes a secret for this browser and shows the dashboard only its digest. What
// comes back is a random pass. The database has its fingerprint, for this browser
// and this site, for one minute and one use.
if (basename((string) ($_SERVER['SCRIPT_NAME'] ?? '')) === 'wp-login.php' && ($_GET['keelstead'] ?? '') === 'login') {
    $page = static function (int $status, string $text, string $form = '', string $script = ''): never {
        http_response_code($status);
        header('Content-Type: text/html; charset=utf-8');
        header('Cache-Control: no-store');
        header('Referrer-Policy: no-referrer');
        header('X-Content-Type-Options: nosniff');
        $style = 'body{font:16px/1.5 system-ui,sans-serif;margin:20vh auto;max-width:30rem;padding:0 1.5rem;color-scheme:light dark}';
        $hash = static fn(string $code): string => "'sha256-" . base64_encode(hash('sha256', $code, true)) . "'";
        header("Content-Security-Policy: default-src 'none'; style-src " . $hash($style) . ($script === '' ? '' : '; script-src ' . $hash($script)) .
            "; form-action 'self'; frame-ancestors 'none'; base-uri 'none'");
        exit('<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>WordPress</title><style>' . $style .
            '</style><p>' . htmlspecialchars($text) . '</p>' . $form . ($script === '' ? '' : '<script>' . $script . '</script>') . "</html>\n");
    };
    $cookie = '__Host-keelstead_login';
    $options = ['path' => '/', 'secure' => true, 'httponly' => true, 'samesite' => 'Strict'];
    $closed = 'This login is no longer valid. Open it again from Keelstead.';
    if ($_SERVER['REQUEST_METHOD'] === 'GET') {
        $secret = rtrim(strtr(base64_encode(random_bytes(32)), '+/', '-_'), '=');
        setcookie($cookie, $secret, $options);
        $digest = rtrim(strtr(base64_encode(hash('sha256', $secret, true)), '+/', '-_'), '=');
        $page(200, 'Logging in to WordPress…', '<form method="post" action="?keelstead=login" data-challenge="' . $digest . '"><input type="hidden" name="pass"></form>', <<<'JS'
const from = window.opener
window.opener = null
const form = document.querySelector('form')
const send = (pass) => { form.elements.pass.value = pass; form.submit() }
const given = location.hash.slice(1)
if (given) {
  history.replaceState(null, '', location.pathname + location.search)
  send(given)
} else if (!from) document.querySelector('p').textContent = 'This login is no longer valid. Open it again from Keelstead.'
else {
  addEventListener('message', (e) => {
    if (e.source !== from || typeof e.data !== 'string') return
    if (e.data === 'close') window.close()
    else send(e.data)
  })
  from.postMessage({ challenge: form.dataset.challenge }, '*')
}
JS);
    }
    if ($_SERVER['REQUEST_METHOD'] !== 'POST') {
        $page(405, $closed);
    }
    // Plugins may add a step of their own to a login, so they come first here.
    add_action('wp_loaded', static function () use ($page, $cookie, $options, $closed): void {
        global $wpdb;
        $table = $wpdb->base_prefix . 'options';
        $name = 'keelstead_login_' . hash('sha256', is_string($_POST['pass'] ?? null) ? $_POST['pass'] : '');
        $value = (string) $wpdb->get_var($wpdb->prepare("SELECT option_value FROM {$table} WHERE option_name = %s", $name));
        // Only the first of two requests removes the row. Whatever is wrong below, the
        // pass is used up.
        $first = $value !== '' && $wpdb->query($wpdb->prepare("DELETE FROM {$table} WHERE option_name = %s", $name)) === 1;
        $pass = $first ? json_decode(substr($value, 10), true) : null;
        $secret = is_string($_COOKIE[$cookie] ?? null) ? $_COOKIE[$cookie] : '';
        $browser = rtrim(strtr(base64_encode(hash('sha256', $secret, true)), '+/', '-_'), '=');
        setcookie($cookie, '', ['expires' => 1] + $options);
        if (!is_array($pass) || $secret === '' || (int) substr($value, 0, 10) < time() || $pass['address'] !== WP_HOME || $pass['browser'] !== '' && !hash_equals($pass['browser'], $browser)) {
            $page(403, $closed);
        }
        $user = get_user_by('login', $pass['user']);
        if (!$user || !user_can($user, 'manage_options')) {
            $page(403, 'WordPress has no administrator named ' . $pass['user'] . '. Log in at wp-admin with another one.');
        }
        wp_set_current_user($user->ID);
        wp_set_auth_cookie($user->ID, false, true);
        do_action('wp_login', $user->user_login, $user);
        wp_safe_redirect(admin_url());
        exit;
    }, PHP_INT_MIN);
}
