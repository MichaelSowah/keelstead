// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// A program of the same name in a container is another file, so it is not ours.
func TestMySQLProcesses(t *testing.T) {
	body, e := os.ReadFile("/bin/sleep")
	must(t, e)
	f := mysqlFolders(t)
	other := filepath.Join(t.TempDir(), "mysqld")
	for _, path := range []string{f.program, other} {
		must(t, os.WriteFile(path, body, 0755))
	}
	if got, e := f.processes(); e != nil || len(got) != 0 {
		t.Fatal("none runs", got, e)
	}
	start := func(path string) *exec.Cmd {
		cmd := exec.Command(path, "60")
		must(t, cmd.Start())
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return cmd
	}
	start(other)
	ours := start(f.program)
	if got, e := f.processes(); e != nil || !slices.Equal(got, []int{ours.Process.Pid}) {
		t.Error("one runs", got, ours.Process.Pid, e)
	}
	must(t, ours.Process.Kill())
	ours.Wait()
	if got, e := f.processes(); e != nil || len(got) != 0 {
		t.Error("it ended", got, e)
	}
	// The package is not there yet.
	must(t, os.Remove(f.program))
	if got, e := f.processes(); e != nil || len(got) != 0 {
		t.Error("no program", got, e)
	}
}
