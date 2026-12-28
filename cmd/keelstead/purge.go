// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

type purgeCLI interface {
	AbandonPurge(context.Context, string, func(inventory.PurgeState) error) error
	CheckPurge(context.Context, string, string) (host.PurgeCheck, error)
	ConfirmPurge(context.Context, string, string, host.PurgeApproval) (inventory.PurgeState, error)
	PurgeStatus(context.Context, string) (inventory.PurgeState, error)
}

func showPurgeStatus(w io.Writer, s inventory.PurgeState) {
	fmt.Fprintln(w, "Environment:", s.Target)
	if s.ID != "" {
		what := "Kept folder to remove:"
		if s.Finished != "" {
			what = "Removed kept folder:"
		}
		for _, name := range s.Kept {
			fmt.Fprintln(w, what, name)
		}
	}
	switch {
	case s.Finished != "":
		fmt.Fprintf(w, "Completed operation %s at %s (%d steps). No further action.\n", s.ID, s.Finished, s.Count)
	case s.ID == "":
		fmt.Fprintln(w, "Retired. No removal started.")
	default:
		fmt.Fprintf(w, "Operation %s pending. %d of %d steps verified.\n", s.ID, s.Next, s.Count)
		for _, kind := range []string{"schedule", "uploads", "static", "database", "role", "hba", "inventory"} {
			done, left := 0, 0
			for i, step := range s.Steps {
				if step.Kind == kind {
					if i < s.Next {
						done++
					} else {
						left++
					}
				}
			}
			if done+left != 0 {
				fmt.Fprintf(w, "%s verified=%d remaining=%d\n", s.Shown(kind), done, left)
			}
		}
		if s.Started {
			fmt.Fprintln(w, "Check the interrupted step:", s.Shown(s.Steps[s.Next].Kind))
		}
		if !s.Started && s.Next == 0 {
			fmt.Fprintf(w, "No steps started. To release the reservation and backup pin, run keelstead site purge %s --abandon\n", s.Target)
		}
		fmt.Fprintln(w, "Resolve blockers. No automatic resume. Review the remaining work again with")
		option := "--waive-backup"
		if !s.Waived {
			option = "--backup=" + s.Archive
		}
		fmt.Fprintf(w, "keelstead site purge %s --check %s\n", s.Target, option)
	}
}

func purgePrompt(p host.PurgeCheck, open func() (io.ReadWriteCloser, error)) error {
	tty, err := open()
	if err != nil {
		return errors.New("permanent removal requires an interactive terminal")
	}
	defer tty.Close()
	reader := bufio.NewReader(tty)
	ask := func(prompt, want string) error {
		if _, e := fmt.Fprint(tty, prompt); e != nil {
			return e
		}
		line, e := reader.ReadString('\n')
		if e != nil || strings.TrimSuffix(line, "\n") != want {
			return errors.New("confirmation did not match, removal cancelled")
		}
		return nil
	}
	fmt.Fprintln(tty, "Permanent removal cannot be undone. Target only the following archived identity.")
	showRetired(tty, p.Preview.RetiredSite)
	if p.State.Sequence != 0 {
		fmt.Fprintln(tty, "Explicit resume of operation", p.State.ID)
	}
	for _, item := range p.Preview.Resources {
		fmt.Fprintln(tty, "Resource:", item)
	}
	for _, step := range p.Remaining {
		fmt.Fprintln(tty, "Remaining:", step)
	}
	if err = ask("Type the exact archived domain: ", p.Preview.Domain); err != nil {
		return err
	}
	if p.State.Waived {
		return ask("No verified recovery guarantee. Type PURGE WITHOUT BACKUP: ", "PURGE WITHOUT BACKUP")
	}
	fmt.Fprintf(tty, "Verify decrypted archive %s off-host. Match coverage %s and captured target %s.\n", p.State.Archive, p.Coverage, p.Fingerprint)
	return ask("To attest verification, type the full ciphertext SHA-256 of the off-host copy: ", p.Ciphertext)
}

func purgeCommand(ctx context.Context, args []string, out, errs io.Writer, m purgeCLI, open func() (io.ReadWriteCloser, error)) int {
	id := args[1]
	switch {
	case len(args) == 3 && args[2] == "--abandon":
		err := m.AbandonPurge(ctx, id, func(p inventory.PurgeState) error {
			tty, err := open()
			if err != nil {
				return errors.New("abandonment requires an interactive terminal")
			}
			defer tty.Close()
			if _, err = fmt.Fprintf(tty, "Keep retired environment %s and release the reservation and backup pin.\nType the exact operation UUID %s to abandon: ", p.Target, p.ID); err != nil {
				return err
			}
			line, err := bufio.NewReader(tty).ReadString('\n')
			if err != nil || line != p.ID+"\n" {
				return errors.New("operation UUID did not match, purge remains pending")
			}
			return nil
		})
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "Abandoned purge. Environment remains retired:", id)
	case len(args) == 3 && args[2] == "--status":
		s, e := m.PurgeStatus(ctx, id)
		if e != nil {
			return operationError(errs, e)
		}
		showPurgeStatus(out, s)
	case len(args) == 3 && strings.HasPrefix(args[2], "--confirm="):
		token := strings.TrimPrefix(args[2], "--confirm=")
		if token == "" {
			return 2
		}
		s, e := m.ConfirmPurge(ctx, id, token, func(p host.PurgeCheck) error { return purgePrompt(p, open) })
		if e != nil {
			return operationError(errs, e)
		}
		showPurgeStatus(out, s)
	case len(args) == 4 && args[2] == "--check":
		choice := strings.TrimPrefix(args[3], "--backup=")
		if args[3] == "--waive-backup" {
			choice = "waive"
		} else if choice == args[3] || !backup.ValidID(choice) {
			return 2
		}
		p, e := m.CheckPurge(ctx, id, choice)
		if e != nil {
			return operationError(errs, e)
		}
		if p.State.Finished != "" {
			showPurgeStatus(out, p.State)
			return 0
		}
		showRetired(out, p.Preview.RetiredSite)
		if p.State.Sequence != 0 {
			fmt.Fprintln(out, "Resume only:", p.State.ID)
		}
		fmt.Fprintln(out, "Inventory rows:", strings.Join(p.Preview.Payload, ", "))
		for _, v := range p.Preview.Resources {
			fmt.Fprintln(out, "Resource:", v)
		}
		for _, v := range p.Remaining {
			fmt.Fprintln(out, "Remaining:", v)
		}
		if p.Preview.Database.ID != "" {
			fmt.Fprintln(out, host.DatabaseWaiver)
		}
		if p.State.Waived {
			fmt.Fprintln(out, "WARNING: recovery waived. Data loss may be permanent.")
		} else {
			fmt.Fprintf(out, "Backup %s ciphertext SHA-256 %s\nVerify off-host coverage %s and captured target %s.\n", p.State.Archive, p.Ciphertext, p.Coverage, p.Fingerprint)
		}
		fmt.Fprintln(out, "Preserve surviving sites, Docker objects, Caddy, history and existing archives.")
		fmt.Fprintln(out, "This read-only check changes nothing. To remove permanently before", time.Unix(p.Expires, 0).UTC().Format(time.RFC3339))
		fmt.Fprintf(out, "keelstead site purge %s --confirm=%s\n", id, p.Token)
	default:
		fmt.Fprintln(errs, "Use --status, --abandon, --check with one recovery decision, or --confirm=TOKEN.")
		return 2
	}
	return 0
}
