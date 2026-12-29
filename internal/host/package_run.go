// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Composer runs up to four times in a locked container, always with the PHP
// image of the site, and gets no more than each part needs:
//
//	check     composer.json and composer.lock             no network, no secret
//	list      names and versions from Packagist           one host, no secret
//	download  the same, and local packages of the project  network, secrets, kept downloads
//	finish    the whole project                            no network, no secret
//
// So a file of the project that is not about packages never meets a secret, the
// network or the kept downloads. The check can write nothing that the others
// would find.
//
//	<parent of sites>/packages/work.img  the work folder: a file system of 1 GiB in a file
//	<parent of sites>/packages/work      where it is mounted, only during a run
//	<run>/packages                       in memory: the program and the secrets
//	<site>/packages                      the kept downloads of a site
const (
	packageLimit  = 10 * time.Minute
	packagePull   = 5 * time.Minute
	packageList   = time.Minute
	packageRounds = 8
	programPath   = "/usr/local/lib/keelstead/composer.phar"
	projectFile   = 16 << 20
)

// GitHub sends the download of a package from the first of these to the others.
var githubHosts = []string{"api.github.com", "codeload.github.com", "github.com", "objects.githubusercontent.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com"}

// packageTools are the parts of the server that Composer needs. The zero value
// is the real server.
type packageTools struct {
	// install takes the place of Composer. Only tests set it.
	install func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error)
	program string
	lookup  lookup
	nft     nftCommand
	own     func() ([]netip.Addr, error)
	ready   func(context.Context, nftCommand) error
	mount   func(ctx context.Context, file, dir string) error
	limit   time.Duration
	pull    time.Duration // For the image, inside limit.
	watch   time.Duration // Between two looks at the rules.
	again   time.Duration // Between two attempts to clear up at the start.
}

func (t packageTools) real() packageTools {
	if t.program == "" {
		t.program = programPath
	}
	if t.lookup == nil {
		t.lookup = lookupHost
	}
	if t.nft == nil {
		t.nft = nft
	}
	if t.own == nil {
		t.own = ownAddresses
	}
	if t.ready == nil {
		t.ready = productionNetwork.packagesReady
	}
	if t.mount == nil {
		t.mount = mountWork
	}
	if t.limit == 0 {
		t.limit = packageLimit
	}
	if t.pull == 0 {
		t.pull = packagePull
	}
	if t.watch == 0 {
		t.watch = 2 * time.Second
	}
	if t.again == 0 {
		t.again = 30 * time.Second
	}
	return t
}

type packageEngine interface {
	Pull(context.Context, string) (string, error)
	RunPackages(context.Context, engine.PackageRun) (engine.PackageResult, error)
	SweepPackages(context.Context, string) error
}

var _ packageEngine = (*engine.Docker)(nil)

type packageJob struct {
	host    layout
	tools   packageTools
	docker  packageEngine
	in      packageRequest
	project composer.Project
	image   string // Its ID on this server.
	started time.Time
	open    map[string][]netip.Addr
	closed  map[string]error // Hosts that Composer may be able to do without.
	access  map[string]packageAccess
	notices []string
}

func (m SiteManager) composerPackages(ctx context.Context, d *tree.Draft, in packageRequest, step func(string)) (report packageReport, err error) {
	defer func() {
		var r *composer.Refusal
		if errors.As(err, &r) {
			err = errors.Join(agent.Refusal(r.Code), err)
		}
	}()
	if step == nil {
		step = func(string) {}
	}
	if uuid.Validate(in.Job) != nil || in.Site.ServerID == "" || in.Hosts == nil {
		return report, errors.New("invalid request for Composer packages")
	}
	j := &packageJob{host: m.host, tools: m.tools.packages.real(), in: in, open: map[string][]netip.Addr{}, closed: map[string]error{}, access: map[string]packageAccess{}}
	defer func() {
		for _, a := range j.access {
			clear(a.Secret)
		}
	}()
	source, err := inspect.Open(in.Project)
	if err != nil {
		return report, err
	}
	defer source.Close()
	if err = j.read(source); err != nil {
		return report, err
	}
	connected, err := m.connect()
	if err != nil {
		return report, err
	}
	defer connected.Close()
	var ok bool
	if j.docker, ok = connected.(packageEngine); !ok {
		return report, errors.New("this server cannot run Composer")
	}
	lock, err := lockFile(ctx, j.host.packageLock(), false)
	if err == nil && lock == nil {
		step("wait")
		lock, err = lockFile(ctx, j.host.packageLock(), true)
	}
	if err != nil {
		return report, err
	}
	defer lock.Close()
	// An agent that was stopped can have left everything behind.
	if err = j.host.clearPackages(ctx, j.tools, j.docker, in.Site.ServerID); err != nil {
		return report, err
	}
	step("check")
	if len(j.project.Needed) > 0 {
		if err = j.tools.ready(ctx, j.tools.nft); err != nil {
			return report, errors.Join(networkRefusal(), err)
		}
	}
	j.started = time.Now()
	limited, stop := context.WithDeadline(ctx, j.started.Add(j.tools.limit))
	defer stop()
	if err = j.pull(limited); err != nil {
		return report, err
	}
	defer func() {
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		err = errors.Join(err, j.host.clearPackages(done, j.tools, j.docker, in.Site.ServerID))
	}()
	if err = j.host.makeWork(ctx, j.tools); err != nil {
		return report, err
	}
	if err = j.install(limited, d, source, step); err != nil {
		// The cause is the first thing that somebody has to know.
		if ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) && !errors.As(err, new(*composer.Refusal)) {
			err = j.late()
		}
		return report, err
	}
	return packageReport{j.project.Packages, j.project.Plugins, j.project.Scripts, j.notices}, nil
}

func (j *packageJob) late() *composer.Refusal {
	return &composer.Refusal{Code: composer.TimeLimit, What: "seconds", Limit: int64(j.tools.limit / time.Second), Measured: int64(time.Since(j.started) / time.Second)}
}

// pull gets the PHP image. A registry that hangs leaves time for the rest.
func (j *packageJob) pull(ctx context.Context) (err error) {
	short, cancel := context.WithTimeout(ctx, j.tools.pull)
	defer cancel()
	if j.image, err = j.docker.Pull(short, j.in.Image.Image); err == nil || short.Err() == nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f := j.late()
	f.Limit, f.What = int64(j.tools.pull/time.Second), "image"
	return errors.Join(f, err)
}

func (j *packageJob) read(source *os.File) error {
	file := func(name string) ([]byte, error) {
		f, err := inspect.Child(source, name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return inspect.ReadFile(f, projectFile)
	}
	project, err := file("composer.json")
	if err != nil {
		return fmt.Errorf("cannot read composer.json: %w", err)
	}
	lock, err := file("composer.lock")
	if errors.Is(err, os.ErrNotExist) {
		return &composer.Refusal{Code: composer.LockMissing}
	}
	if err != nil {
		return fmt.Errorf("cannot read composer.lock: %w", err)
	}
	if j.project, err = composer.Read(project, lock); err != nil {
		return err
	}
	if slices.ContainsFunc(j.project.Front, func(name string) bool { return !hasFile(source, name) }) {
		return j.project.NoFront()
	}
	return nil
}

// hasFile reports whether an ordinary file is there, without following a link.
func hasFile(dir *os.File, name string) bool {
	for {
		first, rest, more := strings.Cut(name, "/")
		f, err := inspect.Child(dir, first)
		if err != nil {
			return false
		}
		defer f.Close()
		if !more {
			i, err := f.Stat()
			return err == nil && i.Mode().IsRegular()
		}
		dir, name = f, rest
	}
}

func (j *packageJob) install(ctx context.Context, d *tree.Draft, source *os.File, step func(string)) error {
	if err := j.host.verifiedProgram(j.tools.program); err != nil {
		return err
	}
	app := filepath.Join(j.host.packageWork(), "app")
	c := &packageCopy{ctx: ctx, to: app}
	for _, name := range append([]string{"composer.json", "composer.lock"}, j.project.Local...) {
		if err := c.path(source, name); err != nil {
			return j.disk(err)
		}
	}
	if err := j.platform(ctx); err != nil {
		return err
	}
	if err := j.harmful(ctx); err != nil {
		return err
	}
	step("download")
	// The downloads depend on these three and nothing else.
	inputs := c.digest(j.in.Image.Image, composer.Program.SHA256)
	if err := j.download(ctx, inputs); err != nil {
		return err
	}
	step("finish")
	if err := c.rest(source); err != nil {
		return j.disk(err)
	}
	r, err := j.compose(ctx, composerRun{folder: "app", write: true, args: []string{"install", "--no-dev", "--optimize-autoloader", "--prefer-dist"}})
	if err != nil {
		return err
	}
	if r.Code != 0 {
		return j.failed(r)
	}
	if err = os.RemoveAll(filepath.Join(app, "vendor", vendorKeeper)); err != nil {
		return err
	}
	if err = j.collect(ctx, d); err != nil {
		return err
	}
	// The next deployment is only slower without them.
	_ = j.keep(ctx, inputs)
	return nil
}

// disk names a limit instead of the error of a single file.
func (j *packageJob) disk(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return j.full()
	}
	return err
}

func (j *packageJob) full() *composer.Refusal {
	return &composer.Refusal{Code: composer.TooLarge, What: "folder", Limit: workBytes, Measured: workBytes}
}

const (
	inApp      = site.ProjectFolder
	inProgram  = "/composer"
	inSecrets  = "/credentials"
	inCache    = "/cache"
	phpMemory  = "448M"
	composerAt = inProgram + "/composer.phar"
)

// composerRun is one Composer command, with only what is named here.
type composerRun struct {
	args []string
	// folder is the project, a part of the work folder.
	folder string
	write  bool
	// cache is another part of it, which the command can always write to.
	cache   string
	secrets bool
	hosts   map[string][]netip.Addr
	// policy lets the project say which lists of bad packages are asked.
	policy bool
	limit  time.Duration // Shorter than what is left.
}

// compose runs one Composer command. Composer tells scripts and plugins about
// every command, so every command gets the two options.
func (j *packageJob) compose(ctx context.Context, c composerRun) (engine.PackageResult, error) {
	left := j.tools.limit - time.Since(j.started)
	if left < time.Second {
		return engine.PackageResult{}, j.late()
	}
	own := c.limit > 0 && c.limit < left
	if own {
		left = c.limit
	}
	work, memory := j.host.packageWork(), j.host.packageMemory()
	env := []string{
		"HOME=/tmp", "COLUMNS=4096", "COMPOSER=composer.json", "COMPOSER_NO_INTERACTION=1", "COMPOSER_FUND=0", "COMPOSER_IPRESOLVE=4",
		"COMPOSER_MEMORY_LIMIT=" + phpMemory, "COMPOSER_VENDOR_DIR=" + inApp + "/vendor", "COMPOSER_BIN_DIR=" + inApp + "/vendor/bin", "COMPOSER_HTACCESS_PROTECT=0",
	}
	folders := []site.Mount{{Source: filepath.Join(work, c.folder), Target: inApp, Writable: c.write}, {Source: filepath.Join(memory, "program"), Target: inProgram}}
	if c.cache != "" {
		env = append(env, "COMPOSER_CACHE_DIR="+inCache, "COMPOSER_CACHE_FILES_DIR="+inCache+"/files", "COMPOSER_CACHE_REPO_DIR="+inCache+"/repo", "COMPOSER_CACHE_VCS_DIR="+inCache+"/vcs")
		folders = append(folders, site.Mount{Source: filepath.Join(work, c.cache), Target: inCache, Writable: true})
	}
	if c.secrets {
		env = append(env, "COMPOSER_HOME="+inSecrets)
		folders = append(folders, site.Mount{Source: filepath.Join(memory, "secrets"), Target: inSecrets})
	} else {
		env = append(env, "COMPOSER_HOME=/tmp/composer")
	}
	if len(c.hosts) == 0 {
		env = append(env, "COMPOSER_DISABLE_NETWORK=1")
	}
	if !c.policy {
		env = append(env, "COMPOSER_POLICY=0")
	}
	r, err := j.docker.RunPackages(ctx, engine.PackageRun{
		Server: j.in.Site.ServerID, Job: j.in.Job, Image: j.in.Image.Image, ImageID: j.image,
		Args: append([]string{"php", composerAt, "--no-ansi", "--no-interaction", "--no-scripts", "--no-plugins"}, c.args...), Env: env,
		Folders: folders, WorkingDir: inApp, Hosts: c.hosts, Limit: left, Mask: j.secrets(),
	})
	if err != nil || !r.TimedOut {
		return r, err
	}
	if ctx.Err() == nil && own {
		return r, nil
	}
	if time.Since(j.started) < j.tools.limit-time.Second {
		// It was not our limit but that of the caller.
		return r, context.DeadlineExceeded
	}
	return r, j.withOutput(j.late(), r)
}

func (j *packageJob) withOutput(f *composer.Refusal, r engine.PackageResult) *composer.Refusal {
	f.Output, f.Cut, f.Last = r.Output, r.Cut, composer.Last(r.Output, 12)
	return f
}

// failed says why a run of Composer ended with an error.
func (j *packageJob) failed(r engine.PackageResult) *composer.Refusal {
	f := composer.Explain(r.Raw)
	// A package host can write the secret it got where a name is expected.
	if text := strings.ToLower(f.Host + "\n" + f.Reason); slices.ContainsFunc(j.secrets(), func(s string) bool { return strings.Contains(text, strings.ToLower(s)) }) {
		f = &composer.Refusal{Code: composer.Failed}
	}
	if r.OutOfMemory {
		f = &composer.Refusal{Code: composer.TooLarge, What: "memory"}
	}
	switch f.What {
	case "memory":
		f.Limit, f.Measured = engine.PackageMemory<<20, engine.PackageMemory<<20
	case "folder":
		f = j.full()
	}
	return j.withOutput(f, r)
}

// platform compares the project with the real PHP, before any download.
func (j *packageJob) platform(ctx context.Context) error {
	r, err := j.compose(ctx, composerRun{folder: "app", args: []string{"check-platform-reqs", "--lock", "--no-dev", "--format=json"}})
	if err != nil {
		return err
	}
	err = composer.Platform(r.Answer, r.Code)
	var f *composer.Refusal
	if errors.As(err, &f) {
		if f.Code == composer.Failed {
			why := j.failed(r)
			if why.Code != composer.Failed {
				return why
			}
			j.withOutput(f, r)
		}
		f.PHP = j.in.Image.PHP
		for _, p := range engine.PHPImages() { // An older image of a version stays in the list.
			if !slices.Contains(f.Available, p.PHP) {
				f.Available = append(f.Available, p.PHP)
			}
		}
	}
	return err
}

// harmful asks Packagist for its list of harmful packages, before anything of
// them is here. Without an answer the installation goes on, with a notice. So
// does one with a package that may be from Packagist: its name is not sent.
func (j *packageJob) harmful(ctx context.Context) error {
	unchecked := func() { j.notices = []string{composer.MalwareUnchecked} }
	if j.project.Unknown {
		unchecked()
	}
	if len(j.project.Packagist) == 0 || len(j.project.Needed) == 0 {
		return nil
	}
	own, err := j.tools.own()
	if err != nil {
		return err
	}
	all, err := packageAddresses(ctx, j.tools.lookup, own, composer.ListHost)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		unchecked()
		return nil
	}
	const folder, cache = "list", "list-cache"
	at, kept := filepath.Join(j.host.packageWork(), folder), filepath.Join(j.host.packageWork(), cache)
	project, lock := j.project.ListFiles()
	if err = errors.Join(os.Mkdir(at, 0755), os.Chmod(at, 0755), os.Mkdir(kept, 0700), os.Lchown(kept, siteUser, siteGroup)); err != nil {
		return j.disk(err)
	}
	for name, data := range map[string][]byte{"composer.json": project, "composer.lock": lock} {
		file := filepath.Join(at, name)
		if err = errors.Join(os.WriteFile(file, data, 0644), os.Chmod(file, 0644)); err != nil {
			return j.disk(err)
		}
	}
	r, err := j.online(ctx, composerRun{folder: folder, cache: cache, args: composer.ListArgs, hosts: map[string][]netip.Addr{composer.ListHost: all}, policy: true, limit: packageList})
	if err != nil {
		return err
	}
	refusal, checked := j.project.Malware(composer.ListAnswer{Code: r.Code, Audit: string(r.Answer), Output: r.Raw, File: func(name string) []byte {
		return keptAnswer(filepath.Join(kept, "repo", composer.ListFolder), name)
	}})
	if refusal != nil {
		return refusal
	}
	if !checked || r.TimedOut {
		unchecked()
	}
	return errors.Join(os.RemoveAll(at), os.RemoveAll(kept))
}

// keptAnswer reads what Composer got from Packagist. Whatever is wrong with it,
// then the list was not read.
func keptAnswer(dir, name string) []byte {
	d, err := inspect.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	f, err := inspect.Child(d, name)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, _ := inspect.ReadFile(f, 4*projectFile)
	return data
}

// download gets the packages. Only here does Composer have access secrets.
func (j *packageJob) download(ctx context.Context, inputs string) error {
	run := composerRun{folder: "app", write: true, args: []string{"install", "--no-dev", "--prefer-dist", "--no-autoloader", "--no-progress"}}
	if len(j.project.Needed) == 0 {
		// Every package comes from the project itself, or there is none.
		r, err := j.compose(ctx, run)
		if err == nil && r.Code != 0 {
			err = j.failed(r)
		}
		return err
	}
	for _, h := range j.project.Needed {
		if err := j.need(ctx, h); err != nil {
			return err
		}
	}
	if err := j.lookOthers(ctx, slices.Concat(j.project.Named, githubHosts)); err != nil {
		return err
	}
	if err := j.useKept(ctx, inputs); err != nil {
		return j.disk(err)
	}
	run.cache, run.secrets, run.hosts = "cache", true, j.open
	for round := 1; ; round++ {
		r, err := j.online(ctx, run)
		if err != nil || r.Code == 0 {
			return err
		}
		f := j.failed(r)
		if f.Code != composer.HostBlocked || !composer.ValidHost(f.Host) || round == packageRounds {
			return f
		}
		// The address of a host that the project names was no good.
		var why *composer.Refusal
		if errors.As(j.closed[f.Host], &why) {
			return j.withOutput(why, r)
		}
		if _, ok := j.open[f.Host]; ok {
			return f
		}
		// Another host sent Composer there. Only the operator can allow that.
		if _, ok, err := j.saved(ctx, f.Host); err != nil {
			return err
		} else if !ok {
			return f
		}
		if err = j.need(ctx, f.Host); err != nil {
			return err
		}
		if err = j.host.emptyVendor(); err != nil {
			return err
		}
	}
}

// lookOthers looks for hosts that Composer may not need. Some are long gone, so
// it asks for all at once.
func (j *packageJob) lookOthers(ctx context.Context, hosts []string) error {
	own, err := j.tools.own()
	if err != nil {
		return err
	}
	type answer struct {
		all []netip.Addr
		err error
	}
	answers := make([]answer, len(hosts))
	var wait sync.WaitGroup
	for i, h := range hosts {
		if _, ok := j.open[h]; !ok {
			wait.Go(func() { answers[i].all, answers[i].err = packageAddresses(ctx, j.tools.lookup, own, h) })
		}
	}
	wait.Wait()
	for i, h := range hosts {
		if a := answers[i]; a.err != nil {
			j.closed[h] = a.err
		} else if a.all != nil {
			j.open[h] = a.all
		}
	}
	return ctx.Err()
}

// online opens the network for one run, and closes it in every case.
func (j *packageJob) online(ctx context.Context, c composerRun) (r engine.PackageResult, err error) {
	if c.secrets {
		if err = j.writeSecrets(); err != nil {
			return r, err
		}
	}
	var all []netip.Addr
	for _, h := range slices.Sorted(maps.Keys(c.hosts)) {
		all = append(all, c.hosts[h]...)
	}
	defer func() {
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		err = errors.Join(err, closePackages(done, j.tools.nft), j.host.removeSecrets())
	}()
	if err = openPackages(ctx, j.tools.nft, all, j.tools.limit-time.Since(j.started)+30*time.Second); err != nil {
		return r, err
	}
	// The bridge must be closed for all others at the moment it is used.
	if err = j.tools.ready(ctx, j.tools.nft); err != nil {
		return r, errors.Join(networkRefusal(), err)
	}
	// Somebody can load other rules at any time. Then the container ends.
	look := func(ctx context.Context) error {
		err := j.tools.ready(ctx, j.tools.nft)
		if err == nil {
			// Rules that are gone say more than addresses that are closed.
			err = packagesOpen(ctx, j.tools.nft, all)
		}
		if err != nil && !errors.As(err, new(*composer.Refusal)) {
			err = errors.Join(networkRefusal(), err)
		}
		return err
	}
	watched, end := context.WithCancelCause(ctx)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		for sleep(watched, j.tools.watch) == nil {
			if err := look(watched); err != nil && watched.Err() == nil {
				end(err)
			}
		}
	}()
	r, err = j.compose(watched, c)
	end(nil)
	<-gone
	if why := context.Cause(watched); errors.As(why, new(*composer.Refusal)) {
		return r, why
	}
	if err == nil && r.Code != 0 {
		// It can have failed before anybody looked.
		err = look(ctx)
	}
	return r, err
}

func (j *packageJob) look(ctx context.Context, host string) error {
	if _, ok := j.open[host]; ok {
		return nil
	}
	own, err := j.tools.own()
	if err != nil {
		return err
	}
	all, err := packageAddresses(ctx, j.tools.lookup, own, host)
	if err == nil {
		j.open[host] = all
	}
	return err
}

// need opens a host that packages come from, with its secret if it has one.
func (j *packageJob) need(ctx context.Context, host string) error {
	if err := j.look(ctx, host); err != nil {
		return err
	}
	_, _, err := j.saved(ctx, host)
	return err
}

func (j *packageJob) saved(ctx context.Context, host string) (packageAccess, bool, error) {
	host = composer.SecretHost(host)
	if a, ok := j.access[host]; ok {
		return a, true, nil
	}
	a, ok, err := j.in.Hosts(ctx, host)
	if err != nil || !ok {
		return a, false, err
	}
	j.access[host] = a // So that it is overwritten in every case.
	if len(a.Secret) > 0 {
		if err = composer.CheckSecret(a.Secret); err != nil {
			return a, false, &composer.Refusal{Code: composer.Failed, Host: host, Reason: "the access secret for " + host + " cannot be used: " + err.Error()}
		}
	}
	return a, true, nil
}

// secrets lists every form in which a secret can appear.
func (j *packageJob) secrets() (out []string) {
	add := func(v string) {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, a := range j.access {
		s := string(a.Secret)
		if s == "" {
			continue
		}
		add(s)
		add(base64.StdEncoding.EncodeToString([]byte(a.User + ":" + s)))
		add(base64.StdEncoding.EncodeToString([]byte(s)))
		add(url.QueryEscape(s))
		quoted, _ := json.Marshal(s)
		add(strings.Trim(string(quoted), `"`))
	}
	return out
}

// writeSecrets writes auth.json into memory. Only the user of the container can
// read it, and the folder above is closed for that user on the server.
func (j *packageJob) writeSecrets() error {
	auth := map[string]map[string]any{}
	add := func(kind, host string, v any) {
		if auth[kind] == nil {
			auth[kind] = map[string]any{}
		}
		auth[kind][host] = v
	}
	for host, a := range j.access {
		switch {
		case len(a.Secret) == 0:
		case host == "github.com":
			add("github-oauth", host, string(a.Secret))
		case a.User != "":
			add("http-basic", host, map[string]string{"username": a.User, "password": string(a.Secret)})
		default:
			add("bearer", host, string(a.Secret))
		}
	}
	data, err := json.Marshal(auth)
	if err != nil {
		return err
	}
	defer clear(data)
	dir := filepath.Join(j.host.packageMemory(), "secrets")
	if err = errors.Join(j.host.removeSecrets(), os.Mkdir(dir, 0755), os.Chmod(dir, 0755)); err != nil {
		return err
	}
	// Package hosts that count installations are not on the list of hosts.
	for name, text := range map[string][]byte{"auth.json": data, "config.json": []byte(`{"config":{"notify-on-install":false}}`)} {
		file := filepath.Join(dir, name)
		if err = errors.Join(os.WriteFile(file, text, 0400), os.Lchown(file, siteUser, siteGroup)); err != nil {
			return err
		}
	}
	return nil
}

func (l layout) removeSecrets() error {
	return os.RemoveAll(filepath.Join(l.packageMemory(), "secrets"))
}

// collect reads vendor as the work of a stranger: Composer has written it, and
// nothing runs any more that could change it.
func (j *packageJob) collect(ctx context.Context, d *tree.Draft) error {
	vendor, err := inspect.Open(filepath.Join(j.host.packageWork(), "app", "vendor"))
	if err != nil {
		return err
	}
	defer vendor.Close()
	files, bytes := d.Size()
	err = walkTree(ctx, vendor, "vendor", func(e tree.Entry, _ *os.File) error {
		files++
		bytes += e.Bytes
		return nil
	})
	switch {
	case err != nil:
		return refused(err)
	case files > tree.MaxFiles:
		return &composer.Refusal{Code: composer.TooLarge, What: "files", Limit: tree.MaxFiles, Measured: int64(files)}
	case bytes > tree.MaxBytes:
		return &composer.Refusal{Code: composer.TooLarge, What: "bytes", Limit: tree.MaxBytes, Measured: bytes}
	}
	if err = j.host.packageSpace(ctx, j.host.treeRoot(), uint64(bytes)+uint64(files)*4096); err != nil {
		return err
	}
	secrets := j.secrets()
	err = walkTree(ctx, vendor, "vendor", func(e tree.Entry, f *os.File) error {
		if holds(e.Path, secrets) || holds(e.Target, secrets) {
			return errSecretFound
		}
		switch e.Kind {
		case tree.Folder:
			return d.Folder(e.Path)
		case tree.Link:
			// Composer ends the link to a local package with a slash.
			return d.Link(e.Path, strings.TrimSuffix(e.Target, "/"))
		}
		find := &finder{secrets: secrets}
		if err := d.File(e.Path, e.Executable, e.Bytes, io.TeeReader(f, find)); err != nil {
			return err
		}
		if find.found {
			return errSecretFound
		}
		return nil
	})
	return refused(err)
}

var errSecretFound = errors.New("an access secret is in the installed packages")

// refused turns what the draft or the walk says about an entry into a refusal.
func refused(err error) error {
	var file *os.PathError
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, errSecretFound):
		return &composer.Refusal{Code: composer.Failed, Reason: err.Error()}
	case errors.As(err, &file), errors.As(err, new(syscall.Errno)):
		return err
	}
	return &composer.Refusal{Code: composer.ArchiveRefused, Reason: err.Error()}
}

func holds(text string, secrets []string) bool {
	return slices.ContainsFunc(secrets, func(s string) bool { return len(s) >= composer.MinSecret && strings.Contains(text, s) })
}

// packageSpace checks the disk of the server before something large is written.
func (l layout) packageSpace(ctx context.Context, dir string, need uint64) error {
	err := backup.CheckSpace(ctx, backup.SpaceNeed{Path: dir, Bytes: need})
	if !errors.Is(err, backup.ErrSpace) {
		return err
	}
	c, e := backup.DiskCapacity(dir)
	if e != nil {
		return e
	}
	return errors.Join(&composer.Refusal{Code: composer.DiskFull, What: "disk", Limit: int64(need + c.Reserve()), Measured: int64(c.Available)}, err)
}
