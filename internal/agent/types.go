// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package agent runs explicitly queued, local administrator operations.
package agent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// BackupStorageFailure is a stable queue outcome. The API projects only
// an exact match to a fixed code, never the result text.
const BackupStorageFailure = "backup storage unavailable, check disk space and backup history"

const Version = "v0.7.1-rc.2"
const Protocol = 1
const Socket = "/run/keelstead/agent.sock"
const MaxInput = 1 << 20

// No generic command runner, restore keys, settings, paths or caller-provided actor.
type Request struct {
	Publish          bool                  `json:",omitempty"`
	Selection        *management.Selection `json:",omitempty"`
	PlanDigest       string                `json:",omitempty"`
	Application      *site.Spec            `json:",omitempty"`
	ID               string
	Operation        string
	Domain           string
	ExpectedRevision int64
	Image            string
	Mode             string
	MigrationID      string
	BackupConfirmed  bool
	Stage            string
	StageRevision    int64
	Baseline         string
	Confirm          string
	Schema           string
	Upstream         string // For FollowAddress it is the new address.
	Commands         [][]string
	CandidateID      string `json:",omitempty"`
	EmptyFolders     bool   `json:",omitempty"`
	// CI only comes from SubmitCI.
	CI *CIDeployment `json:",omitempty"`
}

func Decode(data []byte, value any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid request JSON")
	}
	return nil
}

func (r Request) Validate() error {
	bad := errors.New("invalid queue operation or parameters")
	if r.Publish || r.Selection != nil || r.Application != nil || r.PlanDigest != "" || r.CI != nil {
		return bad
	}
	if !backup.ValidID(r.ID) || r.ExpectedRevision < 0 {
		return bad
	}
	if r.Domain != "" {
		d, e := site.Domain(r.Domain)
		if e != nil || d != r.Domain {
			return bad
		}
	} else if r.Operation != "backup" || r.ExpectedRevision != 0 {
		return bad
	}
	if r.Operation != "rollback" && r.EmptyFolders || r.Operation != "discard" && r.CandidateID != "" || r.Operation != "deploy" && r.Mode != "" || r.Operation != "migrate" && (r.MigrationID != "" || r.BackupConfirmed) ||
		r.Operation != "deploy" && r.Operation != "migrate" && r.Image != "" ||
		r.Operation != FollowAddress && r.Operation != "promote" && r.Upstream != "" ||
		r.Operation != "promote" && (r.Stage != "" || r.StageRevision != 0 || r.Baseline != "" || r.Confirm != "" || r.Schema != "") ||
		r.Operation != "promote" && r.Operation != "migrate" && r.Commands != nil {
		return bad
	}
	for _, cmd := range r.Commands {
		if len(cmd) == 0 || cmd[0] == "" {
			return bad
		}
		for _, arg := range cmd {
			if strings.ContainsRune(arg, 0) {
				return bad
			}
		}
	}
	switch r.Operation {
	case "backup":
	case "discard":
		if !backup.ValidID(r.CandidateID) {
			return bad
		}
	case "rollback":
		if r.ExpectedRevision < 2 {
			return bad
		}
	case "deploy":
		if site.Image(r.Image) != nil || r.Mode != "local" && r.Mode != "public" {
			return bad
		}
	case "migrate":
		if len(r.Commands) != 1 || !r.BackupConfirmed || r.MigrationID == "" || r.Image != "" && site.Image(r.Image) != nil {
			return bad
		}
	case FollowAddress:
		if _, err := netip.ParseAddrPort(r.Upstream); err != nil || r.ExpectedRevision < 1 {
			return bad
		}
	case "promote":
		stage, e := site.Domain(r.Stage)
		b, err := hex.DecodeString(r.Confirm)
		if e != nil || stage != r.Stage || stage == r.Domain || r.StageRevision < 1 || !backup.ValidID(r.Baseline) || err != nil || len(b) != 32 || r.ExpectedRevision < 1 ||
			r.Schema != "" && r.Schema != "unchanged" && r.Schema != "expand" || (r.Schema == "expand") != (len(r.Commands) > 0) {
			return bad
		}
	default:
		return bad
	}
	return nil
}

// Binding is resolved by the host, never supplied by the socket caller.
type Binding struct {
	Action                       string `json:",omitempty"`
	Server, Environment, StageID string
	Inventory                    string
	Config                       int64
	Pair                         *Pair         `json:",omitempty"`
	Source                       *UploadSource `json:",omitempty"`
}
type Job struct {
	Fingerprint                           [32]byte `json:"-"`
	ID, Operation, Actor, Domain, Version string
	ExpectedRevision                      int64
	Binding
	Priority                                          int
	State, Step, Submitted, Started, Finished, Result string
	WaitReason                                        string `json:",omitempty"`
}
type Result struct{ State, Info string }

const (
	Blocked   = "blocked"
	Success   = "succeeded"
	Failed    = "failed"
	Review    = "review"
	Switched  = "switched"
	Cancelled = "cancelled"
)

type progressKey struct{}

func WithProgress(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, progressKey{}, report)
}
func Waiting(ctx context.Context, reason string) error {
	if report, ok := ctx.Value(progressKey{}).(func(string)); ok {
		report(reason)
	}
	return ctx.Err()
}

// RollbackTicket bridges the gap between cancelling an active agent job
// and the dispatcher taking its next turn. It never authorizes a change.
type RollbackTicket interface {
	Attach(context.Context) context.Context
	Close() error
}

type parkKey struct{}

// ParkWaiter transfers a waiting ticket to the dispatcher when an urgent
// rollback interrupts admission. The dispatcher releases it on withdrawal.
func ParkWaiter(ctx context.Context, ticket RollbackTicket) bool {
	park, ok := ctx.Value(parkKey{}).(func(RollbackTicket) bool)
	return ok && park(ticket)
}

type Backend interface {
	ReserveRollback() (RollbackTicket, error)
	Prior(Request, []byte, string) (Job, error)
	Bind(Request) (Binding, error)
	// Call start under the host writer lock, before committing any intent.
	Execute(context.Context, Job, Request, func() bool) Result
	Recover(Job) Result
	CanAcknowledge(Job) error
	CanAcknowledgeRestored(Job) error
}
