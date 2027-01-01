// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// A check gets the files, unpacks them, installs packages and says what it
// found. It changes nothing that is online and never holds the lock of the
// server while it works.

const (
	checkPrefix = "check-"
	// maxChecks is how many can go on at once on the server, without the one of
	// CI. That one starts only while the dashboard does not use both, and the
	// dashboard never waits for it. So for a short time there can be three.
	maxChecks     = 2
	defaultPHP    = "8.5"
	defaultNode   = "26"
	defaultPython = "3.14"
)

// Limits of one step. The helper that reads an archive has 10 minutes of its
// own.
var (
	getTime    = 10 * time.Minute
	unpackTime = 12 * time.Minute
	// recordTime is for the inventory, which a deployment can hold for minutes.
	recordTime = 10 * time.Minute
)

// checkRecord is the file of a check. View is what the dashboard gets.
type checkRecord struct {
	View management.FileCheck
	From site.Source
	// Origin is github, zip or ci. Revision is the commit.
	Origin, Revision, Image, SHA256 string
	Size                            int64
	// Files is the digest of the tree, once it is ready.
	Files string `json:",omitempty"`
	// Example are the names in .env.example.
	Example []string `json:",omitempty"`
	// Access are the IDs of the package hosts that Composer asked for.
	Access []string `json:",omitempty"`
	// Upload is the ZIP that waits for another check until these files are
	// deployed.
	Upload string `json:",omitempty"`
	// Again is the tree of the version that was online, if the check used its
	// files for another image. Name is where those came from.
	Again string `json:",omitempty"`
	// Start is the start command that somebody wrote for these files. Without it
	// they get the one of the site.
	Start string `json:",omitempty"`
	Name  string `json:",omitempty"`
	// Working says that these are the edited files of a static site. The inventory
	// calls them a ZIP until they are a version.
	Working bool `json:",omitempty"`
	// Groups are the extras and groups of a Python project for its packages.
	Groups []string `json:",omitempty"`
	// WordPress is what these files have of it, or empty. Its mode is not decided
	// yet: the form of the site or the version online has it.
	WordPress string `json:",omitempty"`
	// Fetched says that Keelstead brought these files itself, and Language is that
	// of the translation with them.
	Fetched  bool   `json:",omitempty"`
	Language string `json:",omitempty"`
	// Base is the version whose WordPress is changed, and Mode what the site gets.
	// Kept is the digest of the folders that were taken over for managed. Security
	// stays in the line of the present version.
	Base     string `json:",omitempty"`
	Mode     string `json:",omitempty"`
	Kept     string `json:",omitempty"`
	Security bool   `json:",omitempty"`
	// Uploads are the ZIPs of plugins and themes with their places.
	Uploads map[string]string `json:",omitempty"`
	// Online is the digest of the version that was online at that check. Its
	// review said whether the edited files replace a newer one.
	Online string `json:",omitempty"`
}

// name is what the history shows beside the commit or instead of it.
func (r checkRecord) name() string {
	if r.Again != "" {
		return r.Name
	}
	if r.Origin == "github" {
		return r.From.Repository
	}
	return r.View.File
}

func (r checkRecord) ci() bool { return r.Origin == "ci" }

// checkOrder is what somebody asked for, with the facts of the site.
type checkOrder struct {
	site site.Site // Without an ID for the form of a new site.
	rec  checkRecord
	// writable is nil if nobody has chosen folders yet.
	writable []site.Folder
	// saved are the folders of the next version of the site, and also is every
	// other one that must be there: those of its staging copy can be different.
	saved []management.WritableFolder
	also  []string
	image engine.OwnImage
	// suggest says that nobody has chosen the version yet, so the project can.
	suggest bool
	// start is the start command of a site that needs one, or nil.
	start []string
	// commit was chosen by hand. Otherwise it is the newest.
	commit string
	// names are the variables that the site has.
	names []string
	// body brings the archive. Without it, GitHub does.
	body io.Reader
	// zip is an archive that is on the server already, and upload its ID.
	zip, upload string
	// background says that nobody waits for the result.
	background bool
	// report hears about every step.
	report func(management.FileCheck)
	// groups are the saved package groups of a Python site.
	groups []string
	// preset and language are for a new WordPress.
	preset, language string
}

type checkRun struct {
	checkOrder
	m    SiteManager
	dir  string
	lock *os.File
	// old is an earlier check whose files are used again.
	old     checkRecord
	oldList tree.List
	used    bool
	// languages are the translations of a newer WordPress.
	languages []placed
}

// fileWork is what the agent remembers while it runs. Every process has its own.
type fileWork struct {
	commits commitCache
	mu      sync.Mutex
	base    context.Context
	running map[string]*backgroundCheck
	// php has the PHP versions whose image is on its way, and those that failed.
	php map[string]string
	// looks has the last look at wordpress.org for each site.
	looks   map[string]siteLook
	pending sync.WaitGroup
	clean   chan struct{}
}

type backgroundCheck struct {
	stop context.CancelCauseFunc
	done chan struct{}
}

var fileWorks sync.Map

func (m SiteManager) work() *fileWork {
	v, _ := fileWorks.LoadOrStore(m.host.incoming(), &fileWork{running: map[string]*backgroundCheck{}, php: map[string]string{}, looks: map[string]siteLook{}, clean: make(chan struct{}, 1)})
	return v.(*fileWork)
}

// images are those for the files of one type of site.
func (m SiteManager) images(kind string) []engine.OwnImage {
	t := m.tools
	if own := map[string]func() []engine.OwnImage{"php": t.images, "node": t.nodeImages, "python": t.pythonImages, "go": t.goImages}[kind]; own != nil {
		return own()
	}
	return engine.Images(kind)
}

// allImages are those of every type.
func (m SiteManager) allImages() (all []engine.OwnImage) {
	for _, kind := range engine.Types {
		all = append(all, m.images(kind)...)
	}
	return all
}

// languages has the name of each type with an image of Keelstead, and the
// version for new sites. Go has only one image, so nobody chooses a version.
var languages = map[string]struct{ name, usual string }{
	"php": {"PHP", defaultPHP}, "node": {"Node.js", defaultNode}, "python": {"Python", defaultPython}, "go": {"Go", ""},
}

// release is the version of the language that a site runs, or the one for new
// sites.
func (m SiteManager) release(s site.Site) string {
	all, usual := m.images(s.Type), languages[s.Type].usual
	if at := slices.IndexFunc(all, func(p engine.OwnImage) bool { return p.Image == s.Active.Image }); at >= 0 {
		return all[at].Release()
	}
	if len(all) > 0 && !slices.ContainsFunc(all, func(p engine.OwnImage) bool { return p.Release() == usual }) {
		return all[len(all)-1].Release()
	}
	return usual
}

func (m SiteManager) image(kind, version string) (engine.OwnImage, error) {
	all := m.images(kind)
	at := slices.IndexFunc(all, func(p engine.OwnImage) bool { return p.Release() == version })
	if at >= 0 {
		return all[at], nil
	}
	return engine.OwnImage{}, errors.Join(agent.Refusal("no_"+kind+"_image"), errors.New(strings.TrimSuffix("this release has no "+languages[kind].name+" image for "+version, " for ")))
}

// order reads the facts about the site. The caller adds where the files come
// from.
func (m SiteManager) order(ctx context.Context, find func(*inventory.Store) (site.Site, error), in management.CheckInput) (o checkOrder, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
		if find == nil {
			if o.site.ServerID, o.site.Type = h.ID, "php"; in.Type != "" {
				o.site.Type = in.Type
			}
			if in.Source == management.SourceWordPress {
				if e = appsReady(db); e != nil {
					return e
				}
			}
			return takesFiles(db, o.site)
		}
		if o.site, e = find(db); e != nil {
			return e
		}
		if o.site.ServerID != h.ID {
			return site.ErrMissing
		}
		if e = takesFiles(db, o.site); e != nil {
			return e
		}
		if o.names, e = givenNames(db, o.site); e != nil {
			return e
		}
		if o.rec.From, e = db.FileSource(o.site.ID); e != nil {
			return e
		}
		if o.saved, e = listedFolders(db, o.site.ID); e != nil {
			return e
		}
		if o.groups, e = db.PackageGroups(o.site.ID); e != nil {
			return e
		}
		also := o.saved
		if stage, _, ok, e := db.StagingCopy(ctx, o.site); e != nil {
			return e
		} else if ok {
			more, e := listedFolders(db, stage.ID)
			if e != nil {
				return e
			}
			also = append(slices.Clone(also), more...)
		}
		for _, w := range also {
			o.also = append(o.also, w.Path)
		}
		return nil
	})
	if err != nil {
		return o, err
	}
	o.rec.View.Site = o.site.ID
	if o.static() {
		if in.PHP+in.Node+in.Python+in.Start != "" || len(in.Writable)+len(in.Groups) > 0 {
			return o, agent.Refusal("invalid") // Nothing runs there.
		}
		return o, nil
	}
	if err = site.ValidGroups(in.Groups); err != nil {
		return o, errors.Join(agent.Refusal("invalid"), err)
	}
	if o.rec.Groups = o.groups; in.Groups != nil {
		o.rec.Groups = in.Groups
	}
	if o.python() {
		o.rec.View.Groups = append([]string{}, o.rec.Groups...)
	}
	version := map[string]string{"php": in.PHP, "node": in.Node, "python": in.Python}[o.site.Type]
	if in.PHP+in.Node+in.Python != version || !o.python() && len(in.Groups) > 0 {
		return o, agent.Refusal("invalid")
	}
	if err = o.startWords(in.Start); err != nil {
		return o, err
	}
	if version == "" {
		version, o.suggest = m.release(o.site), find == nil
	}
	if o.golang() {
		version = "" // There is one image, whatever made the program.
	}
	image, err := m.image(o.site.Type, version)
	o.use(image)
	return o, err
}

func (o *checkOrder) use(image engine.OwnImage) {
	v := &o.rec.View
	o.image, o.rec.Image, v.PHP, v.Node, v.Python = image, image.Image, image.PHP, image.Node, image.Python
}

// choose takes the folders of the form, with the rules and codes of the settings
// of a site. Without any it takes the saved ones.
func (o *checkOrder) choose(rows []management.WritableFolder) (err error) {
	if rows == nil {
		rows = o.saved
	}
	if rows == nil {
		return nil
	}
	if o.writable, err = management.WritableFolders(rows, o.site.Active.Folder, o.site.OwnStart()); err != nil {
		return folderRefusal(err)
	}
	o.rec.View.Writable = []management.WritableFolder{}
	for i, f := range o.writable {
		o.rec.View.Writable = append(o.rec.View.Writable, management.NewFolder(f, rows[i].LeaveOut))
	}
	return nil
}

func withID(id string) func(*inventory.Store) (site.Site, error) {
	return func(db *inventory.Store) (site.Site, error) { return db.ActiveEnvironment(context.Background(), id) }
}

func withDomain(domain string) func(*inventory.Store) (site.Site, error) {
	return func(db *inventory.Store) (site.Site, error) { return db.Site(domain) }
}

// asked makes an order from the form.
func (m SiteManager) asked(ctx context.Context, find func(*inventory.Store) (site.Site, error), in management.CheckInput) (o checkOrder, err error) {
	if o, err = m.order(ctx, find, in); err != nil {
		return o, err
	}
	if find == nil {
		o.rec.From = site.Source{Repository: in.Repository, Branch: in.Branch, Folder: in.Folder}
	}
	if err = o.choose(in.Writable); err != nil {
		return o, err
	}
	o.rec.View.Source = in.Source
	if in.Source == "online" {
		return m.sameFiles(o)
	}
	if in.Source == management.SourceWorking {
		return o, o.useWorking()
	}
	if in.Source == management.SourceWordPress && find != nil {
		return m.useWordPress(o, in)
	}
	if in.Source == management.SourceWordPress {
		if o.site.Type != "php" {
			return o, agent.Refusal("invalid")
		}
		o.rec.Origin, o.preset, o.language = "zip", in.Preset, in.Language
		return o, nil
	}
	if in.Source == "git" {
		if rules, _ := o.site.FileRules(); !rules.From("github") {
			return o, folderRefusal(site.FilesType)
		}
		if o.rec.From.Repository == "" {
			return o, agent.Refusal("no_repository")
		}
		o.rec.Origin, o.commit = "github", in.Commit
		return o, nil
	}
	u, err := m.host.readUpload(in.Upload)
	if err != nil {
		return o, err
	}
	if u.SHA256 == "" {
		return o, agent.Refusal("not_ready")
	}
	o.rec.Origin, o.rec.SHA256, o.rec.Size, o.rec.View.File = "zip", u.SHA256, u.Size, u.Name
	o.zip, o.upload, o.rec.Upload = filepath.Join(u.dir, sentFile), u.ID, u.ID
	return o, nil
}

// useWorking is an order for the edited files of a static site.
func (o *checkOrder) useWorking() error {
	if !canWork(o.site) {
		return agent.Refusal("invalid")
	}
	o.rec.Working, o.rec.Origin, o.rec.View.File = true, "zip", editedName
	return nil
}

// sameFiles is an order for the files that are online, with all that is known
// about them. Nobody sends them again.
func (m SiteManager) sameFiles(o checkOrder) (checkOrder, error) {
	v := o.site.Active.Tree
	if !m.hasFiles(v) || v.Files == "" {
		return o, folderRefusal(site.FilesMissing)
	}
	r := &o.rec
	r.Again, r.Origin, r.Revision, r.Name = v.Files, v.Origin, v.Revision, v.Name
	r.WordPress, r.Fetched = v.WordPress, o.site.WordPress.Mode != "" && o.site.WordPress.Mode != wordpress.Project
	if v.Origin == "zip" {
		r.View.File = v.Name
	} else {
		r.View.Commit = &management.Commit{ID: v.Revision, ShortID: v.Revision[:min(7, len(v.Revision))], Online: true}
	}
	return o, nil
}

// ManagementCheckBegin starts a check that goes on when the page is closed.
func (m SiteManager) ManagementCheckBegin(ctx context.Context, id string, in management.CheckInput) (out management.FileCheck, err error) {
	find := withID(id)
	if id == "" {
		find = nil
	}
	o, err := m.asked(ctx, find, in)
	if err != nil {
		return out, err
	}
	o.background = true
	w := m.work()
	r, err := m.openCheck(ctx, o)
	if err != nil {
		return out, checkRefusal(err)
	}
	out = r.rec.View
	w.mu.Lock()
	base := w.base
	if base == nil {
		base = context.Background()
	}
	running, stop := context.WithCancelCause(base)
	b := &backgroundCheck{stop, make(chan struct{})}
	w.running[out.ID] = b
	w.pending.Add(1)
	w.mu.Unlock()
	go func() {
		defer w.pending.Done()
		defer close(b.done)
		defer stop(nil)
		_ = r.run(running)
		w.mu.Lock()
		delete(w.running, out.ID)
		w.mu.Unlock()
	}()
	return out, nil
}

// CheckFiles does the same in a terminal and waits for the result.
func (m SiteManager) CheckFiles(ctx context.Context, domain string, in management.CheckInput, report func(management.FileCheck)) (out management.FileCheck, err error) {
	o, err := m.asked(ctx, withDomain(domain), in)
	if err != nil {
		return out, err
	}
	o.report = report
	r, err := m.openCheck(ctx, o)
	if err != nil {
		return out, checkRefusal(err)
	}
	err = r.run(ctx)
	return r.rec.View, err
}

// SiteID finds a site by its address, for a terminal.
func (m SiteManager) SiteID(domain string) (id string, err error) {
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(domain)
		id = s.ID
		return e
	})
	return id, err
}

// ManagementCheckStop ends a check and removes what it wrote.
func (m SiteManager) ManagementCheckStop(ctx context.Context, id string) (out management.FileCheck, err error) {
	w := m.work()
	w.mu.Lock()
	b := w.running[id]
	w.mu.Unlock()
	if b == nil {
		if out, err = m.ManagementCheck(ctx, id); err == nil && out.State == "running" {
			err = agent.Refusal("busy") // It ends at this moment, or a terminal runs it.
		}
		return out, err
	}
	b.stop(errStopped)
	select {
	case <-b.done:
		return m.ManagementCheck(ctx, id)
	case <-ctx.Done():
		return out, busyRefusal(ctx.Err())
	}
}

// openCheck makes the folder of a check and locks it for as long as it goes on.
func (m SiteManager) openCheck(ctx context.Context, o checkOrder) (*checkRun, error) {
	if err := m.cleanFiles(ctx); err != nil && ctx.Err() != nil {
		return nil, err
	}
	r := &checkRun{checkOrder: o, m: m}
	if err := r.room(ctx, 0); err != nil {
		return nil, errors.Join(err, r.dropZip(ctx))
	}
	l := m.host
	done, err := l.openIncoming(ctx)
	if err != nil {
		return nil, busyRefusal(err)
	}
	defer done()
	all, err := l.checks()
	if err != nil {
		return nil, err
	}
	going, same := 0, 0 // All, and those that also come from CI or also do not.
	for _, c := range all {
		if !c.live || c.rec.View.State != "running" {
			continue // A finished one can be held for a new site.
		}
		if going++; c.rec.ci() != o.rec.ci() {
			continue
		}
		if same++; o.site.ID != "" && c.rec.View.Site == o.site.ID {
			return nil, agent.Refusal("check_running")
		}
	}
	if same >= maxChecks || o.rec.ci() && (same > 0 || going >= maxChecks) {
		return nil, agent.Refusal("check_limit")
	}
	now := time.Now().UTC()
	v := &o.rec.View
	v.ID, v.State = uuid.NewString(), "running"
	v.StartedAt, v.ExpiresAt = now.Format(time.RFC3339Nano), now.Add(waitingTime).Format(time.RFC3339)
	v.Steps = []management.CheckStep{{ID: "get", State: "running"}, {ID: "unpack", State: "waiting"}, {ID: "packages", State: "waiting"}}
	v.Migrations, v.Notices = []string{}, []management.CheckNotice{}
	if v.Writable == nil {
		v.Writable = management.FolderRows(o.writable)
	}
	v.Repository, v.Branch, v.Folder = o.rec.From.Repository, o.rec.From.Branch, o.rec.From.Folder
	if v.Source != "git" {
		v.Repository, v.Branch = "", ""
	}
	r.checkOrder = o
	if r.dir, err = l.makeWaiting(checkPrefix + v.ID); err != nil {
		return nil, err
	}
	if r.lock, err = lock(r.dir); err == nil {
		err = r.save()
	}
	if err == nil && o.zip != "" {
		// The upload can end meanwhile. Its bytes stay.
		err = os.Link(o.zip, r.spool())
	}
	if err != nil {
		if r.lock != nil {
			r.lock.Close()
		}
		return nil, errors.Join(err, os.RemoveAll(r.dir))
	}
	return r, nil
}

// room refuses another version of a site whose disk limit is reached, or would be
// with it. Somebody at the terminal can do what they want.
func (r *checkRun) room(ctx context.Context, bytes int64) error {
	if r.site.ID == "" || !r.background && !r.rec.ci() {
		return nil
	}
	return r.m.siteRoom(ctx, r.site.ID, bytes)
}

// dropZip removes the upload of a check that was refused for that.
func (r *checkRun) dropZip(ctx context.Context) error {
	if r.upload == "" {
		return nil
	}
	return r.m.UploadCancel(context.WithoutCancel(ctx), r.upload)
}

func (r *checkRun) spool() string   { return filepath.Join(r.dir, "archive") }
func (r *checkRun) project() string { return filepath.Join(r.dir, "project") }

func (r *checkRun) save() error {
	raw, err := json.Marshal(r.rec)
	if err != nil {
		return err
	}
	return publishWith(filepath.Join(r.dir, recordFile), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
}

// step ends the present step and begins another one.
func (r *checkRun) step(name string) error {
	for i := range r.rec.View.Steps {
		s := &r.rec.View.Steps[i]
		if s.State == "running" {
			s.State = "done"
		}
		if s.ID == name {
			s.State = "running"
		}
	}
	err := r.save()
	r.tell()
	return err
}

func (r *checkRun) tell() {
	if r.report != nil {
		r.report(r.rec.View)
	}
}

// run works through the steps and keeps the result. Whatever happens, only the
// record and a complete tree stay.
func (r *checkRun) run(ctx context.Context) error {
	defer r.lock.Close()
	err := r.steps(ctx)
	v := &r.rec.View
	v.State = "ready"
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		v.State = "failed"
		switch {
		case errors.Is(err, errStopped) || errors.Is(err, context.Canceled) && !r.background:
			v.State = "stopped"
		case errors.Is(err, context.Canceled):
			v.Refusal = &management.CheckRefusal{Code: "interrupted"}
		default:
			v.Refusal = resultOf(err)
			err = v.Refusal
		}
	}
	for i := range v.Steps {
		if v.Steps[i].State == "running" {
			v.Steps[i].State = map[bool]string{true: "done", false: "failed"}[err == nil]
		}
	}
	v.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	gone := errors.Join(os.RemoveAll(r.project()), os.RemoveAll(r.spool()))
	// A full disk can also refuse this record. The next read then finds what
	// happened by itself.
	saved := r.save()
	if resultCode(err) == management.SiteLimit {
		gone = errors.Join(gone, r.dropZip(ctx))
	} else if r.upload != "" && v.State != "stopped" {
		// The ZIP stays, because it can be checked again with other choices. A new
		// one may take its place from now on.
		gone = errors.Join(gone, r.m.uploadChecked(context.WithoutCancel(ctx), r.upload))
	}
	r.tell()
	if err != nil {
		return err
	}
	return errors.Join(gone, saved)
}

func (r *checkRun) steps(ctx context.Context) error {
	if r.rec.Working {
		r.skip("get")
		return r.takeWorking(ctx)
	}
	if r.preset != "" {
		return r.takeWordPress(ctx)
	}
	if r.rec.Base != "" {
		return r.changeWordPress(ctx)
	}
	limit, cancel := context.WithTimeout(ctx, getTime)
	defer cancel()
	if r.rec.Again != "" {
		r.skip("get")
	} else if err := r.get(limit); err != nil {
		return timed(limit, ctx, err, getTime)
	}
	if done, err := r.again(ctx); done || err != nil {
		return err
	}
	if r.rec.Again != "" {
		return r.reuse(ctx)
	}
	return r.unpack(ctx)
}

// timed names the limit if it was the reason.
func timed(limit, ctx context.Context, err error, most time.Duration) error {
	if limit.Err() != nil && ctx.Err() == nil {
		return &management.CheckRefusal{Code: "time_limit", Reason: "seconds", Limit: int64(most / time.Second), Found: int64(most / time.Second),
			Text: fmt.Sprintf("it took longer than %s", most)}
	}
	return err
}

// get brings the archive to the disk. Nothing reads it before its size and
// SHA-256 are right.
func (r *checkRun) get(ctx context.Context) error {
	if r.zip != "" {
		return nil
	}
	dir := filepath.Dir(r.dir)
	if r.body != nil {
		if err := roomFor(ctx, dir, r.rec.Size); err != nil {
			return err
		}
		sum, n, err := r.receive(func(w io.Writer) error { return readBody(ctx, w, io.LimitReader(r.body, r.rec.Size+1)) })
		switch {
		case err != nil:
			return err
		case n != r.rec.Size:
			return errors.Join(agent.Refusal("wrong_size"), fmt.Errorf("%d bytes were announced, %d came", r.rec.Size, n))
		case sum != r.rec.SHA256:
			return errors.Join(agent.Refusal("wrong_sum"), errors.New("the files do not have the SHA-256 that was announced"))
		}
		return nil
	}
	// Nobody knows the size before. Every archive that is allowed must fit.
	if err := roomFor(ctx, dir, maxArchive); err != nil {
		return err
	}
	from := &r.rec.From
	return r.m.ask(ctx, from.Repository, func(c github.Client, token string) (err error) {
		if from.Branch == "" {
			if from.Branch, err = c.DefaultBranch(ctx, from.Repository, token); err != nil {
				return err
			}
			r.rec.View.Branch = from.Branch
		}
		var commit github.Commit
		if r.commit != "" {
			if commit, err = c.One(ctx, from.Repository, r.commit, token); err == nil {
				err = r.belongs(ctx, c, token)
			}
		} else {
			commit, err = c.Branch(ctx, from.Repository, from.Branch, token)
		}
		if err != nil {
			return err
		}
		row := commitRow(from.Repository, commit)
		row.Online = commit.ID == r.site.Active.Revision()
		r.rec.Revision, r.rec.View.Commit = commit.ID, &row
		if err = r.save(); err != nil {
			return err
		}
		r.tell()
		if r.old, r.oldList, r.used = r.earlier(ctx); r.used {
			return nil
		}
		r.rec.SHA256, r.rec.Size, err = r.receive(func(w io.Writer) error {
			_, err := c.Archive(ctx, from.Repository, commit.ID, token, maxArchive, w)
			return err
		})
		return err
	})
}

// belongs refuses a chosen commit unless the branch has it. GitHub also serves
// the commits of every fork through the repository, and checking files needs no
// password. So a stranger could offer a commit that looks like one of yours.
//
// A commit that was online on this site before is good too: after a rewritten
// branch it must stay deployable.
func (r *checkRun) belongs(ctx context.Context, c github.Client, token string) error {
	from := r.rec.From
	if r.m.justListed(r.site.ID, from, r.commit) {
		return nil
	}
	var before bool
	err := r.m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		before, e = db.WasOnline(ctx, r.site.ID, from.Repository, r.commit)
		return
	})
	if err != nil || before {
		return err
	}
	tip, err := c.Branch(ctx, from.Repository, from.Branch, token)
	if err != nil || tip.ID == r.commit {
		return err
	}
	on, err := c.Contains(ctx, from.Repository, tip.ID, r.commit, token)
	if err == nil && !on {
		return errors.Join(agent.Refusal("commit_not_on_branch"), fmt.Errorf("the branch %q does not have this commit; it can come from a fork", from.Branch))
	}
	return err
}

// readBody also ends when the sender stops without a word.
func readBody(ctx context.Context, w io.Writer, body io.Reader) error {
	read := make(chan error, 1)
	go func() { _, err := io.Copy(w, body); read <- err }()
	select {
	case err := <-read:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *checkRun) receive(fill func(io.Writer) error) (sum string, n int64, err error) {
	f, err := os.OpenFile(r.spool(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	to := &counted{to: f, hash: sha256.New()}
	if err = fill(to); err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", to.hash.Sum(nil)), to.n, nil
}

type counted struct {
	to   io.Writer
	hash hash.Hash
	n    int64
}

func (c *counted) Write(p []byte) (int, error) {
	n, err := c.to.Write(p)
	c.hash.Write(p[:n])
	c.n += int64(n)
	return n, err
}

// earlier finds a finished check of the same files for the same image. A commit
// from GitHub is enough. Files that somebody sent can differ for one commit.
func (r *checkRun) earlier(ctx context.Context) (checkRecord, tree.List, bool) {
	if r.site.ID == "" {
		return checkRecord{}, tree.List{}, false
	}
	all, err := r.m.host.checks()
	if err != nil {
		return checkRecord{}, tree.List{}, false
	}
	for _, c := range all {
		o := c.rec
		if o.View.State != "ready" || o.View.Site != r.site.ID || o.Origin != r.rec.Origin || o.Revision != r.rec.Revision || o.Again != r.rec.Again || o.Image != r.rec.Image || !slices.Equal(o.Groups, r.rec.Groups) || o.From.Folder != r.rec.From.Folder ||
			r.rec.Origin != "github" && o.SHA256 != r.rec.SHA256 {
			continue
		}
		// Files that were damaged meanwhile are made again, which replaces them.
		if list, err := tree.Verify(ctx, r.m.host.treeRoot(), o.Files); err == nil && r.fits(list) {
			return o, list, true
		}
	}
	return checkRecord{}, tree.List{}, false
}

func (r *checkRun) fits(list tree.List) bool {
	return !slices.ContainsFunc(r.folders(), func(name string) bool { return !list.HasFolder(name) })
}

// folders are all that the files must have.
func (o checkOrder) folders() []string {
	all := slices.Clone(o.also)
	for _, f := range o.writable {
		if !slices.Contains(all, f.Path) {
			all = append(all, f.Path)
		}
	}
	return all
}

// again uses the files of an earlier check instead of making the same ones.
func (r *checkRun) again(ctx context.Context) (bool, error) {
	if !r.used {
		r.old, r.oldList, r.used = r.earlier(ctx)
	}
	if !r.used {
		return false, nil
	}
	old, list := r.old, r.oldList
	r.rec.Size, r.rec.SHA256, r.rec.Example, r.rec.Access = old.Size, old.SHA256, old.Example, old.Access
	v := &r.rec.View
	v.Files, v.Bytes, v.Packages, v.Detected, v.Steps = old.View.Files, old.View.Bytes, old.View.Packages, old.View.Detected, old.View.Steps
	v.Public = old.View.Public
	if v.Packages != nil {
		v.Packages.Changed = nil // The version online can be another one.
	}
	for _, n := range old.View.Notices {
		if !slices.Contains([]string{"variables_missing", "styles_missing", "writable_code", "allowed_hosts", "debug", "sqlite"}, n.Code) {
			v.Notices = append(v.Notices, n)
		}
	}
	if err := r.inspectTree(ctx, old.Files, list); err != nil {
		return true, err
	}
	r.compare(list)
	return true, r.keep(ctx, func(ctx context.Context) (string, error) {
		_, err := tree.Read(r.m.host.treeRoot(), old.Files) // A clean-up can have come first.
		return old.Files, err
	})
}

// keep publishes the files and records them. The record of the check names them
// before the lock of the store ends, so no clean-up can come in between. Only
// then it waits for the inventory. See the order of the locks in incoming.go.
func (r *checkRun) keep(ctx context.Context, publish func(context.Context) (string, error)) error {
	limit, cancel := context.WithTimeout(ctx, recordTime)
	defer cancel()
	if err := r.store(limit, publish); err != nil {
		return timed(limit, ctx, err, recordTime)
	}
	if r.site.ID == "" {
		return nil
	}
	return timed(limit, ctx, r.record(limit), recordTime)
}

func (r *checkRun) store(ctx context.Context, publish func(context.Context) (string, error)) error {
	done, err := r.m.host.lockTrees(ctx)
	if err != nil {
		return err
	}
	defer done()
	if r.rec.Files, err = publish(ctx); err != nil {
		return err
	}
	if r.site.ID == "" && !r.static() {
		app, err := tree.Dir(r.m.host.treeRoot(), r.rec.Files)
		if err != nil {
			return err
		}
		if r.rec.View.Directories, _, err = releaseFolders(ctx, app); err != nil {
			return err
		}
	}
	return r.save()
}

func (r *checkRun) record(ctx context.Context) error {
	ready := r.rec
	ready.View.State = "ready"
	ready.View.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	report, err := json.Marshal(ready)
	if err != nil {
		return err
	}
	// The site can have changed since the check began.
	return r.m.inventoryContext(asCaller(ctx, ciWriter), true, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.ActiveEnvironment(ctx, r.site.ID)
		if err != nil {
			return err
		}
		if err = takesFiles(db, s); err != nil {
			return err
		}
		return db.SavePrepared(s, ready.prepared(string(report)))
	})
}

// prepared is the row of a finished check.
func (r checkRecord) prepared(report string) inventory.Prepared {
	return inventory.Prepared{ID: r.View.ID, Origin: r.Origin, Revision: r.Revision, Name: r.name(), Folder: r.From.Folder, Image: r.Image,
		Size: r.Size, SHA256: r.SHA256, Files: r.Files, Report: report, Access: r.Access}
}

func (l layout) lockTrees(ctx context.Context) (func(), error) {
	root := l.treeRoot()
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	for {
		f, err := tryLock(root)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return func() { f.Close() }, nil
		}
		if err = sleep(ctx, 50*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// checkFile is a check as it is on the disk.
type checkFile struct {
	rec  checkRecord
	dir  string
	live bool // Some process works on it.
	bad  bool // Its record cannot be read.
}

// checks lists them, the newest first.
func (l layout) checks() (list []checkFile, err error) {
	entries, err := os.ReadDir(l.incoming())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), checkPrefix) {
			continue
		}
		c, err := readCheck(filepath.Join(l.incoming(), e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // Removed at this moment.
		}
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	slices.SortStableFunc(list, func(a, b checkFile) int { return b.started().Compare(a.started()) })
	return list, nil
}

func readCheck(dir string) (c checkFile, err error) {
	c.dir = dir
	f, err := tryLock(dir)
	if err != nil {
		return c, err
	}
	if c.live = f == nil; !c.live {
		// Its process has ended, so the record is final.
		defer f.Close()
	}
	raw, err := os.ReadFile(filepath.Join(dir, recordFile))
	if errors.Is(err, fs.ErrNotExist) {
		if _, e := os.Lstat(dir); e != nil {
			return c, e
		}
		c.bad = true
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.bad = json.Unmarshal(raw, &c.rec) != nil
	return c, nil
}

func (c checkFile) started() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, c.rec.View.StartedAt)
	return t
}

func (c checkFile) old() bool { return !c.live && (c.bad || time.Since(c.started()) >= waitingTime) }
