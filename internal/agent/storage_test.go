// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/management"
)

// storageFake answers as the host does and remembers what it was asked.
type storageFake struct {
	*teamHost
	wrong, fails error
	saved        []management.DestinationInput
	limits       map[string]int64
	details      []string
	removed      []string
	// entered and hold stop a test in its second step.
	entered, hold chan struct{}
}

func (h *storageFake) ManagementDestinations(context.Context) (management.DestinationList, error) {
	return management.DestinationList{Items: []management.Destination{}}, nil
}
func (h *storageFake) ManagementDestinationKey(_ context.Context, server string, port int) (string, error) {
	return "SHA256:of-" + server, h.fails
}
func (h *storageFake) ManagementDestinationCheck(context.Context, management.DestinationInput) error {
	return h.wrong
}
func (h *storageFake) ManagementDestinationSave(_ context.Context, in management.DestinationInput, step func(string), allow func() error) (bool, error) {
	step("Write")
	if h.hold != nil {
		h.entered <- struct{}{}
		<-h.hold
	}
	if h.fails != nil {
		return false, h.fails
	}
	if err := allow(); err != nil {
		return false, err
	}
	h.saved = append(h.saved, in)
	return true, nil
}
func (h *storageFake) ManagementDestinationTest(_ context.Context, _ string, step func(string)) (bool, error) {
	step("Compare")
	return false, h.fails
}
func (h *storageFake) ManagementDestinationRemove(_ context.Context, id string) error {
	if h.fails == nil {
		h.removed = append(h.removed, id)
	}
	return h.fails
}
func (h *storageFake) ManagementDiskLimits(context.Context) (management.SiteDisks, error) {
	return management.SiteDisks{Items: []management.SiteDisk{}}, nil
}
func (h *storageFake) ManagementSetDiskLimit(_ context.Context, site string, bytes int64) error {
	h.limits[site] = bytes
	return h.fails
}
func (h *storageFake) ManagementSaveServerDetails(_ context.Context, display, region, zone string) error {
	h.details = []string{display, region, zone}
	return h.fails
}

type storageLab struct {
	*teamLab
	host    *storageFake
	session string
	factor  *factorLab
}

func newStorage(t *testing.T) *storageLab {
	l := &storageLab{teamLab: newTeam(t)}
	l.host = &storageFake{teamHost: l.teamLab.host, limits: map[string]int64{}}
	l.queue.host = l.host
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	l.factor = &factorLab{authLab: l.authLab}
	l.session = l.signIn(l.first.id)
	return l
}

func (l *storageLab) twoFactor() {
	l.t.Helper()
	l.factor.enroll(l.session)
	l.factor.confirm(l.session, l.factor.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
}

func (l *storageLab) change(action string, form any) management.Request {
	l.t.Helper()
	r := l.ask(l.session, action, "")
	var err error
	r.Body, err = json.Marshal(form)
	must(l.t, err)
	return r
}

const destinationSecret = "synthetic-secret-key"

func (l *storageLab) save() management.Request {
	l.t.Helper()
	r := l.change(management.DestinationSave, map[string]any{"name": "Hetzner", "type": "S3", "keepDays": 7, "endpoint": "s3.test", "region": "eu", "bucket": "b1", "accessKey": "synthetic-access", "secretKey": destinationSecret})
	r.Password = []byte(testPassword)
	return r
}

// ended waits for the test as the page does.
func (l *storageLab) ended() management.DestinationTask {
	l.t.Helper()
	for range 500 {
		list := l.check(l.ask(l.session, management.DestinationsRead, ""), management.DestinationsRead).Destinations
		if list.Task != nil && list.Task.State != management.TaskRunning {
			return *list.Task
		}
		time.Sleep(2 * time.Millisecond)
	}
	l.t.Fatal("the test does not end")
	return management.DestinationTask{}
}

func TestDestinationSaveConfirmed(t *testing.T) {
	l := newStorage(t)
	r := l.save()
	r.Password = nil
	l.check(r, "invalid")
	r.Password = []byte("another password")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	l.twoFactor()
	l.check(l.save(), "code_required")
	// Nobody learns which of the two was wrong.
	r = l.save()
	r.Code = l.factor.wrongCode()
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	r.Password, r.Code = []byte("another password"), l.factor.code(0)
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	if len(l.host.saved) != 0 {
		t.Fatal("saved without the password")
	}
	// A wrong field is found first and does not use up the code.
	r = l.save()
	r.Code = l.factor.code(0)
	l.host.wrong = destination.Invalid("Bucket")
	if res := l.check(r, "invalid"); res.Field != "Bucket" {
		t.Error(res.Field)
	}
	l.host.wrong = nil
	r = l.save()
	r.Code = l.factor.code(0)
	first := l.check(r, management.DestinationTest)
	if first.Trial == nil || first.Trial.State != management.TaskRunning {
		t.Fatal(first.Trial)
	}
	if got := l.ended(); got.State != management.TaskDone || got.ID != first.Trial.ID || !got.Left || got.Code != "" {
		t.Error(got)
	}
	if len(l.host.saved) != 1 || l.host.saved[0].SecretKey != destinationSecret {
		t.Error("not saved")
	}
	l.check(r, "code_used")
	assertCount(t, l.s.db, 1, "audit WHERE event='destination.add'")
	l.noStorageSecrets()
}

// noStorageSecrets looks through the whole database of the agent.
func (l *storageLab) noStorageSecrets() {
	l.t.Helper()
	path := filepath.Join(l.t.TempDir(), "copy.db")
	_, err := l.s.db.Exec("VACUUM INTO ?", path)
	must(l.t, err)
	raw, err := os.ReadFile(path)
	must(l.t, err)
	for _, secret := range []string{destinationSecret, "synthetic-access", testPassword} {
		if bytes.Contains(raw, []byte(secret)) {
			l.t.Error("the queue has a secret")
		}
	}
}

func TestDestinationTestRuns(t *testing.T) {
	l := newStorage(t)
	l.host.entered, l.host.hold = make(chan struct{}, 1), make(chan struct{})
	l.check(l.save(), management.DestinationTest)
	<-l.host.entered
	list := l.check(l.ask(l.session, management.DestinationsRead, ""), management.DestinationsRead).Destinations
	if list.Task == nil || list.Task.State != management.TaskRunning || list.Task.Step != "Write" {
		t.Error(list.Task)
	}
	// One at a time. Another administrator does not see it.
	l.check(l.save(), "busy")
	other := l.signIn(l.join(RoleAdministrator).id)
	if list = l.check(l.ask(other, management.DestinationsRead, ""), management.DestinationsRead).Destinations; list.Task != nil {
		t.Error("another person sees the test")
	}
	// Somebody ends this session while the provider still answers.
	_, err := l.s.db.Exec("DELETE FROM sessions WHERE account=?", l.first.id)
	must(t, err)
	close(l.host.hold)
	l.session = l.signIn(l.first.id)
	if got := l.ended(); got.State != management.TaskFailed || len(l.host.saved) != 0 {
		t.Error(got, "saved without a session")
	}
	l.host.hold = nil
	// The reason has a code, and the page no text of the provider.
	l.host.fails = destination.Full
	l.check(l.change(management.DestinationTest, map[string]any{"id": uuid.NewString()}), management.DestinationTest)
	if got := l.ended(); got.State != management.TaskFailed || got.Code != "copy_full" || got.Step != "Compare" {
		t.Error(got)
	}
	l.host.fails = destination.HostKey
	l.check(l.change(management.DestinationKey, map[string]any{"server": "nas.test", "port": 22}), "copy_host_key")
	l.host.fails = nil
	if res := l.check(l.change(management.DestinationKey, map[string]any{"server": "nas.test", "port": 22}), management.DestinationKey); res.Fingerprint != "SHA256:of-nas.test" {
		t.Error(res.Fingerprint)
	}
}

func TestDestinationRemoveConfirmed(t *testing.T) {
	l := newStorage(t)
	id := uuid.NewString()
	r := l.change(management.DestinationRemove, map[string]any{"id": id})
	l.check(r, "invalid")
	r.Password = []byte("another password")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	r.Password = []byte(testPassword)
	l.host.fails = Refusal("destination_used")
	l.check(r, "destination_used")
	assertCount(t, l.s.db, 0, "audit WHERE event='destination.remove'")
	l.host.fails = nil
	r.Password = []byte(testPassword)
	l.check(r, "storage_saved")
	if len(l.host.removed) != 1 || l.host.removed[0] != id {
		t.Error(l.host.removed)
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='destination.remove'")
}

// The form for a limit has only a code.
func TestDiskLimitConfirmed(t *testing.T) {
	l := newStorage(t)
	r := l.change(management.SetDiskLimit, map[string]any{"siteId": l.own, "limitGB": 2.5})
	l.check(r, "storage_saved")
	if l.host.limits[l.own] != 2_500_000_000 {
		t.Error(l.host.limits)
	}
	l.twoFactor()
	r = l.change(management.SetDiskLimit, map[string]any{"siteId": l.own, "limitGB": nil})
	l.check(r, "code_required")
	r.Code = l.factor.wrongCode()
	l.check(r, "reauth_denied")
	if l.host.limits[l.own] == 0 {
		t.Error("changed without a code")
	}
	l.at = l.at.Add(time.Minute)
	r.Code = l.factor.code(0)
	l.check(r, "storage_saved")
	if l.host.limits[l.own] != 0 {
		t.Error(l.host.limits)
	}
	r.Code = l.factor.code(0)
	l.check(r, "code_used")
	assertCount(t, l.s.db, 2, "audit WHERE event='disk.limit' AND target=?", l.own)
}

func TestServerDetailsSaved(t *testing.T) {
	l := newStorage(t)
	l.check(l.change(management.SaveServerDetails, map[string]any{"display": "Web", "region": "Berlin", "timeZone": "Mars/Base"}), "invalid")
	r := l.change(management.SaveServerDetails, map[string]any{"display": "Web", "region": "Berlin", "timeZone": "Europe/Berlin"})
	bad := r
	bad.Proof = "x"
	l.check(bad, "csrf")
	l.check(r, "storage_saved")
	if len(l.host.details) != 3 || l.host.details[2] != "Europe/Berlin" {
		t.Error(l.host.details)
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='server.details'")
}
