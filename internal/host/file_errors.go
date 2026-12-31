// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// errStopped is the cause when somebody pressed Stop.
var errStopped = errors.New("stopped")

// checkRefusal turns what archives and GitHub answer into the form that the
// dashboard shows. It leaves every other error as it is.
func checkRefusal(err error) error {
	var known *management.CheckRefusal
	var code agent.Refusal
	var asked *github.Error
	var packages *composer.Refusal
	switch {
	case errors.As(err, &packages):
		return packagesRefusal(packages)
	case err == nil || errors.As(err, &known) || errors.As(err, &code):
		return err
	case archive.Reason(err) != nil:
		r := archive.Reason(err)
		if r.Reason == archive.FolderBlocked {
			// The settings of a site call it the same.
			return &management.CheckRefusal{Code: string(site.FoldersFile), Entry: r.Entry, Text: r.Error()}
		}
		return &management.CheckRefusal{Code: r.Code, Reason: r.Reason, Entry: r.Entry, Limit: r.Limit, Found: r.Found, Text: r.Error()}
	case errors.Is(err, archive.ErrHelper):
		return &management.CheckRefusal{Code: "helper_missing", Command: archive.HelperCommand, Text: err.Error()}
	case archive.Full(err):
		return &management.CheckRefusal{Code: archive.DiskFull, Reason: "disk", Text: "the disk is full"}
	case errors.Is(err, github.ErrTooLarge):
		return &management.CheckRefusal{Code: archive.TooLarge, Reason: archive.SentBytes, Limit: maxArchive, Found: maxArchive + 1, Text: err.Error()}
	case errors.As(err, &asked):
		r := &management.CheckRefusal{Code: asked.Code, Text: err.Error()}
		if asked.Code == github.Moved {
			r.Code = github.Unreachable
		}
		if !asked.Until.IsZero() {
			r.Until = asked.Until.UTC().Format(time.RFC3339)
		}
		return r
	case errors.Is(err, context.DeadlineExceeded):
		return &management.CheckRefusal{Code: "time_limit", Text: "it took too long"}
	}
	return err
}

// shownOutput is how much of Composer's output a check keeps.
const shownOutput = 16 << 10

// packagesRefusal keeps everything that the screen names. A limit counts the
// same things here as for an archive.
func packagesRefusal(r *composer.Refusal) *management.CheckRefusal {
	out := &management.CheckRefusal{Code: r.Code, Reason: r.Reason, Limit: r.Limit, Found: r.Measured, Command: r.Command, Host: r.Host, Package: r.Package, Version: r.Version,
		Extension: r.Extension, Needs: r.Needs, PHP: r.PHP, Available: r.Available, Output: r.Output, OutputCut: r.Cut, Text: strings.TrimPrefix(r.Error(), r.Code+": ")}
	for _, p := range r.Packages {
		out.Packages = append(out.Packages, management.BuildPackage{Name: p.Name, Use: p.Use})
	}
	if r.What != "" {
		out.Reason = r.What
		if r.What == "bytes" {
			out.Reason = archive.UnpackedBytes
		}
	}
	if more := len(out.Output) - shownOutput; more > 0 {
		out.Output, out.OutputCut = strings.ToValidUTF8(out.Output[more:], ""), true
	}
	return out
}

// resultOf is the refusal that the record of a check keeps. An error that
// nobody expected has no details there, because it can name anything.
func resultOf(err error) *management.CheckRefusal {
	err = checkRefusal(err)
	var known *management.CheckRefusal
	if errors.As(err, &known) {
		return known
	}
	var code agent.Refusal
	if errors.As(err, &code) {
		return &management.CheckRefusal{Code: string(code), Text: err.Error()}
	}
	return &management.CheckRefusal{Code: "unavailable", Text: err.Error()}
}
