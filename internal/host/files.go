// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/vault"
	"golang.org/x/sys/unix"
)

type layout struct{ config, data, logs, run, sites string }

var production = layout{"/etc/keelstead", "/var/lib/keelstead", "/var/log/keelstead", "/run/keelstead", "/srv/keelstead/sites"}

func (l layout) database() string     { return filepath.Join(l.data, "keelstead.db") }
func (l layout) key() string          { return l.keyPath(l.keyVersion()) }
func (l layout) keyPath(v int) string { return filepath.Join(l.config, fmt.Sprintf("key-v%d", v)) }
func (l layout) keyVersion() int {
	// Keep interrupted v1 initialization resumable even before the proof exists.
	if private(l.settings(), false) == nil {
		if b, err := os.ReadFile(l.settings()); err == nil && bytes.HasSuffix(b, []byte("key_version: 1\n")) {
			return 1
		}
	}
	return vault.Version
}
func (l layout) settings() string { return filepath.Join(l.config, "keelstead.yaml") }

func private(path string, dir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	want := os.FileMode(0600)
	if dir {
		want = os.ModeDir | 0700
	}
	st := info.Sys().(*syscall.Stat_t)
	if info.Mode() != want || int(st.Uid) != os.Geteuid() || (!dir && st.Nlink != 1) {
		return fmt.Errorf("unsafe owner, type or permissions at %s (expected %s owned by the current user)", path, want)
	}
	return nil
}

func (l layout) directories(create bool) error {
	for _, path := range []string{l.config, l.data, l.logs, l.run, filepath.Dir(l.sites), l.sites} {
		if create {
			if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		if err := private(path, true); err != nil {
			// /run is empty after reboot until the next operation needs it.
			if !create && path == l.run && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
	}
	return nil
}

// The directory inode is stable across invocations. Closing the descriptor
// releases the host-wide writer lock even if a previous process was killed.
func lock(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock inventory: %w", err)
	}
	return f, nil
}

func checkDestination(dir string) error {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) {
		return errors.New("use an absolute recovery directory without relative components")
	}
	if err := private(dir, true); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return errors.New("use the real path of the recovery directory")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	for _, managed := range []string{production.config, production.data, production.logs, production.run, filepath.Dir(production.sites)} {
		if dir == managed || strings.HasPrefix(dir, managed+"/") {
			return errors.New("keep recovery storage outside Keelstead directories")
		}
	}
	for _, local := range []string{"/", "/etc", "/var/lib", "/srv", "/run", "/tmp", "/dev", "/dev/shm", production.config, production.data, production.sites} {
		if other, err := os.Stat(local); err == nil && other.Sys().(*syscall.Stat_t).Dev == info.Sys().(*syscall.Stat_t).Dev {
			return errors.New("mount independent off-server recovery storage before initialization")
		}
	}
	return persistent(dir)
}

// Publish a fully synced private file without replacing an existing name.
func publish(path string, write func(string) error) error {
	return publishWith(path, write, renameNew)
}

func publishWith(path string, write func(string) error, rename func(string, string) error) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp, err := os.CreateTemp(dir.Name(), ".init-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = write(tmp.Name()); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("publish %s without replacement: %w", path, err)
	}
	return dir.Sync()
}

func writeNew(path string, b []byte) error {
	return publish(path, func(tmp string) error { return os.WriteFile(tmp, b, 0600) })
}

func match(path string, want []byte) error {
	if err := private(path, false); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() != int64(len(want)) {
		return fmt.Errorf("unexpected file size at %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("existing file differs at %s; refusing to overwrite", path)
	}
	return nil
}

func ensure(path string, b []byte) error {
	err := match(path, b)
	if errors.Is(err, os.ErrNotExist) {
		return writeNew(path, b)
	}
	return err
}

// Site writers always reload inventory and check revisions after this wait.
func waitLock(ctx context.Context, dir string) (*os.File, error) {
	return waitDirectoryLock(ctx, dir, 5*time.Second)
}

func waitDirectoryLock(ctx context.Context, dir string, timeout time.Duration) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("waiting for inventory writer: %w", err)
		}
		f, err := lock(dir)
		if err == nil {
			if ctx.Err() != nil {
				f.Close()
				return nil, ctx.Err()
			}
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}
