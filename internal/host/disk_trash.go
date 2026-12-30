// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

// The row of a file in the trash comes before the file and goes after it. So
// after a stop at any point settleTrash finds out what happened: a row whose
// file is there counts, and one without a file does not.

// diskCheckpoint is where a test stops.
var diskCheckpoint = func(string) error { return nil }

func (d siteDisk) trashDir() (*os.File, error) {
	if _, err := d.host.siteStore(d.site, trashFolder); err != nil {
		return nil, err
	}
	return d.host.siteHandle(d.site, trashFolder)
}

// measuring is how long a request looks for the size of the folders that go to
// the trash. After that the size is what was counted.
const measuring = 700 * time.Millisecond

func (d siteDisk) moveToTrash(ctx context.Context, ids []string) (none management.DiskChange, err error) {
	out := newChanged()
	type moving struct {
		inventory.Trashed
		id   string
		dir  *os.File
		name string
	}
	var list []moving
	defer func() {
		for _, t := range list {
			t.dir.Close()
		}
	}()
	until := time.Now().Add(measuring)
	for i, entries := range d.byPlace(ids, out) {
		p := d.places[i]
		var folders []string
		for _, e := range entries {
			dir, name, err := d.parentOf(p, e.rel)
			var now sitefiles.Entry
			if err == nil {
				now, err = sitefiles.Look(dir, name)
			}
			if err != nil {
				if dir != nil {
					dir.Close()
				}
				out.add(e.id, path.Base(e.rel), nil, err)
				continue
			}
			t := inventory.Trashed{ID: uuid.NewString(), Place: p.path, Path: e.rel, Directory: now.Kind == sitefiles.Folder, Size: now.Size, Reason: "deleted"}
			if t.Directory {
				folders = append(folders, e.rel)
			}
			list = append(list, moving{t, e.id, dir, name})
		}
		if len(folders) == 0 {
			continue
		}
		s, done, err := d.helper(ctx, p, nil)
		if err != nil {
			return none, err
		}
		for n := range list {
			if t := &list[n]; t.Directory && t.Place == p.path && time.Now().Before(until) {
				size, err := s.Measure(ctx, time.Until(until), t.Path)
				if err != nil {
					break
				}
				t.Size = size.Bytes
			}
		}
		done()
	}
	if len(list) == 0 {
		return out.result()
	}
	trash, err := d.trashDir()
	if err != nil {
		return none, err
	}
	defer trash.Close()
	var rows []inventory.Trashed
	for _, t := range list {
		rows = append(rows, t.Trashed)
	}
	if err = d.atOnce(ctx, func(db *inventory.Store) error { return db.AddTrash(ctx, d.site, rows) }); err != nil {
		return none, err
	}
	// From here on the request may end, but not the work.
	ctx = context.WithoutCancel(ctx)
	if err = diskCheckpoint("recorded"); err != nil {
		return none, err
	}
	var there, left []string
	for _, t := range list {
		err := moveNew(t.dir, t.name, trash, t.ID)
		if err == nil {
			there = append(there, t.ID)
		} else {
			left = append(left, t.ID)
		}
		out.add(t.id, t.name, nil, err)
	}
	if err = diskCheckpoint("moved"); err != nil {
		return none, err
	}
	err = errors.Join(trash.Sync(), d.atOnce(ctx, func(db *inventory.Store) error {
		return errors.Join(db.MarkTrash(ctx, inventory.TrashKept, there...), db.ForgetTrash(ctx, left...))
	}))
	if err != nil {
		return none, err // settleTrash does it.
	}
	return out.result()
}

// replaceFile puts a new file in the place of an old one, which goes to the
// trash. With a version it must still be that one.
func (d siteDisk) replaceFile(ctx context.Context, p diskPlace, rel, version, reason string, work *os.File, file string, setMode func(uint32) error) error {
	target, name, err := d.parentOf(p, rel)
	if err != nil {
		return err
	}
	defer target.Close()
	old, err := sitefiles.Look(target, name)
	if sitefiles.CodeOf(err) == sitefiles.NotFound && version == "" {
		return moveNew(work, file, target, name)
	} else if err != nil {
		return err
	}
	if old.Kind != sitefiles.File {
		return &sitefiles.Refusal{Code: sitefiles.IsSpecial, Name: []byte(name)}
	}
	changed := &sitefiles.Refusal{Code: sitefiles.Changed, Name: []byte(name)}
	if version != "" && old.Version != version {
		return changed
	}
	if err = setMode(old.Mode&0777 | 0600); err != nil {
		return err
	}
	trash, err := d.trashDir()
	if err != nil {
		return err
	}
	defer trash.Close()
	t := inventory.Trashed{ID: uuid.NewString(), Place: p.path, Path: rel, Size: old.Size, Reason: reason}
	if err = d.atOnce(ctx, func(db *inventory.Store) error { return db.AddTrash(ctx, d.site, []inventory.Trashed{t}) }); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	forget := func(err error) error {
		return errors.Join(err, unlinkAt(trash, t.ID, 0), d.atOnce(ctx, func(db *inventory.Store) error { return db.ForgetTrash(ctx, t.ID) }))
	}
	if err = diskCheckpoint("recorded"); err != nil {
		return err
	}
	// The trash gets a second name of the old file first. So it is never lost,
	// and the name in the folder always leads to a complete file.
	if err = unix.Linkat(descriptor(target), name, descriptor(trash), t.ID, 0); err != nil {
		return forget(sitefiles.Wrong(err, name))
	}
	kept, err := sitefiles.Look(trash, t.ID)
	if err != nil || kept.Version != old.Version {
		return forget(errors.Join(changed, err))
	}
	if err = diskCheckpoint("linked"); err != nil {
		return err
	}
	if err = swapAt(descriptor(work), file, descriptor(target), name); err != nil {
		return forget(sitefiles.Wrong(err, name))
	}
	// The site can have written in between. What came out must be what is kept.
	if now, err := sitefiles.Look(work, file); err != nil || now.Version != kept.Version {
		if swapAt(descriptor(work), file, descriptor(target), name) == nil {
			return forget(errors.Join(changed, err))
		}
	}
	if err = diskCheckpoint("moved"); err != nil {
		return err
	}
	return errors.Join(trash.Sync(), target.Sync(), unlinkAt(work, file, 0), d.atOnce(ctx, func(db *inventory.Store) error {
		return db.MarkTrash(ctx, inventory.TrashKept, t.ID)
	}))
}

// inTrash finds the rows of a request, or all of them.
func (d siteDisk) inTrash(ids []string, out *changed) (list []inventory.Trashed) {
	if ids == nil {
		return slices.DeleteFunc(slices.Clone(d.trash), func(t inventory.Trashed) bool { return t.State != inventory.TrashKept })
	}
	for _, id := range ids {
		i := slices.IndexFunc(d.trash, func(t inventory.Trashed) bool { return t.ID == id && t.State == inventory.TrashKept })
		if i < 0 {
			out.add(id, "", nil, agent.Refusal("not_found"))
			continue
		}
		list = append(list, d.trash[i])
	}
	return
}

// oldText shows an earlier version of a file. Only root can open the trash, so
// the file must still be one of the site.
func (d siteDisk) oldText(id string) (out management.DiskOldText, err error) {
	gone := newChanged()
	list := d.inTrash([]string{id}, gone)
	if len(list) == 0 {
		return out, gone.first
	}
	trash, err := d.trashDir()
	if err != nil {
		return out, err
	}
	defer trash.Close()
	e, data, err := sitefiles.ReadText(trash, id)
	switch code := sitefiles.CodeOf(err); {
	case code == sitefiles.NotText || code == sitefiles.TooLarge || code == sitefiles.IsSpecial:
		return out, nil
	case err != nil:
		return out, err
	case int(e.UID) != siteUser:
		return out, agent.Refusal("no_permission")
	}
	text := string(data)
	out.Text = &text
	return out, nil
}

func trashIDs(list []inventory.Trashed) (out []string) {
	for _, t := range list {
		out = append(out, t.ID)
	}
	return
}

// restore brings files back to where they were. If that folder is gone, they go
// to the top folder.
func (d siteDisk) restore(ctx context.Context, ids []string) (none management.DiskChange, err error) {
	out := newChanged()
	list := d.inTrash(ids, out)
	if len(list) == 0 {
		return out.result()
	}
	trash, err := d.trashDir()
	if err != nil {
		return none, err
	}
	defer trash.Close()
	if err = d.atOnce(ctx, func(db *inventory.Store) error {
		return db.MarkTrash(ctx, inventory.TrashLeaving, trashIDs(list)...)
	}); err != nil {
		return none, err
	}
	ctx = context.WithoutCancel(ctx)
	var back, stay []string
	for _, t := range list {
		item, err := d.restoreOne(trash, t)
		if err == nil {
			back = append(back, t.ID)
		} else {
			stay = append(stay, t.ID)
		}
		out.add(t.ID, path.Base(t.Path), &item, err)
	}
	if err = diskCheckpoint("moved"); err != nil {
		return none, err
	}
	err = errors.Join(trash.Sync(), d.atOnce(ctx, func(db *inventory.Store) error {
		return errors.Join(db.ForgetTrash(ctx, back...), db.MarkTrash(ctx, inventory.TrashKept, stay...))
	}))
	if err != nil {
		return none, err
	}
	return out.result()
}

func (d siteDisk) restoreOne(trash *os.File, t inventory.Trashed) (item management.DiskItem, err error) {
	writable := slices.DeleteFunc(slices.Clone(d.places), func(p diskPlace) bool { return !p.writable() })
	if len(writable) == 0 {
		return item, agent.Refusal("folder_gone")
	}
	p, folder := writable[0], ""
	if i := slices.IndexFunc(writable, func(p diskPlace) bool { return p.path == t.Place }); i >= 0 {
		p, folder = writable[i], path.Dir(t.Path)
	}
	if folder == "." {
		folder = ""
	}
	dir, err := d.folderAt(p, folder)
	if code := sitefiles.CodeOf(err); folder != "" && (code == sitefiles.NotFound || code == sitefiles.NotFolder) {
		folder = ""
		dir, err = d.folderAt(p, "")
	}
	if err != nil {
		return item, err
	}
	defer dir.Close()
	as, err := numbered(path.Base(t.Path), func(as string) error { return moveNew(trash, t.ID, dir, as) })
	if err != nil {
		return item, err
	}
	e, err := sitefiles.Look(dir, as)
	return p.item(path.Join(folder, as), e), errors.Join(err, dir.Sync())
}

// deleteTrash removes files of the trash for good, or all of them. A large
// folder is out of the way at once and is removed later, see removeAway.
func (d siteDisk) deleteTrash(ctx context.Context, ids []string) (none management.DiskChange, err error) {
	out := newChanged()
	list := d.inTrash(ids, out)
	if len(list) == 0 {
		return out.result()
	}
	trash, err := d.trashDir()
	if err != nil {
		return none, err
	}
	defer trash.Close()
	if err = d.atOnce(ctx, func(db *inventory.Store) error {
		return db.MarkTrash(ctx, inventory.TrashLeaving, trashIDs(list)...)
	}); err != nil {
		return none, err
	}
	ctx = context.WithoutCancel(ctx)
	var gone []string
	for _, t := range list {
		err := dropTrash(trash, t.ID)
		if err == nil {
			gone = append(gone, t.ID)
		}
		out.add(t.ID, path.Base(t.Path), nil, err)
	}
	if err = diskCheckpoint("moved"); err != nil {
		return none, err
	}
	if err = d.atOnce(ctx, func(db *inventory.Store) error { return db.ForgetTrash(ctx, gone...) }); err != nil {
		return none, err
	}
	return out.result()
}

// dropTrash looks at what is there. The site can have swapped it for something
// else after its row was written.
func dropTrash(trash *os.File, id string) error {
	fd := descriptor(trash)
	var st unix.Stat_t
	err := unix.Fstatat(fd, id, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil && st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unlinkAt(trash, id, 0)
	} else if err == nil {
		err = unix.Renameat(fd, id, fd, away+uuid.NewString())
	}
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

func (d siteDisk) trashPage(in management.DiskInput) (out management.TrashPage, err error) {
	out.Items, out.Busy = []management.TrashItem{}, d.disks().reason(d.host, d.site)
	want := strings.ToLower(strings.TrimSpace(in.Query))
	for _, t := range d.trash {
		name := shownName(path.Base(t.Path))
		if t.State != inventory.TrashKept || !strings.Contains(strings.ToLower(name), want) {
			continue
		}
		if out.Total++; int64(out.Total) <= in.From || len(out.Items) == sitefiles.Page {
			continue
		}
		kind := sitefiles.File
		if t.Directory {
			kind = sitefiles.Folder
		}
		p := diskPlace{kind: placeKept, path: t.Place}
		if t.Place == "" {
			p.kind = placeUploads
			if d.site.Direct() {
				p.kind = placeWorking
			}
		}
		out.Items = append(out.Items, management.TrashItem{
			ID: t.ID, Name: name, Kind: diskKind(sitefiles.Entry{Name: []byte(name), Kind: kind}), Size: t.Size, OldPath: shownPath(p, t.Path), Reason: t.Reason,
			DeletedAt: t.Deleted.Format(time.RFC3339), ExpiresAt: t.Deleted.Add(trashTime).Format(time.RFC3339),
		})
	}
	out.Next = nextPart(in.From, len(out.Items), out.Total)
	return out, nil
}

const trashTime = management.TrashDays * 24 * time.Hour

// settleTrash finishes what was cut off and removes what is too old. Nobody else
// works with the files of the site meanwhile.
func (m SiteManager) settleTrash(ctx context.Context, s site.Site, now time.Time) error {
	d, err := m.disk(ctx, s.ID)
	if err != nil || d.upgrade != "" {
		return err
	}
	dir, err := m.host.siteHandle(d.site, trashFolder)
	if errors.Is(err, os.ErrNotExist) && len(d.trash) == 0 {
		return nil
	} else if errors.Is(err, os.ErrNotExist) {
		dir, err = d.trashDir()
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	var keep, forget []string
	var wrong []error // One bad entry does not keep the others.
	rows := map[string]bool{}
	for _, t := range d.trash {
		rows[t.ID] = true
		there, err := sitefiles.Look(dir, t.ID)
		old := now.Sub(t.Deleted) > trashTime
		switch {
		case sitefiles.CodeOf(err) == sitefiles.NotFound:
			forget = append(forget, t.ID)
		case err != nil:
			wrong = append(wrong, err)
		case t.State == inventory.TrashArriving && t.Reason != "deleted" && d.stillThere(t, there):
			// It has two names because the new file never came.
			if err = unlinkAt(dir, t.ID, 0); err == nil {
				forget = append(forget, t.ID)
			}
			wrong = append(wrong, err)
		case old:
			if err = dropTrash(dir, t.ID); err == nil {
				forget = append(forget, t.ID)
			}
			wrong = append(wrong, err)
		case t.State != inventory.TrashKept:
			keep = append(keep, t.ID)
		}
	}
	err = eachName(ctx, dir, func(name string) error {
		id, isWork := strings.CutPrefix(name, workPrefix)
		if isWork && !m.disks().has(id) {
			fd := descriptor(dir)
			return unix.Renameat(fd, name, fd, away+uuid.NewString())
		}
		// Without a row since a restore. It stays as long as any other.
		var st unix.Stat_t
		if isWork || rows[name] || uuid.Validate(name) != nil || unix.Fstatat(descriptor(dir), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || now.Sub(time.Unix(st.Ctim.Unix())) < trashTime {
			return nil
		}
		return dropTrash(dir, name)
	})
	err = errors.Join(append(wrong, err)...)
	if len(keep)+len(forget) == 0 {
		return err
	}
	return errors.Join(err, m.atOnce(ctx, func(db *inventory.Store) error {
		return errors.Join(db.ForgetTrash(ctx, forget...), db.MarkTrash(ctx, inventory.TrashKept, keep...))
	}))
}

// stillThere reports whether a file in the trash is also at its old place.
func (d siteDisk) stillThere(t inventory.Trashed, there sitefiles.Entry) bool {
	i := slices.IndexFunc(d.places, func(p diskPlace) bool { return p.writable() && p.path == t.Place })
	if i < 0 {
		return false
	}
	dir, name, err := d.parentOf(d.places[i], t.Path)
	if err != nil {
		return false
	}
	defer dir.Close()
	now, err := sitefiles.Look(dir, name)
	ino, _, _ := strings.Cut(there.Version, "-")
	return err == nil && now.Kind == sitefiles.File && strings.HasPrefix(now.Version, ino+"-")
}
