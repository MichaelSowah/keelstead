// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const appPassword = "database-app-password"

// opens answers as the database server does for a password or its verifier.
func opens(stored, password string) bool {
	rest, ok := strings.CutPrefix(stored, "SCRAM-SHA-256$4096:")
	if !ok {
		return stored != "" && stored == password
	}
	salt, rest, _ := strings.Cut(rest, "$")
	want, _, _ := strings.Cut(rest, ":")
	raw, _ := base64.StdEncoding.DecodeString(salt)
	key, _ := pbkdf2.Key(sha256.New, password, raw, 4096, 32)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("Client Key"))
	sum := sha256.Sum256(mac.Sum(nil))
	return base64.StdEncoding.EncodeToString(sum[:]) == want
}

// serving fails unless every running copy of the site can open the database.
// It returns the logins they use.
func (h *setupHost) serving(t *testing.T) []string {
	t.Helper()
	used := map[string]bool{}
	web := false
	for name, values := range h.docker.running {
		env := site.Environment{Values: values}
		user, pw := envValue(t, env, "PGUSER"), envValue(t, env, "PGPASSWORD")
		if !opens(h.pg.logins[user], pw) || envValue(t, env, "DB_USERNAME") != user || envValue(t, env, "DB_PASSWORD") != pw {
			t.Errorf("%s cannot open the database as %s", name, user)
		}
		used[user] = true
		web = web || strings.HasPrefix(name, "web ")
	}
	if !web {
		t.Error("the site is not running")
	}
	return slices.Sorted(maps.Keys(used))
}

func (h *setupHost) watchLogins(t *testing.T) {
	h.pg.ends = func(login string) {
		for name, values := range h.docker.running {
			if envValue(t, site.Environment{Values: values}, "PGUSER") == login {
				t.Errorf("ended %s while %s used it", login, name)
			}
		}
	}
}

func TestApplicationPassword(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.watchLogins(t)
	old := h.password(t, s, false)
	if got := h.serving(t); !slices.Equal(got, []string{"store_app"}) || len(h.docker.running) != 4 {
		t.Fatal(got, len(h.docker.running))
	}
	// Saved for later. Changing the password must not switch it on.
	_, e := h.ChangeSettings(s.Domain, map[string]site.Setting{"LATER": {Value: "1"}})
	must(t, e)
	in := management.Selection{Database: "store"}
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, appPassword, in)
	must(t, e)
	if p.Database != "store" || p.DatabaseUser != "store_app" || p.Continuing {
		t.Fatalf("%+v", p)
	}
	j, out := h.user(t, s, appPassword, in)
	if out != labDone || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	next := h.password(t, s, false)
	if next == old || len(next) < 32 || h.pg.logins["store_app"] != next {
		t.Fatal("not a new password")
	}
	if got := h.serving(t); !slices.Equal(got, []string{"store_app"}) || len(h.docker.running) != 4 || len(h.pg.users) != 0 {
		t.Fatal(got, h.pg.users)
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	if after.Revision != s.Revision+2 || after.Active.Config != s.Active.Config || after.Config != s.Config+1 || after.Candidate.Open() {
		t.Fatalf("%+v", after)
	}
	if got := h.logins(t, after); len(got) != 2 || got[1] != "store_app application ready system" {
		t.Fatal(got)
	}
	// Once more, now from the terminal.
	must(t, h.ChangeApplicationPassword(t.Context(), s.Domain, "store"))
	if h.password(t, s, false) == next || len(h.pg.users) != 0 {
		t.Fatal("not changed again")
	}
	h.serving(t)
	// Only an application with the rights of the owner could have changed this.
	h.pg.logins["store_owner"] = "of the application"
	must(t, h.ChangeApplicationPassword(t.Context(), s.Domain, "store"))
	if h.pg.logins["store_owner"] != "of the application" {
		t.Fatal("ended the migration login")
	}
}

// The application of a finished image is the owner, and can give it another
// password. A new one for the application ends that as well.
func TestApplicationPasswordOfOwner(t *testing.T) {
	h := emptyBoxLab(t)
	h.id = uuid.NewString()
	form := imageForm()
	form.Database = true
	if _, out := h.run(t, h.id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.now(t)
	if !s.Database.Owns || s.Database.MySQL() {
		t.Fatalf("%+v", s.Database)
	}
	owner := s.Database.Role(true)
	h.pg.logins[owner] = "of the application"
	must(t, h.ChangeApplicationPassword(t.Context(), s.Domain, s.Database.Name))
	if h.pg.logins[owner] != h.password(t, s, true) {
		t.Fatal("the application still has the login of the owner")
	}
}

func TestApplicationPasswordRefusals(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	ask := func(h *setupHost, s site.Site, database, want string) {
		t.Helper()
		_, _, e := h.ManagementDeployment(t.Context(), s.ID, appPassword, management.Selection{Database: database})
		if want == "" && e != nil || want != "" && !errors.Is(e, agent.Refusal(want)) {
			t.Error(want, e)
		}
	}
	ask(h, s, "none", "not_found")
	ask(h, s, "store", "")
	must(t, h.Lifecycle(t.Context(), s.Domain, "stop", s.Revision))
	// A stopped copy keeps the values it was made with.
	ask(h, s, "store", "site_stopped")
	old := setupHostLab(t, 29)
	s = old.laravel(t)
	ask(old, s, s.Database.Name, "database_upgrade")
}

// The new copy does not start. Visitors stay on the old one with the old
// password, and the same request continues later.
func TestApplicationPasswordRestartFails(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.watchLogins(t)
	in := management.Selection{Database: "store"}
	h.docker.starting = func() error { return errors.New("exec format error") }
	j, out := h.user(t, s, appPassword, in)
	if out != (agent.Result{State: agent.Failed, Info: "restart_failed"}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	if after.Revision != s.Revision || after.Active.ID != s.Active.ID || after.Candidate.Open() {
		t.Fatalf("%+v", after)
	}
	if got := h.serving(t); !slices.Equal(got, []string{"store_app"}) {
		t.Fatal(got)
	}
	if got := h.logins(t, s); got[1] != "store_app application incomplete password system" {
		t.Fatal(got)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return db.BackupReady("") }))
	h.docker.starting = nil
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, appPassword, in)
	must(t, e)
	if !p.Continuing {
		t.Error("did not say that it continues")
	}
	if _, out = h.user(t, s, appPassword, in); out != labDone {
		t.Fatal(out)
	}
	h.serving(t)
}

// The agent dies at every step in turn. Every copy that runs can still open
// the database, and the same request finishes the change.
func TestApplicationPasswordCrash(t *testing.T) {
	finished := false
	states := map[string]int{}
	for n := 1; !finished; n++ {
		if n > 60 {
			t.Fatal("never finished")
		}
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			h := setupHostLab(t, 30)
			s := h.laravel(t)
			h.watchLogins(t)
			in := management.Selection{Database: "store"}
			left := n
			hit := func() {
				if left--; left == 0 {
					panic("the agent died")
				}
			}
			h.docker.crash, h.pg.did, h.pg.fail = hit, hit, func() error { hit(); return nil }
			j, r := reviewDeployment(t, h.SiteManager, s, appPassword, in)
			func() {
				defer func() { _ = recover() }()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			finished = left > 0
			h.docker.crash, h.pg.did, h.pg.fail = nil, nil, nil
			got := h.Recover(j)
			if again := h.Recover(j); again != got {
				t.Fatal("changed its mind", got, again)
			}
			states[got.State+" "+got.Info]++
			if finished {
				if got != labDone {
					t.Fatal(got)
				}
				return
			}
			h.serving(t)
			after, e := h.recorded(s.Domain)
			must(t, e)
			if after.Candidate.Open() {
				t.Fatal("left a private copy")
			}
			// Somebody restarts the site before the change is continued.
			must(t, h.Lifecycle(t.Context(), s.Domain, "restart", 0))
			h.serving(t)
			after, e = h.recorded(s.Domain)
			must(t, e)
			if got != labDone {
				if _, out := h.user(t, after, appPassword, in); out != labDone {
					t.Fatal(out)
				}
			}
			if used := h.serving(t); !slices.Equal(used, []string{"store_app"}) || len(h.pg.users) != 0 || len(h.docker.running) != 4 {
				t.Fatal(used, h.pg.users, len(h.docker.running))
			}
		})
	}
	t.Log(states)
}
