// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

// teamCI adds the keys of CI to the fake host: one for each site and copy.
type teamCI struct{ *teamHost }

func (h teamCI) ManagementCIAccess(context.Context, string) (management.CIAccess, error) {
	return management.CIAccess{}, errors.New("unused")
}
func (h teamCI) ManagementCIChange(context.Context, string, string, management.CIInput) error {
	return errors.New("unused")
}
func (h teamCI) ManagementCIKeys(context.Context) (management.CIKeyList, error) {
	var out management.CIKeyList
	for _, id := range slices.Sorted(maps.Keys(h.owners)) {
		out.Items = append(out.Items, management.SiteCIKey{EnvironmentID: id, Domain: "one.test"})
	}
	return out, nil
}

// past adds a finished job. An empty environment is a site that was never made.
func (l *teamLab) past(actor, op, environment string) string {
	l.t.Helper()
	id := uuid.NewString()
	binding, _ := json.Marshal(Binding{Server: "test", Environment: environment})
	_, err := l.s.db.Exec(`INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,finished,fingerprint)
 VALUES(?,?,?,'one.test','v0',1,?,0,'succeeded','done','2026-12-19T10:00:00.123Z','2026-12-19T10:00:01.123Z',x'00')`, id, op, actor, string(binding))
	must(l.t, err)
	return id
}

// Lists that mix sites show each person only what belongs to their sites. The
// number of all jobs must not tell more either.
func TestListsShowOwnSites(t *testing.T) {
	l := newTeam(t)
	l.queue.host = teamCI{l.host}
	one, all, none := l.join(RoleManager, l.own), l.join(RoleManager), l.join(RoleManager, uuid.NewString())
	jobs := map[string]string{
		"own":          l.past(l.first.id, "restart", l.own),
		"own copy":     l.past(all.id, "stage-launch", l.ownCopy),
		"own by root":  l.past(localActor, "deploy", l.own),
		"own by ci":    l.past(CIActor, "update", l.own),
		"foreign":      l.past(l.first.id, "restart", l.foreign),
		"foreign copy": l.past(localActor, "stage-launch", l.foreignCopy),
		// Somebody worked on the site before it was taken from them.
		"foreign, asked by one": l.past(one.id, "restart", l.foreign),
		"no site, asked by one": l.past(one.id, "setup", ""),
		"no site, asked by all": l.past(all.id, "setup", ""),
		"gone site":             l.past(l.first.id, "restart", uuid.NewString()),
		"server":                l.past(l.first.id, "host-backup", ""),
	}
	_, err := l.s.db.Exec("DELETE FROM audit")
	must(t, err)
	for _, target := range []string{l.own, l.ownCopy, l.foreign, l.foreignCopy, ""} {
		_, err := l.s.db.Exec("INSERT INTO audit(actor,event,target,outcome) VALUES('local-root','restart.accepted',?,'success')", target)
		must(t, err)
	}
	must(t, denialAt(t.Context(), l.s.db, "login", time.Now()))
	sessions := map[string]string{"one": l.signIn(one.id), "all": l.signIn(all.id), "none": l.signIn(none.id), "first": l.signIn(l.first.id)}
	copies := func(ids ...string) []string { return ids }
	for who, want := range map[string]struct{ jobs, sites []string }{
		"one":   {copies("own", "own copy", "own by root", "own by ci", "no site, asked by one"), copies(l.own, l.ownCopy)},
		"all":   {copies("own", "own copy", "own by root", "own by ci", "foreign", "foreign copy", "foreign, asked by one", "no site, asked by all"), copies(l.own, l.ownCopy, l.foreign, l.foreignCopy)},
		"none":  {nil, nil},
		"first": {slices.Collect(maps.Keys(jobs)), copies(l.own, l.ownCopy, l.foreign, l.foreignCopy)},
	} {
		read := func(action string) management.Response {
			r := l.ask(sessions[who], action, "")
			if r.Origin = ""; action == "jobs" {
				r.View = "all"
			}
			return l.check(r, action)
		}
		same := func(list string, got, want []string) {
			t.Helper()
			got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
			if !slices.Equal(got, want) {
				t.Errorf("%s, %s: got %v, want %v", who, list, got, want)
			}
		}
		var got []string
		page := read("jobs").Jobs
		for _, j := range page.Items {
			got = append(got, j.ID)
		}
		var ids []string
		for _, name := range want.jobs {
			ids = append(ids, jobs[name])
		}
		same("jobs", got, ids)
		if int(page.Total) != len(ids) {
			t.Errorf("%s: %d jobs in all, want %d", who, page.Total, len(ids))
		}
		for name, id := range jobs {
			expect := "not_found"
			if slices.Contains(want.jobs, name) {
				expect = ""
			}
			if code := l.admitted(sessions[who], "job", id); code != expect {
				t.Errorf("%s, job %q: %s", who, name, code)
			}
		}
		got = nil
		for _, s := range read("environments").Page.Items {
			got = append(got, s.ID)
		}
		same("sites", got, want.sites)
		got = nil
		for _, k := range read(management.CIKeysRead).CIKeys.Items {
			got = append(got, k.EnvironmentID)
		}
		same("keys", got, want.sites)
		if who != "first" { // The fake host has one release for everybody else.
			got = nil
			for _, r := range read("recent_releases").Recent.Items {
				got = append(got, r.EnvironmentID)
			}
			same("releases", got, want.sites)
		}
		got = nil
		for _, e := range read("audit").Audit.Items {
			if who == "first" && (e.Event == "denial" || !strings.HasPrefix(e.Event, "restart.")) {
				continue // The download below looks for these.
			}
			got = append(got, e.Event+" "+e.Target)
		}
		var events []string
		for _, id := range want.sites {
			events = append(events, "restart.accepted "+id)
		}
		if who == "first" { // Work on the server.
			events = append(events, "restart.accepted ")
		}
		same("audit", got, events)

		// The download has the same lines as the page.
		text := l.downloadAudit(sessions[who])
		for _, id := range []string{l.own, l.ownCopy, l.foreign, l.foreignCopy} {
			if strings.Contains(text, id) != slices.Contains(want.sites, id) {
				t.Errorf("%s: the download has the wrong sites", who)
			}
		}
		if strings.Contains(text, "denial") != (who == "first") || strings.Contains(text, "session.login") != (who == "first") {
			t.Errorf("%s: the download tells of others\n%s", who, text)
		}
	}
}

func (l *teamLab) downloadAudit(session string) string {
	l.t.Helper()
	r := l.ask(session, "export_preview", "")
	p := l.check(r, "audit_chunk").Export
	must(l.t, l.s.denied.flush(l.s.db))
	key := uuid.NewString()
	v := l.ask(session, "reauth", "")
	v.Key, v.Password = key, []byte(testPassword)
	v.Verification = &management.Verification{Environment: p.ID, Operation: "audit-export", Plan: p.Plan}
	l.check(v, "verified")
	r.Action, r.Target, r.Key, r.Cursor = "export_start", p.ID, key, p.Plan
	page := l.check(r, "audit_chunk").Export
	text := page.Text
	for r.Action, r.Target, r.Key = "export_page", "", ""; page.Cursor != ""; text += page.Text {
		r.Cursor = page.Cursor
		page = l.check(r, "audit_chunk").Export
	}
	if page.Sent != page.Total || int(page.Total) != strings.Count(text, "\n") {
		l.t.Fatalf("%d of %d", page.Sent, page.Total)
	}
	return text
}

// The pages of the site list stay full, whoever else has the sites between them.
func TestOwnSitesInPages(t *testing.T) {
	l := newTeam(t)
	own := []string{}
	l.host.owners = map[string]string{}
	for i := range 200 {
		id := uuid.NewString()
		l.host.owners[id] = id
		if i%3 == 0 {
			own = append(own, id)
		}
	}
	session := l.signIn(l.join(RoleViewer, own...).id)
	r := l.ask(session, "environments", "")
	r.Origin = ""
	var got []string
	for pages := 1; ; pages++ {
		page := l.check(r, "environments").Page
		for _, s := range page.Items {
			got = append(got, s.ID)
		}
		if page.NextCursor == "" {
			break
		}
		if len(page.Items) != pageSize {
			t.Fatal("a page with ", len(page.Items))
		}
		r.Cursor = page.NextCursor
	}
	slices.Sort(own)
	if !slices.Equal(got, own) {
		t.Fatalf("%d sites, want %d", len(got), len(own))
	}
}

// Only the person who asked for a job can cancel it, and a viewer reads no output
// of commands.
func TestJobOfAnotherPerson(t *testing.T) {
	l := newTeam(t)
	v, other := l.join(RoleUser, l.own), l.join(RoleManager, l.own)
	id := l.queueFor(v, "restart", l.own)
	cancel := func(who visitor) string {
		r := l.ask(l.signIn(who.id), "job_cancel", id)
		return l.handle(t.Context(), r).Code
	}
	for _, who := range []visitor{other, l.first} {
		r := l.ask(l.signIn(who.id), "job", id)
		r.Origin = ""
		if j := l.check(r, "job").Job; j.CanCancel {
			t.Fatal("offers what it refuses")
		}
		if code := cancel(who); code == "job_cancelled" || code == "cancelled" {
			t.Fatal(code)
		}
		state(t, l.queue, id, "queued")
	}
	r := l.ask(l.signIn(v.id), "job", id)
	r.Origin = ""
	if !l.check(r, "job").Job.CanCancel {
		t.Fatal("cannot cancel the own job")
	}
	cancel(v)
	state(t, l.queue, id, Cancelled)
}

// 20 people and 100 sites with their copies, and a full log of jobs. Every request
// asks for the rights again, so this has to be quick.
func TestManyAccountsAndSites(t *testing.T) {
	l := newTeam(t)
	l.queue.host = teamCI{l.host}
	l.host.owners = map[string]string{}
	var sites []string
	for range 100 {
		id := uuid.NewString()
		l.host.owners[id], l.host.owners[uuid.NewString()] = id, id
		sites = append(sites, id)
	}
	var session string
	for i := range 19 {
		v := l.join(RoleManager, sites[i:i+50]...)
		session = l.signIn(v.id)
	}
	tx, err := l.s.db.Begin()
	must(t, err)
	for i := range 20000 {
		_, err = tx.Exec(`INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,finished,fingerprint)
 VALUES(?,'restart','local-root','one.test','v0',1,?,0,'succeeded','done','2026-12-19T10:00:00.123Z','2026-12-19T10:00:01.123Z',x'00')`, uuid.NewString(), `{"Server":"test","Environment":"`+sites[i%100]+`"}`)
		must(t, err)
	}
	must(t, tx.Commit())
	slowest := map[string]time.Duration{}
	for range 5 {
		for _, action := range []string{"environments", "jobs", "audit", "recent_releases", management.CIKeysRead} {
			r := l.ask(session, action, "")
			if r.Origin = ""; action == "jobs" {
				r.View = "all"
			}
			begun := time.Now()
			res := l.check(r, action)
			slowest[action] = max(slowest[action], time.Since(begun))
			if action == "jobs" && res.Jobs.Total != 10000 {
				t.Fatal(res.Jobs.Total)
			}
		}
	}
	t.Log(slowest)
	for action, took := range slowest {
		if took > time.Second {
			t.Errorf("%s took %s", action, took)
		}
	}
}
