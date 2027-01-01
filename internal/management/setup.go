// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// MaxSetup is the whole creation form as sent. The review of one variable
	// has its own limit. Every other action keeps 4 KiB.
	MaxSetup          = 64 << 10
	maxSetupVariables = 500 // A site can have 512, and Laravel gets five.
	Laravel           = "laravel"
	GenericPHP        = "generic php"
	WordPress         = "wordpress"
	WooCommerce       = "woocommerce"
)

// Setup is the one-page creation form. Its values are sealed in the queue
// and never part of a review, a log or a response.
type Setup struct {
	// Reserved by the agent in the review, refused from the browser.
	Environment string `json:"environmentId,omitempty"`

	Type     string  `json:"type,omitempty"`
	Preset   string  `json:"preset,omitempty"`
	Access   string  `json:"access,omitempty"`
	Domain   string  `json:"domain,omitempty"`
	Image    string  `json:"image,omitempty"`
	Digest   string  `json:"digest,omitempty"`
	Port     int     `json:"port,omitempty"`
	Health   string  `json:"healthPath,omitempty"`
	Folder   *string `json:"folder,omitempty"`
	Memory   int64   `json:"memoryMiB,omitempty"`
	Database bool    `json:"database,omitempty"`
	// Empty means PostgreSQL, and a name made from the address.
	DatabaseEngine string `json:"databaseEngine,omitempty"`
	DatabaseName   string `json:"databaseName,omitempty"`

	Migrate   bool            `json:"migrate,omitempty"`
	Key       *SetupKey       `json:"encryptionKey,omitempty"`
	Variables []SetupVariable `json:"variables,omitempty"`
	Workers   int             `json:"workers,omitempty"`
	Scheduler bool            `json:"scheduler,omitempty"`
	Daily     string          `json:"dailyBackup,omitempty"`
	// The first set of saved commands. It replaces Migrate.
	Commands *site.CommandSet `json:"commandSet,omitempty"`

	// Prepared is the check of the files that the site starts with, in place of
	// an image: its record says which PHP image they need and where they are from.
	Prepared string           `json:"preparedId,omitempty"`
	Writable []WritableFolder `json:"writableFolders,omitempty"`
	// Start is the start command of a site that needs one. Python and Groups are
	// what its files were checked with.
	Start  string   `json:"startCommand,omitempty"`
	Python string   `json:"pythonVersion,omitempty"`
	Groups []string `json:"packageGroups,omitempty"`
	// SPA is the choice for a static site, whose Folder is the one to publish.
	SPA *bool `json:"spa,omitempty"`
	// WordPress is for a new one. A project with this preset has none.
	WordPress *SetupWordPress `json:"wordpress,omitempty"`
	// Upstream is the address of the service behind a reverse proxy, which has
	// nothing else besides these. Shown is the one of its IP addresses, with the
	// port, that the operator saw in the form.
	Upstream string `json:"upstream,omitempty"`
	Shown    string `json:"upstreamAddress,omitempty"`
	KeepHost *bool  `json:"keepHost,omitempty"`
	Follow   bool   `json:"follow,omitempty"`
}
type SetupKey struct {
	Mode  string `json:"mode"`
	Value string `json:"value,omitempty"`
}
type SetupVariable struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
	// Link names the variable of the new database that this one is filled from.
	Link string `json:"link,omitempty"`
}

// SetupError tells the browser which limit or rule was missed, and the name
// of the variable if there is one. It never holds a value.
type SetupError struct{ Code, Variable, Field string }

var badSetup = SetupError{Code: "invalid"}

func (s Setup) Spec() site.Spec {
	return site.Spec{Type: s.Type, Domain: s.Domain, Port: s.Port, Health: s.Health}
}

// ConnectionNames are the variables that the new site gets with its database.
func (s Setup) ConnectionNames(set map[string]site.Setting) []string {
	return site.Site{Spec: s.Spec(), NodeClients: s.Type == "node", GoClients: s.Type == "go" && s.Prepared != "",
		OwnImage: site.OwnImage{Clients: s.Type == "docker"}}.ConnectionNames(s.DatabaseEngine, set)
}

// Serving is where the application answers.
func (s Setup) Serving() site.Serving { return site.Serving{Port: s.Port, Health: s.Health} }

// NewDatabase is the database of the new site.
func (s Setup) NewDatabase() site.DatabaseChoice {
	return site.DatabaseChoice{Name: s.DatabaseName, Engine: s.DatabaseEngine}
}

func (s Setup) validDatabase() SetupError {
	if s.DatabaseEngine != "" && s.DatabaseEngine != site.PostgreSQL && s.DatabaseEngine != site.MySQL ||
		!s.Database && s.DatabaseEngine+s.DatabaseName != "" {
		return badSetup
	}
	if s.DatabaseName != "" && site.DatabaseName(s.DatabaseName) != nil {
		return SetupError{Code: "invalid", Field: site.FieldDatabaseName}
	}
	return SetupError{}
}

// FieldWritable names the writable folders of a form in a refusal.
const FieldWritable = "writableFolders"

// validCode checks what the site will run: an image, or files with their folders.
func (s Setup) validCode() SetupError {
	if s.Prepared == "" {
		image, err := site.ParseImage(s.Image)
		if err != nil || image.Digest != "" && image.Digest != s.Digest || site.Image(image.Repository+"@"+s.Digest) != nil || s.Writable != nil && s.Type != "docker" {
			return badSetup
		}
		return s.validFolders("")
	}
	if s.Type == "docker" || !backup.ValidID(s.Prepared) || s.Image+s.Digest != "" || s.Folder == nil || *s.Folder == "" {
		return badSetup
	}
	return s.validFolders(*s.Folder)
}

// FieldStart names the start command in a refusal.
const FieldStart = "startCommand"

// validStart asks for a start command exactly where a site needs one.
func (s Setup) validStart() SetupError {
	files := s.Type == "python" && s.Prepared != ""
	if (s.Python != "") != files || s.Python != "" && !PythonVersion(s.Python) || !files && s.Groups != nil || site.ValidGroups(s.Groups) != nil {
		return badSetup
	}
	if s.Type == "docker" {
		if s.Start == "" {
			return SetupError{} // The image has its own.
		}
	} else if !s.Spec().OwnStart() || s.Prepared == "" {
		if s.Start != "" {
			return badSetup
		}
		return SetupError{}
	}
	if s.Start == "" {
		return SetupError{Code: string(site.StartRequired), Field: FieldStart}
	}
	if _, err := site.ParseStart(s.Start); err != nil {
		return SetupError{Code: startCode(err), Field: FieldStart}
	}
	return SetupError{}
}

func startCode(err error) string {
	var code site.StartError
	if errors.As(err, &code) {
		return string(code)
	}
	return badSetup.Code
}

func (s Setup) validFolders(root string) SetupError {
	return foldersError(Takes(s.Type, s.Writable, root))
}

func foldersError(_ []site.Folder, err error) SetupError {
	var code site.FoldersError
	if errors.As(err, &code) {
		return SetupError{Code: string(code), Field: FieldWritable}
	}
	if err != nil {
		return badSetup
	}
	return SetupError{}
}

// Valid checks a form the way the browser sent it or the queue sealed it.
func (s Setup) Valid() SetupError {
	if s.Type == "static" {
		return s.validStatic()
	}
	if s.Type == "proxy" {
		return s.validProxy()
	}
	laravel := s.Preset == Laravel
	switch {
	case s.Type != "php" && s.Type != "docker" && !s.Spec().OwnStart(), s.Type == "php" && !laravel && s.Preset != GenericPHP && !isWordPress(s.Preset), s.Type != "php" && s.Preset != "",
		s.Spec().Validate() != nil, !s.validAddress(),
		s.Folder == nil || *s.Folder != "" && site.ValidFolder(*s.Folder) != nil,
		(site.Site{Spec: s.Spec()}).ValidateMemory(s.Memory) != nil,
		s.Migrate && !(laravel && s.Database),
		laravel != (s.Key != nil), !laravel && (s.Workers != 0 || s.Scheduler),
		s.Workers < 0 || s.Workers > site.MaxReplicas,
		s.Daily != "" && !dailyTime(s.Daily), s.SPA != nil, s.Upstream != "", s.Shown != "", s.KeepHost != nil, s.Follow:
		return badSetup
	}
	if bad := s.validCode(); bad.Code != "" {
		return bad
	}
	if bad := s.validStart(); bad.Code != "" {
		return bad
	}
	if bad := s.validDatabase(); bad.Code != "" {
		return bad
	}
	if bad := s.validWordPress(); bad.Code != "" {
		return bad
	}
	if c := s.Commands; c != nil && (s.Migrate || c.Empty() && len(c.Files) == 0 || c.Files != nil && s.Prepared == "" || c.Valid() != nil) {
		return SetupError{Code: "invalid", Field: FieldCommands}
	}
	migration := s.Commands != nil && s.Commands.Migration != nil
	if migration && !s.Database {
		return SetupError{Code: "migration_target", Field: FieldCommands}
	}
	if s.Migrate || migration {
		// Migrations only ever change the database Keelstead creates.
		for _, v := range s.Variables {
			if s.ConnectionNames(map[string]site.Setting{v.Name: {}}) == nil {
				return SetupError{Code: "migration_target", Variable: v.Name}
			}
		}
	}
	return s.values()
}

// validStatic checks the form of a static site. Nothing runs there, so it has
// only files, an address and a backup.
func (s Setup) validStatic() SetupError {
	rest := s
	rest.Type, rest.Access, rest.Domain, rest.Health, rest.Prepared, rest.Folder, rest.SPA, rest.Daily = "", "", "", "", "", nil, nil, ""
	if !reflect.DeepEqual(rest, Setup{}) || s.Spec().Validate() != nil || !s.validAddress() || !backup.ValidID(s.Prepared) ||
		s.Folder == nil || site.ValidFolder(*s.Folder) != nil || s.SPA == nil || s.Daily != "" && !dailyTime(s.Daily) {
		return badSetup
	}
	return SetupError{}
}

// validAddress keeps each kind of address to its own kind of access.
func (s Setup) validAddress() bool {
	switch s.Access {
	case "public":
		return site.CheckCustomerDomain(s.Domain) == nil && !strings.HasSuffix(s.Domain, ".localhost")
	case "private":
		return site.PreviewHost(s.Domain)
	}
	return false
}

// Sealed checks a form taken back from the queue. A new site needs the whole
// form and its reserved ID, Continue only the values it asked for.
func (s *Setup) Sealed(whole bool, domain string) bool {
	if s == nil {
		return !whole
	}
	v := *s
	v.Environment = ""
	if whole {
		return backup.ValidID(s.Environment) && s.Domain == domain && v.Valid().Code == ""
	}
	rest := v
	rest.Key, rest.Variables, rest.Prepared, rest.Writable, rest.Port, rest.Health, rest.Start = nil, nil, "", nil, 0, "", ""
	rest.Folder, rest.SPA, rest.WordPress = nil, nil, nil
	return reflect.DeepEqual(rest, Setup{}) && v.again().Code == ""
}

// again checks what Continue may send: values that were asked for, another
// check if the first files were wrong, and where the application answers. The
// host knows the rest of the site and checks these two against it.
func (s Setup) again() SetupError {
	if s.Port < 0 || s.Port > 65535 {
		return SetupError{Code: "invalid", Field: "port"}
	}
	if len(s.Health) > maxHealthPath {
		return SetupError{Code: "invalid", Field: "healthPath"}
	}
	if s.Prepared != "" && !backup.ValidID(s.Prepared) {
		return badSetup
	}
	if (s.Folder == nil) != (s.SPA == nil) || s.SPA != nil && s.Prepared == "" || s.Folder != nil && site.ValidFolder(*s.Folder) != nil {
		return badSetup
	}
	if _, err := site.ParseStart(s.Start); s.Start != "" && err != nil {
		return SetupError{Code: startCode(err), Field: FieldStart}
	}
	if w := s.WordPress; w != nil {
		if *w != (SetupWordPress{Password: w.Password}) {
			return badSetup
		}
		if bad := w.validPassword(); bad.Code != "" {
			return bad
		}
	}
	// The agent knows the type of the site, and which folders it can have. Without
	// a check of files only a Docker site has any.
	kind := "node"
	if s.Prepared == "" {
		kind = "docker"
	}
	if bad := foldersError(Takes(kind, s.Writable, "")); bad.Code != "" {
		return bad
	}
	return s.values()
}

// WithoutValues keeps everything about a form that may be compared or
// fingerprinted for good.
func (s Setup) WithoutValues() Setup {
	s.Variables = slices.Clone(s.Variables)
	for i := range s.Variables {
		s.Variables[i].Value = ""
	}
	if s.Key != nil {
		s.Key = &SetupKey{Mode: s.Key.Mode}
	}
	if s.WordPress != nil {
		w := *s.WordPress
		w.Password = ""
		s.WordPress = &w
	}
	return s
}

// values checks what must never be stored outside the encrypted request.
func (s Setup) values() SetupError {
	if len(s.Variables) > maxSetupVariables {
		return SetupError{Code: "too_many_variables"}
	}
	seen := map[string]bool{}
	for _, v := range s.Variables {
		switch {
		case site.ValidateChanges(map[string]site.Setting{v.Name: {}}) != nil:
			return badSetup
		case len(v.Value) > MaxSetting:
			return SetupError{Code: "value_too_large", Variable: v.Name}
		case !ValidSettingValue(&v.Value):
			return SetupError{Code: "invalid", Variable: v.Name}
		case v.Link != "" && (!s.Database || !(site.Database{ID: "new", Engine: cmp.Or(s.DatabaseEngine, site.PostgreSQL)}).Links(v.Link) ||
			site.ValidateChanges(map[string]site.Setting{v.Name: {Value: v.Value, Secret: v.Secret, Link: v.Link}}) != nil):
			return SetupError{Code: "invalid", Variable: v.Name}
		case seen[v.Name], v.Name == "APP_KEY" && s.Key != nil:
			return SetupError{Code: "setting_conflict", Variable: v.Name}
		case site.Reserved(v.Name):
			return SetupError{Code: "managed_setting", Variable: v.Name}
		case s.Start != "" && s.startSets(v.Name):
			return SetupError{Code: string(site.FilesSetting), Variable: v.Name}
		case s.Folder != nil && *s.Folder != "" && site.ServerVariable(v.Name):
			return SetupError{Code: string(site.FolderSetting), Variable: v.Name}
		}
		seen[v.Name] = true
	}
	if s.Key == nil || s.Key.Mode == "generate" && s.Key.Value == "" {
		return SetupError{}
	}
	if s.Key.Mode != "existing" {
		return badSetup
	}
	if !encryptionKey(s.Key.Value) {
		return SetupError{Code: "encryption_key_invalid"}
	}
	return SetupError{}
}

// startSets reports a variable that belongs to a version with a start command.
// Continue does not name the type, and the host asks again for that one.
func (s Setup) startSets(name string) bool {
	if s.Prepared == "" {
		return false // A finished image decides about its variables.
	}
	spec := s.Spec()
	if spec.Type == "" {
		spec.Type = "go" // Its names are those of all types.
	}
	return spec.Reserves(site.Candidate{Tree: site.Tree{Files: "new", Start: s.Start}}, name)
}

// encryptionKey accepts what Laravel accepts: 32 bytes, or 16 for AES-128.
func encryptionKey(value string) bool {
	text, ok := strings.CutPrefix(value, "base64:")
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	defer clear(raw)
	return ok && err == nil && !strings.ContainsAny(text, "\r\n") && (len(raw) == 32 || len(raw) == 16)
}

func dailyTime(v string) bool {
	return len(v) == 5 && v[2] == ':' && v[:2] <= "23" && v[3:] <= "59" && strings.Trim(v[:2]+v[3:], "0123456789") == ""
}

// setupAction reports whether a body may be as large as the creation form.
func setupAction(action string) bool {
	return action == "setup_preview" || action == "setup-continue_preview"
}

// ImageLookup is what a typed image means in its registry right now.
type ImageLookup struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
	Platform   string `json:"platform"`
	CheckedAt  string `json:"checkedAt"`
	// The saved login that was used. A public image needs none.
	Credential *CredentialUse `json:"credential,omitempty"`
	ImageDescription
}

// ImageDescription is what an image says about itself. All of it is only there
// to fill in a form: the registry can say anything, and the checks at the first
// start decide. Without Folders it could not be read.
type ImageDescription struct {
	// Port is there if the image names exactly one, and Ports if it names more.
	Port  int   `json:"port,omitempty"`
	Ports []int `json:"ports,omitempty"`
	// Folders are those the image keeps data in.
	Folders []string `json:"folders,omitzero"`
	Start   string   `json:"startCommand,omitempty"`
	// Administrator says that the image starts as root, which no site does.
	Administrator bool `json:"administrator,omitempty"`
}

func parseSetup(action string, raw []byte) (*Setup, SetupError) {
	if len(raw) > MaxSetup {
		return nil, SetupError{Code: "setup_too_large"}
	}
	var wire struct {
		Setup
		Address   string            `json:"address"`
		Key       json.RawMessage   `json:"encryptionKey"`
		Variables []json.RawMessage `json:"variables"`
		Commands  json.RawMessage   `json:"commandSet"`
		WordPress json.RawMessage   `json:"wordpress"`
	}
	f := exactFields(raw, MaxSetup, &wire, "folder")
	if f == nil {
		return nil, badSetup
	}
	take := func(keys ...string) bool {
		for _, key := range keys {
			if !f[key] {
				return false
			}
			delete(f, key)
		}
		return true
	}
	s := wire.Setup
	if take("encryptionKey") {
		s.Key = &SetupKey{}
		k := exactFields(wire.Key, MaxSetup, s.Key)
		if !k["mode"] || len(k) > 2 || len(k) == 2 && !k["value"] {
			return nil, badSetup
		}
	}
	if take(FieldWordPress) {
		if s.WordPress = parseWordPress(wire.WordPress, action == "setup-continue_preview"); s.WordPress == nil {
			return nil, badSetup
		}
	}
	take("variables")
	// Count before decoding, so that the reply names the right limit.
	if len(wire.Variables) > maxSetupVariables {
		return nil, SetupError{Code: "too_many_variables"}
	}
	for _, item := range wire.Variables {
		var v SetupVariable
		k := exactFields(item, MaxSetup, &v)
		if n := len(k); n != 3 && !(n == 4 && k["link"] && v.Link != "") || !k["name"] || !k["value"] || !k["secret"] {
			return nil, badSetup
		}
		s.Variables = append(s.Variables, v)
	}
	files := take("preparedId")
	if files && s.Prepared == "" {
		return nil, badSetup
	}
	if take("startCommand") && s.Start == "" && s.Type != "docker" {
		return nil, SetupError{Code: string(site.StartRequired), Field: FieldStart}
	}
	if take("writableFolders") {
		var ok bool
		if s.Writable, ok = parseFolders(raw, FieldWritable); !ok {
			return nil, badSetup
		}
	}
	if action == "setup-continue_preview" {
		if take("port") && s.Port == 0 || take("healthPath") && s.Health == "" || take("folder") && s.Folder == nil || take("spa") && s.SPA == nil || len(f) != 0 {
			return nil, badSetup
		}
		if s.Key == nil && s.WordPress == nil && len(s.Variables) == 0 && s.Prepared == "" && s.Writable == nil && s.Start == "" && s.Folder == nil && s.SPA == nil && s.Serving() == (site.Serving{}) {
			return nil, SetupError{}
		}
		return &s, s.again()
	}
	// A private site has a reserved address where a public one has a domain.
	name := "domain"
	if s.Access == "private" {
		name, s.Domain = "address", wire.Address
	}
	if s.Type == "static" {
		if !files || !take("type", "access", name, "folder", "spa", "dailyBackup") || len(f) != 0 || wire.Variables != nil {
			return nil, badSetup
		}
		s.Health = "/"
		return &s, s.Valid()
	}
	if s.Type == "proxy" {
		take("keepHost") // Without it, the kind of address decides.
		if take("upstreamAddress") && s.Shown == "" {
			return nil, badSetup
		}
		if files || !take("type", "access", name, "upstream", "healthPath", "follow", "dailyBackup") || len(f) != 0 || wire.Variables != nil {
			return nil, badSetup
		}
		return &s, s.Valid()
	}
	// A form from before MySQL has neither of them.
	take("databaseEngine")
	take("databaseName")
	// Nor has one from before saved commands.
	if take("commandSet") {
		set, ok := parseCommandSet(wire.Commands)
		if !ok {
			return nil, SetupError{Code: "invalid", Field: FieldCommands}
		}
		if !set.Empty() || len(set.Files) > 0 || set.Files != nil && !files {
			s.Commands = &set
		}
	}
	if s.Type == "python" && files && !take("pythonVersion", "packageGroups") {
		return nil, badSetup
	}
	if !files && !take("image", "digest") || s.Type == "php" && !take("preset") || !take("type", "access", name, "port", "healthPath", "folder", "memoryMiB",
		"database", "migrate", "workers", "scheduler", "dailyBackup") || len(f) != 0 || wire.Variables == nil {
		return nil, badSetup
	}
	if s.Folder == nil {
		s.Folder = new(string)
	} else if *s.Folder == "" {
		return nil, badSetup
	}
	return &s, s.Valid()
}

// SetupRefusal explains why the body of a setup review was refused.
func SetupRefusal(action string, raw []byte) SetupError {
	_, e := parseSetup(action, raw)
	return e
}

func parseSetupAction(action string, raw []byte) (in Confirmation, ok bool) {
	if setupAction(action) {
		var e SetupError
		in.Setup, e = parseSetup(action, raw)
		return in, e.Code == ""
	}
	f := exactObject(raw, &in)
	return in, len(f) == 2 && f["draftId"] && f["planDigest"] && backup.ValidID(in.Draft) && PlanHash.MatchString(in.Plan)
}

// LookupBody returns the image to look up in its registry.
func LookupBody(raw []byte) (string, bool) {
	var in struct {
		Image string `json:"image"`
	}
	f := exactObject(raw, &in)
	_, err := site.ParseImage(in.Image)
	return in.Image, len(f) == 1 && f["image"] && err == nil
}
