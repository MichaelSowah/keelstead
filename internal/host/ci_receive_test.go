// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

// pushLab is a site from files with a key for CI.
type pushLab struct {
	*sourceLab
	ci *ciTest
	g  Grant
}

func newPushLab(t *testing.T) *pushLab {
	t.Helper()
	defer func(was time.Duration) { t.Cleanup(func() { ciLook = was }) }(ciLook)
	ciLook = 20 * time.Millisecond
	x := &sourceLab{newPHPLab(t), testutil.NewGitHub(registryToken)}
	x.connectFiles(t, &x.SiteManager)
	c := withSSH(t, x.SiteManager, nil)
	x.SiteManager = c.SiteManager
	p := &pushLab{sourceLab: x, ci: c}
	p.ownImages()
	withAgent(t, &x.SiteManager)
	c.SiteManager = x.SiteManager
	p.g = c.grant(t, x.deploy(commitOf(t, x.SiteManager, "one")))
	return p
}

// withAgent starts a real agent when CI asks for it the first time.
func withAgent(t *testing.T, m *SiteManager) {
	host := *m
	start := sync.OnceValue(func() string { a, _ := labAgent(t, host); return a.path })
	m.tools.agent = func(in agent.Message) (agent.Reply, error) { return agent.Call(start(), in) }
}

// grant installs a new key for a site and looks it up like a request.
func (c *ciTest) grant(t *testing.T, s site.Site) Grant {
	t.Helper()
	g, err := c.ListedCI(s.ID, c.install(t, s, "github").Fingerprint)
	must(t, err)
	return g
}

// another adds a second site from files.
func (x *pushLab) another(t *testing.T, domain string) Grant {
	t.Helper()
	_, err := x.Create(site.Spec{Domain: domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, x.Authorize(domain, stageRepo))
	other := &filesLab{x.setupHost, t, domain}
	return x.ci.grant(t, other.deploy(commitOf(t, x.SiteManager, domain)))
}

func (x *pushLab) zip(t *testing.T, text string) []byte {
	t.Helper()
	return zipFiles(t, map[string]string{"public/index.php": text, "storage/app/a": text, "bootstrap/cache/b": text})
}

func (x *pushLab) request(data []byte) CIRequest {
	return CIRequest{Revision: x.now().Revision, Commit: strings.Repeat("c", 40), Size: int64(len(data)), SHA256: sumOf(data)}
}

func (x *pushLab) receive(t *testing.T, data []byte) *CIReceived {
	t.Helper()
	r, err := x.ReceiveCI(t.Context(), x.g, x.request(data), bytes.NewReader(data))
	must(t, err)
	return r
}

func (x *pushLab) last(t *testing.T) *CILastFiles {
	t.Helper()
	r, err := x.CIStatus(x.g)
	must(t, err)
	return r.Last
}

// waiting are the folders of CI.
func (x *pushLab) waiting(t *testing.T) (names []string) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(x.host.incoming(), ciPrefix+"*"))
	must(t, err)
	return names
}

// untouched says that a request which was refused left nothing at all.
func (x *pushLab) untouched(t *testing.T) {
	t.Helper()
	if w, p, l := x.waiting(t), x.prepared(t), x.last(t); len(w) != 0 || len(p) != 0 || l != nil {
		t.Helper()
		t.Fatalf("left %q %v %+v", w, p, l)
	}
}

func (x *pushLab) stopKey(t *testing.T, g Grant) {
	t.Helper()
	x.ci.change(t, x.ci.site(t, g.Domain), management.CIStopKey, management.CIInput{ID: g.Actor})
}

func wantReason(t *testing.T, err error, want CIReason) {
	t.Helper()
	var got CIReason
	if !errors.As(err, &got) || got != want {
		t.Helper()
		t.Fatalf("%v, want %s", err, want)
	}
}

func TestReceiveCI(t *testing.T) {
	x := newPushLab(t)
	before := x.now()
	data := x.zip(t, "two")
	if s, err := x.CIStatus(x.g); err != nil || s.Domain != x.domain || s.Commit != before.Active.Tree.Revision || s.SHA256 != "" || s.Last != nil {
		t.Fatalf("%+v %v", s, err)
	}
	r := x.receive(t, data)
	want := CILastFiles{ID: r.ID, Revision: before.Revision, Commit: strings.Repeat("c", 40), SHA256: sumOf(data), State: "running"}
	if got := x.last(t); got == nil || *got != want {
		t.Fatalf("%+v", got)
	}
	// Without the agent, the last step refuses. The files are good.
	short(t, &ciHandOver, 0)
	x.tools.agent = func(agent.Message) (agent.Reply, error) { return agent.Reply{}, errors.New("no such file") }
	r.m = x.SiteManager
	_, err := r.Deploy(t.Context())
	wantReason(t, err, CINeedsOperator)
	want.State, want.Reason, want.Message = "failed", CINeedsOperator, ciSentences[CINeedsOperator]
	if got := x.last(t); *got != want {
		t.Fatalf("%+v", got)
	}
	ready := x.prepared(t)
	if len(ready) != 1 || ready[0].Origin != "ci" || ready[0].Revision != want.Commit || len(x.waiting(t)) != 0 {
		t.Fatal(ready, x.waiting(t))
	}
	if s := x.now(); s.Active != before.Active || s.Revision != before.Revision || s.Candidate.Open() {
		t.Fatal(s)
	}
	page, err := x.ManagementFiles(t.Context(), before.ID)
	must(t, err)
	if len(page.Checks) != 1 || page.Checks[0].Reported != want.Commit || page.Checks[0].State != "ready" {
		t.Fatalf("%+v", page.Checks)
	}
}

// Every refusal comes before the first byte is read.
func TestReceiveCIRefusesFirst(t *testing.T) {
	x := newPushLab(t)
	data := x.zip(t, "two")
	good := x.request(data)
	refused := func(name string, ctx context.Context, g Grant, in CIRequest, want CIReason) {
		t.Helper()
		body := &countingReader{Reader: bytes.NewReader(data)}
		_, err := x.ReceiveCI(ctx, g, in, body)
		if want == CIStopped && errors.Is(err, inventory.CIStoppedKey) {
			err = CIStopped
		}
		if ciCode(err) != want || body.n != 0 {
			t.Errorf("%s: %v, read %d", name, err, body.n)
		}
	}
	in := good
	in.Revision++
	refused("another revision", t.Context(), x.g, in, CIOldRevision)
	in = good
	in.Size = maxArchive + 1
	refused("size", t.Context(), x.g, in, CITooLarge)
	full := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) { return backup.Capacity{Available: uint64(good.Size)}, nil })
	refused("disk", full, x.g, good, CIDiskFull)
	other := x.g
	other.SiteID = "00000000-0000-4000-8000-000000000000"
	refused("another site", t.Context(), other, good, CIStopped)

	image := x.ci.online(t, "image.test", "local")
	g := x.ci.grant(t, image)
	in = good
	in.Revision = image.Revision + 1 // The kind of site is the first reason.
	refused("image", t.Context(), g, in, CIWrongKind)
	s := x.now()
	// The other way round, also with an image that the site could run.
	x.docker.pulls = 0
	_, err := x.DeployCI(t.Context(), x.g, stageRepo+"@sha256:"+strings.Repeat("a", 64), s.Revision)
	wantReason(t, err, CIWrongKind)

	_, err = x.launch(commitOf(t, x.SiteManager, "waits"))
	must(t, err)
	// Nobody works on this version, so no later try helps.
	refused("a version that waits", t.Context(), x.g, good, CINeedsOperator)
	must(t, x.updateSite(t.Context(), x.domain, false, func(*inventory.Store, site.Site) error {
		refused("another change", t.Context(), x.g, good, CIBusy)
		return nil
	}))
	must(t, x.Discard(x.domain, x.now().Candidate.ID))
	labSQL(t, x.SiteManager, "UPDATE site_policies SET stopped=1 WHERE site_id='"+s.ID+"'")
	refused("stopped site", t.Context(), x.g, good, CINeedsOperator)
	labSQL(t, x.SiteManager, "UPDATE site_policies SET stopped=0 WHERE site_id='"+s.ID+"'")
	x.untouched(t)
	x.stopKey(t, x.g)
	refused("stopped key", t.Context(), x.g, good, CIStopped)
}

// The change that was seen can end while CI asks if anybody works on it.
func TestReceiveCIAfterAnotherChange(t *testing.T) {
	defer func(was time.Duration) { ciAsk = was }(ciAsk)
	ciAsk = time.Minute
	x := newPushLab(t)
	data := x.zip(t, "two")
	in := x.request(data)
	_, err := x.launch(commitOf(t, x.SiteManager, "ends"))
	must(t, err)
	waits, ended := make(chan string, 1), make(chan error, 1)
	ctx := WithWaitReporter(t.Context(), func(blocker string) error {
		select {
		case waits <- blocker:
		default:
		}
		return nil
	})
	must(t, x.updateSite(t.Context(), x.domain, false, func(db *inventory.Store, s site.Site) error {
		go func() {
			r, err := x.ReceiveCI(ctx, x.g, in, bytes.NewReader(data))
			if err == nil {
				err = r.close()
			}
			ended <- err
		}()
		select {
		case <-waits:
		case err := <-ended:
			t.Fatal("did not wait", err)
		}
		h, err := db.Server()
		must(t, err)
		return x.discard(context.WithValue(t.Context(), writerKey{}, queuedWriter{db, h}), x.domain, s.Candidate.ID)
	}))
	must(t, <-ended)
}

type countingReader struct {
	io.Reader
	n int
}

func (r *countingReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.n += n
	return n, err
}

// A connection can end at any byte, and a sender can lie about both numbers.
func TestReceiveCIBroken(t *testing.T) {
	x := newPushLab(t)
	data := x.zip(t, "two")
	whole := x.request(data)
	for _, at := range []int{0, 1, len(data) / 2, len(data) - 1} {
		_, err := x.ReceiveCI(t.Context(), x.g, whole, bytes.NewReader(data[:at]))
		wantReason(t, err, CIArchiveRefused)
		x.untouched(t)
		_, err = x.ReceiveCI(t.Context(), x.g, whole, io.MultiReader(bytes.NewReader(data[:at]), brokenReader{}))
		wantReason(t, err, CIIncomplete)
		x.untouched(t)
	}
	longer := &countingReader{Reader: io.MultiReader(bytes.NewReader(data), &endless{})}
	_, err := x.ReceiveCI(t.Context(), x.g, whole, longer)
	wantReason(t, err, CIArchiveRefused)
	if longer.n != len(data)+1 {
		t.Fatal("read", longer.n, "of", len(data)+1)
	}
	lie := whole
	lie.SHA256 = strings.Repeat("0", 64)
	_, err = x.ReceiveCI(t.Context(), x.g, lie, bytes.NewReader(data))
	wantReason(t, err, CIArchiveRefused)
	x.untouched(t)
	// A stop of the program, here before anything was complete.
	ctx, cancel := context.WithCancel(t.Context())
	in, out := io.Pipe()
	go func() { _, _ = out.Write(data[:10]); cancel() }()
	_, err = x.ReceiveCI(ctx, x.g, whole, in)
	wantReason(t, err, CIInterrupted)
	x.untouched(t)
	// Then the same files arrive as if nothing had been.
	must(t, x.receive(t, data).close())
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// endless sends for ever, a few bytes at a time.
type endless struct{ pause time.Duration }

func (e *endless) Read(b []byte) (int, error) {
	time.Sleep(e.pause)
	return min(len(b), 7), nil
}

func TestReceiveCISilence(t *testing.T) {
	x := newPushLab(t)
	defer func(a, b time.Duration) { ciSilence, ciSending = a, b }(ciSilence, ciSending)
	data := x.zip(t, "two")
	in := x.request(data)
	ciSilence = 300 * time.Millisecond
	// All bytes are there, but the sender never ends.
	for _, at := range []int{0, 10, len(data)} {
		hold, w := io.Pipe()
		go func() { _, _ = w.Write(data[:at]) }()
		start := time.Now()
		_, err := x.ReceiveCI(t.Context(), x.g, in, hold)
		if wantReason(t, err, CIIncomplete); time.Since(start) < ciSilence || time.Since(start) > 5*time.Second {
			t.Fatal(time.Since(start))
		}
		w.Close()
		x.untouched(t)
	}
	// One that is never silent has a limit of its own.
	ciSending = 500 * time.Millisecond
	in.Size = maxArchive
	_, err := x.ReceiveCI(t.Context(), x.g, in, &endless{20 * time.Millisecond})
	wantReason(t, err, CIIncomplete)
	x.untouched(t)
}

// begun starts a request that has sent some bytes and does not end.
func (x *pushLab) begun(t *testing.T, g Grant, revision int64) (more *io.PipeWriter, ended chan error) {
	t.Helper()
	data := x.zip(t, "slow")
	in := x.request(data)
	in.Revision = revision
	body, w := io.Pipe()
	ended = make(chan error, 1)
	go func() { _, err := x.ReceiveCI(t.Context(), g, in, body); ended <- err }()
	if _, err := w.Write(data[:10]); err != nil {
		t.Fatal(err, <-ended)
	}
	t.Cleanup(func() { w.Close() })
	return w, ended
}

// A key that sends without end uses one place. Other keys, other sites and the
// dashboard go on as if it was not there.
func TestReceiveCIBesideOthers(t *testing.T) {
	x := newPushLab(t)
	x.begun(t, x.g, x.now().Revision)
	data := x.zip(t, "two")
	_, err := x.ReceiveCI(t.Context(), x.g, x.request(data), bytes.NewReader(data))
	wantReason(t, err, CIBusy)

	s := x.deploy(commitOf(t, x.SiteManager, "by hand"))
	in := management.CheckInput{Source: "files", Upload: x.upload(t, data)}
	if c := x.checked(t, s.ID, in); c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	g := x.another(t, "b.test")
	r, err := x.ReceiveCI(t.Context(), g, x.at(t, g, data), bytes.NewReader(data))
	must(t, err)
	_, err = r.Deploy(t.Context())
	must(t, err)

	// Four places on the whole server.
	for _, domain := range []string{"c.test", "d.test"} {
		g := x.another(t, domain)
		x.begun(t, g, x.ci.site(t, domain).Revision)
	}
	x.begun(t, g, x.ci.site(t, "b.test").Revision)
	last := x.another(t, "e.test")
	_, err = x.ReceiveCI(t.Context(), last, x.at(t, last, data), bytes.NewReader(data))
	wantReason(t, err, CIBusy)
	if len(x.waiting(t)) != maxSending {
		t.Fatal(x.waiting(t))
	}
}

func (x *pushLab) at(t *testing.T, g Grant, data []byte) CIRequest {
	in := x.request(data)
	in.Revision = x.ci.site(t, g.Domain).Revision
	return in
}

// The free disk is shared by all that is on its way.
func TestReceiveCICountsTheDiskOnce(t *testing.T) {
	x := newPushLab(t)
	g := x.another(t, "b.test")
	data := x.zip(t, "two")
	x.begun(t, x.g, x.now().Revision)
	need := 2*int64(len(data)+len(x.zip(t, "slow"))) - 10 // Two copies of each, less what is there.
	for _, short := range []int64{1, 0} {
		ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Available: uint64(need-short) + (backup.Capacity{}).Reserve()}, nil
		})
		r, err := x.ReceiveCI(ctx, g, x.at(t, g, data), bytes.NewReader(data))
		if short == 1 {
			wantReason(t, err, CIDiskFull)
			continue
		}
		must(t, err)
		must(t, r.close())
	}
}

func TestStopEndsARequest(t *testing.T) {
	x := newPushLab(t)
	stopped := func(err error, since time.Time) {
		t.Helper()
		if !errors.Is(err, inventory.CIStoppedKey) || time.Since(since) > 5*time.Second || len(x.waiting(t)) != 0 || len(x.prepared(t)) != 0 {
			t.Fatal(err, time.Since(since), x.waiting(t))
		}
	}
	// While it sends.
	_, ended := x.begun(t, x.g, x.now().Revision)
	start := time.Now()
	x.stopKey(t, x.g)
	stopped(<-ended, start)
	// During the check.
	x.g = x.ci.grant(t, x.now())
	r := x.receive(t, x.zip(t, "two"))
	entered, _ := x.slowArchives()
	r.m = x.SiteManager
	go func() { _, err := r.Deploy(t.Context()); ended <- err }()
	<-entered
	start = time.Now()
	x.stopKey(t, x.g)
	stopped(<-ended, start)
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if v, err := db.LastCIFiles(x.g.SiteID, x.g.Actor); err != nil || v.Reason != string(CIStopped) {
			t.Fatal(v, err)
		}
		return nil
	}))
}

// The files wait for their turn, in the order in which they were complete, and
// for the two checks of the dashboard.
func TestCIFilesWaitForTheirTurn(t *testing.T) {
	x := newPushLab(t)
	one := x.receive(t, x.zip(t, "one of ci"))
	g := x.another(t, "b.test")
	data := x.zip(t, "two of ci")
	two, err := x.ReceiveCI(t.Context(), g, x.at(t, g, data), bytes.NewReader(data))
	must(t, err)
	upload := x.upload(t, x.zip(t, "zip"))
	entered, release := x.slowArchives()
	one.m, two.m = x.SiteManager, x.SiteManager
	for _, id := range []string{x.now().ID, ""} {
		_, err := x.ManagementCheckBegin(t.Context(), id, management.CheckInput{Source: "files", Upload: upload})
		must(t, err)
		<-entered
	}
	ended := make(chan string, 2)
	push := func(name string, r *CIReceived) {
		_, err := r.Deploy(t.Context())
		if err != nil {
			name += " " + err.Error()
		}
		ended <- name
	}
	go push("two", two)
	time.Sleep(100 * time.Millisecond)
	go push("one", one)
	select {
	case <-entered:
		t.Fatal("CI took a third check while the dashboard used both")
	case <-time.After(500 * time.Millisecond):
	}
	release()
	// The end can come in any order, but not the checks.
	if first, second := <-ended, <-ended; len(first+second) != len("onetwo") {
		t.Fatal(first, second)
	}
	all, err := x.host.checks()
	must(t, err)
	times := map[string]management.FileCheck{}
	for _, c := range all {
		if c.rec.ci() {
			times[c.rec.View.Site] = c.rec.View
		}
	}
	if a, b := times[x.g.SiteID], times[g.SiteID]; clock(t, a.FinishedAt).After(clock(t, b.StartedAt)) {
		t.Fatalf("%+v %+v", a, b)
	}

	defer func(was time.Duration) { ciTurn = was }(ciTurn)
	ciTurn = 200 * time.Millisecond
	one = x.receive(t, x.zip(t, "one of ci"))
	data = x.zip(t, "again")
	two, err = x.ReceiveCI(t.Context(), g, x.at(t, g, data), bytes.NewReader(data))
	must(t, err)
	_, err = two.Deploy(t.Context())
	wantReason(t, err, CIBusy)
	must(t, one.close())
}

func clock(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, text)
	must(t, err)
	return at
}

// The site can change while the files arrive or wait.
func TestCIFilesOfAChangedSite(t *testing.T) {
	x := newPushLab(t)
	r := x.receive(t, x.zip(t, "two"))
	x.deploy(commitOf(t, x.SiteManager, "by hand"))
	_, err := r.Deploy(t.Context())
	wantReason(t, err, CIOldRevision)
	if len(x.prepared(t)) != 0 {
		t.Fatal("checked files that cannot be used")
	}
	// And during the check.
	r = x.receive(t, x.zip(t, "three"))
	entered, release := x.slowArchives()
	r.m = x.SiteManager
	ended := make(chan error, 1)
	go func() { _, err := r.Deploy(t.Context()); ended <- err }()
	<-entered
	_, err = x.launch(commitOf(t, x.SiteManager, "waits"))
	must(t, err)
	release()
	wantReason(t, <-ended, CINeedsOperator)
	if got := x.last(t); got.Reason != CINeedsOperator || got.State != "failed" {
		t.Fatalf("%+v", got)
	}
}

// A project without the complete vendor folder says so, and nothing starts.
func TestCIFilesWithoutVendor(t *testing.T) {
	x := newPushLab(t)
	_, err := x.receive(t, zipFiles(t, map[string]string{"composer.json": "{}", "composer.lock": "{}"})).Deploy(t.Context())
	wantReason(t, err, CIVendorMissing)
	_, err = x.receive(t, []byte("not a ZIP")).Deploy(t.Context())
	wantReason(t, err, CIArchiveRefused)
}

// A killed program leaves its folder without a lock. status knows at once, and
// the next request of any key removes it.
func TestCIFilesOfAKilledProgram(t *testing.T) {
	x := newPushLab(t)
	r := x.receive(t, x.zip(t, "two"))
	must(t, r.lock.Close())
	if got := x.last(t); got.State != "failed" || got.Reason != CIInterrupted {
		t.Fatalf("%+v", got)
	}
	next := x.receive(t, x.zip(t, "three"))
	if w := x.waiting(t); len(w) != 1 || !strings.HasSuffix(w[0], next.ID) || x.last(t).ID != next.ID {
		t.Fatal(w)
	}
	must(t, next.lock.Close())
	must(t, x.cleanFiles(t.Context()))
	if w := x.waiting(t); len(w) != 0 {
		t.Fatal("the hourly clean-up left", w)
	}
	// Those that wait stay.
	next = x.receive(t, x.zip(t, "four"))
	must(t, x.cleanFiles(t.Context()))
	if _, err := os.Stat(filepath.Join(next.dir, sentFile)); err != nil {
		t.Fatal(err)
	}
	must(t, next.close())
}

// CI hears a code and a fixed sentence for whatever happens.
func TestCIReasons(t *testing.T) {
	for code, text := range ciSentences {
		if code.Error() != string(code)+": "+text || strings.ContainsAny(text, "\n/") || !strings.HasSuffix(text, ".") {
			t.Error(code, text)
		}
	}
	if len(ciSentences) != 18 {
		t.Fatal(len(ciSentences))
	}
	for want, codes := range map[CIReason][]string{
		CIBusy: {"busy", "check_running", "check_limit"}, CITooLarge: {"too_large"}, CIDiskFull: {"disk_full"},
		CIVendorMissing: {"vendor_missing", "lock_missing"}, CIArchiveRefused: {"archive_refused", "wrong_size", "wrong_sum"},
		CIWrongKind: {"files_image", "files_type"}, CIOldRevision: {"prepared_changed"}, CICheckFailed: {"time_limit", "wrong_platform", "module_missing", "program_missing", "libc_missing", "packages_missing", "start_missing", "start_shell"},
		CINeedsOperator: {"helper_missing", "no_php_image", "files_upgrade", "invalid", "unavailable"},
	} {
		for _, code := range codes {
			if got := ciCode(&management.CheckRefusal{Code: code, Text: "/secret/path"}); got != want {
				t.Error(code, got)
			}
		}
	}
	secret := errors.New("open /srv/keelstead/key: DB_PASSWORD=x")
	if err := ciError(t.Context(), secret); err != CINeedsOperator {
		t.Fatal(err)
	}
	if err := ciError(t.Context(), admissionTimeout("backup")); err != CIBusy {
		t.Fatal(err)
	}
	if err := ciError(t.Context(), errors.Join(secret, inventory.CIStoppedKey)); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
}

// The page of a site from files has its own values and its own workflow.
func TestCIPageOfFiles(t *testing.T) {
	x := newPushLab(t)
	s := x.now()
	names := func(p management.CIAccess) (list []string) {
		for _, v := range p.Values {
			list = append(list, v.Name)
		}
		return list
	}
	p := x.ci.page(t, s)
	if p.Kind != "files" || p.Reason != "" || p.WorkflowReason != "" || p.Environment != x.domain || len(p.Files) != 0 || strings.Join(names(p), " ") != "DEPLOY_HOST DEPLOY_PORT DEPLOY_KEY DEPLOY_KNOWN_HOSTS" {
		t.Fatalf("%+v", p)
	}
	if p.Branch != "" || !strings.Contains(p.Workflow, "repository.default_branch)\n") {
		t.Fatal(p.Branch)
	}
	if p.WorkflowPath != ".github/workflows/keelstead-"+x.domain+".yml" || !strings.Contains(p.Workflow, "APP_DIR: '.'\n") || !strings.Contains(p.Workflow, "PHP_IMAGE: '"+s.Active.Image+"'") {
		t.Fatal(p.WorkflowPath, p.Workflow)
	}
	inRepository(t, p)
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main", Folder: "apps/shop"})
	if p = x.ci.page(t, s); !strings.Contains(p.Workflow, "APP_DIR: 'apps/shop'\n") {
		t.Fatal(p.Workflow)
	}
	if p.Branch != "main" || !strings.Contains(p.Workflow, "if: github.ref == 'refs/heads/main'\n") || !strings.Contains(p.Repository.Workflow, "if: github.ref == 'refs/heads/main'\n") {
		t.Fatal(p.Branch, p.Workflow)
	}
	// Such a name could leave its place in the workflow. The default branch must
	// not deploy instead of it.
	x.source(t, site.Source{Repository: "acme/shop", Branch: "it's", Folder: "apps/shop"})
	if p = x.ci.page(t, s); p.WorkflowReason != management.CIBranchName || p.Branch != "it's" || p.Workflow != "" || p.WorkflowPath != "" || p.Repository.Workflow != "" || p.Repository.WorkflowPath != "" || len(p.Values) != 4 {
		t.Fatalf("%+v", p)
	}
	x.source(t, site.Source{Repository: "acme/shop", Branch: "release+hotfix", Folder: "apps/shop"})
	if p = x.ci.page(t, s); p.WorkflowReason != "" || p.Branch != "release+hotfix" || !strings.Contains(p.Workflow, "if: github.ref == 'refs/heads/release+hotfix'\n") {
		t.Fatalf("%+v", p)
	}
	// This name would need quoting in a shell.
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main", Folder: "my shop"})
	if p = x.ci.page(t, s); p.Repository.Workflow != "" || p.Repository.WorkflowPath != "" || len(p.Repository.Values) != 4 || p.Workflow != "" || p.WorkflowPath != "" || p.WorkflowReason != management.CIProjectFolder {
		t.Fatalf("%+v", p)
	}
	_, err := x.Create(site.Spec{Domain: "new.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	if p = x.ci.page(t, x.ci.site(t, "new.test")); p.Kind != "files" || p.Reason != management.CINotOnline {
		t.Fatalf("%+v", p)
	}
}
