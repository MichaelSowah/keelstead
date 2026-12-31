// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sftp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

const (
	etcFolder = "/etc/keelstead-sftp"
	runFolder = "/run/keelstead-sftp"
	lockFile  = "/run/keelstead-sftp.lock"
	program   = "/usr/sbin/sshd"
	noShell   = "/usr/sbin/nologin"
	unitFile  = "/etc/systemd/system/" + Unit
	processes = "/sys/fs/cgroup/system.slice/" + Unit + "/cgroup.procs"
)

type server struct{}

// Server is the service of this server.
func Server() Service { return server{} }

func (server) Lock(ctx context.Context) (func(), error) {
	f, err := os.OpenFile(lockFile, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		select {
		case <-ctx.Done():
			f.Close()
			return nil, errors.Join(errors.New("another program changes the SFTP accounts"), ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	return func() { f.Close() }, nil
}

func (server) Exists() bool { _, err := os.Lstat(etcFolder); return err == nil }

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out, wrong bytes.Buffer
	c := helper.Command(ctx, name, args...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	c.Stdout, c.Stderr = &out, &wrong
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(wrong.String()))
	}
	return out.String(), nil
}

// lookup asks for one entry of a list of the system. Other sources than the
// files count too.
func lookup(ctx context.Context, list, key string) (string, error) {
	out, err := run(ctx, "/usr/bin/getent", list, key)
	var code interface{ ExitCode() int }
	if errors.As(err, &code) && code.ExitCode() == 2 {
		return "", nil
	}
	return strings.TrimSuffix(out, "\n"), err
}

func user(ctx context.Context, key string) (person, bool, error) {
	line, err := lookup(ctx, "passwd", key)
	if found := people(line); err == nil && len(found) == 1 {
		return found[0], true, nil
	}
	if err == nil && line != "" {
		err = errors.New("cannot read the user " + key)
	}
	return person{}, false, err
}

func (server) Free(ctx context.Context, name, site string) error {
	p, there, err := user(ctx, name)
	if err != nil {
		return err
	}
	if there {
		if p.comment == marked+site {
			return nil // Left by an account that was cut off.
		}
		return NameTaken
	}
	group, err := lookup(ctx, "group", name)
	if err == nil && group != "" && !ourGroup(group) {
		err = NameTaken
	}
	return err
}

// ourGroup reports a group that was made just before its user.
func ourGroup(line string) bool {
	f := strings.Split(line, ":")
	if len(f) != 4 || f[3] != "" {
		return false
	}
	n, err := strconv.Atoi(f[2])
	return err == nil && n >= firstNumber && n <= lastNumber
}

func (server) Number(ctx context.Context, used []int) (int, error) {
	var ranges string
	for _, name := range []string{"/etc/subuid", "/etc/subgid"} {
		b, err := os.ReadFile(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		ranges += string(b) + "\n"
	}
	for n := firstNumber; n <= lastNumber; n++ {
		if slices.Contains(used, n) || inRanges(ranges, n) {
			continue
		}
		free := true
		for _, list := range []string{"passwd", "group"} {
			line, err := lookup(ctx, list, strconv.Itoa(n))
			if err != nil {
				return 0, err
			}
			free = free && line == ""
		}
		if free {
			return n, nil
		}
	}
	return 0, errors.New("no user number is free for an SFTP account")
}

func (server) Identity() (string, error) {
	b, err := os.ReadFile(etcFolder + "/host_key.pub")
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func (server) Active(ctx context.Context) bool {
	_, err := run(ctx, "/usr/bin/systemctl", "is-active", "--quiet", Unit)
	return err == nil
}

// ours are the users of this program.
func ours() ([]person, error) {
	b, err := os.ReadFile("/etc/passwd")
	return slices.DeleteFunc(people(string(b)), func(p person) bool {
		return !strings.HasPrefix(p.comment, marked) || p.uid < firstNumber || p.uid > lastNumber || p.shell != noShell
	}), err
}

func (server) Users(site string) (map[string]int, error) {
	list, err := ours()
	out := map[string]int{}
	for _, p := range list {
		if p.comment == marked+site {
			out[p.name] = p.uid
		}
	}
	return out, err
}

func (s server) EndSite(ctx context.Context, site string) error {
	users, err := s.Users(site)
	for name := range users {
		err = errors.Join(err, end(ctx, name))
	}
	return err
}

func (server) End(ctx context.Context, name string) error { return end(ctx, name) }

func (server) Forget(ctx context.Context, name, site string) error {
	p, there, err := user(ctx, name)
	if err != nil {
		return err
	}
	if there && p.comment != marked+site {
		return nil // Its name went to somebody else.
	}
	if err = end(ctx, name); err != nil || !there {
		return err
	}
	if _, err = run(ctx, "/usr/sbin/userdel", name); err != nil {
		return err
	}
	if group, e := lookup(ctx, "group", name); e != nil {
		return e
	} else if group != "" && ourGroup(group) {
		_, err = run(ctx, "/usr/sbin/groupdel", name)
	}
	return err
}

// ensure makes the user of an account, unless it is there.
func ensure(ctx context.Context, a Account) error {
	want := person{a.Name, a.mark(), etcFolder + "/home", noShell, a.UID, a.UID}
	p, there, err := user(ctx, a.Name)
	if err != nil {
		return err
	}
	if !there {
		number := strconv.Itoa(a.UID)
		group, err := lookup(ctx, "group", a.Name)
		if err != nil {
			return err
		}
		if group != "" && ourGroup(group) && strings.Split(group, ":")[2] != number {
			// Left by a try that was cut off. Its number counted as used, so
			// this one has another.
			if _, err = run(ctx, "/usr/sbin/groupdel", a.Name); err != nil {
				return err
			}
			group = ""
		}
		if group == "" {
			if _, err = run(ctx, "/usr/sbin/groupadd", "-g", number, a.Name); err != nil {
				return err
			}
		} else if !ourGroup(group) {
			return NameTaken
		}
		if _, err = run(ctx, "/usr/sbin/useradd", "-u", number, "-g", number, "-c", want.comment, "-d", want.home, "-M", "-N", "-l", "-s", noShell, "-p", "*", a.Name); err != nil {
			return err
		}
		if p, _, err = user(ctx, a.Name); err != nil {
			return err
		}
	}
	if p != want {
		return NameTaken
	}
	// Any password would open the normal SSH service.
	shadow, err := lookup(ctx, "shadow", a.Name)
	if f := strings.Split(shadow, ":"); err == nil && (len(f) < 2 || f[1] != "*") {
		_, err = run(ctx, "/usr/sbin/usermod", "-p", "*", a.Name)
	}
	return err
}

func keyFile(name string) string { return filepath.Join(etcFolder, "keys", name) }
func root(name string) string    { return filepath.Join(runFolder, name) }

// end takes the key of an account away, ends its connections and takes its
// folders away. It does nothing if there is nothing of it.
func end(ctx context.Context, name string) error {
	if err := os.Remove(keyFile(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return errors.Join(disconnect(ctx, name), hide(name))
}

// disconnect ends what the service does for an account now. Without a key nobody
// new comes, so two looks without a process are enough.
func disconnect(ctx context.Context, name string) error {
	until := time.Now().Add(5 * time.Second)
	for quiet := 0; quiet < 2; {
		list, err := serving(name)
		if err != nil {
			return err
		}
		if quiet++; len(list) > 0 {
			quiet = 0
		}
		for _, pid := range list {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
		if time.Now().After(until) {
			// Rather nobody is connected than one who may not be.
			_, err = run(ctx, "/usr/bin/systemctl", "stop", Unit)
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func serving(name string) (out []int, err error) {
	b, err := os.ReadFile(processes)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENODEV) {
		return nil, nil // The service does not run.
	}
	for _, f := range strings.Fields(string(b)) {
		title, e := os.ReadFile("/proc/" + f + "/cmdline")
		if pid, wrong := strconv.Atoi(f); e == nil && wrong == nil && titled(title, name) {
			out = append(out, pid)
		}
	}
	return out, err
}

// mounts are the places inside dir where something is shown, the last first.
func mounts(dir string) ([]string, error) {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	var out []string
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 5 && strings.HasPrefix(f[4], dir+"/") {
			out = append(out, f[4])
		}
	}
	slices.Reverse(out)
	return out, nil
}

// hide takes all that an account sees away. It only ever removes empty folders
// and the link to its home, never a file of a site.
func hide(name string) error {
	dir := root(name)
	list, err := mounts(dir)
	if err != nil {
		return err
	}
	for _, at := range list {
		if err = unix.Unmount(at, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW); err != nil {
			return fmt.Errorf("take %s away: %w", at, err)
		}
	}
	if list, err = mounts(dir); err != nil || len(list) > 0 {
		return errors.Join(err, errors.New("a folder of "+name+" is still shown"))
	}
	if err = os.Remove(filepath.Join(dir, ".home")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return removeEmpty(dir)
}

func removeEmpty(dir string) error {
	list, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, e := range list {
		if e.IsDir() {
			err = errors.Join(err, removeEmpty(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(err, unix.Rmdir(dir))
}

// shown reports whether an account sees exactly these folders.
func shown(a Account) (bool, error) {
	list, err := mounts(root(a.Name))
	if err != nil || len(list) != len(a.Shares) {
		return false, err
	}
	for _, s := range a.Shares {
		at := root(a.Name) + s.Path
		if !slices.Contains(list, at) {
			return false, nil
		}
		var there, want unix.Stat_t
		if err = unix.Fstat(int(s.Dir.Fd()), &want); err != nil {
			return false, err
		}
		if err = unix.Lstat(at, &there); err != nil || there.Dev != want.Dev || there.Ino != want.Ino || int(there.Uid) != a.UID {
			return false, nil
		}
	}
	return true, nil
}

func show(a Account) error {
	for _, s := range a.Shares {
		at := root(a.Name) + s.Path
		if err := openFolders(runFolder, a.Name+s.Path); err != nil {
			return err
		}
		if err := sitefiles.Show(s.Dir, s.Owner, a.UID, at); err != nil {
			return err
		}
	}
	return nil
}

// put replaces a small file of root in one step, and reports whether it was
// different.
func put(path, text string, group int, mode os.FileMode) (bool, error) {
	if b, err := os.ReadFile(path); err == nil && string(b) == text {
		return false, nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(text)
	err = errors.Join(err, f.Chown(0, group), f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		return false, err
	}
	return true, os.Rename(f.Name(), path)
}

func (a Account) open(ctx context.Context) error {
	if err := ensure(ctx, a); err != nil {
		return err
	}
	line := "restrict " + a.Key + "\n"
	have, err := os.ReadFile(keyFile(a.Name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	same, err := shown(a)
	if err != nil {
		return err
	}
	if !same || string(have) != line {
		if err = end(ctx, a.Name); err != nil {
			return err
		}
		if err = show(a); err != nil {
			return errors.Join(err, end(ctx, a.Name))
		}
	}
	link := filepath.Join(root(a.Name), ".home")
	if at, e := os.Readlink(link); e != nil || at != a.Home {
		_ = os.Remove(link + ".new")
		if err = errors.Join(os.Symlink(a.Home, link+".new"), os.Rename(link+".new", link)); err != nil {
			return errors.Join(err, end(ctx, a.Name))
		}
	}
	// The key comes last, so nobody sees half of it.
	_, err = put(keyFile(a.Name), line, a.UID, 0640)
	return err
}

func (s server) Apply(ctx context.Context, list []Account) (map[string]error, error) {
	wrong, any := map[string]error{}, false
	for _, a := range list {
		any = any || a.On
	}
	if !any && !s.Exists() {
		return wrong, nil
	}
	changed, common := prepare(ctx)
	if common != nil && any {
		return wrong, common
	}
	users, err := ours()
	if err != nil {
		return wrong, err
	}
	for _, p := range users {
		if !slices.ContainsFunc(list, func(a Account) bool { return a.Name == p.name && a.mark() == p.comment }) {
			common = errors.Join(common, s.Forget(ctx, p.name, strings.TrimPrefix(p.comment, marked)))
		}
	}
	works := false
	for _, a := range list {
		if a.On {
			err = a.open(ctx)
			works = works || err == nil
		} else {
			err = end(ctx, a.Name)
		}
		if err != nil {
			wrong[a.Name] = err
		}
	}
	// A key without an account opens nothing, but it has no reason to stay.
	keys, err := os.ReadDir(etcFolder + "/keys")
	for _, k := range keys {
		if !slices.ContainsFunc(list, func(a Account) bool { return a.On && a.Name == k.Name() }) {
			err = errors.Join(err, os.Remove(keyFile(k.Name())))
		}
	}
	return wrong, errors.Join(common, err, serve(ctx, works, changed))
}

// prepare makes the folders, the identity and the settings.
func prepare(ctx context.Context) (changed bool, err error) {
	for _, name := range []string{program, unitFile} {
		if _, err = os.Stat(name); err != nil {
			return false, Missing
		}
	}
	for dir, mode := range map[string]os.FileMode{etcFolder: 0755, etcFolder + "/home": 0755, etcFolder + "/keys": 0711, runFolder: 0700} {
		if err = os.MkdirAll(dir, mode); err != nil {
			return false, err
		}
		if err = errors.Join(os.Chown(dir, 0, 0), os.Chmod(dir, mode)); err != nil {
			return false, err
		}
	}
	key := etcFolder + "/host_key"
	if _, err = os.Stat(key + ".pub"); err != nil {
		if _, err = os.Stat(key); errors.Is(err, os.ErrNotExist) {
			// Made under another name, so a cut leaves no half of it.
			_, _ = os.Remove(key+".new"), os.Remove(key+".new.pub")
			if _, err = run(ctx, "/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", key+".new"); err == nil {
				err = os.Rename(key+".new", key)
			}
			_ = os.Remove(key + ".new.pub")
		}
		if err != nil {
			return false, err
		}
		public, err := run(ctx, "/usr/bin/ssh-keygen", "-y", "-f", key)
		if err != nil {
			return false, err
		}
		if _, err = put(key+".pub", public, 0, 0644); err != nil {
			return false, err
		}
	}
	return put(etcFolder+"/sshd_config", settings(etcFolder, runFolder), 0, 0644)
}

// serve starts the service with the first account and stops it with the last.
func serve(ctx context.Context, wanted, changed bool) error {
	running := server{}.Active(ctx)
	if !wanted {
		if running {
			_, err := run(ctx, "/usr/bin/systemctl", "stop", Unit)
			return err
		}
		return nil
	}
	if running && !changed {
		return nil
	}
	if !running {
		l, err := net.Listen("tcp", ":"+strconv.Itoa(Port))
		if errors.Is(err, unix.EADDRINUSE) {
			return PortTaken
		} else if err == nil {
			l.Close()
		}
	}
	_, _ = run(ctx, "/usr/bin/systemctl", "reset-failed", Unit)
	if _, err := run(ctx, "/usr/bin/systemctl", "restart", Unit); err != nil {
		return errors.Join(Failed, err)
	}
	return nil
}

func (server) Logins(ctx context.Context, since time.Time) (map[string]time.Time, error) {
	out, err := run(ctx, "/usr/bin/journalctl", "-q", "--no-pager", "-u", Unit, "-o", "short-unix", "--since", "@"+strconv.FormatInt(since.Unix(), 10), "-g", "^Accepted publickey for ", "-n", "10000")
	var code interface{ ExitCode() int }
	if errors.As(err, &code) && code.ExitCode() == 1 && out == "" {
		err = nil // It found nothing.
	}
	return logins(out), err
}
