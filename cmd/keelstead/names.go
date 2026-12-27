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
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const namesUsage = `keelstead site domain DOMAIN --list
  keelstead site domain DOMAIN (--add=NAME,... | --edit=NAME,...) (--redirect | --serve) (--check | --confirm=TOKEN)
  keelstead site domain DOMAIN (--remove=NAME,... | --main=NAME) (--check | --confirm=TOKEN)
  keelstead site domain DOMAIN --return
  keelstead site certificate DOMAIN (--names=NAME,... | --all) --key=FILE --certificate=FILE [--chain=FILE] (--check | --confirm=TOKEN)
  keelstead site certificate DOMAIN (--names=NAME,... | --all) --automatic (--check | --confirm=TOKEN)`

// The part of host.SiteManager these commands use.
type nameManager interface {
	Names(context.Context, string) ([]management.Domain, error)
	ReviewNames(ctx context.Context, domain, op string, in management.Selection) (management.DeploymentPlan, error)
	ConfirmNames(ctx context.Context, domain, op string, in management.Selection, plan string) error
	ReturnNames(context.Context, string) (host.ReturnedNames, error)
}

// refusedNames explains the codes of a review.
var refusedNames = map[string]string{
	"name_taken":          "this site already has this name",
	"domain_taken":        "another site uses this name, or it stands in the certificate of another site",
	"invalid":             "this name or input cannot be used here",
	"not_found":           "this site has no such name, or the name has no imported certificate",
	"dns_missing":         "no DNS record. Add an A or AAAA record for this server first",
	"dns_unavailable":     "DNS did not answer. Try again",
	"certificate_waiting": "this name has no valid certificate yet",
	"domain_limit":        fmt.Sprintf("a site can have %d names beside its main one", site.MaxNames),
	"needs_32":            "run keelstead inventory upgrade --to=32 first",
	"key_mismatch":        "the private key does not fit the certificate",
	"not_covered":         "the certificate is not for all chosen names",
	"expired":             "the certificate is expired or not valid yet",
	"chain_broken":        "the chain is incomplete or in the wrong order",
	"key_protected":       "the private key has a password. Remove it first",
	"covers_other_site":   "the certificate lists a name of another site, or one that Keelstead needs itself",
	"still_listed":        "the certificate that another name keeps also lists this name. Change them together",
	"deployment_required": "the site must be online first",
	"site_stopped":        "start the site first",
	"candidate_pending":   "finish or discard the new version first",
	"settings_pending":    "restart the site to use its saved variables first",
	"setup_pending":       "finish the setup of the site first",
	"stale_plan":          "the site changed. Run --check again",
}

func nameProblem(err error) error {
	var code agent.Refusal
	if errors.As(err, &code) {
		if text := refusedNames[string(code)]; text != "" {
			return errors.New(text)
		}
	}
	return err
}

func namesCommand(args []string, in io.Reader, out, errs io.Writer, m nameManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) < 3 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		fmt.Fprintln(errs, err)
		return 2
	}
	flags := flag.NewFlagSet("names", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	check := flags.Bool("check", false, "show what would change")
	confirm := flags.String("confirm", "", "token from --check")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	var op string
	var chosen management.Selection
	if args[0] == "certificate" {
		names := flags.String("names", "", "names of the site")
		flags.BoolVar(&chosen.All, "all", false, "every name of the site")
		automatic := flags.Bool("automatic", false, "return to automatic HTTPS")
		key := flags.String("key", "", "private key file, or - for standard input")
		leaf := flags.String("certificate", "", "certificate file, or -")
		chain := flags.String("chain", "", "chain file, or -")
		if flags.Parse(args[2:]) != nil || flags.NArg() != 0 {
			return invalid()
		}
		files := *key != "" && *leaf != ""
		if *automatic == files || *automatic && *key+*leaf+*chain != "" {
			return invalid()
		}
		op, chosen.Names = management.AutomaticCertificate, splitNames(*names)
		if files {
			op = management.InstallCertificate
			if !management.ValidNames(op, chosen) || *check == (*confirm != "") {
				return invalid()
			}
			entered, err := readCertificate(in, *key, *leaf, *chain)
			if err != nil {
				return operationError(errs, err)
			}
			defer entered.Clear()
			chosen.Certificate = entered
		}
	} else {
		list := flags.Bool("list", false, "show the names and their certificates")
		back := flags.Bool("return", false, "turn on the names of a restored site")
		redirect := flags.Bool("redirect", false, "send visitors to the main name")
		serve := flags.Bool("serve", false, "show the site under this name")
		for name, action := range map[string]string{"add": management.AddNames, "edit": management.EditNames, "remove": management.RemoveNames, "main": management.ChangeMainName} {
			flags.Func(name, "names", func(v string) error {
				if op != "" {
					return errors.New("one change at a time")
				}
				op, chosen.Names = action, splitNames(v)
				return nil
			})
		}
		if flags.Parse(args[2:]) != nil || flags.NArg() != 0 {
			return invalid()
		}
		if *list || *back {
			if flags.NFlag() != 1 {
				return invalid()
			}
			if *list {
				return listNames(ctx, domain, out, errs, m)
			}
			return returnNames(ctx, domain, out, errs, m)
		}
		if moded := op == management.AddNames || op == management.EditNames; moded != (*redirect || *serve) || *redirect && *serve {
			return invalid()
		}
		if *serve {
			chosen.Mode = management.NameServes
		} else if *redirect {
			chosen.Mode = management.NameRedirects
		}
	}
	if !management.ValidNames(op, chosen) || *check == (*confirm != "") {
		return invalid()
	}
	if *check {
		p, err := m.ReviewNames(ctx, domain, op, chosen)
		if err != nil {
			return operationError(errs, nameProblem(err))
		}
		return showNames(out, errs, p)
	}
	if err = m.ConfirmNames(ctx, domain, op, chosen, *confirm); err != nil {
		return operationError(errs, nameProblem(err))
	}
	if op == management.ChangeMainName {
		domain = chosen.Names[0]
	}
	fmt.Fprintln(out, "Done.")
	return listNames(ctx, domain, out, errs, m)
}

func splitNames(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// readCertificate reads PEM files. One of them can come from standard input, so
// a key need not be written to a disk.
func readCertificate(in io.Reader, key, leaf, chain string) (*certificate.Input, error) {
	out := &certificate.Input{}
	left := certificate.MaxInput
	used := false
	for _, f := range []struct {
		name, path string
		to         *[]byte
	}{{"private key", key, &out.Key}, {"certificate", leaf, &out.Certificate}, {"chain", chain, &out.Chain}} {
		if f.path == "" {
			continue
		}
		from := in
		if f.path != "-" {
			file, err := os.Open(f.path)
			if err != nil {
				// Never repeat the path. Someone can give the key itself.
				out.Clear()
				return nil, fmt.Errorf("cannot open the file of the %s", f.name)
			}
			defer file.Close()
			from = file
		} else if used {
			out.Clear()
			return nil, errors.New("only one file can come from standard input")
		} else {
			used = true
		}
		data, err := io.ReadAll(io.LimitReader(from, int64(left)+1))
		*f.to = data
		if err != nil {
			out.Clear()
			return nil, fmt.Errorf("cannot read the %s", f.name)
		}
		if left -= len(data); left < 0 {
			out.Clear()
			return nil, fmt.Errorf("the files are larger than %d KiB together", certificate.MaxInput>>10)
		}
	}
	return out, nil
}

func showNames(out, errs io.Writer, p management.DeploymentPlan) int {
	fmt.Fprintln(out, "Preview only:", p.Domain)
	for _, n := range p.Names {
		text := n.Name
		if n.DNS == "elsewhere" {
			text += "  Warning: DNS points to another address. That is right behind a proxy such as Cloudflare."
		}
		if n.Source == "imported" {
			text += "  Uses the imported certificate that already lists it."
		}
		if n.Refused != "" {
			text += "  Refused: " + refusedNames[n.Refused]
		}
		fmt.Fprintln(out, text)
	}
	if len(p.Together) > 0 {
		fmt.Fprintln(out, "Choose these names too:", strings.Join(p.Together, ", "))
	}
	if c := p.Certificate; c != nil {
		fmt.Fprintf(out, "Issuer: %s\nValid: %s to %s\nSHA-256: %s\n", c.Issuer, c.ValidFrom, c.ExpiresAt, c.Fingerprint)
		if len(c.Missing) > 0 {
			fmt.Fprintln(out, "Not covered:", strings.Join(c.Missing, ", "))
		}
		if !c.Trusted {
			fmt.Fprintln(out, "Warning: browsers do not trust this certificate by themselves.")
		}
	}
	if p.Restarts {
		fmt.Fprintln(out, "The application starts again. The old name will redirect.")
	}
	if p.MovesAddress {
		fmt.Fprintln(out, site.AddressVariable, "changes to the new name.")
	}
	if p.Staging {
		fmt.Fprintln(out, "Staging copies of this site become out of date.")
	}
	if p.KeyInBackups {
		fmt.Fprintln(out, "The imported key is deleted here. Older backups still hold it, encrypted.")
	}
	if p.Reload && p.Reloads == 2 {
		fmt.Fprintln(out, "Visitors keep the imported certificate until the automatic one is there. That can take up to 90 seconds.")
		fmt.Fprintln(out, "The web server loads its settings twice. Requests at those moments can fail, also on other sites.")
	} else if p.Reload {
		fmt.Fprintln(out, "The web server loads its settings once. Requests at that moment can fail, also on other sites.")
	}
	if code := management.Refused(p); code != "" {
		fmt.Fprintln(errs, "Not possible:", refusedNames[code])
		return 1
	}
	fmt.Fprintln(out, "Confirmation:", p.Plan)
	return 0
}

func listNames(ctx context.Context, domain string, out, errs io.Writer, m nameManager) int {
	items, err := m.Names(ctx, domain)
	if err != nil {
		return operationError(errs, err)
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tUSE\tCERTIFICATE\tSTATUS\tEXPIRES\tISSUER")
	for _, d := range items {
		use := d.Mode
		if d.Main {
			use = "main"
		}
		expires := "-"
		if d.ExpiresAt != nil {
			expires = *d.ExpiresAt
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", d.Name, use, value(d.Source), d.Status, expires, value(d.Issuer))
	}
	if err = tw.Flush(); err != nil {
		return operationError(errs, err)
	}
	return 0
}

func returnNames(ctx context.Context, domain string, out, errs io.Writer, m nameManager) int {
	r, err := m.ReturnNames(ctx, domain)
	if err != nil {
		return operationError(errs, err)
	}
	if len(r.Names)+len(r.Dropped)+len(r.Automatic) == 0 {
		fmt.Fprintln(out, "No names are waiting.")
	}
	showReturned(out, r)
	return 0
}

func showReturned(out io.Writer, r host.ReturnedNames) {
	for _, n := range r.Names {
		fmt.Fprintln(out, "On again:", n)
	}
	for _, n := range r.Dropped {
		fmt.Fprintln(out, "Left out, another site uses it:", n)
	}
	for _, n := range r.Automatic {
		fmt.Fprintln(out, "The imported certificate cannot be used any more. Automatic HTTPS:", n)
	}
}
