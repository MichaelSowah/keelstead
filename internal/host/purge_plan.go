// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type purgeRunner struct {
	manager    SiteManager
	readers    retirementReaders
	reload     func(context.Context) error
	checkpoint func(string) error // disposable crash fixtures only
}

func (m SiteManager) purger() purgeRunner {
	return purgeRunner{manager: m, readers: retirementReaders{"/etc", 65532, engine.InspectRetired, stoppedUnit},
		reload: func(ctx context.Context) error {
			return helper.Command(ctx, "/usr/bin/systemctl", "daemon-reload").Run()
		}}
}

const DatabaseWaiver = "Database-backed retirements have no coverage proof in v0.3.7. Permanent removal requires an explicit --waive-backup and a second typed confirmation."

type PurgeCheck struct {
	Preview                                  PurgePreview
	State                                    inventory.PurgeState
	Token, Ciphertext, Coverage, Fingerprint string
	Expires                                  int64
	Remaining                                []string
}
type purgePlan struct {
	PurgeCheck
	actions     []purgeAction
	planHash    string
	archiveFile upgradeFile
}
type purgeChoice struct {
	operation, archive string
	expires            int64
}

func (m SiteManager) PurgeStatus(ctx context.Context, id string) (state inventory.PurgeState, err error) {
	if !backup.ValidID(id) {
		return state, errors.New("expected retired UUID")
	}
	if err = m.supported(); err != nil {
		return
	}
	err = inspect.Snapshot(ctx, m.host.database(), func(_ inspect.Reader, v int) error {
		db, e := inventory.Open(m.host.database(), true)
		if e != nil {
			return e
		}
		defer db.Close()
		state, e = db.PurgeStatus(ctx, id)
		return e
	})
	return
}

func (m SiteManager) CheckPurge(ctx context.Context, id, archive string) (PurgeCheck, error) {
	return m.purger().check(ctx, id, archive)
}
func (x purgeRunner) check(ctx context.Context, id, archive string) (PurgeCheck, error) {
	state, err := x.manager.PurgeStatus(ctx, id)
	if err != nil {
		return PurgeCheck{}, err
	}
	if state.Finished != "" {
		return PurgeCheck{State: state}, nil
	}
	op := state.ID
	if op == "" {
		op = uuid.NewString()
	}
	plan, err := x.preview(ctx, id, purgeChoice{op, archive, time.Now().Add(10 * time.Minute).Unix()})
	return plan.PurgeCheck, err
}
func (x purgeRunner) preview(ctx context.Context, id string, c purgeChoice) (plan purgePlan, err error) {
	m := x.manager
	if err = m.supported(); err != nil {
		return
	}
	if err = purgeAdmission(m.host.data, 0); err != nil {
		return plan, errors.New("host admission busy or stale, settle work first")
	}
	// Validate header and sidecars before even opening a read-only store.
	err = inspect.Snapshot(ctx, m.host.database(), func(_ inspect.Reader, v int) error {
		if v != inventory.PurgeSchemaVersion {
			return errors.New("requires keelstead inventory upgrade --to=27")
		}
		return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
			var e error
			plan, e = x.plan(ctx, db, id, c, nil)
			return e
		})
	})
	// Hash large archives after releasing the snapshot. A long-lived
	// SQLite read transaction would block unrelated writers.
	if err == nil && !plan.State.Waived {
		r, e := m.readReceipt(plan.State.Archive)
		if e != nil || r.SHA256 != plan.Ciphertext {
			return plan, errPurgeChanged
		}
		file := filepath.Join(m.host.backups(), plan.State.Archive, backup.Archive)
		if err = checkArchive(ctx, file, r); err != nil {
			return plan, err
		}
		if got, e := upgradeIdentity(file); e != nil || got != plan.archiveFile {
			return plan, errPurgeChanged
		}
		if time.Now().Unix() >= c.expires {
			return plan, errors.New("confirmation expired, repeat --check")
		}
	}
	return
}

func (x purgeRunner) guards(ctx context.Context, p *PurgePreview, op string) error {
	l := x.manager.host
	if err := l.checkRestore(); err != nil {
		return err
	}
	if err := p.routes(x.readers.etc); err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	paths := []string{filepath.Join(l.sites, p.Application, p.ID), filepath.Join(l.publicRoot(), p.ID), filepath.Join(l.sites, ".purge", op), filepath.Join(l.publicRoot(), ".purge", op)}
	reasons, err := x.readers.docker(ctx, p.ID, p.Candidates, paths)
	if err != nil {
		return errors.New("cannot verify Docker ownership")
	}
	if len(reasons) > 0 {
		return errors.New(strings.Join(reasons, ", "))
	}
	return nil
}

func (x purgeRunner) resources(ctx context.Context, p *PurgePreview, state inventory.PurgeState, db *inventory.Store) ([]purgeAction, []backup.Entry, error) {
	l := x.manager.host
	first := state.Sequence == 0
	if first {
		if err := p.inspectUploads(ctx, l.sites, x.readers.uploadUID); err != nil {
			return nil, nil, err
		}
		if err := p.inspectStatic(ctx, l.publicRoot()); err != nil {
			return nil, nil, err
		}
	}
	actions, err := x.units(ctx, p, state)
	if err != nil {
		return nil, nil, err
	}
	var z purgeFiles
	for _, tree := range []purgeTree{
		{base: l.sites, app: p.Application, id: p.ID, op: state.ID, kind: "uploads"},
		{base: l.publicRoot(), id: p.ID, op: state.ID, kind: "static"},
	} {
		if err = z.scan(ctx, tree, state); err != nil {
			return nil, nil, err
		}
	}
	actions = append(actions, z.moves...)
	pg, err := databaseActions(ctx, p, state)
	if err != nil {
		return nil, nil, err
	}
	actions = append(actions, pg...)
	actions = append(actions, z.files...)
	digest, err := db.PurgeDigest(ctx, p.ID)
	if err != nil {
		return nil, nil, err
	}
	actions = append(actions, purgeAction{step: inventory.PurgeStep{Kind: "inventory", Digest: digest}, label: "finalize inventory and preserve history"})
	return actions, z.entries, nil
}

// An interrupted effect may have finished before the verified checkpoint.
// Only the single started resource may be absent. Every later fingerprint
// must match in order. No names or commands are recovered from a token.
func alignActions(state inventory.PurgeState, actions []purgeAction) ([]purgeAction, error) {
	expected := state.Steps[state.Next:]
	if state.Started && len(actions)+1 == len(expected) {
		actions = append([]purgeAction{{step: expected[0], label: "verify interrupted " + expected[0].Kind + " effect"}}, actions...)
	}
	if len(actions) != len(expected) {
		return nil, errPurgeChanged
	}
	for i, a := range actions {
		if expected[i] != a.step {
			return nil, errPurgeChanged
		}
	}
	return actions, nil
}

func (x purgeRunner) plan(ctx context.Context, db *inventory.Store, id string, c purgeChoice, checked *upgradeFile) (out purgePlan, err error) {
	l := x.manager.host
	if !backup.ValidID(id) || !backup.ValidID(c.operation) || c.archive != "waive" && !backup.ValidID(c.archive) {
		return out, errors.New("select one full backup UUID or explicitly waive recovery")
	}
	state, err := db.PurgeStatus(ctx, id)
	if err != nil {
		return out, err
	}
	if state.Finished != "" {
		return out, errors.New("already completed")
	}
	resume := state.ID != ""
	if resume && state.ID != c.operation {
		return out, errPurgeChanged
	}
	state.ID = c.operation
	if c.archive == "waive" {
		state.Waived = true
	} else {
		if resume && (state.Waived || state.Archive != c.archive) {
			return out, errors.New("resume requires the pinned archive or a fresh waiver")
		}
		state.Archive = c.archive
	}
	p, err := inventory.PreviewRetired(ctx, l.database(), id)
	if err != nil {
		return out, err
	}
	if p.Job != state.Retirement || p.Server != state.Server {
		return out, errPurgeChanged
	}
	for _, b := range p.Blockers {
		if !resume || b != "pending purge record "+state.ID {
			return out, errors.New(b)
		}
	}
	p.Blockers = nil
	out.Preview.RetirementPreview = p
	if !state.Waived && p.Database.ID != "" {
		return out, errors.New(DatabaseWaiver)
	}
	if _, wait, e := agent.InspectRetirement(ctx, filepath.Join(l.data, "queue.db"), id); e != nil {
		return out, e
	} else if len(wait) > 0 {
		return out, errors.New(wait[0])
	}
	if err = x.guards(ctx, &out.Preview, state.ID); err != nil {
		return out, err
	}
	actions, entries, err := x.resources(ctx, &out.Preview, state, db)
	if err != nil {
		return out, err
	}
	if resume {
		actions, err = alignActions(state, actions)
		if err != nil {
			return out, err
		}
	} else {
		for _, a := range actions {
			state.Steps = append(state.Steps, a.step)
		}
		state.Count = len(state.Steps)
	}
	// Reserve space for the journal and its audit before recording intent.
	if err = backup.CheckSpace(ctx, backup.SpaceNeed{Path: l.data, Bytes: 1<<20 + uint64(len(actions))*4096}); err != nil {
		return out, err
	}
	out.actions = actions
	if d := p.Database; d.ID != "" {
		out.Preview.Resources = append(out.Preview.Resources, fmt.Sprintf("Database %s, roles %s and %s, managed HBA block %s", d.Physical(), d.Role(true), d.Role(false), d.ID))
	}
	shown := map[string]bool{}
	for _, a := range actions {
		label := a.step.Kind + " · " + a.label
		if !shown[a.step.Kind] {
			shown[a.step.Kind] = true
			switch a.step.Kind {
			case "schedule":
				out.Preview.Resources = append(out.Preview.Resources, filepath.Join(x.readers.etc, "systemd/system", "keelstead-backup-"+id)+".{timer,service}")
			case "uploads", "static":
				root := l.publicRoot()
				if a.step.Kind == "uploads" {
					root = l.sites
				}
				out.Preview.Resources = append(out.Preview.Resources, "Holding area "+filepath.Join(root, ".purge", state.ID, id))
			}
		}
		if !slices.Contains(out.Remaining, label) {
			out.Remaining = append(out.Remaining, label)
		}
	}
	out.State = state
	key, err := inspect.Read(l.key(), 32)
	if err != nil {
		return out, err
	}
	defer clear(key)
	if len(key) != 32 {
		return out, errors.New("invalid host key")
	}
	if !state.Waived {
		if err = out.recovery(ctx, x.manager, db, key, entries, checked); err != nil {
			return out, err
		}
	}
	out.Expires = c.expires
	now := time.Now().Unix()
	if c.expires <= now || c.expires > now+600 {
		return out, errors.New("confirmation expired, repeat --check")
	}
	out.planHash = digestOf([]any{"keelstead-purge-v1", state, p.RetiredSite, p.ReplacementRouted, out.Remaining, out.Ciphertext, out.Coverage, out.Fingerprint, c.expires})
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("keelstead/purge/confirmation/v1"))
	sign := hmac.New(sha256.New, mac.Sum(nil))
	body := fmt.Sprintf("%s.%s.%d", c.operation, c.archive, c.expires)
	sign.Write([]byte(body + "." + out.planHash))
	out.Token = body + "." + hex.EncodeToString(sign.Sum(nil))
	return out, nil
}

func (p *purgePlan) recovery(ctx context.Context, m SiteManager, db *inventory.Store, key []byte, entries []backup.Entry, checked *upgradeFile) error {
	s := p.State
	proof, err := db.PurgeProof(ctx, key, s.Target, s.Archive)
	if err != nil {
		return err
	}
	r, err := m.readReceipt(s.Archive)
	if err != nil {
		return err
	}
	v, err := db.KeyVersion()
	if err != nil || v != proof.KeyVersion || proof.Retirement != s.Retirement || r.ServerID != s.Server || r.Scope != "host" || proof.Ciphertext != r.SHA256 || proof.Size != r.Size || proof.Completed != r.Completed.UTC().Format(time.RFC3339Nano) {
		return errors.New("archive or proof changed")
	}
	archived, err := time.Parse(time.DateTime, p.Preview.Archived)
	age := time.Since(r.Completed)
	if err != nil || r.Completed.Before(archived) || age < 0 || s.Sequence == 0 && age > 24*time.Hour {
		return errors.New("require a recent full backup captured after retirement")
	}
	path := filepath.Join(m.host.backups(), r.ID, backup.Archive)
	if p.archiveFile, err = upgradeIdentity(path); err != nil || checked != nil && p.archiveFile != *checked {
		return errors.New("verified backup changed")
	}
	if s.Sequence == 0 {
		got, e := currentCoverage(ctx, db, p.Preview, entries)
		if e != nil {
			return e
		}
		if got != proof.Fingerprint {
			return errors.New("retired data changed since capture, take a new full backup")
		}
	}
	p.Ciphertext, p.Coverage, p.Fingerprint = r.SHA256, proof.Coverage, proof.Fingerprint
	return nil
}

func currentCoverage(ctx context.Context, db *inventory.Store, p PurgePreview, entries []backup.Entry) (string, error) {
	all, err := db.Retired()
	if err != nil {
		return "", err
	}
	var s site.Site
	for _, item := range all {
		if item.ID == p.ID {
			s = item
			break
		}
	}
	if s.ID == "" {
		return "", errPurgeChanged
	}
	env := backup.Environment{Site: s, Retired: true}
	for i := int64(1); i <= s.Revision; i++ {
		c, mode, e := db.Deployment(s, i)
		if e != nil {
			return "", e
		}
		env.Revisions = append(env.Revisions, backup.Revision{Number: i, Mode: mode, Release: c})
	}
	rows, err := db.BackupRecords(ctx, s)
	if err != nil {
		return "", err
	}
	_, digests, err := db.RetirementBinding(ctx, s.ID)
	if err != nil {
		return "", err
	}
	t := backup.TargetV1{Environment: p.ID, Archived: p.Archived, Retirement: p.Job, Static: digests, Timer: p.timer, Service: p.service}
	if err = t.CompareMembers(env, rows, entries); err != nil {
		return "", err
	}
	return t.Fingerprint(), nil
}

func parsePurgeToken(token string) (purgeChoice, error) {
	var c purgeChoice
	parts := strings.Split(token, ".")
	if len(parts) != 4 || len(parts[3]) != 64 || !backup.ValidID(parts[0]) || parts[1] != "waive" && !backup.ValidID(parts[1]) {
		return c, errors.New("invalid purge confirmation")
	}
	n, err := strconv.ParseInt(parts[2], 10, 64)
	return purgeChoice{parts[0], parts[1], n}, err
}

// A killed owner can leave a ticket. Check the kernel lock without
// deleting anything during preview. Admission itself reaps dead tickets.
func purgeAdmission(data string, expected int) error {
	gate, e := inspect.Open(filepath.Join(data, ".admission"))
	if errors.Is(e, os.ErrNotExist) && expected == 0 {
		return nil
	}
	if e != nil {
		return e
	}
	defer gate.Close()
	if e = unix.Flock(descriptor(gate), unix.LOCK_SH|unix.LOCK_NB); e != nil {
		return e
	}
	names, e := gate.Readdirnames(-1)
	if e != nil {
		return e
	}
	for _, name := range names {
		parts := strings.Split(name, "-")
		if len(parts) != 3 || len(parts[0]) != 20 {
			return errPurgeChanged
		}
		f, err := inspect.Child(gate, name)
		if err != nil {
			return err
		}
		err = ownedObject(f, os.Geteuid(), 0600)
		if err == nil {
			err = unix.Flock(descriptor(f), unix.LOCK_SH|unix.LOCK_NB)
		}
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) && parts[1] == string(exclusive) && strings.HasSuffix(name, ".active") {
			expected--
		} else if err != nil {
			return errors.New("host admission busy")
		}
	}
	if expected != 0 {
		return errors.New("unexpected active host writer")
	}
	return nil
}
