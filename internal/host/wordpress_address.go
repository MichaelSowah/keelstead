// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// WordPress writes its own address into its database, also inside packed values. So
// a site that gets another address needs its database changed.
//
// A site that is online changes it after a backup, once its new version runs and
// right before visitors go there. A journal has both addresses until the switch is
// certain. If it did not happen, the old address comes back. A copy has nobody who
// could notice, so its own address only has to be there before its first version
// answers.

const addressJournal = "address.json"

// wordpressAddress says that the database did not get its new address.
const wordpressAddress = agent.Refusal("wordpress_address_failed")

// errAddressOpen says that a change could not be taken back. Its journal stays,
// and the next repair tries it again.
var errAddressOpen = errors.New("the address in the database of WordPress is not taken back yet; run site reconcile")

// moveAddress replaces an address of a site in every table. $1 is the old address
// and $2 the new one. Without $2, the site has the address of its variables. After
// $1, the address that the database calls its own is replaced too, if it is still
// another one. That is the only one that a copy knows. A marker keeps it until the
// end, so that a repeat after a stop knows it as well.
//
// Only whole addresses count: the change of example.com leaves example.com.gh and
// mail addresses alone. Each address is found plain, inside JSON and encoded for a
// link. guid stays, as WordPress wants. A network also keeps its bare name in two
// tables. In the end nothing of the old address may be left.
const moveAddress = `set -u
exec </dev/null >/dev/null 2>&1
[ -f /app/wp-load.php ] || exit 0
origin() { php -r 'preg_match("~^https?://[^/\\s]+~i", $argv[1], $m); echo $m[0] ?? "";' -- "$1"; }
export TO="$(origin "${2:-${APP_URL:-}}")"
[ -n "$TO" ] || exit 0
quiet='--skip-plugins --skip-themes'
wp() { command wp --path=/app $quiet "$@"; }
export PREFIX="$(wp config get table_prefix)"
[ -n "$PREFIX" ] || exit 31
db() {
	STEP="$1" php -r '
		mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
		try {
			$db = new mysqli("localhost", getenv("DB_USERNAME"), getenv("DB_PASSWORD"), getenv("DB_DATABASE"), 0, getenv("DB_SOCKET"));
			$quoted = fn($table) => chr(96) . str_replace(chr(96), "", $table) . chr(96);
			$name = fn($table) => $quoted(getenv("PREFIX") . $table);
			$tables = array_column($db->query("SHOW TABLES")->fetch_all(), 0);
			$has = fn($table) => in_array(getenv("PREFIX") . $table, $tables, true);
			if (!$has("options")) exit(3);
			$option = fn($key) => (string) $db->execute_query("SELECT option_value FROM {$name("options")} WHERE option_name = ?", [$key])->fetch_column();
			$drop = fn() => $db->execute_query("DELETE FROM {$name("options")} WHERE option_name = ?", ["keelstead_moving"]);
			$host = fn($origin) => preg_replace("~^https?://~i", "", $origin);
			$network = getenv("KEELSTEAD_WORDPRESS_NETWORK") === "1" && $has("site") && $has("blogs");
			switch (getenv("STEP")) {
			case "own":
				echo base64_decode($option("keelstead_moving")) ?: $option("home");
				break;
			case "mark":
				$drop();
				$db->execute_query("INSERT INTO {$name("options")} (option_name, option_value, autoload) VALUES (?, ?, ?)", ["keelstead_moving", base64_encode(getenv("FROM")), "off"]);
				break;
			case "now":
				echo $network ? "https://" . $db->query("SELECT domain FROM {$name("site")} ORDER BY id LIMIT 1")->fetch_column() : getenv("TO");
				break;
			case "names":
				if ($network) foreach (["site", "blogs"] as $table) $db->execute_query("UPDATE {$name($table)} SET domain = ? WHERE domain = ?", [$host(getenv("TO")), $host(getenv("FROM"))]);
				if ($network && $has("usermeta")) $db->execute_query("UPDATE {$name("usermeta")} SET meta_value = ? WHERE meta_key = ? AND meta_value = ?", [$host(getenv("TO")), "source_domain", $host(getenv("FROM"))]);
				// Elementor writes files with addresses, and makes them again without this.
				foreach ($tables as $table) if (str_starts_with($table, getenv("PREFIX")) && str_ends_with($table, "postmeta")) $db->execute_query("DELETE FROM {$quoted($table)} WHERE meta_key = ?", ["_elementor_css"]);
				break;
			case "done":
				$drop();
			}
		} catch (Throwable) { exit(5); }'
}
change() {
	APP_URL="$(db now)" wp search-replace "$pattern" "$new" --regex --regex-flags=i --regex-delimiter='~' --all-tables-with-prefix --skip-columns=guid "$@"
}
left() { [ "$(change --dry-run --format=count)" = 0 ]; }
replace() {
	case "$(change --report-changed-only 2>&1 || echo keelstead-failed)" in
	*keelstead-failed*) return 1 ;;
	# Objects of a plugin can only be opened with its code. A plugin that stops here
	# must not stop the change.
	*'uninitialized class'*) quiet= change --report-changed-only || : ;;
	esac
	left
}
move() {
	export FROM="$1"
	[ -n "$FROM" ] && [ "$FROM" != "$TO" ] || return 0
	pattern="$(php -r '
		preg_match("~^https?://([^:]+)(?::(\d+))?$~i", getenv("FROM"), $part) || exit(1);
		echo "(\\\\*/\\\\*/|%2F%2F)", preg_quote($part[1], "~"), empty($part[2]) ? "(?![\w-]|\.\w|(?::|%3A)\d)" : "(?::|%3A)$part[2](?!\d)";')" || exit 34
	new="$(php -r 'echo "\${1}", preg_replace("~^https?://~i", "", getenv("TO"));')"
	replace || replace || exit 35
	db names || exit 36
}
own="$(db own)"
case $? in 0) ;; 3) exit 0 ;; *) exit 32 ;; esac
move "$(origin "$1")"
own="$(origin "$(db own)")"
if [ -n "$own" ] && [ "$own" != "$TO" ]; then
	FROM="$own" db mark || exit 33
	move "$own"
fi
db done || exit 37
`

// addressMove is one change of a site that is online. Name is its main name after it.
type addressMove struct{ From, To, Name string }

func (l layout) movePath(s site.Site) string {
	return filepath.Join(l.sites, s.ApplicationID, s.ID, partsFolder, addressJournal)
}

// addressOf is what the application of a site hears as its address.
func (m SiteManager) addressOf(db *inventory.Store, s site.Site, c site.Candidate) (string, error) {
	env, err := m.environment(db, s, c)
	for _, v := range env.Values {
		if own, ok := strings.CutPrefix(v, site.AddressVariable+"="); ok {
			return own, err
		}
	}
	return "", err
}

// addressBackup comes before anything of such a change. The caller holds the site.
func (m SiteManager) addressBackup(ctx context.Context, db *inventory.Store, s site.Site) error {
	if s.WordPress.Mode == "" || s.Database.ID == "" {
		return nil
	}
	h, err := db.Server()
	if err != nil {
		return err
	}
	r, err := m.trackRequest(db.RequestID(), "manual", s.Domain, func() (Receipt, error) {
		return m.captureLocked(ctx, db, h, s.Domain, agent.Version, "")
	})
	if err == nil {
		_, err = m.VerifyBackup(r.ID)
	}
	if err != nil {
		return errors.Join(agent.Refusal("backup_failed"), err)
	}
	return nil
}

// launchMoved is launch for a version whose site gets another address. s is the
// site as it is, and next as it will be. The database follows once the container
// runs, because a network answers only under the name in its database.
func (m SiteManager) launchMoved(ctx context.Context, db *inventory.Store, docker candidateEngine, s, next site.Site) (site.Candidate, error) {
	return m.start(ctx, db, docker, next, s.Active.Runtime, func(ctx context.Context, db *inventory.Store, docker candidateEngine, now site.Site) error {
		if s.WordPress.Mode != "" && s.Database.ID != "" {
			if err := m.beginMove(ctx, db, s, now); err != nil {
				return err
			}
		}
		return checkReady(ctx, docker, now)
	})
}

func (m SiteManager) beginMove(ctx context.Context, db *inventory.Store, s, next site.Site) error {
	from, err := m.addressOf(db, s, s.Active)
	if err != nil {
		return err
	}
	to, err := m.addressOf(db, next, next.Candidate)
	if err != nil || from == to || from == "" || to == "" {
		return err // An address that the developer chose stays.
	}
	if _, err = m.host.siteStore(s, partsFolder); err != nil {
		return err
	}
	raw, err := json.Marshal(addressMove{From: from, To: to, Name: next.Domain})
	if err != nil {
		return err
	}
	path := m.host.movePath(s)
	draft := path + ".new"
	if err = os.WriteFile(draft, raw, 0600); err == nil {
		err = errors.Join(syncFile(draft), os.Rename(draft, path), syncFile(filepath.Dir(path)))
	}
	if err != nil {
		return err
	}
	return m.moveAddress(ctx, db, s, nil, from, to)
}

func (m SiteManager) moveAddress(ctx context.Context, db *inventory.Store, s site.Site, c *site.Candidate, from, to string) error {
	if err := m.wordpressRun(ctx, db, s, c, nil, io.Discard, wordpressShell(moveAddress, from, to)); err != nil {
		return errors.Join(wordpressAddress, err)
	}
	return nil
}

// endMove is for the end of such a change, however it ended.
func (m SiteManager) endMove(ctx context.Context, db *inventory.Store, s site.Site, cause error) error {
	if s.WordPress.Mode == "" {
		return cause
	}
	return errors.Join(cause, m.settleMove(ctx, db, s))
}

// settleMove brings the database to the address that the site has. While a switch
// is open nobody knows it, and the repair of the switch comes first.
func (m SiteManager) settleMove(ctx context.Context, db *inventory.Store, s site.Site) error {
	path := m.host.movePath(s)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var v addressMove
	if err = json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if p, err := db.PendingRoute(); err != nil || p.ID != "" {
		return errors.Join(errAddressOpen, err)
	}
	now, err := db.ActiveEnvironment(ctx, s.ID)
	if err != nil {
		return err
	}
	// Whatever ended the change, the repair of it does not stop there.
	repair, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	if err = m.endCommand(repair, db, now); err != nil {
		return errors.Join(errAddressOpen, err)
	}
	if now.Domain != v.Name {
		if err = m.moveAddress(repair, db, now, nil, v.To, v.From); err != nil {
			return errors.Join(errAddressOpen, err)
		}
	}
	return errors.Join(os.Remove(path), syncFile(filepath.Dir(path)))
}

// endCommand waits for the command of a killed agent. It goes on without the agent,
// and two of them would work on the same database.
func (m SiteManager) endCommand(ctx context.Context, db *inventory.Store, s site.Site) error {
	for {
		p, err := db.PendingCommand()
		if err != nil || p.ID == "" || p.Domain != s.Domain {
			return err
		}
		m.resumeStageCommand(db, s.Domain)
		if p, err = db.PendingCommand(); err != nil || p.ID == "" {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// reconcileMoves repairs a change that stopped before its end.
func (m SiteManager) reconcileMoves(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	for _, s := range items {
		if s.WordPress.Mode == "" || s.ServerID != h.ID || busy.has(s.Domain) {
			continue
		}
		if err = m.settleMove(ctx, db, s); err != nil {
			return err
		}
	}
	return nil
}

// copyMoves gives the database of a copy the address of the copy. It has the one
// of its original until then.
func (m SiteManager) copyMoves(ctx context.Context, db *inventory.Store, s site.Site, c *site.Candidate) error {
	if s.WordPress.Mode == "" || s.Database.ID == "" || !s.Isolated() {
		return nil
	}
	return m.moveAddress(ctx, db, s, c, "", "")
}

// moveTime is how long a site may take to start again under another name. In a
// large shop the change of the database takes most of it.
func moveTime(s site.Site) time.Duration {
	t := 7*time.Minute + s.Active.Tree.CommandTime() + s.MoreTime()
	if s.WordPress.Mode != "" {
		t += 20 * time.Minute
	}
	return t
}
