// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
)

type alertLab struct {
	*teamLab
	now  time.Time
	seen Seen
}

func newAlerts(t *testing.T) *alertLab {
	l := &alertLab{teamLab: newTeam(t), now: time.Now().Truncate(time.Second)}
	l.seen = Seen{Email: true, Slack: true, Events: map[string]bool{EventSite: true, EventMetric: true}, Muted: map[string]bool{}, Owners: l.host.owners}
	l.look()
	l.deliver("")
	return l
}

// look is one minute later and sees only these.
func (l *alertLab) look(list ...Finding) {
	l.t.Helper()
	l.now = l.now.Add(time.Minute)
	l.seen.At, l.seen.Findings = l.now, list
	must(l.t, l.queue.Observe(l.t.Context(), l.seen))
}

func (l *alertLab) down(site string) Finding {
	return Finding{Event: EventSite, Subject: site, Site: site, Name: "shop.test", State: Bad}
}

// waiting has what every recipient would get now, by email address or "slack".
func (l *alertLab) waiting() map[string][]string {
	l.t.Helper()
	out := map[string][]string{}
	for _, channel := range []string{EmailChannel, SlackChannel} {
		list, err := l.queue.Outgoing(l.t.Context(), channel, l.now)
		must(l.t, err)
		for _, o := range list {
			for _, n := range o.Notices {
				to := o.Email
				if channel == SlackChannel {
					to = channel
				}
				out[to] = append(out[to], strings.Trim(n.Phase+" "+n.Event+" "+n.Code, " "))
			}
		}
	}
	return out
}

func (l *alertLab) deliver(problem string) {
	l.t.Helper()
	for _, channel := range []string{EmailChannel, SlackChannel} {
		list, err := l.queue.Outgoing(l.t.Context(), channel, l.now)
		must(l.t, err)
		for _, o := range list {
			must(l.t, l.queue.Delivered(l.t.Context(), o, problem, l.now))
		}
	}
}

func (l *alertLab) want(who string, want ...string) {
	l.t.Helper()
	if got := l.waiting()[who]; !slices.Equal(got, want) {
		l.t.Fatalf("%s gets %q, want %q", who, got, want)
	}
}

func TestAlertOnceAtEachEnd(t *testing.T) {
	l := newAlerts(t)
	site := l.down(l.own)
	l.look(site)
	l.want(firstEmail, "began site")
	l.want(SlackChannel, "began site")
	l.deliver("")
	l.look(site)
	l.look(Finding{Event: EventSite, Subject: l.own, State: Unsure})
	l.want(firstEmail)
	// A reminder each day, and not earlier.
	l.now = l.now.Add(23 * time.Hour)
	l.look(site)
	l.want(firstEmail)
	l.now = l.now.Add(time.Hour)
	l.look(site)
	l.want(firstEmail, "still site")
	l.deliver("")
	site.State = Fine
	l.look(site)
	l.look(site)
	l.want(firstEmail, "over site")
	assertCount(t, l.s.db, 0, "alerts")
	l.deliver("")
	assertCount(t, l.s.db, 0, "notices")

	// What is gone or muted ends without a word. A source that could not be read
	// says nothing about it.
	site.State = Bad
	l.look(site)
	l.deliver("")
	l.seen.Events = map[string]bool{EventMetric: true}
	l.look()
	assertCount(t, l.s.db, 1, "alerts")
	l.seen.Events[EventSite] = true
	l.look()
	assertCount(t, l.s.db, 0, "alerts")
	l.want(firstEmail)
	site.Muted = true
	l.look(site)
	l.want(firstEmail)
	site.Muted = false
	l.look(site)
	l.want(firstEmail, "began site")
	// Without a service nothing stays.
	l.seen.Email, l.seen.Slack = false, false
	l.look(site)
	for _, table := range alertTableNames {
		assertCount(t, l.s.db, 0, table)
	}
}

func TestAlertRecipients(t *testing.T) {
	l := newAlerts(t)
	mine, all, other := l.join(RoleManager, l.own), l.join(RoleManager), l.join(RoleManager, l.foreign)
	user, viewer, quiet, disabled := l.join(RoleUser, l.own), l.join(RoleViewer), l.join(RoleAdministrator), l.join(RoleAdministrator)
	nobody := l.join(RoleAdministrator)
	for _, step := range []string{"UPDATE accounts SET notify=0 WHERE id='" + quiet.id + "'", "UPDATE accounts SET enabled=0 WHERE id='" + disabled.id + "'", "UPDATE accounts SET email='' WHERE id='" + nobody.id + "'"} {
		_, err := l.s.db.Exec(step)
		must(t, err)
	}
	l.look()
	l.deliver("")
	l.look(l.down(l.own), Finding{Event: EventMetric, Subject: "rule", Name: "load", State: Bad}, Finding{Event: EventMetric, Subject: "mail", State: Bad, NoSlack: true}, Finding{Event: EventMetric, Subject: "slack", State: Bad, NoEmail: true})
	got := l.waiting()
	want := map[string][]string{firstEmail: {"began site", "began metric", "began metric"}, "slack": {"began site", "began metric", "began metric"}, l.email(mine.id): {"began site"}, l.email(all.id): {"began site"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Fatal(got)
	}
	for _, v := range []visitor{other, user, viewer, quiet, disabled} {
		if email := l.email(v.id); got[email] != nil {
			t.Fatal(v.role, got[email])
		}
	}
	// Rights that end while a message waits end the message, too.
	must(t, l.s.changeAccount(t.Context(), l.first, Account{ID: mine.id, Name: "Somebody", Email: l.email(mine.id), Role: RoleManager, Sites: []string{l.foreign}, Enabled: true}))
	_, err := l.s.db.Exec("UPDATE accounts SET notify=0 WHERE id=?", all.id)
	must(t, err)
	got = l.waiting()
	if len(got) != 2 || got[firstEmail] == nil {
		t.Fatal(got)
	}
	_, told, err := l.s.alertState(t.Context())
	must(t, err)
	if len(told) != 3 || !told["rule"].Equal(l.now) {
		t.Fatal(told)
	}
}

// Fifty sites that fail at once are one message for each recipient.
func TestManyAlertsAreOneMessage(t *testing.T) {
	l := newAlerts(t)
	var list []Finding
	for i := range 50 {
		f := l.down(l.own)
		f.Subject = fmt.Sprint(i)
		list = append(list, f)
	}
	l.look(list...)
	for _, channel := range []string{EmailChannel, SlackChannel} {
		out, err := l.queue.Outgoing(t.Context(), channel, l.now)
		must(t, err)
		if len(out) != 1 || len(out[0].Notices) != 50 {
			t.Fatal(channel, len(out))
		}
	}
}

func TestAlertsAfterRestart(t *testing.T) {
	l := newAlerts(t)
	path := ""
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	restart := func() {
		t.Helper()
		// A killed agent closes nothing.
		q, err := Open(path, l.s.key, l.host)
		must(t, err)
		t.Cleanup(func() { q.Close() })
		l.queue, l.s = q, q.store
	}
	l.look(l.down(l.own))
	restart()
	l.look(l.down(l.own))
	l.want(firstEmail, "began site")
	// The agent ends after the service took the message and before this is saved:
	// the same message leaves again, with the same ID.
	first, err := l.queue.Outgoing(t.Context(), EmailChannel, l.now)
	must(t, err)
	restart()
	second, err := l.queue.Outgoing(t.Context(), EmailChannel, l.now)
	must(t, err)
	if len(first) != 1 || len(second) != 1 || first[0].ID != second[0].ID || len(first[0].ID) != 32 {
		t.Fatal(first, second)
	}
	must(t, l.queue.Delivered(t.Context(), second[0], "", l.now))
	restart()
	l.look(l.down(l.own))
	l.want(firstEmail)
	l.want(SlackChannel, "began site")
}

func TestAlertsThatDoNotArrive(t *testing.T) {
	l := newAlerts(t)
	l.look(l.down(l.own))
	start := l.now
	email := func() []Outgoing {
		t.Helper()
		list, err := l.queue.Outgoing(t.Context(), EmailChannel, l.now)
		must(t, err)
		return list
	}
	var tries []int
	for l.now.Sub(start) < 2*time.Hour {
		for _, o := range email() {
			tries = append(tries, int(l.now.Sub(start).Minutes()))
			must(t, l.queue.Delivered(t.Context(), o, "key_refused", l.now))
		}
		if f, _, err := l.s.alertState(t.Context()); err != nil || (f != nil) != (l.now.Sub(start) >= time.Hour) {
			t.Fatal(l.now.Sub(start), f, err)
		}
		l.now = l.now.Add(time.Minute)
	}
	if !slices.Equal(tries, []int{0, 1, 3, 7, 15, 25, 35, 45, 55, 60}) {
		t.Fatal(tries)
	}
	f, _, err := l.s.alertState(t.Context())
	must(t, err)
	if f.Channel != EmailChannel || f.Problem != "key_refused" {
		t.Fatal(f)
	}
	// Slack waited for none of this.
	l.want(SlackChannel, "began site")
	// The next message that arrives ends it.
	l.look(Finding{Event: EventSite, Subject: l.own, Site: l.own, State: Fine})
	l.deliver("")
	if f, _, err = l.s.alertState(t.Context()); err != nil || f != nil {
		t.Fatal(f, err)
	}
}

func TestAlertsFromTheAuditTrail(t *testing.T) {
	l := newAlerts(t)
	l.look()
	l.want(firstEmail)
	v := l.join(RoleViewer)
	l.look()
	l.want(firstEmail, "once account account.add")
	must(t, l.s.removeAccount(t.Context(), l.first, v.id))
	l.seen.Muted[EventAccount] = true
	l.look()
	l.seen.Muted[EventAccount] = false
	l.look()
	l.want(firstEmail, "once account account.add")
	l.deliver("")

	// Nine wrong passwords are nobody's business.
	for range wrongPasswords - 1 {
		must(t, denialAt(t.Context(), l.s.db, "login", l.now))
	}
	l.look()
	l.want(firstEmail)
	must(t, denialAt(t.Context(), l.s.db, "reauth_denied", l.now))
	l.look()
	l.want(firstEmail, "began passwords")
	l.deliver("")
	l.now = l.now.Add(30 * time.Minute)
	l.look()
	l.want(firstEmail)
	l.now = l.now.Add(30 * time.Minute)
	l.look()
	l.want(firstEmail, "over passwords")
}

func TestAlertTablesLayout(t *testing.T) {
	l := newAuth(t)
	must(t, checkedLayout(t.Context(), inspect.Queries(l.s.db), teamHash))
	for _, name := range alertTableNames {
		assertCount(t, l.s.db, 1, "sqlite_schema WHERE type='table' AND name=?", name)
	}
}

// A rollback that fails and a person who guesses, both through the dashboard.
func TestAlertsWithARealCause(t *testing.T) {
	l, h, r := actionLab(t)
	_, err := l.s.db.Exec("UPDATE accounts SET email=?", firstEmail)
	must(t, err)
	now := time.Now()
	look := func() []Outgoing {
		t.Helper()
		must(t, l.queue.Observe(t.Context(), Seen{At: now, Email: true, Owners: map[string]string{r.Target: "production"}}))
		list, err := l.queue.Outgoing(t.Context(), EmailChannel, now)
		must(t, err)
		return list
	}
	if list := look(); list != nil {
		t.Fatal(list)
	}
	l.check(r, "accepted")
	h.execute = func(_ context.Context, _ Job, _ Request, begin func() bool) Result {
		begin()
		return Result{Failed, "health_failed"}
	}
	run(t, l.queue)
	list := look()
	if len(list) != 1 || len(list[0].Notices) != 1 {
		t.Fatal(list)
	}
	if n := list[0].Notices[0]; n.Event != EventDeployment || n.Code != Failed || n.Site != "production" || n.Name == "" {
		t.Fatalf("%+v", n)
	}
	for range wrongPasswords {
		in := l.credentials()
		in.Email, in.Password = firstEmail, []byte("another long password")
		if code := l.handle(t.Context(), in).Code; code != "login" {
			t.Fatal(code)
		}
		l.at = l.at.Add(30 * time.Second)
		_, err = l.s.db.Exec("UPDATE accounts SET retry=0")
		must(t, err)
	}
	now = l.at
	if list = look(); len(list[0].Notices) != 2 || list[0].Notices[1].Event != EventPasswords {
		t.Fatal(list)
	}
}
