// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type filesManager interface {
	SiteID(string) (string, error)
	CheckFiles(context.Context, string, management.CheckInput, func(management.FileCheck)) (management.FileCheck, error)
	PrepareArchive(context.Context, string, host.FileSource, io.Reader, management.CheckInput, string, func(management.FileCheck)) (management.FileCheck, error)
	ManagementFiles(context.Context, string) (management.SiteFiles, error)
}

func filesCommand(args []string, out, errs io.Writer, m filesManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		return invalid()
	}
	switch args[0] {
	case "prepare":
		in, file, ok := filesFlags(args[2:])
		if !ok {
			return invalid()
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		return prepareFiles(ctx, domain, in, file, out, errs, m)
	case "list", "show":
		if len(args) != map[string]int{"list": 2, "show": 3}[args[0]] {
			return invalid()
		}
		id, err := m.SiteID(domain)
		if err != nil {
			return operationError(errs, err)
		}
		page, err := m.ManagementFiles(context.Background(), id)
		if err != nil {
			return operationError(errs, err)
		}
		if page.Reason != "" {
			text := "This site cannot run files: " + page.Reason
			if page.Upgrade != "" {
				text = "Run this first: " + page.Upgrade
			}
			fmt.Fprintln(errs, text)
			return 1
		}
		if args[0] == "list" {
			listChecks(out, domain, page)
			return 0
		}
		for _, c := range page.Checks {
			if c.ID == args[2] {
				showCheck(out, c)
				return 0
			}
		}
		fmt.Fprintln(errs, "No such check. They end after 24 hours.")
		return 1
	}
	return invalid()
}

func filesFlags(args []string) (in management.CheckInput, file string, ok bool) {
	flags := flag.NewFlagSet("files", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&file, "zip", "", "ZIP on this server")
	flags.StringVar(&in.Commit, "commit", "", "full ID of a commit")
	flags.StringVar(&in.PHP, "php", "", "PHP version")
	flags.StringVar(&in.Node, "node", "", "Node.js version")
	flags.StringVar(&in.Python, "python", "", "Python version")
	flags.Func("groups", "extras and groups of a Python project, separated by commas", func(names string) error {
		in.Groups = []string{}
		if names != "" {
			in.Groups = strings.Split(names, ",")
		}
		return site.ValidGroups(in.Groups)
	})
	flags.StringVar(&in.Start, "start", "", "start command of a Node.js, Python or Go site")
	online := flags.Bool("online", false, "the files that are online, for another image")
	folder := func(kind string) func(string) error {
		return func(path string) error {
			in.Writable = append(in.Writable, management.WritableFolder{Path: path, Kind: kind})
			_, err := management.WritableFolders(in.Writable, "", true) // The site decides about hidden ones.
			return err
		}
	}
	flags.Func("writable", "folder that starts fresh with each version", folder("version"))
	flags.Func("keep", "folder that stays the same for all versions", folder("kept"))
	if flags.Parse(args) != nil || flags.NArg() != 0 || file != "" && in.Commit != "" {
		return in, "", false
	}
	in.Source = "git"
	if file != "" {
		in.Source = "files"
	}
	if *online {
		if in.Source, ok = "online", file == "" && in.Commit == "" && in.Writable == nil; !ok {
			return in, "", false
		}
	}
	return in, file, in.Commit == "" || host.ValidCommit(in.Commit)
}

func prepareFiles(ctx context.Context, domain string, in management.CheckInput, file string, out, errs io.Writer, m filesManager) int {
	last := ""
	report := func(c management.FileCheck) {
		for _, s := range c.Steps {
			if s.State == "running" && s.ID != last {
				last = s.ID
				packages := "Installing packages"
				if c.PHP+c.Python == "" {
					packages = "Checking the build"
				}
				fmt.Fprintln(out, map[string]string{"get": "Getting the files", "unpack": "Unpacking and checking", "packages": packages}[s.ID])
			}
		}
	}
	var c management.FileCheck
	var err error
	if file == "" {
		c, err = m.CheckFiles(ctx, domain, in, report)
	} else {
		f, e := os.Open(file)
		if e != nil {
			return operationError(errs, e)
		}
		defer f.Close()
		h := sha256.New()
		n, e := io.Copy(h, f)
		if e == nil {
			_, e = f.Seek(0, io.SeekStart)
		}
		if e != nil {
			return operationError(errs, e)
		}
		c, err = m.PrepareArchive(ctx, domain, host.FileSource{Origin: "zip", Size: n, SHA256: fmt.Sprintf("%x", h.Sum(nil))}, f, in, filepath.Base(file), report)
	}
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(errs, "Stopped. Nothing was kept and the site is unchanged.")
		return 1
	case err != nil:
		fmt.Fprintln(errs, refusalText(err))
		fmt.Fprintln(errs, "The site is unchanged.")
		return 1
	}
	showCheck(out, c)
	fmt.Fprintln(out, "Nothing is online yet. These files wait for 24 hours.")
	return 0
}

// refusalText adds the details of a refusal that has no sentence of its own.
func refusalText(err error) string {
	var r *management.CheckRefusal
	if !errors.As(err, &r) {
		return err.Error()
	}
	text := r.Error()
	if r.Until != "" {
		text += ", again at " + r.Until
	}
	return text
}

func listChecks(out io.Writer, domain string, page management.SiteFiles) {
	if s := page.Source; s.Repository != "" {
		fmt.Fprintf(out, "Source of %s: %s, branch %s\n", domain, s.Repository, s.Branch)
	} else {
		fmt.Fprintf(out, "Source of %s: ZIP files\n", domain)
	}
	if len(page.Checks) == 0 {
		fmt.Fprintln(out, "No checked files wait.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	program := "PHP"
	if c := page.Checks[0]; c.Node != "" {
		program = "NODE.JS"
	} else if c.Python != "" {
		program = "PYTHON"
	} else if c.PHP == "" {
		program = "VERSION"
	}
	fmt.Fprintf(w, "ID\tSTATE\tFILES\t%s\tSTARTED\tENDS\n", program)
	for _, c := range page.Checks {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, checkState(c), fromText(c), cmp.Or(c.PHP+c.Node+c.Python, "—"), c.StartedAt, c.ExpiresAt)
	}
	w.Flush()
}

func checkState(c management.FileCheck) string {
	if c.Changed != "" {
		return c.State + ", check again"
	}
	return c.State
}

func fromText(c management.FileCheck) string {
	switch {
	case c.Commit != nil:
		return "commit " + c.Commit.ShortID
	case c.File != "":
		return fmt.Sprintf("%q", c.File)
	}
	return c.Source
}

func showCheck(out io.Writer, c management.FileCheck) {
	fmt.Fprintf(out, "Check %s: %s\n", c.ID, checkState(c))
	fmt.Fprintf(out, "From: %s\n", fromText(c))
	if k := c.Commit; k != nil {
		fmt.Fprintf(out, "Commit: %s\n  %q by %q, %s\n", k.ID, k.Message, k.Author, k.At)
	}
	if r := c.Refusal; r != nil {
		fmt.Fprintln(out, "Reason:", strings.TrimSpace(strings.Join([]string{r.Code, r.Reason}, " ")))
		if r.Entry != "" {
			fmt.Fprintf(out, "Entry: %q\n", r.Entry)
		}
		if r.Limit != 0 || r.Found != 0 {
			fmt.Fprintf(out, "Limit: %d, found: %d\n", r.Limit, r.Found)
		}
		for _, d := range [][2]string{{"Host", r.Host}, {"Package", strings.TrimSpace(r.Package + " " + r.Version)}, {"Extension", r.Extension}, {"Needs", r.Needs}, {"Tried with PHP", r.PHP}} {
			if d[1] != "" {
				fmt.Fprintf(out, "%s: %q\n", d[0], d[1])
			}
		}
		for _, p := range r.Packages {
			fmt.Fprintf(out, "  %s %s\n", p.Name, strings.Join(p.Systems, ", "))
			if p.Use != "" {
				fmt.Fprintln(out, "    use instead:", p.Use)
			}
		}
		if r.Output != "" {
			fmt.Fprintln(out, map[bool]string{true: "The installer wrote:", false: "Composer wrote:"}[c.Python != ""])
			for line := range strings.Lines(r.Output) {
				fmt.Fprintf(out, "  %q\n", strings.TrimRight(line, "\r\n"))
			}
		}
		if r.Until != "" {
			fmt.Fprintln(out, "Again at:", r.Until)
		}
		if r.Command != "" {
			if r.Program != "" || r.Code == "package_list_missing" {
				fmt.Fprintln(out, "Run in your project:", r.Command)
			} else {
				fmt.Fprintln(out, "Run once as root:", r.Command)
			}
		}
	}
	if c.State != "ready" {
		return
	}
	version := "PHP: " + c.PHP
	switch {
	case c.Node != "":
		version = "Node.js: " + c.Node
	case c.Python != "":
		version = "Python: " + c.Python
	case len(c.Programs) > 0:
		version = "Programs:"
		for _, p := range c.Programs {
			version += fmt.Sprintf("\n  %q, Go %s, %s", p.Path, cmp.Or(p.Go, "—"), p.Arch)
			if p.Unsupported != "" {
				version += ", which gets no more security fixes"
			}
		}
	}
	if c.Command != "" {
		version += "\nStart command: " + c.Command
	}
	fmt.Fprintf(out, "%s\nFiles: %d, %d bytes\n", version, c.Files, c.Bytes)
	if p := c.Packages; p != nil && c.PHP+c.Python != "" {
		name, by := "PHP packages:", "installed by Composer"
		if c.Python != "" {
			name, by = "Python packages:", "installed from "+p.List
		}
		fmt.Fprintln(out, name, map[string]string{"sent": "sent with the files", "none": "none"}[p.State]+map[bool]string{true: fmt.Sprintf("%s: %d", by, p.Count)}[p.State == "installed"])
	}
	for _, name := range c.Migrations {
		fmt.Fprintf(out, "New migration: %q\n", name)
	}
	for _, n := range c.Notices {
		fmt.Fprintf(out, "%s (%d): %q\n", n.Code, n.Total, n.Items)
	}
}
