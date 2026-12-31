// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

// The queued changes of CI. Both give a machine a right, so both ask for the
// password.
const (
	AllowCI      = "ci-allow"
	CICommandsOn = "ci-commands-on"
)

// The changes that the agent makes at once. They take a right away, or prepare
// something that works only after root's command in the terminal.
const (
	CIAddKey      = "ci_key_add"
	CIDiscardKey  = "ci_key_discard"
	CIStopKey     = "ci_key_stop"
	CISetAddress  = "ci_address"
	CICommandsOff = "ci_commands_off"
)

// CIAccessRead reads the page of one site, and CIKeysRead the keys of all.
const (
	CIAccessRead = "ci_access"
	CIKeysRead   = "ci_keys"
)

// ciPaths are the last parts of the addresses of the direct changes.
var ciPaths = map[string]string{
	"ci/add": CIAddKey, "ci/discard": CIDiscardKey, "ci/stop": CIStopKey, "ci/address": CISetAddress, "ci/commands-off": CICommandsOff,
}

// CIAction reports a queued change of CI.
func CIAction(op string) bool { return op == AllowCI || op == CICommandsOn }

// DirectCIAction reports one that the agent makes at once.
func DirectCIAction(action string) bool {
	return slices.Contains([]string{CIAddKey, CIDiscardKey, CIStopKey, CISetAddress, CICommandsOff}, action)
}

// CIRead reports a read of the page or of all keys.
func CIRead(action string) bool { return action == CIAccessRead || action == CIKeysRead }

// Reasons why the page of a site cannot be used now.
const (
	CIUpgradeNeeded = "upgrade_needed"
	CINotOnline     = "not_online"
	CISiteStopped   = "site_stopped"
)

// CIAddressChanged is why an old line no longer works: it names the address
// and the visibility that the site had before.
const CIAddressChanged = "address_changed"

// CIProjectFolder is why a site has no workflow file: the name of its project
// folder, or of the public folder of a static site, has characters with a meaning in a shell.
const CIProjectFolder = "project_folder"

// CIBranchName is why a site has no workflow file: the name of its saved branch
// has characters with a meaning in a workflow, and no other branch may deploy.
const CIBranchName = "branch_name"

// CIPackNames is why a Node.js site has no workflow file: what lies at the top
// of its version has a name that a workflow cannot hold, or is far too much.
const CIPackNames = "pack_names"

// CINodeVersion is why a Node.js site has no workflow file: this release does not
// know the complete image that builds for its version of Node.js.
const CINodeVersion = "node_version"

// CIPythonVersion is the same for a Python site.
const CIPythonVersion = "python_version"

// CIOwnBuild is why a site from a Python image has no workflow file: Keelstead
// has none that builds such an image.
const CIOwnBuild = "own_build"

// CINoLine is why an old key that deployed before cannot do it now: its line is
// no longer in root's file. It works again if the line comes back.
const CINoLine = "no_line"

// CINoBackup stands wherever CI runs commands in a staging copy. Only copies go
// without a backup, once their owner turned the switch on.
const CINoBackup = "Keelstead makes no backup of a staging copy. If a migration fails halfway, its database stays as it is then."

// CIRefusals are the refusals of a change of keys.
var CIRefusals = []string{
	CIUpgradeNeeded, CINotOnline, CISiteStopped, CIAddressChanged,
	"stopped_key", "key_known", "key_missing", "key_not_waiting", "too_many_waiting", "too_many_keys",
}

// The fields that a refusal can name.
const (
	FieldCIName   = "name"
	FieldCIKey    = "publicKey"
	FieldCIServer = "host"
)

// CIInput is what a direct change needs. ID is the fingerprint of a key.
type CIInput struct {
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
	ID        string `json:"keyId"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
}

// ParseCI reads the body of a direct change. The host checks the values.
func ParseCI(action string, raw []byte) (in CIInput, ok bool) {
	f := exactObject(raw, &in)
	has := func(names ...string) bool {
		return f != nil && len(f) == len(names) && !slices.ContainsFunc(names, func(n string) bool { return !f[n] })
	}
	switch action {
	case CIAddKey:
		ok = has("name", "publicKey") && len(in.Name) <= 256 && len(in.PublicKey) <= 1024
	case CIDiscardKey, CIStopKey:
		ok = has("keyId") && site.Fingerprint(in.ID)
	case CISetAddress:
		ok = has("host", "port") && len(in.Host) <= 256
	case CICommandsOff:
		ok = has()
	}
	return
}

// CIAccess is the page Set up CI of one site. Reason says why it cannot be used
// now, and UpgradeCommand is what to run for upgrade_needed. SSH says why a new
// key would not work on this server: root_login, keys_program, accept_env,
// keys_file or ssh_unavailable. docs/CI-CD.md has the sentence for each.
//
// Kind is image or files. Files are the build files that the workflow for
// images needs. Values, Workflow and WorkflowPath are for the environment at
// GitHub that Environment names. GitHub can hand out its secrets to one branch
// only, but has it for private repositories only on some plans. A value whose
// name contains the site belongs to the repository in both forms, because the
// build reads it. Repository is the same for a repository without environments.
//
// Branch is the one that CI deploys. Empty is the default branch of the
// repository. WorkflowReason says why there is no workflow: project_folder,
// branch_name for this branch, or pack_names. Pack is what the workflow of a
// Node.js site sends, as its lines for PACK. For a Go site from files, it is what
// the workflow sends beside the program, and MainPackage is the package that it
// builds. OutputFolder is the folder that the
// workflow of a static site sends: the public folder of the newest version that
// did not come from CI.
type CIAccess struct {
	Kind           string    `json:"kind"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	Keys           []CIKey   `json:"keys"`
	Values         []CIValue `json:"values"`
	Workflow       string    `json:"workflow"`
	WorkflowPath   string    `json:"workflowPath"`
	WorkflowReason string    `json:"workflowReason,omitempty"`
	Environment    string    `json:"environment,omitempty"`
	Repository     *CIForm   `json:"repository,omitempty"`
	Branch         string    `json:"branch"`
	Pack           []string  `json:"pack,omitempty"`
	MainPackage    *string   `json:"mainPackage,omitempty"`
	OutputFolder   string    `json:"outputFolder,omitempty"`
	Files          []CIFile  `json:"files,omitempty"`
	RunCommands    bool      `json:"runCommands"`
	// NoBackup is the sentence that belongs beside RunCommands of a staging copy.
	NoBackup string `json:"noBackup,omitempty"`
	// Last is what any key of the site sent last.
	Last           *CIPush `json:"last,omitempty"`
	LastUse        string  `json:"lastUse,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	UpgradeCommand string  `json:"upgradeCommand,omitempty"`
	SSH            string  `json:"ssh,omitempty"`
}

// CIPush is what CI sent and what became of it. JobID is that of the job, or empty
// if none began. State is running, done or failed. Reason is all that CI heard,
// and Message its sentence. Code is the exact reason, if there is one, and
// Command the text of the command that it is about. The output of a command is
// only in the results of the job. KeyName is the name of the key that sent it,
// or empty for a key without a name or one that is no longer known.
type CIPush struct {
	JobID         string `json:"jobId,omitempty"`
	EnvironmentID string `json:"environmentId"`
	Domain        string `json:"domain"`
	KeyName       string `json:"keyName,omitempty"`
	Commit        string `json:"commit,omitempty"`
	Image         string `json:"image,omitempty"`
	State         string `json:"state"`
	Reason        string `json:"reason,omitempty"`
	Message       string `json:"message,omitempty"`
	Code          string `json:"code,omitempty"`
	Command       string `json:"command,omitempty"`
	// NoBackup is there if commands that can change data ran, or will run,
	// without a backup, because the site is a staging copy.
	NoBackup string `json:"noBackup,omitempty"`
	SentAt   string `json:"sentAt"`
}

// Offer sets the workflow for the environment and for the whole repository.
func (a *CIAccess) Offer(workflow, inRepository, path string) {
	a.Workflow, a.WorkflowPath = workflow, path
	a.Repository.Workflow, a.Repository.WorkflowPath = inRepository, path
}

// CIForm are the values and the workflow for the secrets and variables of a whole
// repository. Every name contains the site, so several sites fit in one.
type CIForm struct {
	Values       []CIValue `json:"values"`
	Workflow     string    `json:"workflow"`
	WorkflowPath string    `json:"workflowPath"`
}

// CIKey is one key. State is waiting, active, stopped or old. Reason is
// went_online, address_changed or, for an old one, no_line. Install and
// Remove are the commands that root runs in the terminal.
type CIKey struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	EndsAt      string `json:"endsAt,omitempty"`
	LastUse     string `json:"lastUse,omitempty"`
	Install     string `json:"install,omitempty"`
	Remove      string `json:"remove,omitempty"`
}

// CIValue is one row of the table for GitHub. Kind is secret or variable. The
// private key never reaches this server, so its row has no value.
type CIValue struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type CIFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// CIKeyList are the keys of all sites.
type CIKeyList struct {
	Items          []SiteCIKey `json:"items"`
	UpgradeCommand string      `json:"upgradeCommand,omitempty"`
	SSH            string      `json:"ssh,omitempty"`
}

type SiteCIKey struct {
	EnvironmentID string `json:"environmentId"`
	Domain        string `json:"domain"`
	CIKey
}

// CIReview is the part of a review about a key that gets its right back.
type CIReview struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Reason      string `json:"reason,omitempty"`
	// Waits says that the key was never installed, so it waits for 24 hours.
	Waits bool `json:"waits,omitempty"`
}
