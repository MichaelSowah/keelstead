// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
)

// The actions of the page Destinations, of the limits and of the server details.
// None of them waits in the queue.
const (
	DestinationsRead  = "destinations"
	DestinationKey    = "destination-key"
	DestinationSave   = "destination-save"
	DestinationTest   = "destination-test"
	DestinationRemove = "destination-remove"
	DiskLimitsRead    = "disk-limits"
	SetDiskLimit      = "disk-limit"
	SaveServerDetails = "server-details"
)

var storagePaths = map[string]string{
	"/api/v1/server/destinations/host-key": DestinationKey, "/api/v1/server/destinations/save": DestinationSave,
	"/api/v1/server/destinations/test": DestinationTest, "/api/v1/server/destinations/remove": DestinationRemove,
	"/api/v1/server/disk-limits": SetDiskLimit, "/api/v1/server/settings": SaveServerDetails,
}

// StorageRead is one of the two pages.
func StorageRead(action string) bool { return action == DestinationsRead || action == DiskLimitsRead }

// StorageAction is a change of these pages.
func StorageAction(action string) bool {
	switch action {
	case DestinationKey, DestinationSave, DestinationTest, DestinationRemove, SetDiskLimit, SaveServerDetails:
		return true
	}
	return false
}

// StoragePassword says which of them ask for the password, and for a code while
// two-factor login is on.
func StoragePassword(action string) bool {
	return action == DestinationSave || action == DestinationRemove
}

// FileDestination stands for the destination in /etc/keelstead/offsite.json. Only
// root sets it up, in the file. It has no row in the inventory.
const (
	FileDestination     = "offsite.json"
	FileDestinationName = "Off-site"
)

const (
	DestinationPasswordLogin = "Password"
	DestinationKeyLogin      = "Public key"
)

func validDestination(id string) bool { return id == FileDestination || backup.ValidID(id) }

// ReservedDestination has the names with a meaning of their own in the lists.
func ReservedDestination(name string) bool {
	return slices.ContainsFunc([]string{"Local", "Only on this server", FileDestinationName}, func(n string) bool { return strings.EqualFold(n, name) })
}

// DestinationName is a destination somebody can choose for a backup.
type DestinationName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Destination is one row. Keep is a number of days, and 0 deletes nothing. Failed
// is the reason if the last copy failed. Fixed is the one of offsite.json.
type Destination struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Address   string   `json:"address"`
	Keep      int      `json:"keepDays"`
	LastAt    string   `json:"lastCopyAt,omitempty"`
	Failed    string   `json:"failed,omitempty"`
	Schedules []string `json:"schedules"`
	Fixed     bool     `json:"fixed,omitempty"`
	Provider  string   `json:"provider,omitempty"`
	Endpoint  string   `json:"endpoint,omitempty"`
	Region    string   `json:"region,omitempty"`
	Bucket    string   `json:"bucket,omitempty"`
	Folder    string   `json:"folder,omitempty"`
	Server    string   `json:"server,omitempty"`
	Port      int      `json:"port,omitempty"`
	User      string   `json:"user,omitempty"`
	Auth      string   `json:"auth,omitempty"`
}

// DestinationTask is a test that runs, or how the last one of this session ended.
// Step is Write, Read back, Compare or Delete.
type DestinationTask struct {
	ID    string `json:"id"`
	Step  string `json:"step"`
	State string `json:"state"`
	// Code is the reason of a failure, and Field the field of the form.
	Code  string `json:"code,omitempty"`
	Field string `json:"field,omitempty"`
	// Left says that the small test file stays, because the access cannot delete.
	Left bool `json:"left,omitempty"`
}

// The states of a task.
const (
	TaskRunning = "running"
	TaskDone    = "done"
	TaskFailed  = "failed"
)

type DestinationList struct {
	Items     []Destination    `json:"items"`
	PublicKey string           `json:"publicKey"`
	Upgrade   string           `json:"upgradeCommand,omitempty"`
	Task      *DestinationTask `json:"task,omitempty"`
}

// DestinationInput is the form. Secret is the password at the other server.
type DestinationInput struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Keep        int    `json:"keepDays"`
	Provider    string `json:"provider"`
	Endpoint    string `json:"endpoint"`
	Region      string `json:"region"`
	Bucket      string `json:"bucket"`
	Folder      string `json:"folder"`
	Server      string `json:"server"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Auth        string `json:"auth"`
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
	AccessKey   string `json:"accessKey"`
	SecretKey   string `json:"secretKey"`
	Secret      string `json:"remotePassword"`
}

// StorageInput is the body of any of these actions.
type StorageInput struct {
	DestinationInput
	Site string `json:"siteId"`
	// GB is null for no limit. It counts in billions of bytes, like the page.
	GB       *float64 `json:"limitGB"`
	Display  string   `json:"display"`
	TimeZone string   `json:"timeZone"`
}

// SiteDisk is the space of one site in bytes. A part that nobody could measure yet
// is null. Images has only those that no other site uses. Limit is 0 without one.
type SiteDisk struct {
	ID       string `json:"id"`
	Domain   string `json:"domain"`
	Versions *int64 `json:"versions"`
	Files    *int64 `json:"files"`
	Database *int64 `json:"database"`
	Backups  *int64 `json:"backups"`
	Images   *int64 `json:"images"`
	Total    int64  `json:"total"`
	Limit    int64  `json:"limit,omitempty"`
}

// SiteDisks is the table. MeasuredAt is empty before the first look ended, and
// Measuring says that one runs.
type SiteDisks struct {
	Items      []SiteDisk `json:"items"`
	MeasuredAt string     `json:"measuredAt,omitempty"`
	Measuring  bool       `json:"measuring"`
	Upgrade    string     `json:"upgradeCommand,omitempty"`
}

// DiskLimit is for the pages of a site that has one.
type DiskLimit struct {
	UsedBytes  int64 `json:"usedBytes"`
	LimitBytes int64 `json:"limitBytes"`
}

// CopyProblem reports the codes of this page that are neither a wrong form nor a
// failure of this server.
func CopyProblem(code string) bool {
	return strings.HasPrefix(code, "copy_") || code == "destination_used" || code == "destination_busy" || code == SiteLimit
}

// SiteLimit refuses more files for a site whose limit is reached.
const SiteLimit = "site_limit"

func shortLine(s string, most int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func timeZone(name string) bool {
	_, err := time.LoadLocation(name)
	return err == nil && name != "Local" && len(name) <= 64
}

// maxStorageBody has room for a form with every character escaped.
const maxStorageBody = 8 << 10

// ParseStorage reads one body. Who may use it and whether it fits what is saved
// is for the agent.
func ParseStorage(action string, raw []byte) (in StorageInput, ok bool) {
	f := exactFields(raw, maxStorageBody, &in, "limitGB")
	only := func(names ...string) bool {
		for name := range f {
			if !slices.Contains(names, name) {
				return false
			}
		}
		return f != nil
	}
	switch action {
	case DestinationKey:
		ok = only("server", "port") && len(f) == 2
	case DestinationTest:
		ok = only("id") && validDestination(in.ID)
	case DestinationRemove:
		ok = only("id") && backup.ValidID(in.ID)
	case DestinationSave:
		ok = only("id", "name", "type", "keepDays", "provider", "endpoint", "region", "bucket", "folder", "server", "port", "user", "auth", "address", "fingerprint", "accessKey", "secretKey", "remotePassword") &&
			(!f["id"] || backup.ValidID(in.ID)) && in.Name != "" && shortLine(in.Name, 64) && slices.Contains([]int{0, 7, 14, 30, 90}, in.Keep) && len(in.Fingerprint) <= 128
	case SetDiskLimit:
		ok = only("siteId", "limitGB") && len(f) == 2 && backup.ValidID(in.Site) && (in.GB == nil || *in.GB >= 0.001 && *in.GB <= 1e6)
	case SaveServerDetails:
		ok = only("display", "region", "timeZone") && len(f) == 3 && shortLine(in.Display, 64) && shortLine(in.Region, 64) && timeZone(in.TimeZone)
	}
	return in, ok
}

// LimitBytes is 0 for no limit.
func (in StorageInput) LimitBytes() int64 {
	if in.GB == nil {
		return 0
	}
	return int64(*in.GB * 1e9)
}

// parseStorage reads the request. Password and code are next to the fields of the
// form, so that one answer judges them together.
func parseStorage(r *http.Request, q *Request) bool {
	action := storagePaths[r.URL.Path]
	if action == "" || r.Method != "POST" {
		return false
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Idempotency-Key")) != 0 {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*maxStorageBody))
	defer clear(raw)
	if err != nil {
		return true
	}
	var in struct {
		Password string       `json:"password"`
		Code     *string      `json:"code"`
		Form     formOfAction `json:"form"`
	}
	f := exactFields(raw, 2*maxStorageBody-1, &in)
	want := 1
	if StoragePassword(action) {
		if want++; in.Password == "" || len(in.Password) > 1024 {
			return true
		}
	}
	if f["code"] && (StoragePassword(action) || action == SetDiskLimit) {
		if want++; in.Code == nil || !SixDigits.MatchString(*in.Code) {
			return true
		}
	}
	if f == nil || !f["form"] || len(f) != want {
		return true
	}
	if _, ok := ParseStorage(action, in.Form); !ok {
		return true
	}
	q.Action, q.Body = action, in.Form
	if StoragePassword(action) {
		q.Password = []byte(in.Password)
	}
	if in.Code != nil {
		q.Code = []byte(*in.Code)
	}
	return true
}

type formOfAction []byte

func (f *formOfAction) UnmarshalJSON(raw []byte) error {
	*f = slices.Clone(raw)
	return nil
}
