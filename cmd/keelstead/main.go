// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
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

	"golang.org/x/term"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/host"
)

var version = agent.Version

var usage = `Keelstead — single-server host management

  keelstead api enable|disable
  keelstead api public --off
  keelstead operator list
  keelstead operator setup-code
  keelstead operator create|reset|revoke [EMAIL]
  keelstead operator two-factor --remove [EMAIL]
  keelstead audit export [--purge]
  keelstead queue export --to=5 --output=NEW_DIRECTORY
  keelstead agent status|pause|resume
  keelstead job submit < request.json
  keelstead job list
  keelstead job status|cancel|journal REQUEST_ID
  keelstead job ack REQUEST_ID [--after-host-restore]

  keelstead network protect [--apply]
  keelstead version
  keelstead install [--dry-run] [--non-interactive --config install.yaml]
  keelstead init --recipient AGE_PUBLIC_KEY [--recovery-dir /mnt/recovery]
  keelstead recovery verify --inventory=FILE --key-version=N < KEY
  keelstead recovery status
  keelstead recovery export > recovery.age
  keelstead recovery confirm --sha256 CHECKSUM
  keelstead doctor
  ` + inventoryUsage + `
  keelstead site backup DOMAIN [--offsite[=NAME]]
  keelstead backup cutover PRIVATE_DOMAIN (--check | --confirm=TOKEN)
  keelstead backup history
  keelstead backup prune --keep=N (--check | --confirm=TOKEN)   counts all kinds together
  keelstead backup create [--offsite[=NAME]]
  keelstead backup restore ID --to=NEW.test --archive=/absolute/site.tar (--check | --confirm=TOKEN) < SOURCE_KEY
  keelstead backup restore ID --archive=/absolute/host.tar (--check | --confirm=TOKEN) < SOURCE_KEY
  keelstead backup push ID [--to=NAME]
  keelstead backup schedule [DOMAIN] (--hourly=MM | --daily=HH:MM | --weekly=DAY@HH:MM) [--keep=(7|14|30|90|manual)] [--offsite[=NAME]]
  keelstead backup unschedule SCHEDULE_ID
  keelstead backup verify ID [--stdin]
  keelstead ci history DOMAIN
  keelstead ci install DOMAIN --key='ssh-ed25519 ...'
  keelstead ci remove DOMAIN --key='SHA256:...'
  keelstead ci key DOMAIN (--local | --public) < deploy.pub
  keelstead database create DOMAIN NAME [--owner=NAME] [--engine=postgresql|mysql]
  keelstead database install mysql [--dry-run]
  keelstead database list
  keelstead database status DOMAIN NAME
  keelstead database users DOMAIN NAME
  keelstead database user-add DOMAIN NAME USER --permission=read|write|migration
  keelstead database user-password DOMAIN NAME USER
  keelstead database app-password DOMAIN NAME
  keelstead database user-remove DOMAIN NAME USER
  keelstead database remove DOMAIN NAME
  keelstead site create DOMAIN --type=php|go|node|docker --port=8080 --health=/health [--database=postgresql|mysql]
  keelstead site create DOMAIN --type=static [--spa]
  keelstead site create DOMAIN --type=proxy [--health=/]
  keelstead site authorize DOMAIN (--upstream=URL | --test-upstream=URL) [--allow-private]
  keelstead site deploy DOMAIN --dir=PATH [--root=FOLDER | --default-root] (--dry-run | --private [--expected-revision=N])
  keelstead site deploy DOMAIN --upstream=URL [--health=PATH] [--keep-host=on|off] (--dry-run | --private [--expected-revision=N])
  keelstead site follow DOMAIN (--on | --off)
  keelstead site deploy DOMAIN --upstream=URL (--files=DIR [--root=FOLDER | --default-root] | --no-files) (--dry-run | --private [--expected-revision=N])
  keelstead site env list DOMAIN
  keelstead site env set DOMAIN KEY=value
  keelstead site env set DOMAIN KEY --secret
  keelstead site env unset DOMAIN KEY
  keelstead site env import DOMAIN --stdin [--literal]
  keelstead site memory DOMAIN MIB
  keelstead site runtime DOMAIN [--memory=MIB] [--grace=SECONDS] [--port=PORT] [--health=PATH] [--restart] [--expected-revision=N]
  keelstead site uploads DOMAIN --enable
  keelstead site seed SOURCE TARGET --baseline=ID --mask=/absolute/mask.json (--check | --confirm=TOKEN)
  keelstead site clone SOURCE TARGET (--prepare --expected-revision=N | --check=BASELINE_ID | --allocate=BASELINE_ID | --launch=BASELINE_ID)
  keelstead site promote STAGE PRODUCTION --baseline=ID --stage-revision=N [--upstream=URL] (--check | --confirm=TOKEN [--schema=unchanged|expand] [--commands-stdin])
  keelstead site scheduler DOMAIN --force (--check | --confirm=TOKEN)
  keelstead site scheduler DOMAIN (--status | --enable [--drain-timeout=30] -- COMMAND [ARG...] | --disable)
  keelstead site worker --upgrade
  keelstead site worker DOMAIN --list
  keelstead site worker DOMAIN --suspended
  keelstead site worker DOMAIN [--group=NAME] --enable [--replicas=N] [--drain-timeout=30] -- COMMAND [ARG...]
  keelstead site worker DOMAIN [--group=NAME] (--status | --scale=N | --disable | --resume)
  keelstead site worker DOMAIN [--group=NAME] --force (--check | --confirm=TOKEN)
  ` + namesUsage + `
  keelstead site migrations DOMAIN
  keelstead site migrations STAGE --compare=PRODUCTION
  keelstead site migrations DOMAIN --review=JOB --outcome=applied|not-applied|historical --history-reviewed
  keelstead site run DOMAIN [--image=IMAGE [--root=FOLDER | --default-root]] [--migration --migration-id=NAME --backup-confirmed [--history-reviewed]] -- COMMAND [ARG...]
  keelstead site routing (show | history) DOMAIN
  keelstead site routing revert DOMAIN --version=N [--confirm=TOKEN]
  keelstead site commands show DOMAIN
  keelstead site commands set DOMAIN [--migration=LINE [--limit=MINUTES]] [--command=LINE [--limit=MINUTES]]... [--confirm=TOKEN]
  keelstead site commands set DOMAIN --none [--confirm=TOKEN]
  keelstead site commands set DOMAIN ... [--file-command=LINE [--limit=MINUTES]]... [--no-file-commands] [--confirm=TOKEN]
  keelstead site files prepare DOMAIN [--zip=FILE | --commit=ID | --online] [--php=VERSION | --node=VERSION | --python=VERSION [--groups=NAMES]] [--start=COMMAND] [--writable=FOLDER | --keep=FOLDER]...
  keelstead site files list DOMAIN
  keelstead site files show DOMAIN ID
  keelstead php list
  keelstead php install VERSION
  keelstead node list
  keelstead node install VERSION
  keelstead python list
  keelstead python install VERSION
  keelstead site cron list DOMAIN
  keelstead site cron (run | pause | resume) DOMAIN JOB
  keelstead site delete DOMAIN [--confirm=TOKEN]
  keelstead site retired
  keelstead site purge UUID [--check [--backup=UUID | --waive-backup] | --status | --abandon | --confirm=TOKEN]
  keelstead site list
  keelstead site status DOMAIN
  keelstead site logs DOMAIN [--tail=100] [--follow]
  keelstead site start DOMAIN [--expected-revision=N] [--empty-folders]
  keelstead site stop DOMAIN [--expected-revision=N]
  keelstead site restart DOMAIN [--expected-revision=N]
  keelstead site authorize DOMAIN --repository=REGISTRY/PATH
  keelstead site deploy DOMAIN --image=REGISTRY/PATH@sha256:DIGEST [--root=FOLDER | --default-root] --dry-run
  keelstead site deploy DOMAIN --image=REGISTRY/PATH@sha256:DIGEST [--root=FOLDER | --default-root] --private [--expected-revision=0]
  keelstead site deploy DOMAIN --image=REGISTRY/PATH@sha256:DIGEST [--root=FOLDER | --default-root] --online --expected-revision=N
  keelstead site image DOMAIN [[--keep=PATH]... | --no-folders] [--overlap=yes|no]
  keelstead site image DOMAIN (--start=COMMAND | --default-start) [--expected-revision=N]
  keelstead site deploy DOMAIN --prepared=ID [--root=FOLDER] --private [--expected-revision=N]
  keelstead site root DOMAIN (FOLDER | --default) --private --expected-revision=N
  keelstead site discard DOMAIN --candidate=ID
  keelstead site activate DOMAIN --candidate=ID (--local|--public) [--expected-revision=0]
  keelstead site rollback DOMAIN --expected-revision=N [--empty-folders]
  keelstead site reconcile

Download from a separate computer or use mounted recovery storage.
Keep your age private identity off this host. Run init again without flags to verify existing state.`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errs io.Writer) int {
	return runAs(os.Geteuid(), args, out, errs)
}

func runAs(euid int, args []string, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(out, usage)
		return 0
	}
	switch args[0] {
	case "queue":
		if len(args) != 4 || args[1] != "export" || args[2] != "--to=5" || !strings.HasPrefix(args[3], "--output=") {
			fmt.Fprintln(errs, "usage: keelstead queue export --to=5 --output=NEW_DIRECTORY")
			return 2
		}
		if euid != 0 {
			fmt.Fprintln(errs, "keelstead queue export must run as root")
			return 1
		}
		if err := host.Sites().ExportQueue(context.Background(), strings.TrimPrefix(args[3], "--output=")); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Verified schema 5 copy. The live queue is unchanged.")
		return 0
	case "inventory":
		// Leave malformed recovery requests to the usage parser.
		if len(args) == 2 && args[1] == "recover" && euid != 0 {
			fmt.Fprintln(errs, "keelstead inventory recover must run as root")
			return 1
		}
		return inventoryCommand(args[1:], out, errs, host.Sites(), inventoryTTY)
	case "operator", "audit":
		if len(args) == 3 && args[0] == "audit" && args[1] == "export" && args[2] == "--purge" {
			if euid != 0 {
				fmt.Fprintln(errs, "keelstead audit export --purge must run as root")
				return 1
			}
			if err := host.Sites().ExportPurgeAudit(context.Background(), out); err != nil {
				return operationError(errs, err)
			}
			return 0
		}
		return operatorCommand(args, os.Stdin, out, errs)
	case "api":
		public := len(args) == 3 && args[1] == "public" && args[2] == "--off"
		if !public && (len(args) != 2 || args[1] != "enable" && args[1] != "disable") {
			fmt.Fprintln(errs, "usage: keelstead api enable|disable\n       keelstead api public --off")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if args[1] == "disable" {
			ctx = host.WithWaitReporter(ctx, waitReporter(errs, "API disable"))
		}
		work := func() (string, error) { return host.ToggleAPI(ctx, args[1] == "enable") }
		if public {
			ctx = host.WithWaitReporter(ctx, waitReporter(errs, "Turning the public address off"))
			work = func() (string, error) { return host.ClosePublicPanel(ctx) }
		}
		msg, err := work()
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, msg)
		return 0
	case "agent", "job":
		return jobCommand(args, os.Stdin, out, errs, agent.Socket)
	case "network":
		if len(args) < 2 || args[1] != "protect" || len(args) > 3 || len(args) == 3 && args[2] != "--apply" {
			fmt.Fprintln(errs, usage)
			return 2
		}
		if err := host.NetworkProtection(out, len(args) == 3); err != nil {
			return operationError(errs, err)
		}
		return 0
	case "php", "node", "python":
		return imageCommand(args[0], args[1:], out, errs, host.Sites())
	case "ci":
		return ciCommand(args[1:], os.Stdin, out, errs, host.Sites())
	case "database":
		return databaseCommand(args[1:], out, errs, host.Sites())
	case "backup":
		return backupCommand(args[1:], os.Stdin, out, errs, host.Sites())
	case "site":
		if len(args) > 1 && (args[1] == "retired" || args[1] == "purge") {
			if euid != 0 {
				fmt.Fprintf(errs, "keelstead site %s must run as root\n", args[1])
				return 1
			}
			return retiredCommand(args[1:], out, errs, host.Sites())
		}
		if len(args) > 1 && (args[1] == "domain" || args[1] == "certificate") {
			return namesCommand(args[1:], os.Stdin, out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "seed" {
			return seedCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && (args[1] == "worker" || args[1] == "scheduler") {
			return processCommand(args[1], args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "promote" {
			return promoteCommand(args[2:], os.Stdin, out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "backup" {
			rest, offsite, to := offsiteArg(args[2:])
			if len(rest) != 1 || rest[0] == "" {
				fmt.Fprintln(errs, usage)
				return 2
			}
			return createBackup(rest[0], "", "", offsite, to, out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "migrations" {
			return migrationsCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "memory" {
			if len(args) != 4 {
				fmt.Fprintln(errs, usage)
				return 2
			}
			n, err := strconv.ParseInt(args[3], 10, 64)
			if err != nil {
				fmt.Fprintln(errs, usage)
				return 2
			}
			if err = host.Sites().SetMemory(args[2], n); err != nil {
				return operationError(errs, err)
			}
			fmt.Fprintln(out, "Memory limit for new containers (MiB):", n)
			return 0
		}
		if len(args) > 1 && args[1] == "runtime" {
			return runtimeCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "follow" {
			return followCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "image" {
			return siteImageCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "uploads" {
			if len(args) != 4 || args[3] != "--enable" {
				fmt.Fprintln(errs, usage)
				return 2
			}
			if err := host.Sites().EnableUploads(args[2]); err != nil {
				return operationError(errs, err)
			}
			fmt.Fprintln(out, "Persistent /uploads enabled for new containers. Restart or deploy to apply.")
			return 0
		}
		if len(args) > 1 && args[1] == "delete" {
			return deleteCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "routing" {
			return routingCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "run" {
			return runCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "commands" {
			return commandsCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "files" {
			return filesCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "cron" {
			return cronCommand(args[2:], out, errs, host.Sites())
		}
		if len(args) > 1 && args[1] == "env" {
			return envCommand(args[2:], os.Stdin, out, errs, host.Sites())
		}
		return siteCommand(args[1:], out, errs, host.Sites())
	case "install":
		return install(args[1:], out, errs)
	case "recovery":
		if len(args) > 1 && args[1] == "verify" {
			return verifyRecovery(args[2:], os.Stdin, out, errs)
		}
		return recovery(args[1:], out, errs)
	case "init":
		return initialize(args[1:], out, errs)
	}
	if len(args) != 1 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprintln(out, usage)
	case "version", "--version":
		fmt.Fprintln(out, "keelstead", version)
	case "doctor":
		return doctor(out)
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
	return 0
}

func initialize(args []string, out, errs io.Writer) int {
	var o host.Options
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.Recipient, "recipient", "", "age public key")
	flags.StringVar(&o.RecoveryDir, "recovery-dir", "", "private off-server directory")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	} else if err != nil || flags.NArg() != 0 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if err := host.Supported(); err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}
	if term.IsTerminal(int(os.Stdin.Fd())) && host.NeedsRecovery() && o.Recipient == "" {
		fmt.Fprint(errs, "age public recipient: ")
		value, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err == nil {
			o.Recipient = strings.TrimSpace(value)
		}
	}
	result, err := host.Init(o)
	if err != nil {
		fmt.Fprintln(errs, "Initialization failed:", err)
		return 1
	}
	summary(out, result)
	if report(out, host.Services()) != 0 {
		fmt.Fprintln(errs, "Inventory ready. Resolve service checks before deploying and rerun keelstead doctor.")
	}
	if result.Pending {
		return 3
	}
	return 0
}

func summary(out io.Writer, result host.Result) {
	if result.Existing {
		fmt.Fprintln(out, "Verified existing server", result.ID)
	} else {
		fmt.Fprintln(out, "Initialized server", result.ID)
	}
	if result.Export != "" {
		fmt.Fprintln(out, "Encrypted recovery export:", result.Export)
	}
	if result.Pending {
		fmt.Fprintln(out, "Run keelstead recovery export from your workstation over SSH, then confirm the downloaded checksum.")
	}
}

func doctor(out io.Writer) int {
	code := report(out, host.Doctor())
	if code == 0 {
		fmt.Fprintln(out, "Recovery export recorded. Test decryption separately off-host.")
	}
	return code
}

func report(out io.Writer, checks []host.Check) int {
	code := 0
	for _, c := range checks {
		switch {
		case errors.Is(c.Err, host.ErrPending), errors.Is(c.Err, host.ErrBackupWarning), errors.Is(c.Err, host.ErrProcessWarning), errors.Is(c.Err, host.ErrAPIWarning),
			errors.Is(c.Err, host.ErrArchiveWarning), errors.Is(c.Err, host.ErrFilesWarning), errors.Is(c.Err, host.ErrSFTPWarning), errors.Is(c.Err, host.ErrFirewallWarning), errors.Is(c.Err, host.ErrPackageWarning), errors.Is(c.Err, host.ErrReloadWarning), errors.Is(c.Err, host.ErrClockWarning):
			fmt.Fprintln(out, "WARN ", c.Err)
			if code == 0 {
				code = 3
			}
		case c.Err != nil:
			fmt.Fprintf(out, "FAIL  %s: %v\n", c.Name, c.Err)
			code = 1
		default:
			fmt.Fprintln(out, "OK   ", c.Name)
		}
	}
	return code
}

func recovery(args []string, out, errs io.Writer) int {
	checksum := ""
	switch {
	case len(args) == 1 && args[0] == "status":
	case len(args) == 1 && args[0] == "export":
		if file, ok := out.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
			fmt.Fprintln(errs, "Redirect the encrypted export to a protected file on your workstation.")
			return 2
		}
	case len(args) == 3 && args[0] == "confirm" && args[1] == "--sha256":
		checksum = args[2]
	case len(args) == 1 && args[0] == "--help":
		fmt.Fprintln(out, usage)
		return 0
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
	message, err := host.Recovery(args[0], checksum, out)
	if message != "" {
		fmt.Fprintln(out, message)
	}
	if errors.Is(err, host.ErrPending) {
		return 3
	}
	if err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}
	return 0
}
