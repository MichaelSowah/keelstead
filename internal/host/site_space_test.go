// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const megabyte = 1 << 20

func withImages(t *testing.T, sizes func(context.Context) (map[string]int64, error)) {
	t.Helper()
	before := imageSizes
	t.Cleanup(func() { imageSizes = before })
	imageSizes = sizes
}

// fill writes real bytes, because a file can have a size and take no space.
func (x *diskLab) fill(name string, bytes int) {
	x.t.Helper()
	x.write(filepath.Join(x.uploads, name), strings.Repeat("x", bytes))
}

func (x *diskLab) row(id string) management.SiteDisk {
	x.t.Helper()
	list, err := x.ManagementDiskLimits(x.t.Context())
	must(x.t, err)
	for _, r := range list.Items {
		if r.ID == id {
			return r
		}
	}
	x.t.Fatal("no row", list)
	return management.SiteDisk{}
}

func (x *diskLab) limit(bytes int64) {
	x.t.Helper()
	must(x.t, x.ManagementSetDiskLimit(x.t.Context(), x.id, bytes))
	x.spaceOld(x.id)
}

func TestSiteSpace(t *testing.T) {
	x := diskLabAt(t, 40)
	x.fill("a", megabyte)
	must(t, os.MkdirAll(filepath.Join(filepath.Dir(x.uploads), trashFolder, workPrefix+"running"), 0700))
	must(t, os.WriteFile(filepath.Join(filepath.Dir(x.uploads), trashFolder, workPrefix+"running", "f"), make([]byte, megabyte), 0600))
	r, err := x.Backup(t.Context(), x.domain, "test")
	must(t, err)
	image := x.now().Active.ImageID
	if image == "" {
		t.Fatal("no image")
	}
	withImages(t, func(context.Context) (map[string]int64, error) {
		// A look takes long. Others change the server meanwhile.
		return map[string]int64{image: 5000, "sha256:other": 7}, x.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil })
	})
	if first := x.row(x.id); first.Versions != nil || first.Total != 0 {
		t.Fatal("measured before the first look", first)
	}
	must(t, x.lookAtSpace(t.Context()))
	one := x.row(x.id)
	if *one.Files < megabyte || *one.Files > megabyte+100<<10 || *one.Versions == 0 || *one.Backups != r.Size || *one.Images != 5000 || *one.Database != 0 ||
		one.Total != *one.Files+*one.Versions+*one.Backups+5000 {
		t.Errorf("%+v files %d versions %d", one, *one.Files, *one.Versions)
	}
	// The same image in two sites belongs to neither.
	_, err = x.Create(site.Spec{Domain: "second.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, x.Authorize("second.test", stageRepo))
	other := (&filesLab{x.setupHost, t, "second.test"}).deploy(commitOf(t, x.SiteManager, "two"))
	must(t, x.lookAtSpace(t.Context()))
	if a, b := x.row(x.id), x.row(other.ID); *a.Images != 0 || *b.Images != 0 || *b.Backups != 0 {
		t.Error(*a.Images, *b.Images, *b.Backups)
	}
	// What cannot be measured keeps its last value.
	withImages(t, func(context.Context) (map[string]int64, error) { return nil, errors.New("no Docker") })
	before := x.row(x.id)
	must(t, x.lookAtSpace(t.Context()))
	if after := x.row(x.id); after.Images == nil || after.Total != before.Total {
		t.Errorf("%+v", after)
	}
	list, err := x.ManagementDiskLimits(t.Context())
	must(t, err)
	if list.MeasuredAt == "" || list.Items[0].ID != x.id {
		t.Errorf("%+v", list)
	}
}

// One look at a time, and none while the last one is young enough.
func TestSpaceIsMeasuredOnce(t *testing.T) {
	x := diskLabAt(t, 40)
	entered, held := make(chan struct{}, 4), make(chan struct{})
	withImages(t, func(context.Context) (map[string]int64, error) { entered <- struct{}{}; <-held; return nil, nil })
	if x.measureSpace(0) {
		t.Fatal("measures outside of the agent")
	}
	w := x.work()
	w.mu.Lock()
	w.base = t.Context()
	w.mu.Unlock()
	for range 3 {
		if list, err := x.ManagementDiskLimits(t.Context()); err != nil || !list.Measuring {
			t.Fatal(list, err)
		}
	}
	<-entered
	close(held)
	w.pending.Wait()
	if list, err := x.ManagementDiskLimits(t.Context()); err != nil || list.Measuring || len(entered) != 0 || list.MeasuredAt == "" {
		t.Fatal(list, err)
	}
	// Without a limit nobody needs it while no page is open.
	old := time.Now().Add(-2 * spaceWatch)
	must(t, x.changeSpace(func(r *spaceRecord) { r.At = old }))
	x.watchSpace(t.Context())
	w.pending.Wait()
	if len(entered) != 0 {
		t.Fatal("measured without a limit")
	}
	x.limit(1e9)
	w.pending.Wait()
	<-entered
	must(t, x.changeSpace(func(r *spaceRecord) { r.At = old }))
	x.watchSpace(t.Context())
	w.pending.Wait()
	<-entered
}

func atLimit(t *testing.T, err error, limit int64) {
	t.Helper()
	var r *management.CheckRefusal
	if !errors.As(err, &r) || r.Code != management.SiteLimit || r.Limit != limit {
		t.Helper()
		t.Errorf("%v %+v", err, r)
	}
}

func TestLimitDuringUpload(t *testing.T) {
	x := diskLabAt(t, 40)
	uploads := x.place("uploads")
	x.fill("here", megabyte)
	const limit = 10 * megabyte
	x.limit(limit)
	big := make([]byte, 2*management.PieceSize)
	in := management.DiskInput{To: uploads, Name: "big", How: "new", Size: int64(len(big))}
	// Too much from the beginning.
	tooBig := in
	tooBig.Size = limit
	atLimit(t, x.ask(management.DiskUpload, tooBig, nil), limit)
	// It fits at first. Then the application writes, and the next piece is refused.
	var task management.DiskTask
	must(t, x.ask(management.DiskUpload, in, &task))
	_, err := x.ManagementDiskPiece(t.Context(), x.id, task.ID, 0, big[:management.PieceSize])
	must(t, err)
	x.fill("more", limit)
	x.spaceOld(x.id)
	_, err = x.ManagementDiskPiece(t.Context(), x.id, task.ID, 1, big[management.PieceSize:])
	atLimit(t, err, limit)
	if got := x.wait(task.ID); got.State != "failed" || got.Refusal == nil || got.Refusal.Code != management.SiteLimit || got.Refusal.Limit != limit {
		t.Errorf("%+v", got)
	}
	left, err := os.ReadDir(filepath.Join(filepath.Dir(x.uploads), trashFolder))
	must(t, err)
	if _, e := os.Lstat(x.uploads + "/big"); !os.IsNotExist(e) || slices.ContainsFunc(left, func(f os.DirEntry) bool { return strings.HasPrefix(f.Name(), workPrefix) }) {
		t.Error("files of the upload stay", left)
	}
	atLimit(t, x.ask(management.DiskUpload, management.DiskInput{To: uploads, Name: "small", How: "new", Size: 1}, nil), limit)
	// Saving a text, deleting and a backup go on.
	item := x.list(uploads)["here"]
	_, err = x.upload(management.DiskInput{To: uploads, ID: item.ID, Name: "here", How: management.HowEdit, Version: item.Version}, []byte("short"))
	must(t, err)
	_, err = x.Backup(t.Context(), x.domain, "test")
	must(t, err)
	must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(uploads)["more"].ID}}, nil))
	must(t, x.ask(management.DiskEmpty, management.DiskInput{}, nil))
	// There is room again, and nobody has to wait for the next look.
	_, err = x.upload(management.DiskInput{To: uploads, Name: "small", How: "new"}, []byte("x"))
	must(t, err)
}

func TestLimitForVersions(t *testing.T) {
	x := diskLabAt(t, 40)
	first := x.now()
	x.deploy(commitOf(t, x.SiteManager, "two"))
	x.limit(1)
	review := func(op string, in management.Selection) error {
		_, _, err := x.ManagementDeployment(t.Context(), x.id, op, in)
		return err
	}
	for _, op := range []string{"update", "launch", "stage-prepare", "stage-create", "stage-seed", "stage-promote", "stage-launch", copyAction} {
		atLimit(t, review(op, management.Selection{}), 1)
	}
	for _, op := range []string{"backup", "stop", "restart", "retire"} {
		if err := review(op, management.Selection{}); resultCode(err) == management.SiteLimit {
			t.Error(op, err)
		}
	}
	must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
	if x.now().Active.ID == "" || x.now().Revision == first.Revision {
		t.Error("no rollback")
	}
	e, err := x.ManagementEnvironment(t.Context(), x.id)
	must(t, err)
	if e.Disk == nil || e.Disk.LimitBytes != 1 || e.Disk.UsedBytes == 0 {
		t.Errorf("%+v", e.Disk)
	}
	x.limit(0)
	if err = review("update", management.Selection{}); resultCode(err) == management.SiteLimit {
		t.Error(err)
	}
	if e, err = x.ManagementEnvironment(t.Context(), x.id); err != nil || e.Disk != nil {
		t.Error(e.Disk, err)
	}
	if err = x.ManagementSetDiskLimit(t.Context(), uuid.NewString(), 5); resultCode(err) != "not_found" {
		t.Error(err)
	}
}

func TestLimitForChecks(t *testing.T) {
	x := sourceLabAt(t, 40)
	id := x.now().ID
	set := func(bytes int64) { t.Helper(); must(t, x.ManagementSetDiskLimit(t.Context(), id, bytes)) }
	gone := func(upload string) {
		t.Helper()
		if _, err := x.Upload(t.Context(), upload); !errors.Is(err, site.ErrMissing) || len(x.trees(t)) != 0 || len(x.prepared(t)) != 0 {
			t.Error("files stay", err, x.trees(t))
		}
	}
	// The ZIP is small, and what is in it is not.
	data := zipFiles(t, map[string]string{"public/index.php": strings.Repeat("x", megabyte)})
	set(megabyte / 2)
	upload := x.upload(t, data)
	c := x.checked(t, id, management.CheckInput{Source: "files", Upload: upload})
	if c.State != "failed" || c.Refusal == nil || c.Refusal.Code != management.SiteLimit || c.Refusal.Limit != megabyte/2 || c.Refusal.Found < megabyte {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	gone(upload)
	// At the limit it does not even begin.
	own := filepath.Join(x.host.sites, id, id, "uploads")
	must(t, os.MkdirAll(own, 0700))
	must(t, os.WriteFile(filepath.Join(own, "f"), make([]byte, megabyte), 0600))
	x.spaceOld(id)
	upload = x.upload(t, data)
	_, err := x.ManagementCheckBegin(t.Context(), id, management.CheckInput{Source: "files", Upload: upload})
	atLimit(t, err, megabyte/2)
	gone(upload)
	// A new site has no limit yet, and a terminal is not asked.
	if c = x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, data)}); c.State != "ready" {
		t.Errorf("%+v", c.Refusal)
	}
	_, err = x.PrepareFiles(t.Context(), x.domain, FileSource{Origin: "zip", Size: int64(len(data)), SHA256: sumOf(data)}, bytes.NewReader(data))
	must(t, err)
}

func TestLimitForCI(t *testing.T) {
	x := sourceLabAt(t, 40)
	x.deploy(commitOf(t, x.SiteManager, "one"))
	c := withSSH(t, x.SiteManager, nil)
	x.SiteManager = c.SiteManager
	g := c.grant(t, x.now())
	must(t, x.ManagementSetDiskLimit(t.Context(), x.now().ID, 1))
	data := zipFiles(t, map[string]string{"public/index.php": "x"})
	body := bytes.NewReader(data)
	_, err := x.ReceiveCI(t.Context(), g, CIRequest{Revision: x.now().Revision, Commit: strings.Repeat("c", 40), Size: int64(len(data)), SHA256: sumOf(data)}, body)
	if !errors.Is(err, CISiteLimit) || body.Len() != len(data) {
		t.Error(err, body.Len())
	}
	if _, err = x.DeployCI(t.Context(), g, stageRepo+"@"+updateDigest, x.now().Revision); resultCode(err) != management.SiteLimit {
		t.Error(err)
	}
}

func TestServerDetails(t *testing.T) {
	m, _ := newServer(t)
	m.supported = func() error { return nil }
	release, before, cards, name := osRelease, procDir, serverAddresses, hostName
	t.Cleanup(func() { osRelease, procDir, serverAddresses, hostName = release, before, cards, name })
	osRelease, procDir = filepath.Join(t.TempDir(), "os-release"), t.TempDir()
	must(t, os.WriteFile(osRelease, []byte("ID=ubuntu\nVERSION_ID=\"24.04\"\nPRETTY_NAME=\"Ubuntu 24.04.3 LTS\"\n"), 0600))
	must(t, os.WriteFile(filepath.Join(procDir, "meminfo"), []byte("MemTotal: 8388608 kB\nMemAvailable: 4194304 kB\n"), 0600))
	hostName = func() (string, error) { return "vps-1", nil }
	serverAddresses = func() (all []netip.Addr) {
		for _, a := range []string{"127.0.0.1", "10.0.0.3", "203.0.113.7", "fe80::1", "2001:db8::7", "100.64.0.9"} {
			all = append(all, netip.MustParseAddr(a))
		}
		return all
	}
	must(t, m.ManagementSaveServerDetails(t.Context(), "Web server", "Falkenstein", "Europe/Berlin"))
	must(t, m.ManagementSaveServerDetails(t.Context(), "Web server 1", "Falkenstein", "Europe/Berlin"))
	got, err := m.ManagementServerSettings(t.Context())
	must(t, err)
	if got.Display != "Web server 1" || got.Region != "Falkenstein" || got.TimeZone != "Europe/Berlin" || got.Hostname != "vps-1" || got.System != "Ubuntu 24.04.3 LTS" ||
		!slices.Equal(got.Addresses, []string{"203.0.113.7", "2001:db8::7"}) || !strings.Contains(got.Hardware, "8 GB RAM") || !strings.Contains(got.Hardware, "vCPU") {
		t.Errorf("%+v", got)
	}
	serverAddresses = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.0.0.3")} }
	if got, err = m.ManagementServerSettings(t.Context()); err != nil || !slices.Equal(got.Addresses, []string{"10.0.0.3"}) {
		t.Error(got.Addresses, err)
	}
	// An inventory from before them says what is needed.
	old := setupHostLab(t, 39)
	for _, err := range []error{old.ManagementSaveServerDetails(t.Context(), "a", "", "UTC"), old.ManagementSetDiskLimit(t.Context(), uuid.NewString(), 5),
		old.ManagementDestinationCheck(t.Context(), management.DestinationInput{Name: "a", Type: "WebDAV", Address: "https://dav.test/", User: "u", Secret: "p"})} {
		if p := management.ProblemOf(err); p == nil || p.Code != "upgrade_required" || !strings.Contains(p.Command, "--to=40") {
			t.Error(err)
		}
	}
	if _, err = old.ManagementDiskLimits(t.Context()); err != nil {
		t.Error(err)
	}
}

// A promotion makes a version of production, so the limit of production counts.
func TestLimitForPromotion(t *testing.T) {
	m, production, stage := stagedLabAt(t, 40)
	for _, x := range []site.Site{production, stage} {
		own := filepath.Join(m.host.sites, x.ApplicationID, x.ID, "uploads")
		must(t, os.MkdirAll(own, 0700))
		must(t, os.WriteFile(filepath.Join(own, "f"), make([]byte, 5000), 0600))
	}
	review := func() error {
		_, _, err := m.ManagementDeployment(t.Context(), stage.ID, "stage-promote", management.Selection{})
		return err
	}
	must(t, m.ManagementSetDiskLimit(t.Context(), stage.ID, 1))
	if err := review(); resultCode(err) == management.SiteLimit {
		t.Error("the limit of the copy stopped a promotion")
	}
	must(t, m.ManagementSetDiskLimit(t.Context(), production.ID, 1))
	atLimit(t, review(), 1)
}
