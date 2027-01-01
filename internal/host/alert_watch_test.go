// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/messages"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

// watchedServer has sites that a test takes down, a stand-in for every message
// service, and the real queue. Each round is one minute later.
type watchedServer struct {
	*testing.T
	SiteManager
	post   *testutil.Post
	watch  *alertWatch
	docker *testDocker
	queue  *agent.Queue
	key    []byte
	time   time.Time
	mu     sync.Mutex
	down   map[string]bool
	asked  map[string]int
	units  map[string]string
}

const alertEmail = "ada@example.com"

func newWatched(t *testing.T) *watchedServer {
	t.Helper()
	m, _ := newServer(t)
	w := &watchedServer{T: t, post: testutil.NewPost(t), time: time.Now().Truncate(time.Minute), down: map[string]bool{}, asked: map[string]int{}, units: map[string]string{}}
	web := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.asked[r.Host]++
		if w.down[r.Host] {
			out.WriteHeader(503)
		}
	}))
	t.Cleanup(web.Close)
	w.docker = &testDocker{port: uint16(web.Listener.Addr().(*net.TCPAddr).Port)}
	m.services = func() []Check { return nil }
	m.connect = func() (candidateEngine, error) { return w.docker, nil }
	w.SiteManager = m
	w.tools.messages = &messages.Sender{Brevo: w.post.URL + "/brevo", Resend: w.post.URL + "/resend", Postmark: w.post.URL + "/postmark", Slack: w.post.URL + "/slack/", Roots: w.post.Roots}
	command, network, folder := runCommand, networkCheck, scheduleDir
	t.Cleanup(func() { runCommand, networkCheck, scheduleDir = command, network, folder })
	scheduleDir = t.TempDir()
	networkCheck = func() error { return nil }
	runCommand = func(_ context.Context, _ string, units ...string) ([]byte, error) {
		var out strings.Builder
		for _, u := range units[3:] {
			state := w.units[u]
			if state == "" {
				state = "active"
			}
			fmt.Fprintf(&out, "Id=%s\nActiveState=%s\n\n", u, state)
		}
		return []byte(out.String()), nil
	}
	w.key = read(t, w.host.key())
	w.restart()
	t.Cleanup(func() { w.queue.Close() })
	db, err := sql.Open("sqlite", filepath.Join(w.host.data, "queue.db"))
	must(t, err)
	defer db.Close()
	_, err = db.Exec("INSERT INTO accounts(id,name,email,role,all_sites,salt,verifier) VALUES('ada','Ada',?,'administrator',1,zeroblob(16),zeroblob(32))", alertEmail)
	must(t, err)
	return w
}

// restart leaves the old agent behind as if it was killed.
func (w *watchedServer) restart() {
	w.Helper()
	old := w.queue
	q, err := agent.Open(filepath.Join(w.host.data, "queue.db"), w.key, w.SiteManager)
	must(w.T, err)
	w.queue, w.watch = q, w.newAlertWatch(q)
	w.watch.now = func() time.Time { return w.time }
	if old != nil {
		w.Cleanup(func() { old.Close() })
	}
}

func (w *watchedServer) services(kinds ...string) {
	w.Helper()
	for _, kind := range kinds {
		s, secret := inventory.MessageService{Kind: kind, Service: messages.Brevo, MessageSettings: inventory.MessageSettings{From: w.post.From}}, w.post.Key
		if kind == agent.SlackChannel {
			s, secret = inventory.MessageService{Kind: kind, Service: messages.Slack}, w.post.Hook()
		}
		must(w.T, w.atOnce(w.Context(), func(db *inventory.Store) error {
			return db.SaveMessageService(w.Context(), w.key, s, []byte(secret))
		}))
	}
}

// pass lets this many minutes go by.
func (w *watchedServer) pass(minutes int) {
	w.Helper()
	for range minutes {
		w.time = w.time.Add(time.Minute)
		must(w.T, w.watch.look(w.Context()))
		for _, channel := range []string{agent.EmailChannel, agent.SlackChannel} {
			must(w.T, w.watch.deliver(w.Context(), channel))
		}
	}
}

func (w *watchedServer) set(domain string, down bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down[domain] = down
}

// told are the subjects of the emails since the last call.
func (w *watchedServer) told(want ...string) []testutil.Letter {
	w.Helper()
	emails := w.post.Letters(messages.Brevo)
	w.post.Forget()
	ok := len(emails) == len(want)
	for i := range min(len(emails), len(want)) {
		ok = ok && strings.HasSuffix(emails[i].Subject, want[i])
	}
	if !ok {
		w.Fatalf("told %q, want %q", emails, want)
	}
	return emails
}

func TestSiteDownAndUp(t *testing.T) {
	w := newWatched(t)
	s := liveSite(t, w.SiteManager, "shop.test")
	// Without a service nobody is asked anything.
	asked := w.asked[s.Domain]
	w.pass(3)
	if w.asked[s.Domain] != asked {
		t.Fatal("asked for nobody")
	}
	w.services("email", "slack")
	w.pass(10)
	w.told()
	w.set(s.Domain, true)
	start := w.time
	for len(w.post.Letters("")) == 0 {
		w.pass(1)
	}
	if took := w.time.Sub(start); took < 2*time.Minute || took > 8*time.Minute {
		t.Fatal("told after", took)
	}
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 || !strings.Contains(slack[0].Text, "shop.test is down") {
		t.Fatal(slack)
	}
	text := w.told("shop.test is down. It did not answer three times")[0].Text
	for _, part := range []string{"Server: ", "shop.test", "Look at: shop.test → Logs", w.time.UTC().Format("2006-01-02 15:04") + " UTC"} {
		if !strings.Contains(text, part) {
			t.Error("missing", part, "in", text)
		}
	}
	w.pass(10)
	w.told()
	// The container is gone, which is still the same.
	w.docker.missing = true
	w.set(s.Domain, false)
	w.pass(6)
	w.told()
	w.docker.missing = false
	w.pass(6)
	w.told("shop.test is up again")

	// Two failures are not enough.
	w.docker.missing = true
	for asked := w.watch.sites.sites[s.ID].failed; asked < 2; asked = w.watch.sites.sites[s.ID].failed {
		w.pass(1)
	}
	w.docker.missing = false
	w.pass(10)
	w.told()
	// A site that somebody stops is not down, and neither is one being changed.
	must(t, w.Lifecycle(t.Context(), s.Domain, "stop", 1))
	w.pass(10)
	must(t, w.Lifecycle(t.Context(), s.Domain, "start", 1))
	w.pass(6)
	w.set(s.Domain, true)
	labSQL(t, w.SiteManager, "INSERT INTO jobs(id,operation,target,step) VALUES('now','site.activate','"+s.ID+"','switching')")
	w.pass(10)
	w.told()
	// A change that was cut off hides nothing for long.
	labSQL(t, w.SiteManager, "UPDATE jobs SET started_at=datetime('now','-2 hours') WHERE id='now'")
	w.pass(8)
	w.told("is down. It did not answer three times")
	// Off closes it without a word.
	must(t, w.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetSiteCheck(t.Context(), s.ID, 0) }))
	w.pass(6)
	w.told()
	asked = w.asked[s.Domain]
	w.pass(6)
	if w.asked[s.Domain] != asked {
		t.Fatal("asked a site that is off")
	}
}

func TestSiteIntervals(t *testing.T) {
	for every, want := range map[int64][]int64{1: {600, 601, 602, 603, 604}, 5: {600, 605, 610}, 15: {600, 615}} {
		var got []int64
		w := siteWatch{}
		for now := int64(600); len(got) < len(want); now++ {
			if w.due(now, every) {
				got = append(got, now)
				w.asked = now
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Error(every, got)
		}
	}
	// A minute that the agent missed is made up for.
	if !(siteWatch{asked: 604}).due(606, 5) || (siteWatch{asked: 606}).due(609, 5) || (siteWatch{}).due(7, 0) {
		t.Fatal("wrong minute")
	}
}

// A site that restarts again and again is down once.
func TestSiteGoesUpAndDown(t *testing.T) {
	w, told := siteWatch{}, ""
	for i, c := range "...xxx.x..xxxx...xx." {
		w = w.after(c == '.', int64(600+i))
		if s := w.state(); s == agent.Bad && !strings.HasSuffix(told, "down ") {
			told += "down "
		} else if s == agent.Fine && strings.HasSuffix(told, "down ") {
			told += "up "
		}
	}
	if told != "down up " {
		t.Fatal(told)
	}
}

func TestFiftySitesFailAtOnce(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	first := liveSite(t, w.SiteManager, "site-00.test")
	for i := 1; i < 50; i++ {
		liveSite(t, w.SiteManager, fmt.Sprintf("site-%02d.test", i))
	}
	w.pass(1)
	w.docker.missing = true
	w.pass(8)
	slack := w.post.Letters(messages.Slack)
	text := w.told(", and 49 more")[0].Text
	if len(slack) != 1 || strings.Count(text, " is down.") != 50 || !strings.Contains(text, first.Domain) || strings.Count(slack[0].Text, "Look at: ") != 50 {
		t.Fatal(len(slack), text)
	}
	w.docker.missing = false
	w.pass(8)
	w.told("site-00.test is up again, and 49 more")
}

func TestBackupAlerts(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	s := liveSite(t, w.SiteManager, "shop.test")
	w.pass(1)
	// A backup that fails on purpose, for the real reason of a full disk.
	if _, err := w.Backup(lowSpace(t.Context()), s.Domain, "test"); err == nil {
		t.Fatal("had room")
	}
	w.pass(3)
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 {
		t.Fatal(slack)
	}
	w.told("The backup of shop.test failed")
	r, err := w.Backup(t.Context(), s.Domain, "test")
	must(t, err)
	w.pass(3)
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 {
		t.Fatal(slack)
	}
	w.told("The backup of shop.test works again")

	// The copy has nowhere to go.
	if w.PushBackup(t.Context(), r.ID, "") == nil {
		t.Fatal("sent")
	}
	w.pass(2)
	w.told("The copy of the backup of shop.test to the place outside this server failed")
	_, err = w.track("offsite", r.ID, func() (Receipt, error) { return Receipt{ID: r.ID}, nil })
	must(t, err)
	w.pass(2)
	w.told("arrive outside this server again")

	if _, err = w.Backup(lowSpace(t.Context()), "", "test"); err == nil {
		t.Fatal("had room")
	}
	w.pass(1)
	w.told("The backup of the whole server failed")
}

// A copy that arrived at one destination says nothing about the others.
func TestCopyAlertsForEachDestination(t *testing.T) {
	of := func(archive string) string { return archive }
	copied := func(to, state string) Attempt {
		return Attempt{Kind: "offsite", Scope: "a", Destination: to, State: state}
	}
	known := map[string]bool{"": true, "one": true, "two": true}
	for name, tc := range map[string]struct {
		history []Attempt // The newest first.
		want    agent.FindingState
	}{
		"nothing":                      {nil, agent.Unsure},
		"one is fine":                  {[]Attempt{copied("one", "complete")}, agent.Fine},
		"the other failed before":      {[]Attempt{copied("one", "complete"), copied("two", "failed")}, agent.Bad},
		"the other works again":        {[]Attempt{copied("two", "complete"), copied("one", "complete"), copied("two", "failed")}, agent.Fine},
		"it failed at a removed place": {[]Attempt{copied("one", "complete"), copied("gone", "failed")}, agent.Fine},
		"only at a removed place":      {[]Attempt{copied("gone", "failed")}, agent.Unsure},
		"another site":                 {[]Attempt{{Kind: "offsite", Scope: "b", State: "failed"}}, agent.Unsure},
		"one that is still on its way": {[]Attempt{copied("one", "running"), copied("one", "failed")}, agent.Bad},
	} {
		if got := newestCopy(tc.history, "a", known, of).State; got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestMissedBackup(t *testing.T) {
	w := newWatched(t)
	s := liveSite(t, w.SiteManager, "shop.test")
	l := scheduledOn(t, w.SiteManager, s, s.ID, "02:00", 7)
	w.services("email")
	w.pass(1)
	w.told()
	// The timer never starts it.
	w.time = w.time.Add(36 * time.Hour)
	w.pass(3)
	w.told("The scheduled backup of shop.test is overdue")
	w.time = w.time.Add(24 * time.Hour)
	w.pass(1)
	w.told("Still not over: The scheduled backup of shop.test is overdue")
	run := w.StartScheduled(s.ServerID, s.ID)
	_, err := w.track("scheduled", s.ID, func() (Receipt, error) { return Receipt{ID: l.r.ID}, nil })
	must(t, err)
	must(t, run.End())
	w.time = time.Now()
	w.pass(1)
	w.told("There is a new backup of shop.test")
	// One that is off is not late.
	must(t, os.Remove(filepath.Join(scheduleDir, "timers.target.wants", timerFor(s.ServerID, s.ID).name(".timer"))))
	w.time = w.time.Add(60 * time.Hour)
	w.pass(1)
	w.told()
}

func TestServiceAlerts(t *testing.T) {
	w := newWatched(t)
	w.services("email")
	w.units["docker.service"] = "inactive"
	w.pass(1)
	w.units["docker.service"] = "active"
	w.units["keelstead-api.service"] = "inactive" // The dashboard is off on purpose.
	w.pass(3)
	w.told()
	w.units["caddy.service"], w.units["keelstead-api.service"] = "failed", "failed"
	w.pass(3)
	text := w.told("Caddy stopped with an error, and 1 more")[0].Text
	if !strings.Contains(text, "The dashboard stopped with an error.") {
		t.Fatal(text)
	}
	w.units = map[string]string{"caddy.service": "activating"}
	w.pass(3)
	w.told("The dashboard runs again")
	w.units = map[string]string{}
	networkCheck = func() error { return errors.New("open") }
	w.pass(3)
	w.told("Caddy runs again", "The network protection stopped")
}

func (w *watchedServer) sample(s metricSample) {
	w.Helper()
	s.Minute = w.time.Unix()/60 + 1
	must(w.T, writeSample(w.host.historyPath(), s))
	w.pass(1)
}

func TestValueAlerts(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	for _, a := range []inventory.MetricAlert{{Metric: "cpu", Threshold: 90, Email: true, Enabled: true}, {Metric: "load", Threshold: 2.5, Slack: true, Enabled: true}, {Metric: "memory", Threshold: 10, Email: true}} {
		must(t, w.atOnce(t.Context(), func(db *inventory.Store) error { return db.SaveMetricAlert(t.Context(), a) }))
	}
	quiet := metricSample{CPU: 1000, Memory: 5000, Disk: 7900, Load: 100}
	for range 6 {
		w.sample(quiet)
	}
	w.told()
	full := quiet
	full.Disk = 8000
	w.sample(full)
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 {
		t.Fatal(slack)
	}
	w.told("The disk is filling up. It is at 80% or more")
	w.sample(quiet) // Just below is not over yet.
	w.told()
	quiet.Disk = 5000
	w.sample(quiet)
	w.told("The disk is below 80% again")

	busy := quiet
	busy.CPU, busy.Load = 9500, 300
	for range 4 {
		w.sample(busy)
	}
	w.sample(quiet)
	for range 4 {
		w.sample(busy)
	}
	w.told()
	w.sample(busy)
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 || !strings.Contains(slack[0].Text, "The load average has been at 2.5 or more for five minutes.") || strings.Contains(slack[0].Text, "CPU") {
		t.Fatal(slack)
	}
	w.told("The CPU has been at 90% or more for five minutes")
	// A minute without a reading says nothing.
	busy.CPU, quiet.CPU = math.MaxUint16, 1000
	w.sample(busy)
	w.pass(3)
	w.told()
	for range 5 {
		w.sample(quiet)
	}
	w.told("The CPU is below 90% again")
	// The switch for the disk is for every alert about it.
	must(t, w.atOnce(t.Context(), func(db *inventory.Store) error { return db.MuteEvent(t.Context(), "disk", true) }))
	w.sample(full)
	w.told()
}

// certifiedRoutes shows a certificate that ends when a test says.
type certifiedRoutes struct {
	*routeLab
	status string
	end    time.Time
}

func (r *certifiedRoutes) NameCertificate(context.Context, site.Site, string) routing.Certificate {
	return routing.Certificate{Status: r.status, NotAfter: r.end}
}

func TestCertificateAlerts(t *testing.T) {
	w := newWatched(t)
	s := liveSite(t, w.SiteManager, "shop.test")
	r := &certifiedRoutes{&routeLab{testRoutes: w.router.(*testRoutes)}, "issued", w.time.Add(60 * 24 * time.Hour)}
	w.watch.m.router = r
	w.services("email")
	// Only a public site has a certificate that somebody has to care for.
	f, err := w.alertFacts(t.Context())
	must(t, err)
	if got := w.watch.m.certificateFindings(t.Context(), f, w.time); len(got) != 0 {
		t.Fatal(got)
	}
	f.sites[0].Mode = "public"
	for _, x := range []struct {
		status string
		days   int
		want   agent.FindingState
	}{{"issued", 60, agent.Fine}, {"issued", 5, agent.Fine}, {"expiring", 15, agent.Fine}, {"expiring", 13, agent.Bad}, {"renew_by_hand", 20, agent.Fine}, {"renew_by_hand", 14, agent.Bad}, {"invalid", -1, agent.Bad}, {"invalid", 30, agent.Unsure}} {
		r.status, r.end = x.status, w.time.Add(time.Duration(x.days)*24*time.Hour)
		got := w.watch.m.certificateFindings(t.Context(), f, w.time)
		if len(got) != 1 || got[0].State != x.want || got[0].Name != s.Domain || got[0].Site != s.ID {
			t.Error(x, got)
		}
	}
}

// The agent is killed after the service took the message and before that is
// written down. The one that gives way is "never twice": the same message comes
// again. Killed at any other moment, nothing comes twice and nothing is lost.
func TestRestartWhileSending(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	s := liveSite(t, w.SiteManager, "shop.test")
	w.pass(1)
	w.set(s.Domain, true)
	w.post.Set(messages.Brevo, testutil.PostSlow)
	ctx, kill := context.WithCancel(t.Context())
	for len(w.post.Letters(messages.Slack)) == 0 {
		w.time = w.time.Add(time.Minute)
		must(t, w.watch.look(ctx))
		must(t, w.watch.deliver(ctx, agent.SlackChannel))
	}
	// Slack has it while the email still waits for an answer.
	ended := make(chan error)
	go func() { ended <- w.watch.deliver(ctx, agent.EmailChannel) }()
	for w.post.Tries(messages.Brevo) == 0 {
		time.Sleep(time.Millisecond)
	}
	before := time.Now()
	kill()
	if err := <-ended; !errors.Is(err, context.Canceled) || time.Since(before) > 2*time.Second {
		t.Fatal(err, time.Since(before))
	}
	w.post.Set(messages.Brevo, "")
	w.restart()
	w.pass(10)
	if slack := w.post.Letters(messages.Slack); len(slack) != 1 {
		t.Fatal(slack)
	}
	w.told("shop.test is down. It did not answer three times")
	w.set(s.Domain, false)
	w.restart()
	w.pass(6)
	w.told("shop.test is up again")
}

// run ends with the agent, also while every service hangs.
func TestAlertWatchEnds(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	w.units["caddy.service"] = "failed"
	w.pass(1)
	for _, service := range []string{messages.Brevo, messages.Slack} {
		w.post.Set(service, testutil.PostSlow)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.watch.run(ctx) }()
	for w.post.Tries(messages.Brevo) == 0 || w.post.Tries(messages.Slack) == 0 {
		time.Sleep(time.Millisecond)
	}
	// Nobody holds the inventory or the queue meanwhile.
	short, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	must(t, w.atOnce(short, func(db *inventory.Store) error { return db.MuteEvent(short, "copy", true) }))
	_, err := w.queue.Outgoing(short, agent.EmailChannel, w.time)
	must(t, err)
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still sending")
	}
}

// Nothing that Keelstead keeps secret is in any text, in the queue or in an
// error, even if a service repeats the key it was given.
func TestAlertsHaveNoSecret(t *testing.T) {
	w := newWatched(t)
	w.services("email", "slack")
	s := liveSite(t, w.SiteManager, "shop.test")
	const setting = "a-value-of-the-site"
	_, err := w.ChangeSettings(s.Domain, map[string]site.Setting{"API_KEY": {Secret: true, Value: setting}})
	must(t, err)
	w.pass(1)
	w.set(s.Domain, true)
	w.units["caddy.service"] = "failed"
	if _, err = w.Backup(lowSpace(t.Context()), s.Domain, "test"); err == nil {
		t.Fatal("had room")
	}
	w.pass(8)
	texts := strings.Join(w.post.Texts(), "\n")
	if !strings.Contains(texts, "is down") || !strings.Contains(texts, "failed") {
		t.Fatal(texts)
	}
	good := w.post.Key
	w.post.Key = "another"
	w.set(s.Domain, false)
	w.pass(70) // Every try is refused, and the service says the key back.
	queue := read(t, filepath.Join(w.host.data, "queue.db"))
	if !bytes.Contains(queue, []byte("key_refused")) {
		t.Fatal("no reason kept")
	}
	for _, secret := range []string{good, w.post.Hook(), "hooks.slack.com", setting} {
		if strings.Contains(texts, secret) || bytes.Contains(queue, []byte(secret)) || bytes.Contains(read(t, w.host.database()), []byte(secret)) {
			t.Error("found", secret)
		}
	}
	if m := regexp.MustCompile(`(?i)http|panic|error:`).FindString(texts); m != "" {
		t.Error("a log line in", texts)
	}
}
