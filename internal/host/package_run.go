// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	program string // Composer.
	python  string // uv.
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
	if t.python == "" {
		t.python = pythonProgramPath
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

type composerJob struct {
	*packageJob
	project composer.Project
}

func (m SiteManager) composerPackages(ctx context.Context, d *tree.Draft, in packageRequest, step func(string)) (report packageReport, err error) {
	defer func() { err = packageCodes(err, "") }()
	if step == nil {
		step = func(string) {}
	}
	base, err := m.packageJob(in, composer.Failed, "vendor")
	if err != nil {
		return report, err
	}
	defer base.forget()
	j := &composerJob{packageJob: base}
	source, err := inspect.Open(in.Project)
	if err != nil {
		return report, err
	}
	defer source.Close()
	if err = j.read(source); err != nil {
		return report, err
	}
	if err = m.alone(ctx, base, len(j.project.Needed) > 0, step, func(limited context.Context) error { return j.install(limited, d, source, step) }); err != nil {
		return report, err
	}
	return packageReport{Count: j.project.Packages, Plugins: j.project.Plugins, Scripts: j.project.Scripts, Notices: j.notices}, nil
}

func (j *composerJob) read(source *os.File) error {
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

func (j *composerJob) install(ctx context.Context, d *tree.Draft, source *os.File, step func(string)) error {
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
		return j.why(r)
	}
	if err = os.RemoveAll(filepath.Join(app, j.result, vendorKeeper)); err != nil {
		return err
	}
	if err = j.collect(ctx, d); err != nil {
		return err
	}
	// The next deployment is only slower without them.
	_ = j.keep(ctx, inputs)
	return nil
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
func (j *composerJob) compose(ctx context.Context, c composerRun) (engine.PackageResult, error) {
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
	return j.run(ctx, packageStep{args: append([]string{"php", composerAt, "--no-ansi", "--no-interaction", "--no-scripts", "--no-plugins"}, c.args...), env: env, folders: folders, hosts: c.hosts, limit: c.limit})
}

// connected is compose with the network of its hosts.
func (j *composerJob) connected(ctx context.Context, c composerRun) (engine.PackageResult, error) {
	if c.secrets {
		if err := j.writeSecrets(); err != nil {
			return engine.PackageResult{}, err
		}
	}
	return j.online(ctx, c.hosts, func(ctx context.Context) (engine.PackageResult, error) { return j.compose(ctx, c) })
}

// why says why a run of Composer ended with an error.
func (j *composerJob) why(r engine.PackageResult) *composer.Refusal {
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
func (j *composerJob) platform(ctx context.Context) error {
	r, err := j.compose(ctx, composerRun{folder: "app", args: []string{"check-platform-reqs", "--lock", "--no-dev", "--format=json"}})
	if err != nil {
		return err
	}
	err = composer.Platform(r.Answer, r.Code)
	var f *composer.Refusal
	if errors.As(err, &f) {
		if f.Code == composer.Failed {
			why := j.why(r)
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
func (j *composerJob) harmful(ctx context.Context) error {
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
	r, err := j.connected(ctx, composerRun{folder: folder, cache: cache, args: composer.ListArgs, hosts: map[string][]netip.Addr{composer.ListHost: all}, policy: true, limit: packageList})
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
func (j *composerJob) download(ctx context.Context, inputs string) error {
	run := composerRun{folder: "app", write: true, args: []string{"install", "--no-dev", "--prefer-dist", "--no-autoloader", "--no-progress"}}
	if len(j.project.Needed) == 0 {
		// Every package comes from the project itself, or there is none.
		r, err := j.compose(ctx, run)
		if err == nil && r.Code != 0 {
			err = j.why(r)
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
		r, err := j.connected(ctx, run)
		if err != nil || r.Code == 0 {
			return err
		}
		f := j.why(r)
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
		if err = j.host.emptyResult(j.result); err != nil {
			return err
		}
	}
}

// need opens a host that packages come from, with its secret if it has one.
func (j *composerJob) need(ctx context.Context, host string) error {
	if err := j.look(ctx, host); err != nil {
		return err
	}
	_, _, err := j.saved(ctx, host)
	return err
}

func (j *composerJob) saved(ctx context.Context, host string) (packageAccess, bool, error) {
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

// writeSecrets writes auth.json into memory. Only the user of the container can
// read it, and the folder above is closed for that user on the server.
func (j *composerJob) writeSecrets() error {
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
