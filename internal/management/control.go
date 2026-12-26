// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package management defines the optional unprivileged API boundary.
// No queue commands or generic agent message types cross this socket.
package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	ControlDir = "/run/keelstead-control"
	HTTPDir    = "/run/keelstead-http"
	Control    = ControlDir + "/api.sock"
	HTTP       = HTTPDir + "/api.sock"
	account    = "keelstead-api"
	MaxFrame   = 16 << 10
	// MaxSetupFrame fits the largest creation form in its base64 envelope.
	// Only the two reviews that carry a form may use it.
	MaxSetupFrame = 96 << 10
	// MaxSettingFrame does the same for the review of one variable.
	MaxSettingFrame = 136 << 10
	// MaxReply caps an agent reply, which can carry a whole log page:
	// LogBytes of encoded text plus the fields of up to 10,000 lines.
	MaxReply = 4 << 20
	Deadline = 5 * time.Second
	Protocol = 1
)

type Identity struct{ UID, GID uint32 }

func identity(name string) (Identity, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return Identity{}, err
	}
	if name == account {
		groups, e := u.GroupIds()
		if e != nil || len(groups) != 1 || groups[0] != u.Gid {
			return Identity{}, errors.New("API account requires only its primary group")
		}
	}

	g, err := user.LookupGroup(name)
	if err != nil || u.Gid != g.Gid {
		return Identity{}, errors.New("unexpected primary group for " + name)
	}
	uid, e := strconv.ParseUint(u.Uid, 10, 32)
	gid, f := strconv.ParseUint(u.Gid, 10, 32)
	if e != nil || f != nil || uid == 0 || gid == 0 {
		return Identity{}, errors.New("invalid identity for " + name)
	}
	return Identity{uint32(uid), uint32(gid)}, nil
}

func checkNode(path string, mode os.FileMode, gid uint32) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	owner := st.Sys().(*syscall.Stat_t)
	if st.Mode() != mode || owner.Uid != 0 || owner.Gid != gid {
		return errors.New("unexpected ownership or mode for " + path)
	}
	return nil
}

func CheckParts() (Identity, error) {
	api, e := identity(account)
	if e != nil {
		return api, e
	}
	c, e := identity("caddy")
	if e != nil {
		return api, e
	}
	if api.UID == c.UID || api.GID == c.GID {
		return api, errors.New("API and Caddy require separate identities")
	}
	if e = checkNode(ControlDir, os.ModeDir|0710, api.GID); e != nil {
		return api, e
	}
	return api, checkNode(HTTPDir, os.ModeDir|0710, c.GID)
}

func CheckSockets() error {
	a, err := CheckParts()
	if err != nil {
		return err
	}
	c, err := identity("caddy")
	if err != nil {
		return err
	}
	if err = checkNode(HTTP, os.ModeSocket|0660, c.GID); err != nil {
		return err
	}
	if err = checkNode(Control, os.ModeSocket|0660, a.GID); err != nil {
		return err
	}
	return checkNode(Parts, os.ModeSocket|0660, a.GID)
}

// Only the explicitly typed API operations cross this boundary.
type hello struct {
	Protocol int
	Version  string
	*Request
}
type Request struct {
	Verification                                    *Verification `json:",omitempty"`
	Body                                            []byte        `json:",omitempty"`
	Revision                                        *int64        `json:",omitempty"`
	Target, Cursor, Key, View                       string        `json:",omitempty"`
	Action, Host, Origin, Session, Challenge, Proof string
	Password                                        []byte
}
type Submission struct {
	JobID string `json:"jobId"`
	State string `json:"state"`
	// The site a creation form makes.
	Environment string `json:"environmentId,omitempty"`
	// A new database password. Only the first answer to a request has it.
	Password string `json:"password,omitempty"`
}
type ExportChunk struct {
	ID     string `json:"exportId,omitempty"`
	Plan   string `json:"planDigest,omitempty"`
	Text   string `json:"text"`
	Cursor string `json:"cursor"`
	Total  int64  `json:"total"`
	Sent   int64  `json:"sent"`
}
type Response struct {
	Export         *ExportChunk    `json:",omitempty"`
	Catalogue      *CataloguePage  `json:",omitempty"`
	BackupCapacity *BackupCapacity `json:",omitempty"`
	Deployment     *DeploymentPlan `json:",omitempty"`
	Image          *ImageLookup    `json:",omitempty"`
	// Address is the temporary address of a private site.
	Address        string            `json:",omitempty"`
	Rollback       *RollbackPlan     `json:",omitempty"`
	Registration   *RegistrationPlan `json:",omitempty"`
	Submission     *Submission       `json:",omitempty"`
	Page           *Page             `json:",omitempty"`
	Jobs           *JobPage          `json:",omitempty"`
	Environment    *Environment      `json:",omitempty"`
	Sources        *ApprovedSources  `json:",omitempty"`
	Release        *ReleaseDetail    `json:",omitempty"`
	Candidate      *CandidateStatus  `json:",omitempty"`
	CI             *CIHistory        `json:",omitempty"`
	Releases       *ReleaseList      `json:",omitempty"`
	Recent         *RecentReleases   `json:",omitempty"`
	Domains        *DomainList       `json:",omitempty"`
	Databases      *DatabaseList     `json:",omitempty"`
	Backups        *BackupList       `json:",omitempty"`
	Processes      *Processes        `json:",omitempty"`
	Settings       *SiteSettings     `json:",omitempty"`
	Staging        *Staging          `json:",omitempty"`
	Server         *ServerFacts      `json:",omitempty"`
	History        *MetricHistory    `json:",omitempty"`
	Services       *ServiceList      `json:",omitempty"`
	ServerBackups  *ServerBackups    `json:",omitempty"`
	Storage        *DiskUsage        `json:",omitempty"`
	Audit          *AuditList        `json:",omitempty"`
	Part           *Part             `json:",omitempty"`
	ServerSettings *ServerSettings   `json:",omitempty"`
	Logs           *LogPage          `json:",omitempty"`
	Job            *JobStatus        `json:",omitempty"`
	Code           string
	// The variable a refusal is about. Never its value.
	Variable string `json:",omitempty"`
	// The field of a form a refusal is about.
	Field                       string `json:",omitempty"`
	ID, Token, Challenge, Proof string `json:",omitempty"`
	Expiry                      int64  `json:",omitempty"`
	Retry                       int    `json:",omitempty"`
}
type Handler func(context.Context, Request) Response

func respond(c *net.UnixConn, version string, handle Handler) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), Deadline)
	defer cancel()
	until, _ := ctx.Deadline()
	_ = c.SetDeadline(until)
	data, err := io.ReadAll(io.LimitReader(c, MaxSettingFrame+1))
	defer clear(data)
	if err != nil || len(data) > MaxSettingFrame {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var h hello
	result := Response{Code: "incompatible"}
	err = dec.Decode(&h)
	limit := MaxFrame
	if h.Request != nil && setupAction(h.Action) {
		limit = MaxSetupFrame
	} else if h.Request != nil && settingAction(h.Action) {
		limit = MaxSettingFrame
	}
	if len(data) > limit {
		return
	}
	if err == nil && dec.Decode(new(any)) == io.EOF && h.Protocol == Protocol && h.Version == version {
		if h.Request == nil {
			result.Code = "inert"
		} else if handle != nil {
			defer clear(h.Password)
			defer clear(h.Body)
			result = handle(ctx, *h.Request)
		}
	}
	_ = json.NewEncoder(c).Encode(result)
}

func listen(path string, api Identity) (*net.UnixListener, error) {
	if e := checkNode(filepath.Dir(path), os.ModeDir|0710, api.GID); e != nil {
		return nil, e
	}
	// The agent lock is held and only root can write here. A root socket is a
	// leftover, even if a kill came before its group and mode were set.
	if st, e := os.Lstat(path); e == nil {
		if st.Mode().Type() != os.ModeSocket || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return nil, errors.New("unexpected file at " + path)
		}
		if e = os.Remove(path); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	ln, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return nil, e
	}
	if e = os.Chown(path, 0, int(api.GID)); e == nil {
		e = os.Chmod(path, 0660)
	}
	if e != nil {
		ln.Close()
		return nil, e
	}
	return ln, nil
}

func serve(ctx context.Context, ln *net.UnixListener, uid uint32, limit int, answer func(context.Context, *net.UnixConn)) error {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	var pending sync.WaitGroup
	defer pending.Wait()
	slots := make(chan struct{}, limit)
	for {
		c, e := ln.AcceptUnix()
		if e != nil {
			return e
		}
		if !peer(c, uid) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			pending.Go(func() { defer func() { <-slots }(); answer(ctx, c) })
		default:
			c.Close()
		}
	}
}

// Run independently of the root CLI accept loop, the queue and the writer.
// Missing optional components leave the CLI and running jobs alone.
func Watch(ctx context.Context, version string, enabled func() bool, handle Handler, part PartHandler) {
	// Visits to private sites use slots of their own. See previewHTTP.
	sockets := []socket{
		{path: Control, limit: 8 + previewChecks, answer: func(_ context.Context, c *net.UnixConn) { respond(c, version, handle) }},
		{path: Parts, limit: partSlots, answer: func(ctx context.Context, c *net.UnixConn) { respondPart(ctx, c, version, part) }},
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if enabled() {
			if api, err := CheckParts(); err == nil {
				if err = open(sockets, api); err == nil {
					watchListeners(ctx, sockets, api, ticker.C, enabled)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// socket is one of the agent's listeners for the API, with how many requests
// it answers at a time.
type socket struct {
	path   string
	limit  int
	answer func(context.Context, *net.UnixConn)
	ln     *net.UnixListener
}

// open listens on every socket or on none.
func open(sockets []socket, api Identity) error {
	for i := range sockets {
		ln, err := listen(sockets[i].path, api)
		if err != nil {
			for _, s := range sockets[:i] {
				s.ln.Close()
			}
			return err
		}
		sockets[i].ln = ln
	}
	return nil
}

func watchListeners(parent context.Context, sockets []socket, api Identity, ticks <-chan time.Time, enabled func() bool) {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{}, len(sockets))
	for _, s := range sockets {
		go func() {
			_ = serve(ctx, s.ln, api.UID, s.limit, s.answer)
			done <- struct{}{}
		}()
	}
	ended := 0
	defer func() {
		for stop(); ended < len(sockets); ended++ {
			<-done
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			ended++
			return
		case <-ticks:
			if !enabled() {
				return
			}
			current, err := CheckParts()
			if err != nil || current != api {
				return
			}
			for _, s := range sockets {
				if checkNode(s.path, os.ModeSocket|0660, api.GID) != nil {
					return
				}
			}
		}
	}
}
