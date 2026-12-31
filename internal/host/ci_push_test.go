// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const thirdDigest = "sha256:" + "9999999999999999999999999999999999999999999999999999999999999999"

// heard collects what CI prints.
func heard(ctx context.Context) (context.Context, *[]string) {
	var lines []string
	return WithPushReport(ctx, func(line string) { lines = append(lines, line) }), &lines
}

func short(t *testing.T, v *time.Duration, d time.Duration) {
	was := *v
	*v = d
	t.Cleanup(func() { *v = was })
}

// The files of CI go online, and CI hears each step.
func TestPushFromStartToEnd(t *testing.T) {
	x := newPushLab(t)
	_, err := x.receive(t, x.zip(t, "one of ci")).Deploy(t.Context()) // With the PHP image of this release.
	must(t, err)
	before, data := x.now(), x.zip(t, "two")
	r := x.receive(t, data)
	ctx, lines := heard(t.Context())
	out, err := r.Deploy(ctx)
	must(t, err)
	s := x.now()
	if s.Revision != before.Revision+1 || out.Revision != s.Revision || out.Job != s.Active.ID || out.SHA256 != sumOf(data) || out.Commit != strings.Repeat("c", 40) || out.Domain != s.Domain || out.Last != nil {
		t.Fatalf("%+v", out)
	}
	if got := x.last(t); got.ID != r.ID || got.State != "done" || got.Job != s.Active.ID || got.Reason != "" {
		t.Fatalf("%+v", got)
	}
	if len(x.waiting(t)) != 0 {
		t.Fatal(x.waiting(t))
	}
	want := []string{"Starts the new version. The earlier one stays online.", "The new version passed its checks.", "The new version is online."}
	if !slices.Equal(*lines, want) {
		t.Fatal(*lines)
	}
}

// CI hears the notices of the check and of another PHP image as codes. Neither
// stops it.
func TestPushPrintsNotices(t *testing.T) {
	x := newPushLab(t)
	list := x.tools.images()
	for i := range list {
		repository, _, _ := strings.Cut(list[i].Image, "@")
		list[i].Image = repository + "@" + thirdDigest
	}
	x.tools.images = func() []engine.OwnImage { return list }
	withAgent(t, &x.SiteManager)
	data := zipFiles(t, map[string]string{"public/index.php": "two", ".env": "SECRET=x", "storage/app/a": "a", "bootstrap/cache/b": "b"})
	ctx, lines := heard(t.Context())
	_, err := x.receive(t, data).Deploy(ctx)
	must(t, err)
	all := strings.Join(*lines, "\n")
	if !strings.Contains(all, "newer_php_image") || !strings.Contains(all, "The check found: ") || strings.Contains(all, "SECRET") || strings.Contains(all, ".env") {
		t.Fatal(all)
	}
	if !strings.HasSuffix(x.now().Active.Image, thirdDigest) {
		t.Fatal(x.now().Active.Image)
	}
}

// Without the agent nothing changes, now or later.
func TestPushWithoutAgent(t *testing.T) {
	x := newPushLab(t)
	short(t, &ciHandOver, 100*time.Millisecond)
	calls := 0
	x.tools.agent = func(in agent.Message) (agent.Reply, error) {
		if in.Action == "ci" {
			calls++
		}
		return agent.Reply{}, errors.New("no such file")
	}
	before := x.now()
	r := x.receive(t, x.zip(t, "two"))
	_, err := r.Deploy(t.Context())
	wantReason(t, err, CINeedsOperator)
	if got := x.last(t); calls < 2 || got.State != "failed" || got.Reason != CINeedsOperator || x.now().Active.ID != before.Active.ID || len(x.waiting(t)) != 0 {
		t.Fatalf("%d %+v", calls, got)
	}
	// It may have heard it all the same. Its job may not begin any more.
	if _, _, err = x.BindPush(t.Context(), r.ID, agent.CIDeployment{Site: x.g.SiteID, Key: x.g.Actor, Files: r.ID}); err != agent.Refusal("not_found") {
		t.Fatal(err)
	}
}

// The agent can be starting again, and its answer can get lost.
func TestPushWaitsForAgent(t *testing.T) {
	x := newPushLab(t)
	works, calls := x.tools.agent, 0
	x.tools.agent = func(in agent.Message) (agent.Reply, error) {
		if in.Action != "ci" {
			return works(in)
		}
		switch calls++; calls {
		case 1:
			return agent.Reply{}, errors.New("no such file")
		case 2:
			return agent.Reply{}, agent.Answer("agent_stopping")
		case 3:
			_, _ = works(in)
			return agent.Reply{}, errors.New("connection reset")
		}
		return works(in)
	}
	out, err := x.receive(t, x.zip(t, "two")).Deploy(t.Context())
	if err != nil || calls != 4 || out.Revision != 2 || x.now().Revision != 2 {
		t.Fatal(out, err, calls)
	}
}

func TestPushRefusedByAgent(t *testing.T) {
	x := newPushLab(t)
	for code, want := range map[string]CIReason{"change_pending": CIBusy, "stale_plan": CIOldRevision, "review_hold": CINeedsOperator, "dispatch_paused": CINeedsOperator, "some long text": CINeedsOperator} {
		calls := 0
		x.tools.agent = func(agent.Message) (agent.Reply, error) { calls++; return agent.Reply{}, agent.Answer(code) }
		ctx, lines := heard(t.Context())
		r := x.receive(t, x.zip(t, code))
		_, err := r.Deploy(ctx)
		wantReason(t, err, want)
		v := sentBy(t, x.SiteManager, r.ID)
		exact := code
		if strings.Contains(code, " ") {
			exact = "unavailable"
		}
		if calls != 1 || v.Code != exact || v.Reason != string(want) || !slices.Contains(*lines, "The exact reason is "+exact+".") {
			t.Fatal(calls, v, *lines)
		}
	}
}

// pushQueue stands for an agent that holds its jobs.
type pushQueue struct{ job agent.Job }

func (q *pushQueue) call(in agent.Message) (agent.Reply, error) {
	if in.Action == "ci" {
		q.job = agent.Job{ID: in.ID, State: "queued"}
	}
	if in.ID != q.job.ID {
		return agent.Reply{}, agent.UnknownJob
	}
	j := q.job
	return agent.Reply{Job: &j}, nil
}

// A job outlives its workflow, whether that waited for an hour or was ended.
func TestPushOutlivesItsWorkflow(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		x := newPushLab(t)
		short(t, &ciFollow, 200*time.Millisecond)
		q := &pushQueue{}
		x.tools.agent = q.call
		ctx, cancel := context.WithCancel(t.Context())
		if stopped {
			ciFollow = time.Minute
			time.AfterFunc(2*time.Second, cancel)
		}
		r := x.receive(t, x.zip(t, "two"))
		_, err := r.Deploy(ctx)
		cancel()
		wantReason(t, err, CIStillRunning)
		if got := x.last(t); got.ID != r.ID || got.State != "running" || got.Reason != "" {
			t.Fatalf("%+v", got)
		}
		// Nobody can send anything else meanwhile, with any key.
		data := x.zip(t, "three")
		_, err = x.ReceiveCI(t.Context(), x.g, x.request(data), bytes.NewReader(data))
		wantReason(t, err, CIBusy)
		g := x.ci.grant(t, x.now())
		_, err = x.ReceiveCI(t.Context(), g, x.request(data), bytes.NewReader(data))
		wantReason(t, err, CIBusy)
		if len(x.waiting(t)) != 0 {
			t.Fatal(x.waiting(t))
		}
		// An unreachable agent says nothing about the job.
		x.tools.agent = func(agent.Message) (agent.Reply, error) { return agent.Reply{}, errors.New("no such file") }
		if got := x.last(t); got.State != "running" {
			t.Fatalf("%+v", got)
		}
		x.tools.agent = q.call
		// Whoever cancels it by hand on the server leaves no other record.
		q.job.State, q.job.Finished, q.job.Result = agent.Cancelled, "now", "cancelled before execution"
		if stopped {
			q.job.ID = "" // Or the queue was replaced.
		}
		want := CINeedsOperator
		if stopped {
			want = CIInterrupted
		}
		if got := x.last(t); got.State != "failed" || got.Reason != want || got.Message == "" {
			t.Fatalf("%+v", got)
		}
		r = x.receive(t, data)
		must(t, r.close())
	}
}

// Two pushes at the same moment: one version, and the other one hears busy or
// old_revision, never anything else.
func TestTwoPushesAtOnce(t *testing.T) {
	x := newPushLab(t)
	other := x.ci.grant(t, x.now())
	a := x.receive(t, x.zip(t, "a"))
	data := x.zip(t, "b")
	_, err := x.ReceiveCI(t.Context(), x.g, x.request(data), bytes.NewReader(data))
	wantReason(t, err, CIBusy) // The same key.
	b, err := x.ReceiveCI(t.Context(), other, x.request(data), bytes.NewReader(data))
	must(t, err)
	ended := make(chan error, 2)
	for _, r := range []*CIReceived{a, b} {
		go func() { _, err := r.Deploy(t.Context()); ended <- err }()
	}
	one, two := <-ended, <-ended
	if one != nil {
		one, two = two, one
	}
	if one != nil || two != CIBusy && two != CIOldRevision || x.now().Revision != 2 {
		t.Fatal(one, two, x.now().Revision)
	}
}

// A change of the dashboard and one of CI never wait for each other: the second
// one is refused while the first one is not over.
func TestPushBesideDashboard(t *testing.T) {
	x := newJobLab(t)
	withAgent(t, &x.SiteManager)
	entered, release := make(chan bool), make(chan bool)
	x.docker.deploy.did = func(line string) engine.CommandResult {
		if line == migrateLine {
			entered <- true
			<-release
		}
		return ended(0)
	}
	pushed := make(chan error, 1)
	ctx, lines := heard(t.Context())
	s := x.now()
	go func() {
		_, err := x.DeployCI(ctx, x.g, s.Repository+"@"+secondDigest, s.Revision)
		pushed <- err
	}()
	<-entered
	if status, err := x.CIStatus(x.g); err != nil || status.Last == nil || status.Last.State != "running" || status.Last.Image != s.Repository+"@"+secondDigest || status.Revision != s.Revision {
		t.Fatalf("%+v %v", status, err)
	}
	// The job shows its stages from the start, though nobody chose them.
	stages := func(id, state string) (out string) {
		list, _, _, err := x.ManagementUpdate(t.Context(), id, management.Selection{}, state, "")
		must(t, err)
		for _, v := range list {
			out += v.ID + " " + v.State + ", "
		}
		return out
	}
	if got := stages(x.status(t).ID, "background"); got != "backup done, download done, test done, migrate running, switch pending, " {
		t.Fatal(got)
	}
	// CI again, with another key.
	_, err := x.DeployCI(t.Context(), x.ci.grant(t, s), s.Repository+"@"+thirdDigest, s.Revision)
	wantReason(t, err, CIBusy)
	// The CLI of the server sees an open version too.
	if _, err = x.Launch(t.Context(), s.Domain, s.Repository+"@"+thirdDigest, s.Revision); err == nil {
		t.Fatal("another version beside it")
	}
	close(release)
	must(t, <-pushed)
	want := []string{"Makes a backup.", "The backup is complete.", "Starts the new version. The earlier one stays online.", "The new version passed its checks.",
		"Command 1 of 3 finished.", "Command 2 of 3 finished.", "Command 3 of 3 finished.", "The new version is online."}
	if !slices.Equal(*lines, want) {
		t.Fatal(*lines)
	}
	if now := x.now(); now.Revision != 2 || !strings.HasSuffix(now.Active.Image, secondDigest) {
		t.Fatal(now)
	}
	// Exactly this once more: the switch does not count as the second press.
	s = x.now()
	x.docker.deploy.did = nil
	ctx, lines = heard(t.Context())
	_, err = x.DeployCI(ctx, x.g, s.Active.Image, s.Revision)
	wantReason(t, err, CINeedsOperator)
	if !slices.Equal(*lines, []string{"The exact reason is commands_finished."}) || x.now().Revision != s.Revision {
		t.Fatal(*lines)
	}
}

func (x *jobLab) status(t *testing.T) *CILastFiles {
	t.Helper()
	r, err := x.CIStatus(x.g)
	must(t, err)
	return r.Last
}

// Before its job starts, a push shows the stages that it will have.
func TestPushStagesAhead(t *testing.T) {
	for on, want := range map[bool]string{true: "backup pending, download pending, test pending, migrate pending, switch pending", false: "backup skipped, download pending, test pending, switch pending"} {
		x := newJobLab(t)
		x.allow(on)
		j, _ := x.job(secondDigest)
		list, _, _, err := x.ManagementUpdate(t.Context(), j.ID, management.Selection{}, "queued", "")
		must(t, err)
		var got []string
		for _, v := range list {
			got = append(got, v.ID+" "+v.State)
		}
		if strings.Join(got, ", ") != want {
			t.Error(on, got)
		}
	}
}

// Without the switch, an image goes online as it always did, without the agent.
func TestImagesWithoutTheSwitch(t *testing.T) {
	x := newJobLab(t)
	x.allow(false)
	x.tools.agent = func(agent.Message) (agent.Reply, error) {
		t.Error("asked the agent")
		return agent.Reply{}, errors.New("no")
	}
	s := x.now()
	out, err := x.DeployCI(t.Context(), x.g, s.Repository+"@"+secondDigest, s.Revision)
	if err != nil || out.Revision != 2 || out.Commands != management.CISkipped || len(x.docker.deploy.started) != 0 {
		t.Fatal(out, err)
	}
	if status, err := x.CIStatus(x.g); err != nil || status.Last != nil {
		t.Fatalf("%+v %v", status, err)
	}
	// With it, everything that needs no job is refused before one is made.
	x.allow(true)
	for want, try := range map[CIReason]func(site.Site) error{
		CIOldRevision: func(s site.Site) error {
			_, err := x.DeployCI(t.Context(), x.g, s.Active.Image, s.Revision-1)
			return err
		},
		CIBusy: func(s site.Site) error {
			r, err := x.openSending(t.Context(), x.g, CIRequest{})
			must(t, err)
			defer r.close()
			_, err = x.DeployCI(t.Context(), x.g, s.Active.Image, s.Revision)
			return err
		},
	} {
		wantReason(t, try(x.now()), want)
	}
	wrong := x.g
	wrong.Mode = "public"
	if _, err = x.DeployCI(t.Context(), wrong, s.Repository+"@"+thirdDigest, 2); err == nil || !strings.Contains(err.Error(), "grant does not match") {
		t.Fatal(err)
	}
	// A second image of the same key must not take the place of a running job.
	short(t, &ciFollow, 200*time.Millisecond)
	q := &pushQueue{}
	x.tools.agent = q.call
	_, err = x.DeployCI(t.Context(), x.g, s.Repository+"@"+thirdDigest, 2)
	wantReason(t, err, CIStillRunning)
	first := x.newest()
	_, err = x.DeployCI(t.Context(), x.g, s.Repository+"@"+updateDigest, 2)
	wantReason(t, err, CIBusy)
	if x.newest() != first || sentBy(t, x.SiteManager, first).State != inventory.CIFilesRunning {
		t.Fatal("lost the running job")
	}
	x.stopKey()
	if _, err = x.DeployCI(t.Context(), x.g, s.Repository+"@"+thirdDigest, 2); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
}

// The line of a partial backup has its code and no path.
func TestPushNamesAPartialBackup(t *testing.T) {
	x := newJobLab(t)
	j, r := x.job(secondDigest)
	if out := x.execute(j, r); out.State != agent.Success {
		t.Fatal(out)
	}
	list := attemptsOf(t, x.SiteManager, j.ID)
	receipt, err := x.readReceipt(list[0].Archive)
	must(t, err)
	if slices.ContainsFunc(x.pushSteps(t.Context(), j.ID), func(l string) bool { return strings.Contains(l, "partial_backup") }) {
		t.Fatal("complete")
	}
	receipt.Kept = []KeptWarning{{Site: x.first.Domain, KeptFolder: backup.KeptFolder{Path: "storage/secret", Count: 1}}}
	raw, err := json.Marshal(receipt)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(x.host.backups(), receipt.ID, "receipt.json"), raw, 0600))
	lines := x.pushSteps(t.Context(), j.ID)
	if !slices.Contains(lines, "The backup lacks some files: partial_backup.") || strings.Contains(strings.Join(lines, " "), "secret") {
		t.Fatal(lines)
	}
}
