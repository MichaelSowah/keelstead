// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

type siteManager interface {
	LaunchStaging(context.Context, string, string, string) (site.Candidate, error)
	AllocateStaging(context.Context, string, string, string) (site.Site, error)
	CloneBaseline(string, string, int64, string) (site.CloneBaseline, error)
	AuthorizeOrigin(context.Context, string, string, bool) (site.Origin, error)
	AuthorizePrivate(context.Context, string, string, bool) (site.Origin, error)
	PrepareRelease(context.Context, string, host.DirectRelease) (host.Prepared, error)
	SiteDatabase(context.Context, string, string) (site.Database, error)
	Create(site.Spec) (site.Site, error)
	List() ([]site.Site, error)
	Status(string) (site.Site, error)
	Preview(string, string, *string) (site.Plan, error)
	Authorize(string, string) error
	LaunchFolder(context.Context, string, string, *string, int64) (site.Candidate, error)
	DeployImage(context.Context, string, string, *string, int64) error
	LaunchPrepared(context.Context, string, string, *string, int64) (site.Candidate, error)
	ChangeFolder(context.Context, string, string, int64) (host.Prepared, error)
	Discard(string, string) error
	Activate(context.Context, string, string, string, int64) error
	Rollback(context.Context, string, int64) error
	Reconcile(context.Context) error
	Lifecycle(context.Context, string, string, int64) error
	Logs(context.Context, string, int, bool, io.Writer) error
}

// SSH may close its output pipe without delivering SIGHUP. Poll for a
// disconnect while queued without consuming stdin or printing every poll.
func checkOutput(out io.Writer) error {
	if f, ok := out.(*os.File); ok {
		fds := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLOUT}}
		if _, err := unix.Poll(fds, 0); err != nil && !errors.Is(err, unix.EINTR) {
			return err
		}
		if fds[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0 {
			return context.Canceled
		}
	}
	return nil
}

func rollbackReporter(out io.Writer) func(string) error { return waitReporter(out, "Rollback") }
func waitReporter(out io.Writer, operation string) func(string) error {
	var last string
	return func(reason string) error {
		if err := checkOutput(out); err != nil {
			return err
		}
		if reason == "" || last == reason {
			return nil
		}
		last = reason
		_, err := fmt.Fprintf(out, "%s waiting for %s. Press Ctrl-C to withdraw.\n", operation, reason)
		return err
	}
}

func siteCommand(args []string, out, errs io.Writer, manager siteManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintln(errs, "Site:", err)
		if errors.Is(err, host.ErrPending) {
			return 3
		}
		return 1
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" ||
		(len(args) == 2 && (args[1] == "--help" || args[1] == "-h")) {
		fmt.Fprintln(out, usage)
		return 0
	}
	if args[0] == "reconcile" {
		if len(args) != 1 {
			return invalid()
		}
		if err := manager.Reconcile(context.Background()); err != nil {
			return failed(err)
		}
		fmt.Fprintln(out, "No pending route changes.")
		return 0
	}
	if args[0] == "list" {
		if len(args) != 1 {
			return invalid()
		}
		items, err := manager.List()
		if err != nil {
			return failed(err)
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "DOMAIN\tTYPE\tPORT\tHEALTH PATH\tREVISION\tSTATE\tCONTAINER\tREADINESS")
		for _, s := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n", s.Domain, s.Type, portLabel(s), s.Health, s.Revision, s.State(), value(s.Live.State), value(s.Live.Health))
		}
		if err := tw.Flush(); err != nil {
			return failed(err)
		}
		return 0
	}
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		fmt.Fprintln(errs, err)
		return 2
	}
	flags := flag.NewFlagSet("site", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	has := func(name string) bool {
		found := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == name {
				found = true
			}
		})
		return found
	}
	switch args[0] {
	case "clone":
		if len(args) < 4 {
			return invalid()
		}
		target, e := site.Domain(args[2])
		if e != nil || domain == target {
			return invalid()
		}
		prepare := flags.Bool("prepare", false, "save a source baseline")
		expected := flags.Int64("expected-revision", 0, "production revision")
		launch := flags.String("launch", "", "launch the approved baseline image privately")
		allocate := flags.String("allocate", "", "bind a staging environment to a saved baseline")
		check := flags.String("check", "", "check a saved baseline")
		if flags.Parse(args[3:]) != nil || flags.NArg() != 0 {
			return invalid()
		}
		if has("launch") {
			if flags.NFlag() != 1 || uuid.Validate(*launch) != nil {
				return invalid()
			}
			c, err := manager.LaunchStaging(context.Background(), domain, target, *launch)
			if err != nil {
				return failed(err)
			}
			fmt.Fprintf(out, "Staging: %s\nBaseline: %s\nCandidate: %s\nImage: %s\n", target, *launch, c.ID, c.Image)
			return 0
		}
		if has("allocate") {
			if flags.NFlag() != 1 || uuid.Validate(*allocate) != nil {
				return invalid()
			}
			stage, err := manager.AllocateStaging(context.Background(), domain, target, *allocate)
			if err != nil {
				return failed(err)
			}
			fmt.Fprintf(out, "Staging: %s (%s)\nBaseline: %s\nRevision: %d\n", stage.Domain, stage.ID, stage.BaselineID, stage.Revision)
			if stage.Candidate.Open() {
				fmt.Fprintln(out, "Candidate:", stage.Candidate.ID)
			}
			if stage.Type == "proxy" {
				fmt.Fprintln(out, "Use site authorize --test-upstream with a dedicated test service before deployment.")
			} else if !stage.Direct() {
				fmt.Fprintf(out, "Database: %s\nUploads: %t\nOutbound policy: blocked\n", value(stage.Database.Name), stage.Uploads)
				if stage.Repository == "" {
					fmt.Fprintln(out, "Set staging settings and authorize the source repository before launch.")
				}
			}
			return 0
		}
		switch {
		case *prepare && *expected > 0 && !has("check"):
		case !has("prepare") && !has("expected-revision") && uuid.Validate(*check) == nil:
		default:
			return invalid()
		}
		b, err := manager.CloneBaseline(domain, target, *expected, *check)
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Baseline: %s\nSource: %s (%s)\nTarget: %s\nRevision: %d\nDeployment: %s\nRelease: %s\nDigest: sha256:%s\nConfiguration: %d\n", b.ID, domain, b.SourceID, b.Target, b.Revision, b.DeploymentID, b.ReleaseID, b.Digest, b.Config)
		if *prepare {
			fmt.Fprintln(out, "Source recorded. No staging site, route or data copy created.")
		} else {
			fmt.Fprintln(out, "Production matches the recorded source.")
		}
	case "logs":
		tail := flags.Int("tail", 100, "number of lines")
		follow := flags.Bool("follow", false, "stream new entries")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *tail < 0 || *tail > site.MaxTail {
			return invalid()
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if err := manager.Logs(ctx, domain, *tail, *follow, out); err != nil && ctx.Err() == nil {
			return failed(err)
		}
	case "start", "stop", "restart":
		revision := flags.Int64("expected-revision", 0, "guard against a stale deployment")
		var empty bool
		if args[0] == "start" {
			flags.BoolVar(&empty, "empty-folders", false, "skip the commands that create files if one failed after a restore")
		}
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *revision < 0 || has("expected-revision") && *revision == 0 {
			return invalid()
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if empty {
			ctx = host.WithEmptyFolders(ctx)
		}
		if err := manager.Lifecycle(ctx, domain, args[0], *revision); err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "%s: %s complete.\n", domain, args[0])
	case "create":
		database := flags.String("database", "", "managed database")
		spec := site.Spec{Domain: domain}
		flags.BoolVar(&spec.SPA, "spa", false, "enable static SPA fallback")
		flags.StringVar(&spec.Type, "type", "", "application type")
		port := flags.String("port", "", "internal HTTP port")
		flags.StringVar(&spec.Health, "health", "", "HTTP readiness path")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 {
			return invalid()
		}
		if has("spa") && spec.Type != "static" {
			return invalid()
		}
		if spec.Direct() {
			if has("database") || has("port") || (spec.Type == "static" && has("health")) {
				return invalid()
			}
			if !has("health") {
				spec.Health = "/"
			}
		} else {
			n, err := strconv.ParseUint(*port, 10, 16)
			if err != nil {
				fmt.Fprintln(errs, "--port must be between 1 and 65535")
				return 2
			}
			spec.Port = int(n)
		}
		if err = spec.Validate(); err != nil {
			fmt.Fprintln(errs, err)
			return 2
		}
		if *database != "" && *database != site.PostgreSQL && *database != site.MySQL {
			return invalid()
		}
		item, err := manager.Create(spec)
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Registered %s (%s).\n", item.Domain, item.ID)
		if *database != "" {
			d, err := manager.SiteDatabase(context.Background(), domain, *database)
			if err != nil {
				fmt.Fprintf(errs, "Site %s is registered. Repeat the same command to finish its database.\n", domain)
				return failed(err)
			}
			fmt.Fprintln(out, "Database:", d.Name, d.State)
		}
	case "status":
		if len(args) != 2 {
			return invalid()
		}
		item, err := manager.Status(domain)
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Site: %s\nID: %s\nType: %s\nPort: %s\nHealth: %s\nCreated (UTC): %s\nState: %s\nRevision: %d\n",
			item.Domain, item.ID, item.Type, portLabel(item), item.Health, item.CreatedAt, item.State(), item.Revision)
		fmt.Fprintln(out, "Application:", item.ApplicationID, "Environment:", item.EnvironmentName)
		if item.Recovery {
			fmt.Fprintln(out, "Recovery copy: private HTTPS, isolated integrations and suspended processes")
		}
		if item.BaselineID != "" {
			fmt.Fprintln(out, "Baseline:", item.BaselineID)
			if !item.Direct() {
				fmt.Fprintln(out, "Outbound policy: blocked")
				fmt.Fprintln(out, "Staging policy: email, payments, webhooks, queues and scheduler disabled")
			} else if item.Type == "proxy" {
				fmt.Fprintln(out, "External test upstream: verify application isolation separately")
			}
		}
		if item.Direct() {
			if item.Type == "static" {
				fmt.Fprintln(out, "SPA fallback:", item.SinglePage(item.Active))
			}
			fmt.Fprintln(out, "Readiness:", value(item.Live.Health))
		} else {
			fmt.Fprintln(out, "Memory for new containers (MiB):", item.MemoryLimit())
			fmt.Fprintf(out, "Time to finish requests: %d s, for new containers %d s\n", item.Active.Grace(), item.GraceLimit())
			fmt.Fprintln(out, "Persistent uploads for new containers:", item.Uploads)
			fmt.Fprintf(out, "Configuration: active %d, latest %d\n", item.Active.Config, item.Config)
		}
		for _, d := range item.Databases() {
			fmt.Fprintln(out, "Database:", d.Name, d.State)
		}
		if item.Live.State != "" {
			fmt.Fprintf(out, "Container state: %s\nReadiness: %s\n", item.Live.State, value(item.Live.Health))
			if !item.Live.StartedAt.IsZero() {
				fmt.Fprintln(out, "Uptime:", max(time.Duration(0), time.Since(item.Live.StartedAt).Truncate(time.Second)))
			}
		}
		if item.Revision == 0 {
			fmt.Fprintln(out, "Active deployment: none")
		} else {
			suffix := ""
			if item.Mode == "local" {
				suffix = ":8443"
			}
			if item.Private {
				suffix = ":" + site.PreviewPort + " (private; open it from the dashboard)"
			}
			fmt.Fprintf(out, "Active deployment: %s\nActive release: %s\nURL: https://%s%s\n", item.Active.ID, item.Active.ReleaseID, item.Domain, suffix)
			if !item.Direct() {
				fmt.Fprintf(out, "Active image: %s\nActive backend: http://127.0.0.1:%d\n", item.Active.Image, item.Active.Port)
			} else if item.Type == "proxy" {
				fmt.Fprintln(out, "Active upstream:", item.Active.Origin.URL, item.Active.Origin.Address)
				showForward(out, item)
				if item.Active.Files != "" {
					fmt.Fprintf(out, "Active files: %s%s\n", item.Active.Files, fromFolder(item.Active))
				}
			}
		}
		if item.Active.Folder != "" && item.Active.Files == "" {
			fmt.Fprintln(out, "Active folder:", item.Active.Folder)
		}
		showImage(out, item.Active)
		if item.Active.Runtime != "" {
			fmt.Fprintln(out, "Runtime:", item.Active.Runtime)
		}
		if item.Repository != "" {
			fmt.Fprintln(out, "Approved repository:", item.Repository)
		}
		if item.Candidate.ID != "" {
			showCandidate(out, item.Candidate)
			if c := item.Candidate; c.Folder != "" && c.Files == "" {
				fmt.Fprintln(out, "Candidate folder:", c.Folder)
			}
		}
	case "activate", "rollback":
		revision := flags.Int64("expected-revision", 0, "current active revision")
		var id string
		var local, public, empty bool
		if args[0] == "rollback" {
			flags.BoolVar(&empty, "empty-folders", false, "skip the commands that create files if one failed in the last rollback")
		} else {
			flags.StringVar(&id, "candidate", "", "ready candidate ID")
			flags.BoolVar(&local, "local", false, "loopback TLS for .test")
			flags.BoolVar(&public, "public", false, "public HTTPS")
		}
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *revision < 0 {
			return invalid()
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if args[0] == "rollback" {
			if *revision < 2 {
				return invalid()
			}
			if empty {
				ctx = host.WithEmptyFolders(ctx)
			}
			ctx = host.WithCapacityWarning(ctx, func(w string) { fmt.Fprintln(errs, "Warning:", w) })
			err = manager.Rollback(host.WithWaitReporter(ctx, rollbackReporter(errs)), domain, *revision)
		} else {
			if local == public || uuid.Validate(id) != nil {
				return invalid()
			}
			mode := "local"
			if public {
				mode = "public"
			}
			if s, err := manager.Status(domain); err == nil && s.Candidate.ID == id && s.Candidate.FromFiles() {
				fmt.Fprintln(out, noBackup)
			}
			err = manager.Activate(ctx, domain, id, mode, *revision)
		}
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Verified HTTPS for %s at revision %d.\n", domain, *revision+1)
	case "authorize":
		origin := flags.String("upstream", "", "approved production upstream")
		testOrigin := flags.String("test-upstream", "", "dedicated staging upstream")
		repo := flags.String("repository", "", "allowed repository")
		private := flags.Bool("allow-private", false, "approve a service on this server or in a private network")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || flags.NFlag() != 1 && !(*private && flags.NFlag() == 2 && !has("repository")) {
			return invalid()
		}
		if has("upstream") || has("test-upstream") {
			test := has("test-upstream")
			if test {
				origin = testOrigin
			}
			if _, err = site.OriginURL(site.CleanOrigin(*origin)); err != nil {
				fmt.Fprintln(errs, err)
				return 2
			}
			authorize := manager.AuthorizeOrigin
			if *private {
				authorize = manager.AuthorizePrivate
			}
			o, e := authorize(context.Background(), domain, *origin, test)
			if e != nil {
				return failed(e)
			}
			if test {
				fmt.Fprintln(out, "Approved test upstream:", o.URL, o.Address)
			} else {
				fmt.Fprintln(out, "Approved upstream:", o.URL, o.Address)
			}
			return 0
		}
		if site.Repository(*repo) != nil {
			return invalid()
		}
		if err := manager.Authorize(domain, *repo); err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Authorized %s for %s.\n", *repo, domain)
	case "discard":
		id := flags.String("candidate", "", "candidate ID from site status")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || uuid.Validate(*id) != nil {
			return invalid()
		}
		if err := manager.Discard(domain, *id); err != nil {
			return failed(err)
		}
		fmt.Fprintln(out, "Discarded private candidate", *id)
	case "deploy":
		dir := flags.String("dir", "", "static build directory")
		origin := flags.String("upstream", "", "upstream URL")
		health := flags.String("health", "", "path of the upstream that answers HTTP 200")
		keepHost := flags.String("keep-host", "", "on sends the visitor's domain to the upstream")
		folder, files := folderFlags(flags), fileFlags(flags)
		image := flags.String("image", "", "digest-pinned image")
		prepared := flags.String("prepared", "", "ID of checked files")
		dry := flags.Bool("dry-run", false, "preview deployment")
		private := flags.Bool("private", false, "start a private candidate")
		online := flags.Bool("online", false, "put the image online at once")
		expected := flags.Int64("expected-revision", 0, "expected active revision")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 {
			return invalid()
		}
		if *online && (*dry || *private || *expected < 1 || !has("image") || has("prepared") || has("dir") || has("upstream") || has("files") || has("no-files")) {
			return invalid()
		}
		if *dry == *private && !*online || *expected < 0 || (*dry && *expected != 0) {
			fmt.Fprintln(errs, "Choose --dry-run or --private. Use site activate after a private launch.")
			return 2
		}
		root, valid := folder()
		if !valid || !has("upstream") && (has("health") || has("keep-host")) || has("health") && *health == "" {
			return invalid()
		}
		if has("prepared") {
			if has("image") || has("dir") || has("upstream") || has("files") || has("no-files") || has("default-root") || !*private || uuid.Validate(*prepared) != nil {
				return invalid()
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			fmt.Fprintln(out, noBackup, "Commands that create files do run.")
			c, err := manager.LaunchPrepared(ctx, domain, *prepared, root, *expected)
			if err != nil {
				fmt.Fprintln(errs, refusalText(err))
				return 1
			}
			showCandidate(out, c)
			fmt.Fprintln(out, "Private readiness passed. No public route created.")
			return 0
		}
		if has("dir") || has("upstream") {
			if has("image") || has("dir") == has("upstream") {
				return invalid()
			}
			release := host.DirectRelease{Kind: "static", Input: *dir, Folder: root, Expected: *expected, Dry: *dry}
			if has("upstream") {
				var known bool
				if release.Files, known = files(); !known || has("no-files") && root != nil {
					return invalid()
				}
				if _, e := site.OriginURL(site.CleanOrigin(*origin)); e != nil {
					fmt.Fprintln(errs, e)
					return 2
				}
				release.Kind, release.Input, release.Health = "proxy", *origin, *health
				if has("keep-host") {
					on := *keepHost == "on"
					if !on && *keepHost != "off" {
						return invalid()
					}
					release.KeepHost = &on
				}
			} else if has("files") || has("no-files") {
				return invalid()
			}
			if release.Input == "" {
				return invalid()
			}
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			c, e := manager.PrepareRelease(ctx, domain, release)
			if e != nil {
				return failed(e)
			}
			if *dry {
				fmt.Fprintln(out, "Preview digest:", c.Digest)
				if c.Files != "" {
					fmt.Fprintln(out, "Files digest:", c.Files)
				}
				showRelease(out, c, root != nil, has("no-files"))
				fmt.Fprintln(out, "Dry run only. No changes or upstream requests made.")
			} else {
				showCandidate(out, c.Candidate)
				showRelease(out, c, root != nil, has("no-files"))
				fmt.Fprintln(out, "Ready for activation. Routing unchanged.")
			}
			return 0
		}
		if has("files") || has("no-files") {
			return invalid()
		}
		if err = site.Image(*image); err != nil {
			fmt.Fprintln(errs, err)
			return 2
		}
		if *online {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			fmt.Fprintln(out, noBackup)
			if err := manager.DeployImage(ctx, domain, *image, root, *expected); err != nil {
				return failed(err)
			}
			fmt.Fprintf(out, "Verified HTTPS for %s at revision %d.\n", domain, *expected+1)
			return 0
		}
		if *private {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			c, err := manager.LaunchFolder(ctx, domain, *image, root, *expected)
			if err != nil {
				return failed(err)
			}
			showCandidate(out, c)
			if c.Folder != "" || root != nil {
				s, err := manager.Status(domain)
				if err != nil {
					return failed(err)
				}
				showFolder(out, s.Spec, c.Folder)
			}
			fmt.Fprintln(out, "Private readiness passed. No public route created.")
			return 0
		}
		plan, err := manager.Preview(domain, *image, root)
		if err != nil {
			return failed(err)
		}
		fmt.Fprintf(out, "Site: %s\nImage: %s\nTarget: %s\nBackend: 127.0.0.1 (port unallocated) -> %d/tcp\nReadiness: GET %s (HTTP 200)\n",
			plan.Site.Domain, plan.Image, plan.Platform, plan.Site.Port, plan.Site.Health)
		if plan.Folder != "" || root != nil {
			showFolder(out, plan.Site.Spec, plan.Folder)
		}
		fmt.Fprintln(out, "Dry run only. Image contents unverified. No changes made.")
	case "root":
		rest, folder := args[2:], ""
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			folder, rest = rest[0], rest[1:]
		}
		none := flags.Bool("default", false, "no folder")
		private := flags.Bool("private", false, "start a private candidate")
		expected := flags.Int64("expected-revision", 0, "active revision")
		if err := flags.Parse(rest); err != nil || flags.NArg() != 0 || *none == (folder != "") || !*private || *expected < 1 {
			return invalid()
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		c, err := manager.ChangeFolder(ctx, domain, folder, *expected)
		if err != nil {
			return failed(err)
		}
		showCandidate(out, c.Candidate)
		showRelease(out, c, true, false)
		fmt.Fprintln(out, "Ready for activation. Routing unchanged.")
	default:
		return invalid()
	}
	return 0
}

func portLabel(s site.Site) string {
	if s.Direct() {
		return "-"
	}
	return strconv.Itoa(s.Port)
}

func value(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func fromFolder(c site.Candidate) string {
	if c.Folder == "" {
		return ""
	}
	return " from folder " + c.Folder
}

// showRelease reports the folder and the files served without the application.
func showRelease(out io.Writer, c host.Prepared, chosen, removed bool) {
	if c.Files == "" && (c.Folder != "" || chosen) {
		showFolder(out, c.Site.Spec, c.Folder)
	}
	showServed(out, c.Candidate, c.Served, removed)
}

func showFolder(out io.Writer, s site.Spec, folder string) {
	fmt.Fprintln(out, "Folder:", s.FolderName(folder))
	if warning := s.FolderWarning(folder); warning != "" {
		fmt.Fprintln(out, "Warning:", warning)
	}
}

// showServed states what a proxy answers without its application.
func showServed(out io.Writer, c site.Candidate, n static.Served, removed bool) {
	if c.Files != "" {
		fmt.Fprintf(out, "Files served first: %d files, %d bytes%s\n", n.Files, n.Bytes, fromFolder(c))
		fmt.Fprintln(out, "Anyone can download these files without signing in to the application.")
	} else if removed {
		fmt.Fprintln(out, "Files served first: none")
	}
}

// noBackup stands before what a terminal does with checked files.
const noBackup = "No backup is made, and no migration or data command runs."

// showImage prints what a version of a Docker site has beside its image.
func showImage(out io.Writer, c site.Candidate) {
	if !c.Listed() {
		return
	}
	if folders, err := c.WritableFolders(); err == nil && len(folders) > 0 {
		var paths []string
		for _, f := range folders {
			paths = append(paths, f.Path)
		}
		fmt.Fprintln(out, "Kept folders:", strings.Join(paths, ", "))
	}
	if line := c.Tree.StartLine(); line != "" {
		fmt.Fprintln(out, "Start command:", line)
	}
}

func showCandidate(out io.Writer, c site.Candidate) {
	fmt.Fprintf(out, "Candidate: %s\nLast recorded step: %s\n", c.ID, c.Step)
	if c.Digest != "" {
		fmt.Fprintln(out, "Release:", c.Digest)
		if c.Origin.URL != "" {
			fmt.Fprintln(out, "Candidate upstream:", c.Origin.URL, c.Origin.Address)
		}
		if c.Files != "" {
			fmt.Fprintf(out, "Candidate files: %s%s\n", c.Files, fromFolder(c))
		}
		return
	}
	fmt.Fprintln(out, "Image:", c.Image)
	showImage(out, c)
	if c.FromFiles() {
		fmt.Fprintln(out, "Prepared files:", c.Tree.Files)
		if c.Tree.Revision != "" {
			fmt.Fprintf(out, "Commit: %s of %s\n", c.Tree.Revision, c.Tree.Name)
		} else {
			fmt.Fprintln(out, "ZIP:", c.Tree.Name)
		}
	}
	if c.Runtime != "" {
		fmt.Fprintln(out, "Candidate runtime:", c.Runtime)
	}
	if c.ReleaseID != "" {
		fmt.Fprintln(out, "Release:", c.ReleaseID)
	}
	if c.ContainerID != "" {
		fmt.Fprintln(out, "Container:", c.ContainerID)
	}
	if c.Step == "ready" {
		fmt.Fprintf(out, "Private backend: http://127.0.0.1:%d\n", c.Port)
	}
	if c.Failure != "" {
		fmt.Fprintln(out, "Failure:", c.Failure)
	}
}
