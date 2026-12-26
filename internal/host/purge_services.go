// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

func stillDue(state inventory.PurgeState, step inventory.PurgeStep) bool {
	return slices.Contains(state.Steps[state.Next:], step)
}

func databaseActions(ctx context.Context, p *PurgePreview, state inventory.PurgeState) (all []purgeAction, err error) {
	for _, d := range p.Databases() {
		actions, err := removeDatabase(ctx, d, state)
		if err != nil {
			return nil, err
		}
		all = append(all, actions...)
	}
	return all, nil
}

// removeMySQL has two steps of its own. The users go last, because they say
// whose database it is.
func removeMySQL(ctx context.Context, d site.Database, state inventory.PurgeState) (actions []purgeAction, err error) {
	objects, err := mysql.InspectRemoval(ctx, d)
	if err != nil {
		return nil, err
	}
	if state.Sequence == 0 && !objects.Schema {
		return nil, errors.New("missing retired database")
	}
	if objects.Schema {
		actions = append(actions, action("database", "drop retired MySQL database", []any{d.ID, objects}, func(c context.Context) error { return objects.Apply(c, d) }))
	}
	users := mysql.RetiredObjects{Logins: objects.Logins}
	if users.Logins != "" {
		actions = append(actions, action("role", "drop disabled MySQL users", []any{d.ID, users}, func(c context.Context) error { return users.Apply(c, d) }))
	}
	return actions, nil
}

func removeDatabase(ctx context.Context, d site.Database, state inventory.PurgeState) ([]purgeAction, error) {
	if d.MySQL() {
		return removeMySQL(ctx, d, state)
	}
	objects, err := postgres.InspectRemoval(ctx, d)
	if err != nil {
		return nil, err
	}
	if state.Sequence == 0 && objects.Database == 0 {
		return nil, errors.New("missing retired database")
	}
	var actions []purgeAction
	if objects.Database != 0 {
		actions = append(actions, action("database", "drop retired database", objects, func(c context.Context) error { return objects.Apply(c, d) }))
	}
	roles := objects
	roles.Database = 0
	if roles.App != 0 {
		actions = append(actions, action("role", "drop disabled role pair", roles, func(c context.Context) error { return roles.Apply(c, d) }))
	}
	block := postgres.RetiredObjects{Block: objects.Block}
	if block.Block != "" {
		actions = append(actions, action("hba", "remove exact managed HBA block", block, func(c context.Context) error { return block.Apply(c, d) }))
	}
	reload := action("hba", "verify PostgreSQL reload", d.ID, func(c context.Context) error { return postgres.ReloadAfterRemoval(c, d) })
	if state.Sequence == 0 || stillDue(state, reload.step) {
		actions = append(actions, reload)
	}
	return actions, nil
}

type unitIdentity struct {
	File resourceID
	Body string
}

func readUnit(dir *os.File, name string) (u unitIdentity, err error) {
	f, err := inspect.Child(dir, name)
	if err != nil {
		return u, err
	}
	defer f.Close()
	if err = ownedObject(f, os.Geteuid(), 0644); err != nil {
		return u, err
	}
	if u.File, err = identify(f); err != nil {
		return u, err
	}
	data, err := inspect.ReadFile(f, 2048)
	u.Body = string(data)
	return u, err
}

// Only the one standard enable link is managed. Do not call disable,
// which can also remove aliases outside this operation.
func enableLink(dir *os.File, name, path string, expected string) (string, error) {
	wants, err := inspect.Child(dir, "timers.target.wants")
	if err != nil {
		return "", err
	}
	defer wants.Close()
	var st unix.Stat_t
	fd := descriptor(wants)
	if err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFLNK || int(st.Uid) != os.Geteuid() || st.Nlink != 1 {
		return "", errPurgeChanged
	}
	b := make([]byte, 4096)
	n, err := unix.Readlinkat(fd, name, b)
	if err != nil || string(b[:n]) != path && string(b[:n]) != "../"+name {
		return "", errPurgeChanged
	}
	identity := digestOf([]any{st.Dev, st.Ino, st.Ctim, string(b[:n])})
	if expected != "" {
		if expected != identity {
			return "", errPurgeChanged
		}
		if err = unix.Unlinkat(fd, name, 0); err != nil {
			return "", err
		}
		err = wants.Sync()
	}
	return identity, err
}

func (x purgeRunner) units(ctx context.Context, p *PurgePreview, state inventory.PurgeState) ([]purgeAction, error) {
	base := filepath.Join(x.readers.etc, "systemd/system")
	stem := "keelstead-backup-" + p.ID
	dir, err := inspect.Open(base)
	if errors.Is(err, os.ErrNotExist) && x.manager.host != production {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var actions []purgeAction
	timer := stem + ".timer"
	target := filepath.Join(base, timer)
	link, err := enableLink(dir, timer, target, "")
	if err == nil {
		actions = append(actions, action("schedule", "unlink stopped timer", link, func(c context.Context) error {
			if e := x.readers.stopped(c, target, true); e != nil {
				return e
			}
			f, e := inspect.Open(base)
			if e != nil {
				return e
			}
			defer f.Close()
			_, e = enableLink(f, timer, target, link)
			return e
		}))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	reload := action("schedule", "reload managed units", p.ID, func(c context.Context) error {
		if e := x.reload(c); e != nil {
			return e
		}
		for _, ext := range []string{".timer", ".service"} {
			if e := x.readers.stopped(c, filepath.Join(base, stem+ext), false); e != nil {
				return e
			}
		}
		return nil
	})
	for _, ext := range []string{".timer", ".service"} {
		name := stem + ext
		path := filepath.Join(base, name)
		u, e := readUnit(dir, name)
		if errors.Is(e, os.ErrNotExist) {
			// A crash after unlink may leave the old inactive unit cached.
			if e = x.readers.stopped(ctx, path, false); e != nil && (!stillDue(state, reload.step) || x.readers.stopped(ctx, path, true) != nil) {
				return nil, e
			}
			continue
		}
		if e != nil {
			return nil, e
		}
		if e = x.readers.stopped(ctx, path, true); e != nil {
			return nil, e
		}
		data := []byte(u.Body)
		if ext == ".timer" {
			daily := clockTimeInUnit.Find(data)
			if !clockTime.Match(daily) || !bytes.Equal(data, timerFile(string(daily))) {
				return nil, errPurgeChanged
			}
			p.timer = u.Body
		} else {
			if !bytes.Equal(data, serviceFile(p.Server, p.ID, false)) && !bytes.Equal(data, serviceFile(p.Server, p.ID, true)) {
				return nil, errPurgeChanged
			}
			p.service = u.Body
		}
		actions = append(actions, action("schedule", "remove "+ext[1:]+" unit", u, func(c context.Context) error {
			if e := x.readers.stopped(c, path, true); e != nil {
				return e
			}
			f, e := inspect.Open(base)
			if e != nil {
				return e
			}
			defer f.Close()
			if got, e := readUnit(f, name); e != nil || got != u {
				return errPurgeChanged
			}
			if e = unix.Unlinkat(descriptor(f), name, 0); e != nil {
				return e
			}
			return f.Sync()
		}))
	}
	if state.Sequence == 0 && ((p.timer == "") != (p.service == "") || link != "" && p.timer == "") {
		return nil, errors.New("incomplete schedule")
	}
	if state.Sequence == 0 && p.timer != "" || stillDue(state, reload.step) {
		actions = append(actions, reload)
	}
	return actions, nil
}
