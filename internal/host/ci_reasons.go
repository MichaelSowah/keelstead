// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// CIReason is all that CI hears about a refusal. Its text is fixed: never a
// path, a variable or the output of a command. A stopped key has its own error.
type CIReason string

const (
	CIStopped        CIReason = "stopped_key"
	CIWrongKind      CIReason = "wrong_kind"
	CIOldRevision    CIReason = "old_revision"
	CIBusy           CIReason = "busy"
	CITooLarge       CIReason = "too_large"
	CIDiskFull       CIReason = "disk_full"
	CISiteLimit      CIReason = management.SiteLimit
	CIVendorMissing  CIReason = "vendor_missing"
	CIArchiveRefused CIReason = "archive_refused"
	CICheckFailed    CIReason = "check_failed"
	CINeedsOperator  CIReason = "needs_operator"
	CIIncomplete     CIReason = "incomplete"
	CIInterrupted    CIReason = "interrupted"
	// Nothing changed yet with the first two. The others say what is true about
	// the data of the site.
	CIBackupFailed  CIReason = "backup_failed"
	CIStartFailed   CIReason = "start_failed"
	CICommandFailed CIReason = "command_failed"
	CINotSwitched   CIReason = "not_switched"
	// CIStillRunning is no end: after 60 minutes the job goes on without the
	// workflow.
	CIStillRunning CIReason = "still_running"
)

var ciSentences = map[CIReason]string{
	CIStopped:        "This key was stopped in Keelstead. Allow it again in the dashboard, on the page Set up CI. After a restore of the server, make a new key.",
	CIWrongKind:      "This site does not take what this workflow sends. Copy the workflow file again from the page Set up CI.",
	CIOldRevision:    "The site changed since this run looked at it. Nothing was changed. Run the workflow again.",
	CIBusy:           "Another change goes on, on this site or on the server. Nothing was changed. Run the workflow again later.",
	CITooLarge:       "The project is too large. A site takes 100 MiB as a ZIP and 500 MiB unpacked, with 50,000 files.",
	CIDiskFull:       "The disk of the server does not have enough room. Nothing was changed.",
	CISiteLimit:      "This site has reached its disk limit. Nothing was changed. Remove something, or raise the limit in the dashboard, on the page Disk usage of the server.",
	CIVendorMissing:  "The packages of the project are missing or not complete: the folder vendor for PHP, or python_packages for Python. Install them before you send the files.",
	CIArchiveRefused: "Keelstead cannot use this archive. The page Deployments shows the reason if the archive arrived complete.",
	CICheckFailed:    "The check of the files failed. The page Deployments shows the reason.",
	CINeedsOperator:  "Somebody has to look at this site in Keelstead before CI can deploy again. Nothing was changed.",
	CIIncomplete:     "The files did not arrive in time. Nothing was changed. Run the workflow again.",
	CIInterrupted:    "The server stopped during this deployment. Look at the state of the site, then run the workflow again.",
	CIBackupFailed:   "The backup before the commands failed. Nothing was changed. The page Deployments shows the reason.",
	CIStartFailed:    "The new version did not start, or one of its checks failed. The earlier version is still online, and no command that can change data has run.",
	CICommandFailed:  "A command that can change data failed, or nobody knows how it ended. The database may have changed. The earlier version is still online. Look at the site in Keelstead before you run this again.",
	CINotSwitched:    "Commands that can change data have finished, but the new version did not go online. The database may have changed already. The earlier version is still online. Look at the site in Keelstead before you run this again.",
	CIStillRunning:   "The deployment still runs. Keelstead goes on without this workflow. Look at the site in Keelstead.",
}

func (r CIReason) Error() string { return string(r) + ": " + ciSentences[r] }

// ciSwitchedOff takes the place of "Run the workflow again" when the owner turned
// the switch off before the first command: another run would put the new code
// online without its migration.
const ciSwitchedOff = "commands_off. CI may no longer run commands that can change data. Nothing was changed. If you run the workflow again, the new version goes online without these commands."

func ciMessage(reason, code string) string {
	if reason == string(CIOldRevision) && code == string(inventory.CISwitchedOff) {
		return ciSwitchedOff
	}
	return ciSentences[CIReason(reason)]
}

// ciEnd is the reason of a job that ended, with its exact code.
type ciEnd struct {
	reason CIReason
	code   string
}

func (e ciEnd) Error() string { return string(e.reason) + ": " + ciMessage(string(e.reason), e.code) }
func (e ciEnd) Unwrap() error { return e.reason }

// CILine is the last line that CI prints for an error, or empty for one that has
// no reason. Nothing else of the error may reach CI.
func CILine(err error) string {
	var end ciEnd
	var reason CIReason
	switch {
	case errors.As(err, &end):
		return end.Error()
	case errors.As(err, &reason):
		return reason.Error()
	}
	return ""
}

// ciError leaves only what CI may hear. An operator finds the rest in the
// dashboard, with the check of the files.
func ciError(ctx context.Context, err error) error {
	var known CIReason
	switch {
	case err == nil || errors.Is(err, inventory.CIStoppedKey):
		return err
	case errors.As(err, &known):
		return known
	case ctx.Err() != nil:
		return CIInterrupted
	}
	return ciCode(err)
}

// ciCode finds the reason. What nobody expected needs a person.
func ciCode(err error) CIReason {
	var known CIReason
	switch {
	case err == nil:
		return ""
	case errors.Is(err, inventory.CIStoppedKey):
		return CIStopped
	case errors.As(err, &known):
		return known
	case errors.Is(err, ErrAdmissionTimeout):
		return CIBusy
	}
	switch resultCode(err) {
	case "busy", "check_running", "check_limit":
		return CIBusy
	case archive.TooLarge:
		return CITooLarge
	case archive.DiskFull:
		return CIDiskFull
	case management.SiteLimit:
		return CISiteLimit
	case "vendor_missing", "lock_missing":
		return CIVendorMissing
	case archive.Refused, "wrong_size", "wrong_sum",
		string(site.StaticProject), string(site.StaticProgram), string(site.StaticLink), string(site.StaticFolder):
		return CIArchiveRefused
	case string(site.FilesImage), string(site.FilesType):
		return CIWrongKind
	case "prepared_changed":
		// Somebody changed the project folder, the PHP version or the writable
		// folders meanwhile. The files themselves are good.
		return CIOldRevision
	case "time_limit",
		// What was sent is wrong, and other files can go online at once.
		wrongPlatform, moduleMissing, noProgram, libcMissing, packagesMissing, string(site.StartMissing), string(site.StartShell):
		return CICheckFailed
	case "interrupted":
		return CIInterrupted
	}
	return CINeedsOperator
}

func resultCode(err error) string {
	if err == nil {
		return ""
	}
	return resultOf(err).Code
}
