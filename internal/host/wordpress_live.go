// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// Changes of plugins and themes in the mode standard are made in the folders of
// the site while it runs. A backup comes first. Each new folder is complete before
// it takes the place of the old one, in one step. Then the site must still answer,
// or everything goes back. A journal beside the folders says what was moved, so
// that the same happens after a stop at any point.

const (
	// partsFolder holds what goes in and what came out, one folder per request.
	partsFolder  = "parts"
	partsJournal = "journal.json"

	// wordpressBroken says that the site did not answer after a change, and that it
	// was taken back.
	wordpressBroken = agent.Refusal("wordpress_broken")
	// wordpressCommand is for a plugin or theme that did not switch on or off.
	wordpressCommand  = agent.Refusal("wordpress_command_failed")
	wordpressDatabase = agent.Refusal(inventory.WordPressDatabaseFailed)
	wordpressChanged  = agent.Refusal("wordpress_changed")
	// wordpressThemeActive is for the removal of a theme that a site uses.
	wordpressThemeActive = agent.Refusal("wordpress_theme_active")
)

// partsSettle is how long PHP may still use the old code of a file. Only tests
// change it.
var partsSettle = 3 * time.Second

// wpHead makes WP-CLI quiet. What a plugin prints can be anything.
const wpHead = `set -u
exec 3>&1 </dev/null >/dev/null 2>&1
network=
[ "${KEELSTEAD_WORDPRESS_NETWORK:-0}" = 1 ] && network=--network
wp() { command wp --path=/app "$@"; }
`

// stateMark is before the one line of an answer that is meant for Keelstead.
const stateMark = "keelstead-state:"

// readState tells which plugins and theme are switched on. No plugin runs for it.
const readState = wpHead + `
wp --skip-plugins --skip-themes eval '
	$state = ["plugins" => array_values((array) get_option("active_plugins")), "stylesheet" => (string) get_option("stylesheet"), "template" => (string) get_option("template")];
	$state["themes"] = [$state["stylesheet"], $state["template"]];
	if (is_multisite()) {
		$state["network"] = (object) get_site_option("active_sitewide_plugins", []);
		foreach (get_sites(["number" => 0, "fields" => "ids"]) as $id) array_push($state["themes"], (string) get_blog_option($id, "stylesheet"), (string) get_blog_option($id, "template"));
		$state["themes"] = array_values(array_unique($state["themes"]));
	}
	echo "\n` + stateMark + `", base64_encode(json_encode($state)), "\n";' >&3
`

// writeState puts it back, without any hook of a plugin.
const writeState = `set -u
exec wp --path=/app --skip-plugins --skip-themes eval '
	$state = json_decode((string) base64_decode(trim((string) stream_get_contents(STDIN))), true);
	if (!is_array($state["plugins"] ?? null)) exit(1);
	update_option("active_plugins", $state["plugins"]);
	update_option("template", $state["template"]);
	update_option("stylesheet", $state["stylesheet"]);
	if (is_multisite()) update_site_option("active_sitewide_plugins", (array) ($state["network"] ?? []));' >/dev/null 2>&1
`

// switchParts takes pairs of "off", "on" or "theme" and the name of a folder. A
// plugin whose files are gone is only taken off the list. Some plugins end the
// first program that loads them, and WP-CLI then reports a success for nothing. So
// only what the database says afterwards counts, and there is a second attempt.
const switchParts = wpHead + `
is() {
	WANT="$1" PART="$2" wp --skip-plugins --skip-themes eval '
		$part = (string) getenv("PART");
		$want = getenv("WANT");
		if ($want === "theme") exit(get_option("stylesheet") === $part ? 0 : 1);
		$list = is_multisite() ? array_keys((array) get_site_option("active_sitewide_plugins", [])) : (array) get_option("active_plugins");
		if (is_multisite() && $want === "off") $list = array_merge($list, (array) get_option("active_plugins"));
		$found = (bool) array_filter($list, fn($file) => $file === $part || str_starts_with($file, "$part/"));
		exit($found === ($want === "on") ? 0 : 1);'
}
forget() {
	PART="$1" wp --skip-plugins --skip-themes eval '
		$part = (string) getenv("PART");
		$stays = fn($file) => $file !== $part && !str_starts_with($file, "$part/");
		update_option("active_plugins", array_values(array_filter((array) get_option("active_plugins"), $stays)));
		if (is_multisite()) update_site_option("active_sitewide_plugins", array_filter((array) get_site_option("active_sitewide_plugins", []), $stays, ARRAY_FILTER_USE_KEY));'
}
change() {
	case "$1" in
	off) wp plugin deactivate "$2" $network ;;
	on) wp plugin activate "$2" $network ;;
	theme) [ -z "$network" ] || wp theme enable "$2" --network
		wp theme activate "$2" ;;
	*) exit 9 ;;
	esac
	is "$1" "$2"
}
while [ "$#" -gt 1 ]; do
	is "$1" "$2" || change "$1" "$2" || change "$1" "$2" || {
		[ "$1" = off ] && forget "$2" && is off "$2"
	} || exit 21
	shift 2
done
`

// settleVersion brings the tables to the version of WordPress. A version that came
// back can lack the theme that is on. Without one, visitors see an empty page.
const settleVersion = wpHead + `
wp --skip-plugins --skip-themes core update-db $network || exit 23
wp --skip-plugins --skip-themes eval 'exit(wp_get_theme()->exists() ? 0 : 1);' && exit 0
wp --skip-plugins --skip-themes eval '
	$theme = WP_Theme::get_core_default_theme() ?: current(wp_get_themes());
	if (!$theme) exit(1);
	switch_theme($theme->get_stylesheet());' || exit 24
`

func wordpressShell(script string, args ...string) []string {
	return append([]string{"/bin/sh", "-c", script, "keelstead-wordpress"}, args...)
}

// wordpressRun runs one of the scripts above, in the version that is online or in
// the one that is given.
func (m SiteManager) wordpressRun(ctx context.Context, db *inventory.Store, s site.Site, c *site.Candidate, input []byte, out io.Writer, args []string) error {
	o := RunOptions{Args: args, input: input, plain: true}
	if c != nil {
		o.Image, o.Names, o.version = c.Image, c.Names, c
	}
	code, err := m.runLocked(ctx, db, s, o, out)
	if err != nil {
		return errors.Join(wordpressCommand, err)
	}
	if code != 0 {
		return errors.Join(wordpressCommand, commandStatus(code))
	}
	return nil
}

// commandStatus is how a command of WordPress ended.
type commandStatus int

func (s commandStatus) Error() string {
	return fmt.Sprintf("the command of WordPress ended with status %d", int(s))
}

// partsState is what readState answers.
type partsState struct {
	Plugins    []string                   `json:"plugins"`
	Network    map[string]json.RawMessage `json:"network,omitempty"`
	Stylesheet string                     `json:"stylesheet"`
	Template   string                     `json:"template"`
	// Themes are all that some site of a network uses, with their parents.
	Themes []string `json:"themes"`
}

// lastBytes keeps the end of an output.
type lastBytes struct{ b []byte }

func (l *lastBytes) Write(p []byte) (int, error) {
	const most = 256 << 10
	l.b = append(l.b, p...)
	if len(l.b) > most {
		l.b = bytes.Clone(l.b[len(l.b)-most:])
	}
	return len(p), nil
}

// readParts returns the state as text, for writeState, and what it means.
func (m SiteManager) readParts(ctx context.Context, db *inventory.Store, s site.Site) (text string, state partsState, err error) {
	var out lastBytes
	if err = m.wordpressRun(ctx, db, s, nil, nil, &out, wordpressShell(readState)); err != nil {
		return "", state, err
	}
	for line := range bytes.Lines(out.b) {
		if found, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte(stateMark)); ok {
			text = string(found)
		}
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Stylesheet == "" {
		return "", state, errors.Join(wordpressCommand, errors.New("WordPress did not say what is switched on"))
	}
	return text, state, nil
}

// themesUnused refuses to take away a theme that visitors see. It asks before the
// backup, so that nobody waits for one that is of no use.
func (m SiteManager) themesUnused(ctx context.Context, domain string, changes []management.WordPressChange) error {
	var gone []string
	for _, c := range changes {
		if c.Kind == wordpress.Theme && c.Action == management.RemovePart {
			gone = append(gone, c.ID)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		_, state, err := m.readParts(ctx, db, s)
		if err == nil && slices.ContainsFunc(gone, func(id string) bool { return slices.Contains(state.Themes, id) }) {
			err = wordpressThemeActive
		}
		return err
	})
}

// partSwitches are the arguments for switchParts: what goes off before files move
// and what goes on after it.
func partSwitches(changes []management.WordPressChange) (off, on []string) {
	for _, c := range changes {
		switch {
		case c.Kind == wordpress.Plugin && (c.Action == management.RemovePart || c.Action == management.DeactivatePart):
			off = append(off, "off", c.ID)
		case c.Action == management.ActivatePart || c.Activate:
			on = append(on, map[string]string{wordpress.Plugin: "on", wordpress.Theme: "theme"}[c.Kind], c.ID)
		}
	}
	return off, on
}

// partMove is one folder that is replaced, added or removed. Inode is the new
// folder, or for a removal the old one, so that a repair knows where it is.
type partMove struct {
	Kind, ID string
	Place    string
	Inode    uint64
	Remove   bool
}

type partsRecordFile struct {
	Moves []partMove
	State string
	// Alone is for a change that no stage of its request records. Then it counts as
	// not finished for as long as this journal is there.
	Alone bool
}

// partsWork is one such change of one site.
type partsWork struct {
	m    SiteManager
	db   *inventory.Store
	site site.Site
	id   string
	dir  string
	partsRecordFile
}

func inodeAt(dir *os.File, name string) (uint64, error) {
	var st unix.Stat_t
	err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return 0, nil
	}
	return st.Ino, err
}

// kept opens the folder with the plugins or themes of the site.
func (w *partsWork) kept(kind string) (*os.File, error) {
	return w.m.host.siteHandle(w.site, keptFolders, site.Folder{Path: partFolder(kind), Kept: true}.Name())
}

// places calls fn with that folder and the one for this change.
func (w *partsWork) places(v partMove, fn func(kept, own *os.File) error) error {
	kept, err := w.kept(v.Kind)
	if err != nil {
		return err
	}
	defer kept.Close()
	own, err := inspect.Open(w.dir)
	if err != nil {
		return err
	}
	defer own.Close()
	if err = fn(kept, own); err != nil {
		return err
	}
	return errors.Join(kept.Sync(), own.Sync())
}

// move does one of them. The site can write in its folder at the same time, so
// nothing is overwritten.
func (w *partsWork) move(v partMove) error {
	return w.places(v, func(kept, own *os.File) error {
		k, o := int(kept.Fd()), int(own.Fd())
		if v.Remove {
			return renameAtNew(k, v.ID, o, v.Place)
		}
		if there, err := inodeAt(kept, v.ID); err != nil {
			return err
		} else if there != 0 {
			return swapAt(o, v.Place, k, v.ID)
		}
		return renameAtNew(o, v.Place, k, v.ID)
	})
}

// back undoes one of them, if it was done.
func (w *partsWork) back(v partMove) error {
	return w.places(v, func(kept, own *os.File) error {
		k, o := int(kept.Fd()), int(own.Fd())
		live, err := inodeAt(kept, v.ID)
		if err != nil {
			return err
		}
		put, err := inodeAt(own, v.Place)
		switch {
		case err != nil:
			return err
		case v.Remove && put != v.Inode, !v.Remove && live != v.Inode:
			return nil // It never came to this move.
		case live != 0 && put != 0:
			return swapAt(o, v.Place, k, v.ID)
		case v.Remove:
			return renameAtNew(o, v.Place, k, v.ID)
		}
		return renameAtNew(k, v.ID, o, v.Place)
	})
}

// prepare gets every new folder ready beside the ones of the site.
func (w *partsWork) prepare(ctx context.Context, files string, changes []management.WordPressChange) error {
	parent, err := w.m.host.siteStore(w.site, partsFolder)
	if err != nil {
		return err
	}
	dir := filepath.Join(parent, w.id)
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	w.dir = dir // From here on it is ours to remove.
	app, err := tree.Dir(w.m.host.treeRoot(), files)
	if err != nil {
		return err
	}
	list, err := tree.Read(w.m.host.treeRoot(), files)
	if err != nil {
		return err
	}
	maker := folderMaker{host: w.m.host, site: w.site, app: app, list: list}
	return written(w.dir, func() error {
		for i, c := range changes {
			v := partMove{Kind: c.Kind, ID: c.ID, Place: strconv.Itoa(i), Remove: c.Action == management.RemovePart}
			switch {
			case c.Brings():
				dir := filepath.Join(w.dir, v.Place)
				if err := maker.fill(ctx, dir, site.Folder{Path: partPath(c.Kind, c.ID)}); err != nil {
					return err
				}
				f, err := inspect.Open(dir)
				if err != nil {
					return err
				}
				id, err := folderIdentity(f)
				f.Close()
				if v.Inode = id.Inode; err != nil {
					return err
				}
			case v.Remove:
				kept, err := w.kept(c.Kind)
				if err != nil {
					return err
				}
				v.Inode, err = inodeAt(kept, c.ID)
				kept.Close()
				if err != nil {
					return err
				}
				if v.Inode == 0 {
					return wordpressMoved
				}
			default:
				continue
			}
			w.Moves = append(w.Moves, v)
		}
		return nil
	})
}

// record writes the journal. From here on a stop is repaired.
func (w *partsWork) record() error {
	raw, err := json.Marshal(w.partsRecordFile)
	if err != nil {
		return err
	}
	draft := filepath.Join(w.dir, ".journal")
	if err = os.WriteFile(draft, raw, 0600); err != nil {
		return err
	}
	return errors.Join(syncFile(draft), os.Rename(draft, filepath.Join(w.dir, partsJournal)), syncFile(w.dir))
}

// restore puts the files and what was switched on back.
func (w *partsWork) restore(ctx context.Context) error {
	for _, v := range slices.Backward(w.Moves) {
		if err := w.back(v); err != nil {
			return err
		}
	}
	if w.State != "" {
		return w.m.wordpressRun(ctx, w.db, w.site, nil, []byte(w.State+"\n"), io.Discard, wordpressShell(writeState))
	}
	return nil
}

// clean takes everything of this change away. keepRemoving removes it later.
func (w *partsWork) clean() error {
	return errors.Join(putAway(w.dir), syncFile(filepath.Dir(w.dir)))
}

// unchangedParts refuses a change whose plugins or themes have moved on since the
// check, in wp-admin or by another change. It could bring an older version back.
func (m SiteManager) unchangedParts(s site.Site, changes []management.WordPressChange) error {
	now, err := m.presentWordPress(s)
	if err != nil {
		return err
	}
	for _, c := range changes {
		have, there := part(now, c.Kind, c.ID)
		// A ZIP can bring a new plugin or replace the one that is there.
		if c.Upload == "" && there != (c.Action != management.AddPart) || have.Version != c.From {
			return wordpressChanged
		}
	}
	return nil
}

// changeParts makes the change that a check has prepared. The caller has made the
// backup and holds the site. Alone is explained in partsRecordFile.
func (m SiteManager) changeParts(ctx context.Context, db *inventory.Store, s site.Site, id, files string, changes []management.WordPressChange, alone bool) (err error) {
	docker, err := m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	if err = m.unchangedParts(s, changes); err != nil {
		return err
	}
	w := &partsWork{m: m, db: db, site: s, id: id, partsRecordFile: partsRecordFile{Alone: alone}}
	if err = w.prepare(ctx, files, changes); err != nil {
		if w.dir != "" {
			err = errors.Join(err, w.clean())
		}
		return err
	}
	before := frontPage(ctx, docker, s)
	if w.State, _, err = m.readParts(ctx, db, s); err != nil {
		return errors.Join(err, w.clean())
	}
	if err = w.record(); err != nil {
		return errors.Join(err, w.clean())
	}
	if err = w.change(ctx, docker, changes, before); err == nil {
		return nil // The caller records it, and then cleans up.
	}
	// Whatever ended this, the site gets its old plugins back.
	repair, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	if e := w.restore(repair); e != nil {
		return errors.Join(errPartsOpen, err, e)
	}
	return errors.Join(err, w.clean())
}

// errPartsOpen says that a change could not be taken back. Its journal stays, and
// the next repair tries it again.
var errPartsOpen = errors.New("a change of plugins or themes is not taken back yet; run site reconcile")

func (w *partsWork) change(ctx context.Context, docker candidateEngine, changes []management.WordPressChange, before int) error {
	off, on := partSwitches(changes)
	run := func(args []string) error {
		if len(args) == 0 {
			return nil
		}
		return w.m.wordpressRun(ctx, w.db, w.site, nil, nil, io.Discard, wordpressShell(switchParts, args...))
	}
	if err := run(off); err != nil {
		return err
	}
	for _, v := range w.Moves {
		if err := w.move(v); err != nil {
			return errors.Join(wordpressMoved, err)
		}
	}
	if err := run(on); err != nil {
		return err
	}
	return stillAnswers(ctx, docker, w.site, before)
}

// frontPage is the status of the first page, or 0 without an answer.
func frontPage(ctx context.Context, docker candidateEngine, s site.Site) int {
	s.Candidate = s.Active
	port, err := docker.Binding(ctx, s)
	if err != nil {
		return 0
	}
	status, _ := s.Ask(ctx, port, "/")
	return status
}

// stillAnswers checks the site after such a change: its health page as always, and
// that the first page has no error that it did not have before.
func stillAnswers(ctx context.Context, docker candidateEngine, s site.Site, before int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(partsSettle):
	}
	s.Candidate = s.Active
	port, err := docker.Binding(ctx, s)
	if err != nil {
		return err
	}
	if err = s.WaitReady(ctx, port); err != nil {
		return errors.Join(wordpressBroken, err)
	}
	if after := frontPage(ctx, docker, s); before != 0 && before < http.StatusInternalServerError && (after == 0 || after >= http.StatusInternalServerError) {
		return errors.Join(wordpressBroken, fmt.Errorf("the first page answers with %d", after))
	}
	return nil
}

// preparedParts finds the check of such a change again. Direct is false for the
// files of a whole version.
func (m SiteManager) preparedParts(ctx context.Context, db *inventory.Store, s site.Site, id string) (r checkRecord, files string, direct bool, err error) {
	if s.WordPress.Mode != wordpress.Standard || id == "" {
		return r, "", false, nil
	}
	list, err := db.PreparedFiles(ctx, s.ID)
	at := slices.IndexFunc(list, func(p inventory.Prepared) bool { return p.ID == id })
	if err != nil || at < 0 {
		return r, "", false, err // The usual way says what is wrong.
	}
	if err = json.Unmarshal([]byte(list[at].Report), &r); err != nil {
		return r, "", false, err
	}
	if w := r.View.WordPress; w == nil || !w.Direct {
		return r, "", false, nil
	}
	made, _ := time.Parse(time.DateTime, list[at].Created)
	if time.Since(made) >= waitingTime || r.Base != s.Active.Tree.Files || !m.hasFiles(site.Tree{Files: list[at].Files}) {
		return r, "", true, agent.Refusal("prepared_changed")
	}
	return r, list[at].Files, true, nil
}

// changesWordPress says that a check made changes of plugins, themes or WordPress.
func (m SiteManager) changesWordPress(ctx context.Context, db *inventory.Store, s site.Site, id string) (bool, error) {
	if !ownWordPress(s) || id == "" {
		return false, nil
	}
	list, err := db.PreparedFiles(ctx, s.ID)
	at := slices.IndexFunc(list, func(p inventory.Prepared) bool { return p.ID == id })
	if err != nil || at < 0 {
		return false, err
	}
	var r checkRecord
	err = json.Unmarshal([]byte(list[at].Report), &r)
	return r.View.WordPress != nil, err
}

// reviewParts shows such a change. It has no new version, so little of an update
// applies to it.
func (m SiteManager) reviewParts(db *inventory.Store, s site.Site, in management.Selection, r checkRecord, p *management.DeploymentPlan) error {
	if err := updateReview(s, s.Active.Image); err != nil {
		return err
	}
	if in.Backup == isCopy(s) || in.Migrate || in.Label != "" || in.Answers() != (site.Serving{}) || len(in.Omit) > 0 {
		return agent.Refusal("invalid")
	}
	if err := wholeDatabases(s); err != nil {
		return err
	}
	if c, err := db.OpenChange(s.ID); err != nil {
		return err
	} else if c.ID != "" {
		return agent.Refusal("setup_pending")
	}
	p.Project, p.Release = &r.View, releaseDigest(s.Active)
	return nil
}

// partsStages makes the change after the backup.
func (m SiteManager) partsStages(ctx context.Context, db *inventory.Store, r agent.Request, s site.Site, stage func(string, func() error) error) error {
	err := stage(wordpressStage, func() error {
		return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
			rec, files, direct, err := m.preparedParts(ctx, db, s, r.Selection.Prepared)
			if err == nil && !direct {
				err = agent.Refusal("prepared_changed")
			}
			if err != nil {
				return err
			}
			if err = m.verifiedTree(ctx, files); err != nil {
				return err
			}
			return m.changeParts(ctx, db, s, r.ID, files, rec.View.WordPress.Changes, false)
		})
	})
	if err != nil {
		return err
	}
	// What is left takes only room. The next repair finds it too.
	_ = (&partsWork{dir: filepath.Join(m.host.sites, s.ApplicationID, s.ID, partsFolder, r.ID)}).clean()
	return nil
}

const wordpressStage = "wordpress"

// reconcileParts repairs a change that stopped before its end.
func (m SiteManager) reconcileParts(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	for _, s := range items {
		if s.WordPress.Mode == "" || s.ServerID != h.ID || busy.has(s.Domain) {
			continue
		}
		parent := filepath.Join(m.host.sites, s.ApplicationID, s.ID, partsFolder)
		list, err := os.ReadDir(parent)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		for _, e := range list {
			if uuid.Validate(e.Name()) != nil {
				continue
			}
			w := &partsWork{m: m, db: db, site: s, id: e.Name(), dir: filepath.Join(parent, e.Name())}
			c, err := db.RequestChange(w.id)
			if err != nil {
				return err
			}
			found, err := w.journal()
			if err != nil {
				return err
			}
			// Without a journal nothing was moved.
			if found && (w.Alone || c.ID == "" || stageOpen(c, wordpressStage)) {
				if err = w.restore(ctx); err != nil {
					return errors.Join(errPartsOpen, err)
				}
			}
			if err = w.clean(); err != nil {
				return err
			}
		}
	}
	return nil
}

// journal reads what record wrote.
func (w *partsWork) journal() (bool, error) {
	raw, err := os.ReadFile(filepath.Join(w.dir, partsJournal))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, &w.partsRecordFile)
}

// settleWordPress is the work between the checks of a version and its way online.
func (m SiteManager) settleWordPress(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate, r checkRecord) error {
	if slices.ContainsFunc(r.View.WordPress.Changes, func(c management.WordPressChange) bool { return c.Kind == wordpress.Core }) {
		if err := m.wordpressRun(ctx, db, s, &c, nil, io.Discard, wordpressShell(settleVersion)); err != nil {
			return errors.Join(wordpressDatabase, err)
		}
	}
	if r.Kept == "" {
		return nil
	}
	// Somebody can have changed a plugin in wp-admin since the copy was made.
	now, err := m.collectParts(ctx, s, nil)
	if err == nil && now != r.Kept {
		err = wordpressChanged
	}
	return err
}

// switchedParts does the rest after a version went online. In the mode managed it
// has the plugins and themes, and they are switched. In standard they belong in the
// folders of the site, and the version only brought them along.
func (m SiteManager) switchedParts(ctx context.Context, domain, id string, changes []management.WordPressChange) error {
	changes = slices.DeleteFunc(slices.Clone(changes), func(c management.WordPressChange) bool { return c.Kind == wordpress.Core })
	off, on := partSwitches(changes)
	if len(changes) == 0 {
		return nil
	}
	err := m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.WordPress.Mode == wordpress.Standard {
			if err := m.changeParts(ctx, db, s, id, s.Active.Tree.Files, changes, true); err != nil {
				return err
			}
			// This ends it. A stop before takes it back.
			return (&partsWork{dir: filepath.Join(m.host.sites, s.ApplicationID, s.ID, partsFolder, id)}).clean()
		}
		if len(off)+len(on) == 0 {
			return nil
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		before := frontPage(ctx, docker, s)
		state, _, err := m.readParts(ctx, db, s)
		if err != nil {
			return err
		}
		err = m.wordpressRun(ctx, db, s, nil, nil, io.Discard, wordpressShell(switchParts, append(off, on...)...))
		if err == nil {
			err = stillAnswers(ctx, docker, s, before)
		}
		if err == nil {
			return nil
		}
		repair, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		return errors.Join(err, m.wordpressRun(repair, db, s, nil, []byte(state+"\n"), io.Discard, wordpressShell(writeState)))
	})
	if err != nil {
		return &handoffError{pending: []string{"plugins"}, cause: err}
	}
	return nil
}

// settleRollback does the same for an earlier version that came back. Orders and
// everything else that was written since then stay.
func (m SiteManager) settleRollback(ctx context.Context, domain string) error {
	err := m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.WordPress.Mode == "" || s.WordPress.Mode == wordpress.Project {
			return nil
		}
		return m.wordpressRun(ctx, db, s, nil, nil, io.Discard, wordpressShell(settleVersion))
	})
	if err != nil {
		return &handoffError{pending: []string{"WordPress database"}, cause: errors.Join(wordpressDatabase, err)}
	}
	return nil
}

// dropOldParts forgets the plugins and themes that a site had in the mode standard
// before it was managed. The version that brings them back has its own.
func (m SiteManager) dropOldParts(db *inventory.Store, s site.Site) error {
	list, err := db.Folders(s.ID)
	if err != nil {
		return err
	}
	for _, f := range list {
		if !f.Kept || !f.Made || f.Listed || !slices.Contains(partFolders, f.Path) {
			continue
		}
		dir := m.keptPath(s, f.Folder)
		if err = errors.Join(putAway(dir), syncFile(filepath.Dir(dir))); err != nil {
			return err
		}
		if err = db.ForgetFolder(s, f.Path); err != nil {
			return err
		}
	}
	return nil
}
