// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

const upgradeID = "77f9fe86-2f3a-4286-a444-1d98aa8dd122"

type upgradeTerminal struct {
	io.Reader
	io.Writer
}

func (upgradeTerminal) Close() error { return nil }

type upgradeStub struct{ current bool }

func (m upgradeStub) RecoverInventory(_ context.Context, out io.Writer) error {
	if !m.current {
		return errors.New("recovery refused")
	}
	_, err := io.WriteString(out, "recovery complete")
	return err
}

func TestInventoryRecover(t *testing.T) {
	for _, ok := range []bool{true, false} {
		var out bytes.Buffer
		code := inventoryCommand([]string{"recover"}, &out, &out, upgradeStub{ok}, nil)
		if (code == 0) != ok || !strings.Contains(out.String(), "recovery") {
			t.Fatal(code, out.String())
		}
	}
}

func (m upgradeStub) UpgradeInventoryTo(_ context.Context, _ int, id string, ask func() (string, error), confirm func(host.Receipt) error) (bool, error) {
	if m.current {
		return false, nil
	}
	if id == "" {
		var err error
		id, err = ask()
		if err != nil {
			return false, err
		}
	}
	if id != upgradeID {
		return false, errors.New("wrong backup")
	}
	err := confirm(host.Receipt{ID: id, ServerID: "host-A", Completed: time.Unix(1, 0)})
	return err == nil, err
}

func TestInventoryUpgradeCLI(t *testing.T) {
	for _, tc := range []struct {
		name, input             string
		flag, current, detached bool
		exit                    int
	}{
		{"flag", "yes\n", true, false, false, 0},
		{"prompt", upgradeID + "\nY\n", false, false, false, 0},
		{"blank", "\n", true, false, false, 1},
		{"decline", upgradeID + "\nno\n", false, false, false, 1},
		{"EOF", "yes", true, false, false, 1},
		{"no terminal", "", true, false, true, 1},
		{"already upgraded", "", false, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tty, out, errs bytes.Buffer
			opened := 0
			open := func() (io.ReadWriteCloser, error) {
				opened++
				if tc.detached {
					return nil, errors.New("no terminal")
				}
				return upgradeTerminal{strings.NewReader(tc.input), &tty}, nil
			}
			args := []string{"upgrade", "--to=26"}
			if tc.flag {
				args = append(args, "--backup="+upgradeID)
			}
			got := inventoryCommand(args, &out, &errs, upgradeStub{tc.current}, open)
			if got != tc.exit || (got == 0) != (out.Len() > 0) || (got != 0) != (errs.Len() > 0) {
				t.Fatal(got, out.String(), errs.String())
			}
			if tc.current {
				if opened != 0 || !strings.Contains(out.String(), "already") {
					t.Fatal(opened, out.String())
				}
				return
			}
			if opened != 1 {
				t.Fatal(opened)
			}
			if tc.detached {
				return
			}
			msg := tty.String()
			if strings.Contains(msg, "backup UUID") == tc.flag || strings.Count(msg, "Continue?") != 1 {
				t.Fatal(msg)
			}
			for _, want := range []string{"host-A", upgradeID, "1970-01-01T00:00:01Z", "25 to 26", "Downgrade"} {
				if !strings.Contains(msg, want) {
					t.Fatal(msg)
				}
			}
		})
	}
}

func TestInventoryRecoverUsage(t *testing.T) {
	for _, extra := range []string{"--to=27", "extra", "--help", "--"} {
		var out, errs bytes.Buffer
		if code := inventoryCommand([]string{"recover", extra}, &out, &errs, nil, nil); code != 2 || out.Len() != 0 || errs.String() != "usage: keelstead inventory recover\n" {
			t.Fatalf("%s: code %d, output %q, error %q", extra, code, out.String(), errs.String())
		}
	}
}

func TestInventoryUpgradeUsage(t *testing.T) {
	for _, suffix := range []string{"", "upgrade", "upgrade --to=25", "upgrade --to=38", "upgrade --to=26 --yes", "upgrade --to=26 --backup=", "upgrade --to=26 --backup=bad", "upgrade --to=26 --to=26", "upgrade --to=26 extra", "upgrade --to=26 --backup=" + upgradeID + " --backup=" + upgradeID} {
		var buf bytes.Buffer
		if run(append([]string{"inventory"}, strings.Fields(suffix)...), &buf, &buf) != 2 || !strings.Contains(buf.String(), inventoryUsage) {
			t.Fatal(suffix, buf.String())
		}
	}
}

// The command must reach the newest inventory that this build knows.
func TestUpgradeReachesNewest(t *testing.T) {
	if last := inventoryTargets[len(inventoryTargets)-1]; last != strconv.Itoa(inventory.NewestVersion) {
		t.Fatal(last)
	}
}

func TestAdditiveUpgradePrompt(t *testing.T) {
	for to, want := range map[string]string{"27": "26 to 27", "28": "27 to 28", "29": "28 to 29", "30": "29 to 30", "31": "30 to 31"} {
		var tty, out bytes.Buffer
		open := func() (io.ReadWriteCloser, error) { return upgradeTerminal{strings.NewReader("yes\n"), &tty}, nil }
		code := inventoryCommand([]string{"upgrade", "--to=" + to, "--backup=" + upgradeID}, &out, &out, upgradeStub{}, open)
		if code != 0 || !strings.Contains(tty.String(), want) || !strings.Contains(out.String(), want) {
			t.Fatal(tty.String(), out.String())
		}
	}
}
