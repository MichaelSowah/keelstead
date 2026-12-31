// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// installWordPress runs once in a container of the new site. It reads the password
// from its input. WP-CLI repeats passwords, so nothing that it says leaves the
// container.
//
// WordPress cannot go on with half of its tables. So the database holds a marker for
// as long as this runs, and what a cut off installation left is removed. Anything
// else in the database stays, and nothing is installed. A finished installation has
// an option made with the key of the site: a repeat then only sets the password.
//
// $1 address, $2 title, $3 administrator, $4 email, $5 language, $6 network, $7 shop
const installWordPress = `set -eu
wp() { command wp --path=/app "$@" >/dev/null 2>&1; }
IFS= read -r password || exit 9
[ "${#password}" -ge 12 ] || exit 9
code=0
php -r '
	mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
	try {
		$db = new mysqli("localhost", getenv("DB_USERNAME"), getenv("DB_PASSWORD"), getenv("DB_DATABASE"), 0, getenv("DB_SOCKET"));
		$tables = array_column($db->query("SHOW TABLES")->fetch_all(), 0);
		if ($tables && !in_array("keelstead_installing", $tables, true)) {
			$options = (preg_replace("/\W/", "", (string) getenv("WORDPRESS_PREFIX")) ?: "wp_") . "options";
			if (!in_array($options, $tables, true)) exit(8);
			$mark = $db->query("SELECT option_value FROM $options WHERE option_name = " . chr(39) . "keelstead_installed" . chr(39))->fetch_column();
			exit(is_string($mark) && hash_equals(hash_hmac("sha256", "installed", (string) getenv("WORDPRESS_KEY")), $mark) ? 6 : 8);
		}
		$db->query("CREATE TABLE IF NOT EXISTS keelstead_installing (started TIMESTAMP DEFAULT CURRENT_TIMESTAMP)");
		$db->query("SET foreign_key_checks = 0");
		foreach (array_diff($tables, ["keelstead_installing"]) as $name) $db->query("DROP TABLE " . chr(96) . str_replace(chr(96), chr(96) . chr(96), $name) . chr(96));
	} catch (Throwable) { exit(7); }' </dev/null >/dev/null 2>&1 || code=$?
export KEELSTEAD_WORDPRESS_NETWORK=0 ADMINISTRATOR="$3"
case "$code" in
0) wp core install --url="$1" --title="$2" --admin_user="$3" --admin_email="$4" --locale="$5" --skip-email </dev/null || exit 10 ;;
6) export KEELSTEAD_WORDPRESS_NETWORK="$6" ;;
*) exit "$code" ;;
esac
# The login page of WordPress also compares the escaped password.
printf '%s\n' "$password" | wp --skip-plugins --skip-themes eval '
	$password = wp_slash(rtrim((string) fgets(STDIN), "\n"));
	$user = get_user_by("login", getenv("ADMINISTRATOR"));
	if (strlen($password) < 12 || !$user || !user_can($user, "manage_options")) exit(1);
	wp_set_password($password, $user->ID);
	exit(wp_check_password($password, get_user_by("login", $user->user_login)->user_pass) ? 0 : 1);' || exit 12
unset password
[ "$code" = 0 ] || exit 0
exec </dev/null
if [ "$6" = 1 ]; then
	wp core multisite-convert --title="$2" --skip-config || exit 13
fi
export KEELSTEAD_WORDPRESS_NETWORK="$6"
wp rewrite structure '/%postname%/' || exit 14
if [ "$7" = 1 ]; then
	wp plugin activate woocommerce || exit 15
fi
# WP-CLI must see the site as visitors will. Only then the marker goes. A plugin can
# end the first program that loads it without an error, so there are two attempts.
finish() { wp eval '
	global $wpdb;
	if (!is_blog_installed() || is_multisite() && !get_site()) exit(1);
	update_option("keelstead_installed", hash_hmac("sha256", "installed", getenv("WORDPRESS_KEY")), false);
	$wpdb->query("DROP TABLE keelstead_installing");' &&
	wp --skip-plugins --skip-themes eval 'global $wpdb; exit($wpdb->get_var("SHOW TABLES LIKE \"keelstead_installing\"") ? 1 : 0);'
}
finish || finish || exit 16
`

// databaseInUse is the status for a database that already holds something.
const databaseInUse = 8

// wordpressCron is the one job that a new WordPress starts with. Without it
// WordPress would do this work while a visitor waits.
var wordpressCron = inventory.CronJob{Name: "WordPress tasks", Schedule: "*/5 * * * *", Command: site.Command{Text: site.WordPressTasks, Limit: 15}, Enabled: true}

// wordpress installs it in the empty database of the new site.
func (x setupRun) wordpress(ctx context.Context, s site.Site) error {
	w := x.form.WordPress
	if w == nil || w.Password == "" {
		return agent.Refusal("invalid")
	}
	version := x.form.candidate(x.image)
	flag := map[bool]string{true: "1", false: "0"}
	code, err := x.m.runLocked(ctx, x.db, s, RunOptions{Image: x.image, version: &version, Names: true, input: []byte(w.Password + "\n"),
		Args: []string{"/bin/sh", "-c", installWordPress, "install-wordpress", setupAddress(x.form.Setup), w.Title, w.Administrator, w.Email,
			cmp.Or(w.Language, wordpress.English), flag[w.Network], flag[x.form.Preset == management.WooCommerce]}}, io.Discard)
	if err != nil {
		return err
	}
	if code == databaseInUse {
		return agent.Refusal("database_not_empty")
	}
	if code != 0 {
		return errors.Join(agent.Refusal("wordpress_install_failed"), fmt.Errorf("the installation of WordPress ended with status %d", code))
	}
	jobs, err := x.db.CronJobs(s.ID)
	if err != nil || slices.ContainsFunc(jobs, func(j inventory.CronJob) bool { return j.Text == wordpressCron.Text }) {
		return err
	}
	_, err = x.db.SaveCron(s, wordpressCron)
	return err
}

// setupAddress is the one address that a new site calls its own.
func setupAddress(f management.Setup) string {
	if f.Access == "private" {
		return site.PreviewURL(f.Domain)
	}
	return site.URL(f.Domain)
}

func newWordPressKey() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	defer clear(raw)
	return hex.EncodeToString(raw)
}

// wordpressIn is what a version with these files records for a site in this mode.
// Only Keelstead brings the files of a site whose WordPress comes from it.
func (r checkRecord) wordpressIn(mode string) (string, error) {
	if r.Mode != "" {
		mode = r.Mode
	}
	switch {
	case mode == "":
		return "", nil
	case mode != wordpress.Project && !r.Fetched:
		return "", errors.Join(agent.Refusal("wordpress_files"), errors.New("the files of this WordPress come from Keelstead"))
	case r.View.WordPress != nil && r.View.WordPress.Direct:
		return "", agent.Refusal("prepared_changed") // Only parts of a WordPress.
	case r.WordPress == "":
		return "", errors.Join(agent.Refusal("wordpress_missing"), errors.New("there is no WordPress in these files"))
	}
	c, err := wordpress.ReadContents(r.WordPress)
	return c.In(mode).Encode(), err
}

// wordpressOf reads the report of a check for the same.
func wordpressOf(report, mode string) (string, error) {
	if mode == "" {
		return "", nil
	}
	var r checkRecord
	if err := json.Unmarshal([]byte(report), &r); err != nil {
		return "", err
	}
	return r.wordpressIn(mode)
}

// wordpressPlaces are where projects have WordPress, and the folder that visitors
// then see. The second kind keeps it apart from its own code.
var wordpressPlaces = []struct{ folder, root string }{
	{".", "."}, {"public", "public"}, {"web", "web"}, {"public_html", "public_html"}, {"wordpress", "wordpress"},
	{"wp", "."}, {"public/wp", "public"}, {"web/wp", "web"},
}

// lookWordPress finds it in a project. It reads files and runs nothing.
func (r *checkRun) lookWordPress(draft *tree.Draft) error {
	if r.site.Type != "php" || r.rec.WordPress != "" {
		return nil
	}
	root, err := draft.Open()
	if err != nil {
		return err
	}
	defer root.Close()
	for _, place := range wordpressPlaces {
		files := root.FS()
		if place.folder != "." {
			if files, err = fs.Sub(files, place.folder); err != nil {
				return err
			}
		}
		c, ok, err := wordpress.Look(files)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		r.rec.WordPress = c.In(wordpress.Project).Encode()
		if err = r.lookConfig(root.FS(), place.root); err != nil {
			return err
		}
		d := r.rec.View.Detected
		if d == nil || d.Preset != "other" {
			return nil
		}
		d.Preset, d.Root, d.Health = management.WordPress, place.root, wordpressStart
		if slices.ContainsFunc(c.Parts, func(p wordpress.Part) bool { return p.Kind == wordpress.Plugin && p.ID == "woocommerce" }) {
			d.Preset = management.WooCommerce
		}
		if place.folder != place.root {
			d.Health = "/" + path.Base(place.folder) + wordpressStart
			return nil // Its uploads are wherever its own code says.
		}
		uploads := path.Join(place.root, wordpress.UploadFolder)
		if len(d.Writable) > 0 || r.writable != nil {
			return nil
		}
		d.Writable = []management.WritableFolder{management.NewFolder(site.Folder{Path: uploads, Kept: true}, nil)}
		if !draft.List().HasFolder(uploads) {
			return draft.Folder(uploads)
		}
		return nil
	}
	return nil
}

var (
	readVariable = regexp.MustCompile(`(?:getenv|env)\(\s*['"]([A-Za-z_][A-Za-z0-9_]{0,127})['"]|\$_(?:ENV|SERVER)\[\s*['"]([A-Za-z_][A-Za-z0-9_]{0,127})['"]`)
	// A value in the code instead of a variable. The words are those of the
	// sample file of WordPress.
	writtenPassword = regexp.MustCompile(`define\(\s*['"]DB_PASSWORD['"]\s*,\s*(?:'([^']+)'|"([^"$]+)")\s*\)`)
	samplePassword  = "password_here"
)

// lookConfig says which variables wp-config.php reads. Its text and its values
// never leave the server.
func (r *checkRun) lookConfig(files fs.FS, root string) error {
	raw, err := readSmall(files, path.Join(root, wordpress.ConfigPath))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	c := &management.ConfigReview{Reads: []string{}}
	for _, m := range readVariable.FindAllSubmatch(raw, 1000) {
		if name := string(m[1]) + string(m[2]); !slices.Contains(c.Reads, name) && len(c.Reads) < noticeItems && !strings.HasPrefix(name, "HTTP") && !strings.HasPrefix(name, "SERVER_") && !strings.HasPrefix(name, "REQUEST_") {
			c.Reads = append(c.Reads, name)
		}
	}
	if m := writtenPassword.FindSubmatch(raw); m != nil {
		c.HasPassword = string(m[1])+string(m[2]) != samplePassword
	}
	r.rec.View.Config = c
	return nil
}

func readSmall(files fs.FS, name string) ([]byte, error) {
	f, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil {
		return nil, err
	} else if !i.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return io.ReadAll(io.LimitReader(f, 256<<10))
}
