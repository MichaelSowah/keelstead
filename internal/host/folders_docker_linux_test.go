// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/tree"
)

// loadedDocker is the Docker of the guest. Its images were loaded, so there is no
// registry to ask, and they are not on the list of published ones, which
// CheckFolder of the engine wants.
type loadedDocker struct {
	*engine.Docker
	images map[string]string
}

func (d loadedDocker) Pull(_ context.Context, image string) (string, error) {
	if id := d.images[image]; id != "" {
		return id, nil
	}
	return "", errors.New("unknown image " + image)
}
func (d loadedDocker) LocalImage(_ context.Context, image, recorded string) error {
	if d.images[image] != recorded {
		return errors.New("another image")
	}
	return nil
}
func (d loadedDocker) CheckFolder(_ context.Context, s site.Site) (string, error) {
	if d.images[s.Candidate.Image] == "" {
		return "", site.FolderUnsupported
	}
	return "", nil
}

const (
	labFront = `<?php
$cache = @include '/app/bootstrap/cache/config.php';
$db = new PDO('pgsql:host=/var/run/postgresql;dbname=' . getenv('PGDATABASE'), $cache['user'] ?? getenv('PGUSER'), $cache['password'] ?? getenv('PGPASSWORD'));
if (isset($_POST['name'])) file_put_contents($_POST['name'], $_POST['text']);
echo json_encode(['front' => true, 'version' => trim(file_get_contents('/app/version.txt')), 'cache' => $cache['name'] ?? null, 'cached' => is_array($cache),
  'user' => $db->query('SELECT current_user')->fetchColumn(), 'code' => @file_put_contents('/app/version.txt', 'x'), 'php' => PHP_VERSION]);
`
	labTool = `<?php
error_reporting(E_ALL & ~E_WARNING);
if ($argv[1] === 'fail') { echo "cannot make it\n", getenv('PGPASSWORD'), "\n"; exit(3); }
$db = new PDO('pgsql:host=/var/run/postgresql;dbname=' . getenv('PGDATABASE'), getenv('PGUSER'), getenv('PGPASSWORD'));
$made = true;
try { $db->exec('CREATE TABLE made_by_a_file_command(id int)'); } catch (PDOException $e) { $made = false; }
file_put_contents('/app/bootstrap/cache/config.php', '<?php return ' . var_export(['name' => getenv('APP_NAME'), 'user' => getenv('PGUSER'), 'password' => getenv('PGPASSWORD')], true) . ';');
echo json_encode(['table' => $made, 'code' => file_put_contents('/app/public/own.php', 'x'), 'network' => count(array_filter(scandir('/sys/class/net'), fn($n) => $n !== 'lo' && $n[0] !== '.')) > 0,
  'uid' => posix_getuid()]), "\n", getenv('PGPASSWORD'), "\n";
`
)

// TestFoldersDocker is opt-in and runs through scripts/acceptance/folders/lab.sh
// in a disposable guest: real Docker, a real PostgreSQL and our PHP images.
// Only Caddy, the registry and the host's service checks are not real.
func TestFoldersDocker(t *testing.T) {
	names := strings.Fields(os.Getenv("KEELSTEAD_TEST_FOLDER_IMAGES"))
	if len(names) == 0 {
		t.Skip("requires a disposable Docker guest")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	loaded := loadedDocker{images: map[string]string{}}
	var images []string
	for i, name := range names {
		id := docker("image", "inspect", "--format", "{{.Id}}", name)
		docker("tag", name, fmt.Sprint(stageRepo, ":", i))
		image := stageRepo + "@" + id
		loaded.images[image] = id
		images = append(images, image)
	}
	h := newFilesLab(t)
	h.tools = siteTools{partial: true}
	h.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		if err != nil {
			return nil, err
		}
		return loadedDocker{d, loaded.images}, nil
	}
	_, err := h.CreateDatabase(t.Context(), h.domain, site.DatabaseChoice{Name: "folders"})
	must(t, err)
	set := func(value string) {
		t.Helper()
		_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: value}})
		must(t, err)
	}
	set("one")
	commands := func(lines ...string) string {
		var list []site.Command
		for _, l := range lines {
			list = append(list, site.Command{Text: l, Limit: 1})
		}
		return site.EncodeCommands(list)
	}
	version := func(name, image string, folders ...site.Folder) site.Release {
		t.Helper()
		d, err := tree.Begin(h.host.treeRoot())
		must(t, err)
		for path, text := range map[string]string{"public/index.php": labFront, "tool.php": labTool, "version.txt": name} {
			must(t, d.File(path, false, int64(len(text)), strings.NewReader(text)))
		}
		for _, dir := range []string{"bootstrap/cache", "public/media", "storage/app/public", "storage/framework/cache"} {
			must(t, d.Folder(dir))
		}
		must(t, site.LaravelPreset().AddLinks(func(n string) bool { return n == "public" }, d.Link))
		digest, err := d.Publish(t.Context())
		must(t, err)
		if folders == nil {
			folders = []site.Folder{{Path: "storage", Kept: true}, {Path: "public/media", Kept: true}, {Path: "bootstrap/cache"}}
		}
		return site.Release{Image: image, Folder: "public", Names: true, Tree: site.Tree{Files: digest, Folders: site.EncodeFolders(folders), Commands: commands("php tool.php cache"), Origin: "zip"}}
	}
	type answer struct {
		Front, Cached bool
		Version       string
		Cache         *string
		User          string
		Code          any
	}
	ask := func(l *filesLab, method, address, body string) (int, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, fmt.Sprintf("http://127.0.0.1:%d%s", l.now().Active.Port, address), strings.NewReader(body))
		must(t, err)
		r.Host = l.domain
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := http.DefaultClient.Do(r)
		must(t, err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		must(t, err)
		return res.StatusCode, string(data)
	}
	page := func(l *filesLab, name, cache string) {
		t.Helper()
		_, text := ask(l, "GET", "/", "")
		var a answer
		if err := json.Unmarshal([]byte(text), &a); err != nil {
			t.Fatal(err, text)
		}
		got := "none"
		if a.Cache != nil {
			got = *a.Cache
		}
		if a.Version != name || got != cache || a.User == "" || a.Code != false {
			t.Fatalf("%s, expected version %s with %s", text, name, cache)
		}
	}
	query := func(text string) (out string) {
		t.Helper()
		db, err := sql.Open("sqlite", h.host.database())
		must(t, err)
		defer db.Close()
		must(t, db.QueryRow(text).Scan(&out))
		return
	}
	runs := func() []inventory.FileRun {
		return h.runs(query("SELECT job_id FROM file_command_runs ORDER BY rowid DESC LIMIT 1"))
	}
	count := func() string { return query("SELECT COUNT(*) FROM file_command_runs") }

	// Uploaded files, through a link and below the root folder, on each image.
	for i, image := range images {
		h.deploy(version(fmt.Sprint("php", i), image))
		page(h, fmt.Sprint("php", i), "one")
		for folder, address := range map[string]string{"storage/app/public": "/storage", "public/media": "/media"} {
			for _, f := range []string{"x.php", "index.php", "x.phtml", "x.php.jpg", "note.txt"} {
				if status, _ := ask(h, "POST", "/", "name=/app/"+folder+"/"+f+"&text="+"<?php+echo+'PWNED'.(1%2B1);"); status != 200 {
					t.Fatal("cannot upload", status)
				}
			}
			for _, f := range []string{"/x.php", "/", "", "/index.php", "/x.phtml", "/x.php.jpg", "/x.php/a", "/X.PHP", "//x.php", "/%78.php"} {
				if _, text := ask(h, "GET", address+f, ""); strings.Contains(text, "PWNED2") {
					t.Errorf("%s ran %s%s", names[i], address, f)
				}
			}
			if status, text := ask(h, "GET", address+"/note.txt", ""); status != 200 || !strings.Contains(text, "PWNED'.") {
				t.Errorf("%s does not send %s/note.txt: %d %s", names[i], address, status, text)
			}
		}
	}
	image := images[0]

	list := runs()
	if len(list) != 1 || list[0].State != "ok" || list[0].Output != "" {
		t.Fatalf("%+v", list)
	}

	// The whole way of a Laravel-like ZIP: the form checks it, suggests folders and
	// commands, and the first version starts with them.
	first := &sourceLab{&filesLab{h.setupHost, t, "zip.test"}, testutil.NewGitHub(registryToken)}
	first.connectFiles(t, &first.SiteManager)
	first.tools.images = func() []engine.PHPImage { return []engine.PHPImage{{PHP: "8.5", Image: image}} }
	_, err = h.Create(site.Spec{Domain: first.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(first.domain, stageRepo))
	_, err = h.CreateDatabase(t.Context(), first.domain, site.DatabaseChoice{Name: "zip"})
	must(t, err)
	_, err = h.ChangeSettings(first.domain, map[string]site.Setting{"APP_NAME": {Value: "zipped"}})
	must(t, err)
	s := first.deploy(first.fromZip(t, laravelZip(t, labFront, labTool)))
	if s.Revision != 1 {
		t.Fatal(s.Revision)
	}
	page(first.filesLab, "zip", "zipped")
	if list := first.runs(s.Active.ID); len(list) != 1 || list[0].Command != "php artisan package:discover" || list[0].State != "ok" {
		t.Fatalf("%+v", list)
	}
	for _, f := range []string{"photo.txt", "x.php", "index.php"} {
		if status, _ := ask(first.filesLab, "POST", "/", "name=/app/storage/app/public/"+f+"&text="+"<?php+echo+'PWNED'.(1%2B1);"); status != 200 {
			t.Fatal("cannot upload", status)
		}
	}
	if status, text := ask(first.filesLab, "GET", "/storage/photo.txt", ""); status != 200 || !strings.Contains(text, "PWNED'.") {
		t.Fatal("public/storage is not reachable", status, text)
	}
	for _, f := range []string{"/x.php", "/", "", "/index.php", "/x.php/a"} {
		if _, text := ask(first.filesLab, "GET", "/storage"+f, ""); strings.Contains(text, "PWNED2") {
			t.Error("ran an uploaded file", f)
		}
	}

	// The caches follow the variables, and a rollback uses them again.
	h.deploy(version("a", image))
	set("two")
	must(t, h.Lifecycle(t.Context(), h.domain, "restart", h.now().Revision))
	page(h, "a", "two")
	old := h.password(t, h.now(), false)
	must(t, h.ChangeApplicationPassword(t.Context(), h.domain, "folders"))
	if h.password(t, h.now(), false) == old {
		t.Fatal("the same password")
	}
	page(h, "a", "two")
	h.deploy(version("b", image))
	before := count()
	must(t, h.Rollback(t.Context(), h.domain, h.now().Revision))
	page(h, "a", "two")
	if count() != before {
		t.Fatal("made the caches again")
	}

	// A command that fails leaves the version online. Without it the older one
	// starts with its files as sent.
	broken := version("broken", image)
	broken.Tree.Commands = commands("php tool.php cache", "php tool.php fail", "php tool.php cache")
	online := h.now()
	if _, err = h.launch(broken); !errors.Is(err, agent.Refusal(site.FilesCommand)) {
		t.Fatal(err)
	}
	if h.now().Active != online.Active {
		t.Fatal("changed")
	}
	page(h, "a", "two")
	list = runs()
	if len(list) != 3 || list[1].State != "failed" || *list[1].Exit != 3 || !strings.Contains(list[1].Output, "cannot make it") || strings.Contains(list[1].Output, h.password(t, h.now(), false)) || list[2].State != "skipped" {
		t.Fatalf("%+v", list)
	}
	// What a command could do.
	if out := list[0].Output; !strings.Contains(out, `"table":false,"code":false,"network":false,"uid":65532}`) || strings.Contains(out, h.password(t, h.now(), false)) {
		t.Fatal(out)
	}
	if left := docker("ps", "-aq", "--filter", "status=exited"); left != "" {
		t.Fatal("left containers", left)
	}

	// The data of a folder that left the list goes only when no container has it.
	s = h.now()
	row := func(path, kind string) management.WritableFolder {
		return management.WritableFolder{Path: path, Kind: kind, LeaveOut: []string{}}
	}
	s = applyDeployment(t, h.SiteManager, s, management.SaveFolders, management.Selection{Folders: []management.WritableFolder{{Path: "storage", Kind: "kept", LeaveOut: []string{"framework/cache"}}, row("bootstrap/cache", "version")}})
	fewer := []site.Folder{{Path: "storage", Kept: true}, {Path: "bootstrap/cache"}}
	h.deploy(version("c", image, fewer...))
	h.deploy(version("d", image, fewer...))
	media := filepath.Join(h.host.sites, s.ID, s.ID, keptFolders, "public+media")
	docker("create", "--name", "old-job", "-v", media+":/x", names[0])
	drop := management.Selection{Path: "public/media"}
	_, _, err = h.ManagementDeployment(t.Context(), s.ID, management.DeleteFolder, drop)
	refusedWith(t, err, "writable_used")
	docker("rm", "old-job")
	applyDeployment(t, h.SiteManager, h.now(), management.DeleteFolder, drop)
	if _, err = os.Stat(media); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	// Production's data goes to a new staging copy.
	prod := h.now()
	kept := filepath.Join(h.host.sites, s.ID, s.ID, keptFolders, "storage")
	must(t, os.WriteFile(filepath.Join(kept, "framework/cache/private"), nil, 0600))
	must(t, os.Chown(filepath.Join(kept, "framework/cache/private"), siteUser, siteGroup))
	b, err := h.CloneBaseline(prod.Domain, stageTarget, prod.Revision, "")
	must(t, err)
	st, err := h.AllocateStaging(t.Context(), prod.Domain, stageTarget, b.ID)
	must(t, err)
	in := management.Selection{Path: "storage"}
	if p, _, err := h.ManagementDeployment(t.Context(), st.ID, copyAction, in); err != nil || p.Copy == nil || p.Copy.Refusal != "writable_running" || p.Copy.Entries == 0 {
		t.Fatalf("production runs: %+v %v", p.Copy, err)
	}
	must(t, h.Lifecycle(t.Context(), prod.Domain, "stop", prod.Revision))
	j, r := reviewDeployment(t, h.SiteManager, st, copyAction, in)
	r.Selection.StageDomain = prod.Domain
	if res := h.Execute(t.Context(), j, r, func() bool { return true }); res.State != agent.Success {
		t.Fatal(res)
	}
	must(t, h.Lifecycle(t.Context(), prod.Domain, "start", h.now().Revision))
	must(t, h.Authorize(stageTarget, stageRepo))
	stage := &filesLab{h.setupHost, t, stageTarget}
	stage.deploy(version("d", image, fewer...))
	if status, text := ask(stage, "GET", "/storage/note.txt", ""); status != 200 || !strings.Contains(text, "PWNED'.") {
		t.Fatal(status, text)
	}
	if left, err := os.ReadDir(filepath.Join(h.host.sites, st.ApplicationID, st.ID, keptFolders, "storage/framework/cache")); err != nil || len(left) != 0 {
		t.Fatal("copied what is left out", left, err)
	}
	state, err := h.ManagementFolders(t.Context(), prod.ID)
	if err != nil || len(state.Folders) != 2 || state.Folders[0].Bytes == nil && state.Folders[1].Bytes == nil {
		t.Fatalf("%+v %v", state, err)
	}
}
