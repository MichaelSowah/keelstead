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
