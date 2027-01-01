// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/host"
	"golang.org/x/term"
)

// removeTwoFactor is the way back in for somebody who lost the phone. It asks for
// no password: only root on the server can run it.
const removeTwoFactor = "operator two-factor --remove"

// prompts ask the person at the terminal. hidden does not show what is typed.
type prompts struct {
	terminal bool
	hidden   func() ([]byte, error)
	line     func() (string, error)
}

func operatorCommand(args []string, in *os.File, out, errs io.Writer) int {
	lines := bufio.NewReader(in)
	return operatorWith(args, out, errs, prompts{term.IsTerminal(int(in.Fd())),
		func() ([]byte, error) { return term.ReadPassword(int(in.Fd())) },
		func() (string, error) { return lines.ReadString('\n') }}, host.LocalOperator)
}

// operatorAction splits the command from the email at its end. Without an email it
// is about the only account, as in the releases that knew no other.
func operatorAction(args []string) (action, email string, ok bool) {
	action = strings.Join(args, " ")
	if n := len(args) - 1; n > 1 && strings.Contains(args[n], "@") {
		action, email = strings.Join(args[:n], " "), args[n]
	}
	switch action {
	case "operator create", "operator reset", "operator revoke", removeTwoFactor:
		return action, email, true
	case "operator list", "operator setup-code", "audit export":
		return action, email, email == ""
	}
	return action, email, false
}

func operatorWith(args []string, out, errs io.Writer, ask prompts, acquire func() (*agent.Admin, func(), error)) int {
	action, email, ok := operatorAction(args)
	if !ok {
		return 2
	}
	var person agent.Account
	var password []byte
	defer func() { clear(password) }()
	if action == "operator create" || action == "operator reset" {
		if !ask.terminal {
			fmt.Fprintln(errs, "A local terminal is required for hidden password entry.")
			return 2
		}
		var err error
		if email != "" {
			if person.Email, err = agent.CleanEmail(email); err != nil {
				return operationError(errs, err)
			}
		}
		if email != "" && action == "operator create" {
			if person, err = askPerson(errs, ask, person.Email); err != nil {
				return operationError(errs, err)
			}
		}
		if password, err = askPassword(errs, ask); err != nil {
			return operationError(errs, err)
		}
	}
	admin, release, err := acquire()
	if err != nil {
		return operationError(errs, err)
	}
	defer release()
	ctx := context.Background()
	switch action {
	case "audit export":
		if err = admin.Export(ctx, out); err != nil {
			return operationError(errs, err)
		}
		return 0
	case "operator setup-code":
		code, err := admin.SetupCode(ctx)
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, agent.SetupMessage(code))
		return 0
	case "operator list":
		people, err := admin.Accounts(ctx)
		if err != nil {
			return operationError(errs, err)
		}
		return listPeople(out, people)
	case removeTwoFactor:
		removed, err := admin.RemoveTwoFactor(ctx, email)
		if err != nil {
			return operationError(errs, err)
		}
		reportRemoval(out, removed)
		return 0
	case "operator revoke":
		err = admin.Revoke(ctx, email)
	case "operator reset":
		err = admin.Reset(ctx, email, password)
	case "operator create":
		if email == "" {
			err = admin.Password(ctx, false, password)
		} else {
			err = admin.Add(ctx, person, password)
		}
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintln(out, action, "completed.")
	return 0
}

func askPassword(errs io.Writer, ask prompts) ([]byte, error) {
	read := func(prompt string) ([]byte, error) {
		fmt.Fprint(errs, prompt)
		password, err := ask.hidden()
		fmt.Fprintln(errs)
		return password, err
	}
	first, err := read("New password (15+ characters): ")
	if err != nil {
		clear(first)
		return nil, err
	}
	second, err := read("Confirm password: ")
	defer clear(second)
	if err == nil && !bytes.Equal(first, second) {
		err = errors.New("password confirmation did not match")
	}
	if err != nil {
		clear(first)
		return nil, err
	}
	return first, nil
}

// askPerson asks for the rest of a new account. Single sites are chosen in the
// dashboard, where their names are.
func askPerson(errs io.Writer, ask prompts, email string) (agent.Account, error) {
	p := agent.Account{Email: email}
	read := func(prompt string) (string, error) {
		fmt.Fprint(errs, prompt)
		line, err := ask.line()
		return strings.TrimSpace(line), err
	}
	var err error
	if p.Name, err = read("Name: "); err != nil {
		return p, err
	}
	if p.Role, err = read("Role (administrator, manager, user or viewer): "); err != nil {
		return p, err
	}
	p.Role = strings.ToLower(p.Role)
	if p.AllSites = p.Role == agent.RoleAdministrator; !p.AllSites {
		all, err := read("All sites? (yes or no): ")
		if err != nil {
			return p, err
		}
		if p.AllSites = strings.EqualFold(all, "yes"); !p.AllSites {
			fmt.Fprintln(errs, "This account sees no site until an administrator chooses some in the dashboard.")
		}
	}
	return p, nil
}

func listPeople(out io.Writer, people []agent.Account) int {
	if len(people) == 0 {
		fmt.Fprintln(out, "There is no account. Run keelstead operator setup-code.")
		return 0
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "EMAIL\tNAME\tROLE\tSITES\tSTATUS\tTWO-FACTOR")
	for _, p := range people {
		sites, status, factor := fmt.Sprint(len(p.Sites)), "active", "off"
		if p.AllSites {
			sites = "all"
		}
		if !p.Enabled {
			status = "disabled"
		}
		if p.TwoFactor {
			factor = "on"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", cmp.Or(p.Email, "-"), cmp.Or(p.Name, "-"), p.Role, sites, status, factor)
	}
	if w.Flush() != nil {
		return 1
	}
	return 0
}

func reportRemoval(out io.Writer, r agent.RemovedFactor) {
	if !r.Removed {
		fmt.Fprintln(out, "Two-factor login was already off. Nothing changed.")
		return
	}
	fmt.Fprintln(out, "Two-factor login is off and every session of this account is signed out.")
	// Name the reset before the sign-in: the password alone is enough now.
	if n := r.WrongCodes + r.Shown; n > 0 {
		codes := "wrong codes were"
		if n == 1 {
			codes = "wrong code was"
		}
		fmt.Fprintf(out, "WARN  %d %s entered, the last at %s. Whoever entered them knew the password.\n", n, codes, r.Last.Format("2006-01-02 15:04:05 MST"))
		fmt.Fprintln(out, "If that was not you, run keelstead operator reset now, before you sign in again.")
		// Someone who waits for the removal can turn on a key of their own.
		fmt.Fprintln(out, "Then run this command once more, in case someone signed in before the reset.")
	}
	fmt.Fprintln(out, "Sign in with the password and turn it on again.")
	fmt.Fprintln(out, "Stored credentials for private images stay and keep working.")
}
