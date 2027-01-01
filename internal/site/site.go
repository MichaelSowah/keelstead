// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package site defines the contract for sites and deployment plans.
package site

import (
	_ "crypto/sha256" // Register the digest algorithm used by distribution/reference.
	"errors"
	"net"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/distribution/reference"
)

type Spec struct {
	Domain, Type string
	Port         int
	Health       string
	SPA          bool
}

type Site struct {
	Recovery  bool
	MemoryMiB int64
	// GraceSeconds is saved for the next start, like the memory. 0 is the default.
	GraceSeconds int `json:",omitzero"`
	// ID is the environment UUID used by every deployment, grant and secret.
	// ApplicationID links sibling environments to the original production UUID.
	ApplicationID, EnvironmentName string
	BaselineID                     string
	Uploads                        bool
	Database                       Database
	Config                         int64
	Spec
	ID, ServerID, CreatedAt string
	Repository              string
	Revision                int64
	Candidate               Candidate
	Active                  Candidate
	Mode                    string
	Stopped                 bool
	Live                    Runtime
	// Rooted is set once any published release had its own folder or files.
	// The route then reads both for each release, also after a rollback.
	Rooted bool `json:",omitzero"`
	// Chosen is set once any published version of a static site had choices of
	// its own. The route then reads them for each version, see Static.
	Chosen bool `json:",omitzero"`
	// Forwarded is set once any published version of a proxy had choices of its
	// own. The route then reads them for each version, see Candidate.Host.
	Forwarded bool `json:",omitzero"`
	// Follows is set for a proxy that takes a new address of its service itself.
	Follows bool `json:",omitzero"`
	// NodeClients is set for a site whose database address Node.js clients read.
	NodeClients bool `json:",omitzero"`
	// GoClients is the same for Go. A Python site always has its own.
	GoClients bool `json:",omitzero"`
	// WordPress is set for a site that runs it.
	WordPress WordPress `json:",omitzero"`
	OwnImage
	// Private is set until a site is put online for the first time.
	Private bool `json:",omitzero"`
	// Further are the databases after the first one, oldest first.
	Further []Database `json:",omitempty"`
	// Route has the further names, imported certificates and routing settings.
	Route *Route `json:",omitempty"`
}

// Databases lists every managed database. The first one is the main one.
func (s Site) Databases() []Database {
	if s.Database.ID == "" {
		return nil
	}
	return append([]Database{s.Database}, s.Further...)
}

// Equal compares every field, databases included.
func (s Site) Equal(other Site) bool { return reflect.DeepEqual(s, other) }

// Provisioning reports whether a database is reserved but not ready, or whether
// its removal stopped halfway.
func (s Site) Provisioning() bool {
	return slices.ContainsFunc(s.Databases(), func(d Database) bool { return d.State == "provisioning" || d.State == DatabaseRemoving })
}

// HasFolders reports whether the route reads a folder for each release.
func (s Site) HasFolders() bool { return s.Rooted || s.Active.Folder != "" || s.Active.Files != "" }

// HasChoices reports whether the route reads the choices of each version.
func (s Site) HasChoices() bool { return s.Chosen || s.Active.Static.Chosen() }

// Runtime is observed from Docker and HTTP, never persisted in the inventory.
type Runtime struct {
	State     string
	Health    string
	StartedAt time.Time
	MemoryMiB int64 `json:"-"`
}

const MaxTail = 10000

// Candidate identifies one private deployment attempt, never a public route.
type Candidate struct {
	Digest, IndexHash                                         string
	Origin                                                    Origin
	Config                                                    int64
	Runtime                                                   string
	ID, Image, Step, Failure, ContainerID, ReleaseID, ImageID string
	Port                                                      uint16
	// Folder is what the release serves from or starts in. Files is the
	// digest of a proxy bundle. Omit empty values: plan hashes and backup
	// manifests without a folder must stay identical to earlier releases.
	Folder string `json:",omitzero"`
	Files  string `json:",omitzero"`
	Label  string `json:",omitzero"`
	// Names is set when this release gets the standard database variables.
	Names bool `json:",omitzero"`
	// Serving is empty for a release from before inventory 31.
	Serving Serving `json:",omitzero"`
	// Tree is set for a version from files.
	Tree Tree `json:",omitzero"`
	// Static is set for a version of a static site since inventory 37.
	Static Static `json:",omitzero"`
	// Host says which name a version of a proxy sends to its service, see
	// SendsUpstream.
	Host string `json:",omitzero"`
}

func (c Candidate) Open() bool {
	return c.ID != "" && c.Step != "failed" && c.Step != "discarded"
}

func (s Site) State() string {
	if s.Stopped {
		return "stopped"
	}
	if s.Revision > 0 {
		return s.Mode + "-active"
	}
	if s.Candidate.Open() {
		return "private-" + s.Candidate.Step
	}
	return "registered"
}

func Repository(name string) error {
	if Image(name+"@sha256:"+strings.Repeat("0", 64)) != nil {
		return errors.New("expected a fully qualified repository without tag or digest")
	}
	return nil
}

func (s Site) Allows(image string) error {
	if err := Image(image); err != nil {
		return err
	}
	repo, _, _ := strings.Cut(image, "@")
	if s.Repository == "" || s.Repository != repo {
		return errors.New("image repository is not authorized for this site")
	}
	return nil
}

type Plan struct {
	Site            Site
	Image, Platform string
	Folder          string
}

var (
	label       = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	healthPath  = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	ErrMissing  = errors.New("site not found")
	ErrConflict = errors.New("domain already registered with different settings")
)

// Domain returns the single key used for registration, lookup and routing.
func Domain(value string) (string, error) {
	invalid := errors.New("expected an ASCII domain such as app.example.com")
	if !isASCII(value) {
		return "", invalid
	}
	name := strings.ToLower(strings.TrimSuffix(value, "."))
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 || strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", invalid
	}
	for _, part := range labels {
		if !label.MatchString(part) {
			return "", invalid
		}
	}
	return name, nil
}

// Keep Domain usable for looking up and retiring pre-reservation sites.
// Every assignment, including a future cutover target, must also pass this check.
var managementHost = regexp.MustCompile(`(?i)^ks-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.localhost\.?$`)

func CheckCustomerDomain(name string) error {
	if managementHost.MatchString(name) {
		return errors.New(name + " is reserved for the Keelstead management listener")
	}
	if previewReserved.MatchString(name) {
		return errors.New(name + " is reserved for private sites")
	}
	return nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

func (s Spec) Direct() bool { return s.Type == "static" || s.Type == "proxy" }

func (s Spec) Container() bool {
	return s.Type == "php" || s.Type == "go" || s.Type == "docker" || s.Type == "node" || s.Type == "python"
}

var pythonVersion = regexp.MustCompile(`^Python 3\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// OtherProgram is recorded for a version of a Go site whose program was not made
// with Go. It runs the same way.
const OtherProgram = "program"

// ValidRuntime checks what the engine found for a type whose version matters
// again at every later start. A type without a rule takes anything.
func (s Spec) ValidRuntime(runtime string) bool {
	switch s.Type {
	case "node":
		return ValidNodeRuntime(runtime)
	case "python":
		return ValidPythonRuntime(runtime)
	}
	return true
}

// SameRuntime reports a type that must run exactly the version that was tested.
func (s Spec) SameRuntime() bool { return s.Type == "node" || s.Type == "python" }

// ValidPythonRuntime is ValidNodeRuntime for Python. Your own image can have
// any stable version of it.
func ValidPythonRuntime(runtime string) bool { return pythonVersion.MatchString(runtime) }

var nodeVersion = regexp.MustCompile(`^Node[.]js v(24|26)\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// Use the same exact release syntax for probes and persisted deployments.
func ValidNodeRuntime(runtime string) bool { return nodeVersion.MatchString(runtime) }

// Validate checks the application type and its HTTP configuration.
func (s Spec) Validate() error {
	if name, err := Domain(s.Domain); err != nil || name != s.Domain {
		return errors.New("expected a normalized site domain")
	}
	if s.SPA && s.Type != "static" {
		return errors.New("--spa requires a static site")
	}
	if s.Direct() {
		if s.Port != 0 || (s.Type == "static" && s.Health != "/") {
			return errors.New("unexpected port or static readiness path")
		}
		return validateHealth(s.Health)
	}
	if !s.Container() {
		return errors.New("choose --type=php, go, node, python, docker, static or proxy")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("--port must be between 1 and 65535")
	}
	return validateHealth(s.Health)
}

func validateHealth(value string) error {
	if len(value) > 1024 || !healthPath.MatchString(value) || strings.Contains(value, "//") ||
		strings.Contains(value+"/", "/../") || strings.Contains(value+"/", "/./") {
		return errors.New("--health must be an absolute HTTP path without query, fragment or traversal")
	}
	return nil
}

// Image validates syntax only. Registry authorization and manifest selection
// must happen before the engine starts a candidate.
func Image(value string) error {
	invalid := errors.New("expected a fully qualified image pinned by SHA-256 digest, without a tag")
	if len(value) > 330 || !strings.Contains(value, "@sha256:") {
		return invalid
	}
	ref, err := reference.Parse(value)
	if err != nil {
		return invalid
	}
	pinned, ok := ref.(reference.Canonical)
	if !ok || pinned.String() != value || pinned.Digest().Algorithm() != "sha256" {
		return invalid
	}
	if _, tagged := ref.(reference.Tagged); tagged {
		return invalid
	}
	registry := reference.Domain(pinned)
	if registry == "" || registry != strings.ToLower(registry) {
		return invalid
	}
	host := registry
	if strings.Contains(registry, ":") && !strings.HasSuffix(registry, "]") {
		h, p, err := net.SplitHostPort(registry)
		port, parseErr := strconv.ParseUint(p, 10, 16)
		if err != nil || parseErr != nil || port == 0 {
			return invalid
		}
		host = h
	}
	if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return nil
	}
	if _, err := Domain(host); err != nil && host != "localhost" {
		return invalid
	}
	return nil
}

func (s Site) MemoryLimit() int64 {
	if s.MemoryMiB == 0 {
		return defaultMemory
	}
	return s.MemoryMiB
}

// nodeFilesMemory is for a new Node.js or Python site from files. Node.js itself
// takes a good part of the default, and each worker of a Python server has the
// whole application.
const nodeFilesMemory = 512

// CopyMemory is what a new staging copy of this site gets.
func (s Site) CopyMemory() int64 {
	if s.Managed {
		// Only the image knows what it needs, and production has shown it.
		return max(nodeFilesMemory, s.MemoryLimit())
	}
	if (s.Type == "node" || s.Type == "python") && s.Active.FromFiles() {
		return nodeFilesMemory
	}
	return defaultMemory
}
func (s Site) ValidateMemory(n int64) error {
	if s.Direct() || n < 128 || n > 65536 || s.Type == "php" && n < 256 {
		return errors.New("memory requires 128–65536 MiB for container sites, at least 256 for PHP")
	}
	return nil
}
