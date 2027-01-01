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
	// Only the two reviews that carry a form, a routing draft and saved commands
	// may use it.
	MaxSetupFrame = 96 << 10
	// MaxSettingFrame does the same for the review of one variable and for a
	// piece of a ZIP.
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
	return checkNode(Control, os.ModeSocket|0660, a.GID)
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
	// User is the administrator of a WordPress who logs in from the dashboard.
	User string `json:",omitempty"`
	// Code is the second factor.
	Code []byte `json:",omitempty"`
	// Email says who signs in. It is empty while the only account has none.
	Email string `json:",omitempty"`
	// Browser is a short name like "Firefox on macOS", for the list of sessions.
	Browser string `json:",omitempty"`
	// Address is who connected to the public address of the dashboard. It is empty
	// for the tunnel, whose requests all come from this server.
	Address string `json:",omitempty"`
	// Reported is the visitor behind Cloudflare, if Cloudflare connected. Basic is
	// the name and password in front, as the browser sent them, and Known is the
	// value of a browser that signed in before.
	Reported, Basic, Known string `json:",omitempty"`
}

// Person is who is signed in. Rights are the rows of the table of roles that this
// person has, so that the dashboard need not know the roles themselves.
//
// Access is another number after every change of the role or the sites, so that an
// open page can tell.
type Person struct {
	ID       string   `json:"id"`
	Access   int64    `json:"access"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	TimeZone string   `json:"timezone"`
	Role     string   `json:"role"`
	AllSites bool     `json:"allSites"`
	Rights   []string `json:"rights"`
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
	// Visitor is the network that a visitor of the public address counts with.
	Visitor string `json:",omitempty"`
	// Person comes with an authenticated session. EmailLogin says that the sign-in
	// needs an email.
	Person     *Person `json:",omitempty"`
	EmailLogin bool    `json:",omitempty"`
	// Known is for a browser that signed in at the public address. Previews says
	// that private sites can be opened from there too.
	Known    string `json:",omitempty"`
	Previews bool   `json:",omitempty"`
	Panel    *Panel `json:",omitempty"`
	// Setup says that there is no account yet, and only the page for the first one.
	Setup          bool            `json:",omitempty"`
	Account        *OwnAccount     `json:",omitempty"`
	Team           *Team           `json:",omitempty"`
	KeptAccess     *KeptAccessList `json:",omitempty"`
	Export         *ExportChunk    `json:",omitempty"`
	Catalogue      *CataloguePage  `json:",omitempty"`
	BackupCapacity *BackupCapacity `json:",omitempty"`
	Deployment     *DeploymentPlan `json:",omitempty"`
	Image          *ImageLookup    `json:",omitempty"`
	Upstream       *UpstreamCheck  `json:",omitempty"`
	// Address is the temporary address of a private site.
	Address string `json:",omitempty"`
	// Pass opens wp-admin once. It is a secret and goes into no log.
	Pass           string            `json:",omitempty"`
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
	ServerSettings *ServerSettings   `json:",omitempty"`
	Logs           *LogPage          `json:",omitempty"`
	LogRows        *LogRows          `json:",omitempty"`
	LogExport      *LogExportState   `json:",omitempty"`
	Job            *JobStatus        `json:",omitempty"`
	Commands       *CommandState     `json:",omitempty"`
	Folders        *FolderState      `json:",omitempty"`
	Cron           *CronState        `json:",omitempty"`
	CronRuns       *CronRuns         `json:",omitempty"`
	CronRun        *CronRun          `json:",omitempty"`
	CIAccess       *CIAccess         `json:",omitempty"`
	CIKeys         *CIKeyList        `json:",omitempty"`
	SFTP           *SFTPAccess       `json:",omitempty"`
	Messages       *Messages         `json:",omitempty"`
	SiteCheck      *SiteCheck        `json:",omitempty"`
	Firewall       *FirewallState    `json:",omitempty"`
	// Trial is a test of a destination that began, and Fingerprint the key that an
	// SFTP server shows.
	Destinations *DestinationList `json:",omitempty"`
	Trial        *DestinationTask `json:",omitempty"`
	Fingerprint  string           `json:",omitempty"`
	SiteDisks    *SiteDisks       `json:",omitempty"`
	Code         string

	Routing        *RoutingState         `json:",omitempty"`
	RoutingDraft   *RoutingDraft         `json:",omitempty"`
	RoutingVersion *RoutingVersionDetail `json:",omitempty"`
	Protection     *ProtectionState      `json:",omitempty"`
	Cloudflare     *CloudflareState      `json:",omitempty"`
	Cache          *CacheState           `json:",omitempty"`
	// Problem is the row or field of a routing draft that a refusal is about.
	Problem *RoutingProblem `json:",omitempty"`

	// The variable a refusal is about. Never its value.
	Variable string `json:",omitempty"`
	// The field of a form a refusal is about.
	Field string `json:",omitempty"`
	// TwoFactor says that signing in needs a code. Anyone may know it.
	TwoFactor bool         `json:",omitempty"`
	Warning   *CodeWarning `json:",omitempty"`
	// Factor is a new key for two-factor login. Only one answer has it.
	Factor *FactorKey `json:",omitempty"`
	// ServerTime tells the operator what the codes are compared with.
	ServerTime int64 `json:",omitempty"`
	// Credentials names what has to be removed first, never a user name.
	Credentials []string `json:",omitempty"`
	// Registry is where a refused image is, and Credential the login that was
	// used for it. Registries lists all saved logins.
	Registry   string          `json:",omitempty"`
	Credential *CredentialUse  `json:",omitempty"`
	Registries *CredentialList `json:",omitempty"`
	Access     *AccessList     `json:",omitempty"`
	Upload     *Upload         `json:",omitempty"`
	Check      *FileCheck      `json:",omitempty"`
	Files      *SiteFiles      `json:",omitempty"`
	Commits    *CommitList     `json:",omitempty"`
	// WordPress is the panel of a site, and Packages what the directory has.
	WordPress *WordPressState    `json:",omitempty"`
	Packages  *WordPressPackages `json:",omitempty"`
	// Disk is an answer about the files of a site, and DiskData a piece of one.
	Disk     json.RawMessage `json:",omitempty"`
	DiskData *[]byte         `json:",omitempty"`
	PHP      *PHPImage       `json:",omitempty"`
	// Refusal has the limits, names and times of a refusal about files.
	Refusal *CheckRefusal `json:",omitempty"`
	// Command is what root has to run on the server first.
	Command                     string `json:",omitempty"`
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
	if h.Request != nil && (setupAction(h.Action) || commandsAction(h.Action) || protectionAction(h.Action) || h.Action == RoutingSaveAction) {
		limit = MaxSetupFrame
	} else if h.Request != nil && (settingAction(h.Action) || certificateAction(h.Action) || h.Action == UploadPiece || h.Action == Disk) {
		limit = MaxSettingFrame
	} else if h.Request != nil && tokenAction(h.Action) {
		limit = maxTokenFrame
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
			defer clear(h.Code)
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

func serve(ctx context.Context, ln *net.UnixListener, uid uint32, version string, handle Handler) error {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	var pending sync.WaitGroup
	defer pending.Wait()
	// Visits to private sites and the public address use slots of their own. See
	// previewHTTP and panelHTTP.
	slots := make(chan struct{}, 8+previewChecks+panelChecks+panelCalls)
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
			pending.Go(func() { defer func() { <-slots }(); respond(c, version, handle) })
		default:
			c.Close()
		}
	}
}

// Run independently of the root CLI accept loop, the queue and the writer.
// Missing optional components leave the CLI and running jobs alone.
func Watch(ctx context.Context, version string, enabled func() bool, handle Handler) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if enabled() {
			if api, err := CheckParts(); err == nil {
				if ln, err := listen(Control, api); err == nil {
					watchListener(ctx, ln, api, version, ticker.C, enabled, handle)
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

func watchListener(parent context.Context, ln *net.UnixListener, api Identity, version string, ticks <-chan time.Time, enabled func() bool, handle Handler) {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = serve(ctx, ln, api.UID, version, handle)
	}()
	defer func() { stop(); <-done }()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticks:
			if !enabled() {
				return
			}
			current, err := CheckParts()
			if err != nil || current != api || checkNode(Control, os.ModeSocket|0660, api.GID) != nil {
				return
			}
		}
	}
}
