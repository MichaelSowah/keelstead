// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inventory"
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
	CIVendorMissing  CIReason = "vendor_missing"
	CIArchiveRefused CIReason = "archive_refused"
	CICheckFailed    CIReason = "check_failed"
	CINeedsOperator  CIReason = "needs_operator"
	CIIncomplete     CIReason = "incomplete"
	CIInterrupted    CIReason = "interrupted"
)

var ciSentences = map[CIReason]string{
	CIStopped:        "This key was stopped in Keelstead. Allow it again in the dashboard, on the page Set up CI. After a restore of the server, make a new key.",
	CIWrongKind:      "This site does not take what this workflow sends. Copy the workflow file again from the page Set up CI.",
	CIOldRevision:    "The site changed since this run looked at it. Nothing was changed. Run the workflow again.",
	CIBusy:           "Another change goes on, on this site or on the server. Nothing was changed. Run the workflow again later.",
	CITooLarge:       "The project is too large. A site takes 100 MiB as a ZIP and 500 MiB unpacked, with 50,000 files.",
	CIDiskFull:       "The disk of the server does not have enough room. Nothing was changed.",
	CIVendorMissing:  "The project has a composer.json, but the folder vendor is missing or not complete. Run composer install before you send the files.",
	CIArchiveRefused: "Keelstead cannot use this archive. The page Deployments shows the reason if the archive arrived complete.",
	CICheckFailed:    "The check of the files failed. The page Deployments shows the reason.",
	CINeedsOperator:  "Somebody has to look at this site in Keelstead before CI can deploy again. Nothing was changed.",
	CIIncomplete:     "The files did not arrive in time. Nothing was changed. Run the workflow again.",
	CIInterrupted:    "The server stopped during this deployment. Look at the state of the site, then run the workflow again.",
}

func (r CIReason) Error() string { return string(r) + ": " + ciSentences[r] }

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
	case "vendor_missing", "lock_missing":
		return CIVendorMissing
	case archive.Refused, "wrong_size", "wrong_sum":
		return CIArchiveRefused
	case string(site.FilesImage), string(site.FilesType):
		return CIWrongKind
	case "prepared_changed":
		// Somebody changed the project folder, the PHP version or the writable
		// folders meanwhile. The files themselves are good.
		return CIOldRevision
	case "time_limit":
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
