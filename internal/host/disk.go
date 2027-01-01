// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sitefiles"
	"github.com/keelstead/keelstead/internal/tree"
)

// The page Files. A helper of package sitefiles does everything that reads or
// writes a file of the site. This program, which is root, only opens folders
// step by step and renames entries between two of them. A file that is made or
// received grows in a folder that nobody sees, and appears complete.
//
//	<site>/trash/<id>           a file in the trash, see package inventory
//	<site>/trash/work-<id>      where something new is made
//
// A static site has its working copy instead, see working_copy.go.

// diskPlace is one of the site folders on the page.
type diskPlace struct {
	kind, path string
	// parts lead to it from the folder of the site. dir is a folder of root
	// instead, with a release.
	parts []string
	dir   string
}

const (
	placeUploads = "uploads"
	placeKept    = "kept"
	placeVersion = "version"
	placeRelease = "release"
	placeWorking = "working"
)

func (p diskPlace) writable() bool {
	return p.kind == placeUploads || p.kind == placeKept || p.kind == placeWorking
}

// id names an entry for the page. A path is bytes, and a page has only text.
func (p diskPlace) id(rel string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.kind + ":" + p.path + "\x00" + rel))
}

func (p diskPlace) name() string {
	switch p.kind {
	case placeUploads:
		return "Uploads"
	case placeRelease:
		return "Release"
	case placeWorking:
		return "Working copy"
	}
	return p.path
}

// siteDisk is what one request knows about a site.
type siteDisk struct {
	SiteManager
	site    site.Site
	places  []diskPlace
	upgrade string // The command that is needed before anything can change.
	trash   []inventory.Trashed
}

func (m SiteManager) disk(ctx context.Context, id string) (d siteDisk, err error) {
	d.SiteManager = m
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		d.site = s
		ready, err := db.ProtectionReady()
		if err == nil && s.Type == "static" {
			ready, err = db.StaticFilesReady()
		}
		if err == nil && !ready {
			d.upgrade, err = db.NextStep()
		}
		if err == nil {
			d.trash, err = db.Trash(ctx, id)
		}
		return err
	})
	if err != nil {
		return d, err
	}
	d.places, err = m.diskPlaces(d.site)
	return d, err
}

func (m SiteManager) diskPlaces(s site.Site) (out []diskPlace, err error) {
	if s.Uploads && s.Container() {
		out = append(out, diskPlace{kind: placeUploads, parts: []string{"uploads"}})
	}
	if digest := s.Bundle(s.Active); s.Direct() && digest != "" {
		there, err := m.host.hasWorking(s)
		if there {
			out = append(out, diskPlace{kind: placeWorking, parts: []string{workingFolder, workingCopy, workingFiles}})
		}
		return append(out, diskPlace{kind: placeRelease, dir: filepath.Join(m.host.publicRoot(), s.ID, digest, "public")}), err
	}
	if !s.Active.HasContents() {
		return out, nil
	}
	folders, err := s.Active.WritableFolders()
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if f.Kept {
			out = append(out, diskPlace{kind: placeKept, path: f.Path, parts: []string{keptFolders, f.Name()}})
		} else {
			out = append(out, diskPlace{kind: placeVersion, path: f.Path, parts: []string{madeFolders, s.Active.Tree.Key, f.Name()}})
		}
	}
	if !s.Active.FromFiles() {
		return out, nil // The files of an image are in Docker.
	}
	app, err := tree.Dir(m.host.treeRoot(), s.Active.Tree.Files)
	return append(out, diskPlace{kind: placeRelease, dir: app}), err
}

// openPlace opens the top folder of a place.
func (d siteDisk) openPlace(p diskPlace) (f *os.File, err error) {
	if p.dir != "" {
		f, err = inspect.Open(p.dir)
	} else {
		f, err = d.host.siteHandle(d.site, p.parts...)
	}
	if err != nil {
		return nil, errors.Join(agent.Refusal("folder_gone"), err)
	}
	info, err := f.Stat()
	if err == nil && (!info.IsDir() || p.dir == "" && int(info.Sys().(*syscall.Stat_t).Uid) != siteUser) {
		err = fmt.Errorf("unexpected owner or type of %s", f.Name())
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// find reads the id of an entry. It must be in a place that the site has now.
func (d siteDisk) find(id string) (p diskPlace, rel string, err error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(id)
	key, rel, ok := strings.Cut(string(raw), "\x00")
	if err != nil || !ok {
		return p, "", agent.Refusal("invalid")
	}
	if _, err = sitefiles.Split(rel); err != nil {
		return p, "", agent.Refusal("invalid")
	}
	i := slices.IndexFunc(d.places, func(p diskPlace) bool { return p.kind+":"+p.path == key })
	if i < 0 {
		return p, "", agent.Refusal("folder_gone")
	}
	return d.places[i], rel, nil
}

func (d siteDisk) writableAt(id string) (p diskPlace, rel string, err error) {
	if p, rel, err = d.find(id); err == nil && !p.writable() {
		err = agent.Refusal("read_only")
	}
	return
}

// diskHelpers limits how many work at the same time, below the limit of the
// unit.
var diskHelpers = make(chan struct{}, 6)

// helper starts one for a short request. second is where it makes something.
func (d siteDisk) helper(ctx context.Context, p diskPlace, second *os.File) (s *sitefiles.Session, done func(), err error) {
	select {
	case diskHelpers <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, agent.Refusal("busy")
	}
	s, err = d.session(ctx, p, second)
	if err != nil {
		<-diskHelpers
		return nil, nil, err
	}
	return s, func() { s.Close(); <-diskHelpers }, nil
}

func (d siteDisk) session(ctx context.Context, p diskPlace, second *os.File) (*sitefiles.Session, error) {
	root, err := d.openPlace(p)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	places := []sitefiles.Place{{Dir: root, Owner: siteUser, Fixed: !p.writable()}}
	if p.dir != "" {
		places[0].Owner = 0 // The files of a release show whose they are.
	}
	if second != nil {
		places = append(places, sitefiles.Place{Dir: second, Owner: siteUser})
	}
	return d.connectFiles(ctx, places...)
}

func (m SiteManager) connectFiles(ctx context.Context, places ...sitefiles.Place) (*sitefiles.Session, error) {
	if m.tools.files != nil {
		return m.tools.files(places...)
	}
	return sitefiles.Connect(ctx, places...)
}

// diskRefusal gives the page the reason of a refusal, with the name of the file.
func diskRefusal(err error) error {
	if errors.Is(err, sitefiles.ErrHelper) {
		return errors.Join(&management.CheckRefusal{Code: "helper_missing", Command: sitefiles.HelperCommand}, err)
	}
	var r *sitefiles.Refusal
	if !errors.As(err, &r) {
		return err
	}
	return errors.Join(&management.CheckRefusal{Code: r.Code, Reason: r.Reason, Entry: shownName(string(r.Name)), Limit: r.Limit, Found: r.Found}, err)
}

// shownName makes text of the name of a file, which can be any bytes.
func shownName(name string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, strings.ToValidUTF8(name, string(unicode.ReplacementChar)))
}

var (
	diskPictures = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}
	diskTexts    = strings.Fields(`.html .htm .xhtml .svg .webmanifest .rss .atom .txt .csv .tsv .js .mjs .cjs .ts .mts .cts .jsx .tsx .vue .css .scss .sass .less .md .markdown
		.php .phtml .inc .twig .json .log .xml .yml .yaml .toml .ini .conf .cfg
		.env .example .lock .sh .sql .po .htaccess .htpasswd .gitignore .gitattributes .gitkeep .editorconfig .map .neon .dist .stub .rst`)
	diskNames = strings.Fields("cname _headers _redirects license readme changelog makefile dockerfile artisan caddyfile procfile authors copying notice")
)

// phpVersion is a PHP file with its version, such as page.php8.
var phpVersion = regexp.MustCompile(`\.php[0-9]$`)

// diskKind goes by the name. What a file really is counts when it is opened.
func diskKind(e sitefiles.Entry) string {
	if e.Kind != sitefiles.File {
		return e.Kind
	}
	name := strings.ToLower(string(e.Name))
	switch ext := path.Ext(name); {
	case slices.Contains(diskPictures, ext):
		return "image"
	case ext == ".zip":
		return "archive"
	case slices.Contains(diskTexts, ext) || slices.Contains(diskNames, name) || phpVersion.MatchString(name) || strings.HasPrefix(name, ".env"):
		return "text"
	}
	return "binary"
}

func (p diskPlace) item(rel string, e sitefiles.Entry) management.DiskItem {
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	i := management.DiskItem{ID: p.id(rel), Parent: p.id(parent), Name: shownName(path.Base(rel)), Kind: diskKind(e), Mode: fmt.Sprintf("%04o", e.Mode&0777), Size: e.Size, Modified: e.Modified.UTC().Format(time.RFC3339), Version: e.Version}
	if e.Kind == sitefiles.Folder && e.Items >= 0 {
		i.Items = &e.Items
	}
	if p.dir != "" {
		if i.Owner = fmt.Sprint(e.UID); e.UID == 0 {
			i.Owner = "root"
		}
	}
	return i
}

func nextPart(from int64, n, total int) *int64 {
	next := from + int64(n)
	if n == 0 || next >= int64(total) {
		return nil
	}
	return &next
}

// ManagementDisk answers one request of the page Files.
func (m SiteManager) ManagementDisk(ctx context.Context, id, verb string, in management.DiskInput) (out management.DiskAnswer, err error) {
	defer func() { err = diskRefusal(err) }()
	d, err := m.disk(ctx, id)
	if err != nil {
		return out, err
	}
	switch verb {
	case management.DiskPlaces:
		out.Value, err = d.state()
	case management.DiskList:
		out.Value, err = d.list(ctx, in)
	case management.DiskFolders:
		out.Value, err = d.directories(ctx)
	case management.DiskOpen:
		var f management.DiskFile
		if f, err = d.open(ctx, in.ID); f.Text != nil {
			out.Event = "disk.open"
		}
		out.Value = f
	case management.DiskRead:
		if out.Data, err = d.read(ctx, in); err == nil && in.At == 0 {
			out.Event = "disk.download"
		}
	case management.DiskTrashed:
		out.Value, err = d.trashPage(in)
	case management.DiskTasks:
		out.Value = d.disks().list(id)
	case management.DiskTargets:
		out.Value, err = d.targets(ctx)
	case management.DiskLook:
		out.Value, err = d.look(ctx, in.IDs)
	case management.DiskOld:
		var old management.DiskOldText
		if old, err = d.oldText(in.ID); old.Text != nil {
			out.Event = "disk.open"
		}
		out.Value = old
	case management.DiskWorking:
		if !canWork(d.site) || d.upgrade != "" {
			return out, agent.Refusal("invalid")
		}
		out.Value, err = d.followWorking(ctx, d.site)
	case management.DiskCancel:
		out.Value, err = d.disks().stop(id, in.Task)
	case management.DiskClear:
		out.Value = d.disks().clear(id)
	default:
		return d.change(ctx, verb, in)
	}
	return out, err
}

// change does what changes something, unless the files of the site wait.
func (d siteDisk) change(ctx context.Context, verb string, in management.DiskInput) (out management.DiskAnswer, err error) {
	if d.upgrade != "" {
		return out, &management.CheckRefusal{Code: "upgrade_required", Command: d.upgrade}
	}
	if verb == management.DiskEdit || verb == management.DiskReset {
		return d.changeWorking(ctx, verb)
	}
	done, err := d.shareFiles(d.site)
	if err != nil {
		return out, err
	}
	kept := false // A task keeps the lock until its end.
	defer func() {
		if !kept {
			done()
		}
	}()
	out.Event = "disk." + verb
	switch verb {
	case management.DiskCreate:
		out.Value, err = d.create(ctx, in)
	case management.DiskRename:
		out.Value, err = d.rename(in)
	case management.DiskMode:
		out.Value, err = d.mode(ctx, in)
	case management.DiskMove:
		out.Value, err = d.move(in)
	case management.DiskTrash:
		out.Value, err = d.moveToTrash(ctx, in.IDs)
	case management.DiskRestore:
		out.Value, err = d.restore(ctx, in.IDs)
	case management.DiskDelete:
		out.Value, err = d.deleteTrash(ctx, in.IDs)
	case management.DiskEmpty:
		out.Value, err = d.deleteTrash(ctx, nil)
	case management.DiskUpload:
		out.Value, err = d.beginUpload(ctx, in)
	case management.DiskFinish:
		out.Event = "" // The upload has its entry.
		out.Value, err = d.finishUpload(ctx, in.Task)
	case management.DiskCopy, management.DiskCompress, management.DiskExtract:
		out.Value, err = d.beginWork(ctx, verb, in, done)
		kept = err == nil
	default:
		err = agent.Refusal("invalid")
	}
	if err == nil && slices.Contains([]string{management.DiskDelete, management.DiskEmpty, management.DiskFinish}, verb) {
		d.spaceOld(d.site.ID)
	}
	return out, err
}

func (d siteDisk) state() (management.DiskState, error) {
	out := management.DiskState{
		Places: []management.DiskPlace{}, Busy: d.disks().reason(d.host, d.site), UpgradeCommand: d.upgrade,
		Image: d.site.Container() && !d.site.Active.FromFiles(), TrashDays: management.TrashDays,
		MaxFile: management.MaxDiskFile, MaxText: management.MaxDiskText, PieceSize: management.PieceSize, ReadSize: management.DiskReadSize,
	}
	out.UploadsOff = d.site.Container() && !d.site.Uploads
	out.Editable = canWork(d.site)
	for _, t := range d.trash {
		if t.State == inventory.TrashKept {
			out.Trash++
		}
	}
	for _, p := range d.places {
		out.Places = append(out.Places, management.DiskPlace{ID: p.id(""), Kind: p.kind, Path: p.path, Writable: p.writable()})
	}
	return out, nil
}

func (d siteDisk) list(ctx context.Context, in management.DiskInput) (out management.DiskPage, err error) {
	p, rel, err := d.find(in.ID)
	if err != nil {
		return out, err
	}
	s, done, err := d.helper(ctx, p, nil)
	if err != nil {
		return out, err
	}
	defer done()
	l, err := s.List(ctx, sitefiles.Query{Path: rel, Text: strings.TrimSpace(in.Query), Sort: in.Sort, Down: in.Descending, Folders: in.Folders, From: in.From})
	if err != nil {
		return out, err
	}
	out = management.DiskPage{Items: []management.DiskItem{}, Total: l.Total, Truncated: l.Cut, Next: nextPart(in.From, len(l.Entries), l.Total), Busy: d.disks().reason(d.host, d.site)}
	for _, e := range l.Entries {
		at := string(e.Path)
		if at == "" {
			at = path.Join(rel, string(e.Name))
		}
		i := p.item(at, e)
		if e.Path != nil {
			i.Path = shownPath(p, path.Dir(at))
		}
		out.Items = append(out.Items, i)
	}
	out.Path = []management.DiskCrumb{{ID: p.id(""), Name: p.name()}}
	parts, _ := sitefiles.Split(rel)
	for n, part := range parts {
		out.Path = append(out.Path, management.DiskCrumb{ID: p.id(strings.Join(parts[:n+1], "/")), Name: shownName(part)})
	}
	return out, nil
}

const maxTargets = 2000

// targets are the folders where files can go, for a form that asks for one.
func (d siteDisk) targets(ctx context.Context) (out management.DiskTargetList, err error) {
	out.Folders = []management.DiskTarget{}
	for _, p := range d.places {
		if !p.writable() {
			continue
		}
		add := func(rel string) {
			out.Folders = append(out.Folders, management.DiskTarget{ID: p.id(rel), Path: shownPath(p, rel)})
		}
		s, done, err := d.helper(ctx, p, nil)
		if err != nil {
			return out, err
		}
		add("")
		for q := (sitefiles.Query{Folders: true, Deep: true}); ; {
			l, err := s.List(ctx, q)
			if err != nil {
				done()
				return out, err
			}
			for _, e := range l.Entries {
				add(string(e.Path))
			}
			q.From += int64(len(l.Entries))
			out.Truncated = out.Truncated || l.Cut || len(out.Folders) > maxTargets
			if len(l.Entries) == 0 || q.From >= int64(l.Total) || len(out.Folders) > maxTargets {
				break
			}
		}
		done()
	}
	out.Folders = out.Folders[:min(len(out.Folders), maxTargets)]
	slices.SortStableFunc(out.Folders, func(a, b management.DiskTarget) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// look finds entries that the page remembers. Those that are gone are left out.
func (d siteDisk) look(ctx context.Context, ids []string) (management.DiskFound, error) {
	out := management.DiskFound{Items: []management.DiskItem{}}
	for _, p := range d.places {
		var here []string
		for _, id := range ids {
			if q, rel, err := d.find(id); err == nil && rel != "" && q.id("") == p.id("") {
				here = append(here, rel)
			}
		}
		if len(here) == 0 {
			continue
		}
		s, done, err := d.helper(ctx, p, nil)
		if err != nil {
			return out, err
		}
		for _, rel := range here {
			e, err := s.Look(ctx, rel)
			if code := sitefiles.CodeOf(err); code == "" && err != nil || code == sitefiles.Stopped {
				done()
				return out, err
			} else if err != nil {
				continue
			}
			item := p.item(rel, e)
			item.Path = shownPath(p, path.Dir(rel))
			out.Items = append(out.Items, item)
		}
		done()
	}
	return out, nil
}

// shownPath is a path as the page and an SFTP account see it.
func shownPath(p diskPlace, rel string) string {
	top := p.path
	if p.kind == placeUploads || p.kind == placeRelease {
		top = p.kind
	} else if p.kind == placeWorking {
		top = workingHome[1:]
	}
	parts, _ := sitefiles.Split(path.Join(top, rel))
	for i := range parts {
		parts[i] = shownName(parts[i])
	}
	return "/" + strings.Join(parts, "/")
}

// directories lets a form choose a folder of the release.
func (d siteDisk) directories(ctx context.Context) (out management.DiskDirectories, err error) {
	out.Directories = []string{}
	i := slices.IndexFunc(d.places, func(p diskPlace) bool { return p.kind == placeRelease })
	if i < 0 {
		out.Reason = "no_release"
		if d.site.Container() && d.site.Active.ID != "" {
			out.Reason = "image"
		}
		return out, nil
	}
	out.Directories, out.Truncated, err = releaseFolders(ctx, d.places[i].dir)
	return out, err
}

const maxReleaseFolders = 1000

// releaseFolders lists the folders of a release that a site can serve, those at the top first if there
// are too many. Its files belong to root, so nobody changes them meanwhile.
// Nobody serves the packages of a package manager.
func releaseFolders(ctx context.Context, root string) (list []string, more bool, err error) {
	list = []string{"."}
	for i := 0; i < len(list); i++ {
		if err = ctx.Err(); err != nil {
			return nil, false, err
		}
		entries, err := os.ReadDir(filepath.Join(root, list[i]))
		if err != nil {
			return nil, false, err
		}
		for _, e := range entries {
			name := path.Join(list[i], e.Name())
			if !e.IsDir() || site.ValidFolder(name) != nil || slices.Contains([]string{"vendor", "node_modules"}, e.Name()) {
				continue
			}
			if len(list) > maxReleaseFolders {
				slices.Sort(list)
				return list, true, nil
			}
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return list, false, nil
}

// diskPicture goes by the first bytes. A file with another start never gets a
// type that a browser shows.
func diskPicture(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

func (d siteDisk) open(ctx context.Context, id string) (out management.DiskFile, err error) {
	p, rel, err := d.find(id)
	if err != nil {
		return out, err
	}
	s, done, err := d.helper(ctx, p, nil)
	if err != nil {
		return out, err
	}
	defer done()
	e, start, err := s.Read(ctx, rel, "", 0, 16)
	if err != nil {
		return out, err
	}
	out.Item, out.Picture = p.item(rel, e), diskPicture(start)
	if out.Picture != "" || e.Size > management.MaxDiskText {
		return out, nil
	}
	e, data, err := s.Text(ctx, rel)
	if sitefiles.CodeOf(err) == sitefiles.NotText {
		return out, nil
	} else if err != nil {
		return out, err
	}
	text := string(data)
	out.Item, out.Text = p.item(rel, e), &text
	return out, nil
}

func (d siteDisk) read(ctx context.Context, in management.DiskInput) ([]byte, error) {
	p, rel, err := d.find(in.ID)
	if err != nil {
		return nil, err
	}
	s, done, err := d.helper(ctx, p, nil)
	if err != nil {
		return nil, err
	}
	defer done()
	if in.Version == "" {
		return nil, agent.Refusal("invalid")
	}
	e, data, err := s.Read(ctx, rel, in.Version, in.At, management.DiskReadSize)
	if err == nil && e.Size > management.MaxDiskFile {
		err = &sitefiles.Refusal{Code: sitefiles.TooLarge, Reason: sitefiles.ManyBytes, Limit: management.MaxDiskFile, Found: e.Size}
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// changed collects what became of each entry.
type changed struct {
	management.DiskChange
	first error
}

func newChanged() *changed {
	return &changed{DiskChange: management.DiskChange{Items: []management.DiskItem{}, Refused: []management.DiskRefused{}}}
}

func (c *changed) add(id, name string, i *management.DiskItem, err error) {
	if err == nil {
		c.Changed++
		if i != nil {
			c.Items = append(c.Items, *i)
		}
		return
	}
	if c.first == nil {
		c.first = err
	}
	code := "unavailable"
	var refused agent.Refusal
	if known := sitefiles.CodeOf(err); known != "" {
		code = known
	} else if errors.As(err, &refused) {
		code = string(refused)
	}
	c.Refused = append(c.Refused, management.DiskRefused{ID: id, Name: shownName(name), Code: code})
}

func (c *changed) result() (management.DiskChange, error) {
	if c.Changed == 0 {
		return c.DiskChange, c.first
	}
	return c.DiskChange, nil
}

func (d siteDisk) create(ctx context.Context, in management.DiskInput) (out management.DiskItem, err error) {
	p, rel, err := d.writableAt(in.To)
	if err != nil {
		return out, err
	}
	if !management.DiskName(in.Name) {
		return out, agent.Refusal("invalid")
	}
	s, done, err := d.helper(ctx, p, nil)
	if err != nil {
		return out, err
	}
	defer done()
	rel = path.Join(rel, in.Name)
	if in.Kind == "folder" {
		err = s.NewFolder(ctx, rel)
	} else {
		err = s.NewFile(ctx, rel)
	}
	if err != nil {
		return out, err
	}
	e, err := s.Look(ctx, rel)
	return p.item(rel, e), err
}

func (d siteDisk) mode(ctx context.Context, in management.DiskInput) (management.DiskChange, error) {
	mode, ok := management.ParseDiskMode(in.Mode)
	if !ok {
		return management.DiskChange{}, agent.Refusal("invalid")
	}
	out := newChanged()
	for i, list := range d.byPlace(in.IDs, out) {
		p := d.places[i]
		s, done, err := d.helper(ctx, p, nil)
		for _, e := range list {
			item := management.DiskItem{}
			fail := err
			if fail == nil {
				fail = s.SetMode(ctx, e.rel, mode)
			}
			if fail == nil {
				var now sitefiles.Entry
				now, fail = s.Look(ctx, e.rel)
				item = p.item(e.rel, now)
			}
			out.add(e.id, path.Base(e.rel), &item, fail)
		}
		if err == nil {
			done()
		}
	}
	return out.result()
}

type diskEntry struct{ id, rel string }

// byPlace sorts writable entries by their place in d.places.
func (d siteDisk) byPlace(ids []string, out *changed) map[int][]diskEntry {
	list := map[int][]diskEntry{}
	for _, id := range ids {
		p, rel, err := d.writableAt(id)
		if err == nil && rel == "" {
			err = agent.Refusal("read_only") // The top folder stays as it is.
		}
		if err != nil {
			out.add(id, path.Base(rel), nil, err)
			continue
		}
		i := slices.IndexFunc(d.places, func(q diskPlace) bool { return q.kind == p.kind && q.path == p.path })
		list[i] = append(list[i], diskEntry{id, rel})
	}
	return list
}

// parentOf opens the folder of an entry.
func (d siteDisk) parentOf(p diskPlace, rel string) (dir *os.File, name string, err error) {
	root, err := d.openPlace(p)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	return sitefiles.Parent(root, rel)
}

func (d siteDisk) folderAt(p diskPlace, rel string) (*os.File, error) {
	root, err := d.openPlace(p)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return sitefiles.OpenFolder(root, rel)
}

func moveNew(from *os.File, name string, to *os.File, as string) error {
	return sitefiles.Wrong(renameAtNew(descriptor(from), name, descriptor(to), as), as)
}

// numbered tries a name and then the same with a number, until one is free.
func numbered(name string, try func(string) error) (string, error) {
	for n := 0; ; n++ {
		next := name
		if n > 0 {
			end := fmt.Sprintf(" (%d)", n)
			next = strings.ToValidUTF8(name[:min(len(name), 255-len(end))], "") + end
			if len(name)+len(end) <= 255 {
				next = name + end
			}
		}
		err := try(next)
		if sitefiles.CodeOf(err) != sitefiles.Exists || n == 1000 {
			return next, err
		}
	}
}

func (d siteDisk) rename(in management.DiskInput) (out management.DiskItem, err error) {
	p, rel, err := d.writableAt(in.ID)
	if err != nil {
		return out, err
	}
	if rel == "" {
		return out, agent.Refusal("read_only")
	}
	if !management.DiskName(in.Name) {
		return out, agent.Refusal("invalid")
	}
	dir, name, err := d.parentOf(p, rel)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	if err = moveNew(dir, name, dir, in.Name); err != nil {
		return out, err
	}
	e, err := sitefiles.Look(dir, in.Name)
	return p.item(path.Join(path.Dir(rel), in.Name), e), err
}

func (d siteDisk) move(in management.DiskInput) (none management.DiskChange, err error) {
	to, below, err := d.writableAt(in.To)
	if err != nil {
		return none, err
	}
	target, err := d.folderAt(to, below)
	if err != nil {
		return none, err
	}
	defer target.Close()
	out := newChanged()
	for i, list := range d.byPlace(in.IDs, out) {
		p := d.places[i]
		for _, e := range list {
			item := management.DiskItem{}
			err := func() error {
				if p.kind == to.kind && p.path == to.path && path.Dir(e.rel) == path.Join(".", below) {
					return nil // It is there already.
				}
				dir, name, err := d.parentOf(p, e.rel)
				if err != nil {
					return err
				}
				defer dir.Close()
				as, err := numbered(name, func(as string) error { return moveNew(dir, name, target, as) })
				if err != nil {
					return err
				}
				now, err := sitefiles.Look(target, as)
				item = to.item(path.Join(below, as), now)
				return err
			}()
			if err == nil && item.ID == "" {
				out.add(e.id, "", nil, nil)
				continue
			}
			out.add(e.id, path.Base(e.rel), &item, err)
		}
	}
	return out.result()
}

const (
	trashFolder = "trash"
	workPrefix  = "work-"
)

// workFolder makes an empty folder that belongs to the site and that nobody but
// a helper enters.
func (l layout) workFolder(s site.Site, id string) (*os.File, error) {
	parent, err := l.siteStore(s, trashFolder)
	if err != nil {
		return nil, err
	}
	name := filepath.Join(parent, workPrefix+id)
	if err = errors.Join(os.Mkdir(name, 0700), os.Lchown(name, siteUser, siteGroup)); err != nil {
		return nil, err
	}
	return l.siteHandle(s, trashFolder, workPrefix+id)
}

// dropWork removes such a folder. What takes too long is removed later.
func (l layout) dropWork(s site.Site, id string) {
	dir, err := l.siteHandle(s, trashFolder)
	if err != nil {
		return
	}
	defer dir.Close()
	gone := away + uuid.NewString()
	if unix.Renameat(descriptor(dir), workPrefix+id, descriptor(dir), gone) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = removeFolder(ctx, dir, gone)
}
