// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/keelstead/keelstead/internal/installer"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// What every installer of packages has in common: one at a time on this server,
// in a locked container, with a work folder of a fixed size, a time limit, and a
// network that opens only the hosts it was given.

type packageJob struct {
	host    layout
	tools   packageTools
	docker  packageEngine
	in      packageRequest
	image   string // Its ID on this server.
	started time.Time
	open    map[string][]netip.Addr
	closed  map[string]error // Hosts that the installer may be able to do without.
	access  map[string]packageAccess
	notices []string
	// failed is the code for a run that ended with an error. result is the
	// folder of the project that gets the packages.
	failed, result string
}

func (m SiteManager) packageJob(in packageRequest, failed, result string) (*packageJob, error) {
	if uuid.Validate(in.Job) != nil || in.Site.ServerID == "" || in.Hosts == nil {
		return nil, errors.New("invalid request for packages")
	}
	return &packageJob{host: m.host, tools: m.tools.packages.real(), in: in, open: map[string][]netip.Addr{}, closed: map[string]error{}, access: map[string]packageAccess{}, failed: failed, result: result}, nil
}

// forget overwrites the secrets.
func (j *packageJob) forget() {
	for _, a := range j.access {
		clear(a.Secret)
	}
}

// packageCodes gives a refusal its code also as one of the agent. runtime is
// that of installer.Refusal.
func packageCodes(err error, runtime string) error {
	var r *installer.Refusal
	if errors.As(err, &r) {
		r.Runtime = runtime
		return errors.Join(agent.Refusal(r.Code), err)
	}
	return err
}

// alone waits for its turn, prepares the work folder and calls install. It
// removes everything of the run afterwards, whatever happened.
func (m SiteManager) alone(ctx context.Context, j *packageJob, network bool, step func(string), install func(context.Context) error) (err error) {
	connected, err := m.connect()
	if err != nil {
		return err
	}
	defer connected.Close()
	var ok bool
	if j.docker, ok = connected.(packageEngine); !ok {
		return errors.New("this server cannot install packages")
	}
	lock, err := lockFile(ctx, j.host.packageLock(), false)
	if err == nil && lock == nil {
		step("wait")
		lock, err = lockFile(ctx, j.host.packageLock(), true)
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	// An agent that was stopped can have left everything behind.
	if err = j.host.clearPackages(ctx, j.tools, j.docker, j.in.Site.ServerID); err != nil {
		return err
	}
	step("check")
	if network {
		if err = j.tools.ready(ctx, j.tools.nft); err != nil {
			return errors.Join(networkRefusal(), err)
		}
	}
	j.started = time.Now()
	limited, stop := context.WithDeadline(ctx, j.started.Add(j.tools.limit))
	defer stop()
	if err = j.pull(limited); err != nil {
		return err
	}
	defer func() {
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		err = errors.Join(err, j.host.clearPackages(done, j.tools, j.docker, j.in.Site.ServerID))
	}()
	if err = j.host.makeWorkFor(ctx, j.tools, j.result); err != nil {
		return err
	}
	if err = install(limited); err != nil {
		// The cause is the first thing that somebody has to know.
		if ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) && !errors.As(err, new(*installer.Refusal)) {
			err = j.late()
		}
	}
	return err
}

func (j *packageJob) late() *installer.Refusal {
	return &installer.Refusal{Code: installer.TimeLimit, What: "seconds", Limit: int64(j.tools.limit / time.Second), Measured: int64(time.Since(j.started) / time.Second)}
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

// disk names a limit instead of the error of a single file.
func (j *packageJob) disk(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return j.full()
	}
	return err
}

func (j *packageJob) full() *installer.Refusal {
	return &installer.Refusal{Code: installer.TooLarge, What: "folder", Limit: workBytes, Measured: workBytes}
}

// packageStep is one run of a program, with only what is named here.
type packageStep struct {
	args, env []string
	folders   []site.Mount
	hosts     map[string][]netip.Addr
	limit     time.Duration // Shorter than what is left.
}

// run starts the locked container for one step and waits for its end.
func (j *packageJob) run(ctx context.Context, s packageStep) (engine.PackageResult, error) {
	left := j.tools.limit - time.Since(j.started)
	if left < time.Second {
		return engine.PackageResult{}, j.late()
	}
	own := s.limit > 0 && s.limit < left
	if own {
		left = s.limit
	}
	r, err := j.docker.RunPackages(ctx, engine.PackageRun{
		Server: j.in.Site.ServerID, Job: j.in.Job, Image: j.in.Image.Image, ImageID: j.image,
		Args: s.args, Env: s.env, Folders: s.folders, WorkingDir: inApp, Hosts: s.hosts, Limit: left, Mask: j.secrets(),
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

func (j *packageJob) withOutput(f *installer.Refusal, r engine.PackageResult) *installer.Refusal {
	f.Output, f.Cut, f.Last = r.Output, r.Cut, installer.Last(r.Output, 12)
	return f
}

// online opens the network for one run, and closes it in every case.
func (j *packageJob) online(ctx context.Context, hosts map[string][]netip.Addr, use func(context.Context) (engine.PackageResult, error)) (r engine.PackageResult, err error) {
	var all []netip.Addr
	for _, h := range slices.Sorted(maps.Keys(hosts)) {
		all = append(all, hosts[h]...)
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
		if err != nil && !errors.As(err, new(*installer.Refusal)) {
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
	r, err = use(watched)
	end(nil)
	<-gone
	if why := context.Cause(watched); errors.As(why, new(*installer.Refusal)) {
		return r, why
	}
	if err == nil && r.Code != 0 {
		// It can have failed before anybody looked.
		err = look(ctx)
	}
	return r, err
}

// lookOthers looks for hosts that the installer may not need. Some are long gone, so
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

// collect reads the packages as the work of a stranger: the installer has written them, and
// nothing runs any more that could change it.
func (j *packageJob) collect(ctx context.Context, d *tree.Draft) error {
	packages, err := inspect.Open(filepath.Join(j.host.packageWork(), "app", j.result))
	if err != nil {
		return err
	}
	defer packages.Close()
	files, bytes := d.Size()
	err = walkTree(ctx, packages, j.result, func(e tree.Entry, _ *os.File) error {
		files++
		bytes += e.Bytes
		return nil
	})
	switch {
	case err != nil:
		return j.refused(err)
	case files > tree.MaxFiles:
		return &installer.Refusal{Code: installer.TooLarge, What: "files", Limit: tree.MaxFiles, Measured: int64(files)}
	case bytes > tree.MaxBytes:
		return &installer.Refusal{Code: installer.TooLarge, What: "bytes", Limit: tree.MaxBytes, Measured: bytes}
	}
	if err = j.host.packageSpace(ctx, j.host.treeRoot(), uint64(bytes)+uint64(files)*4096); err != nil {
		return err
	}
	secrets := j.secrets()
	err = walkTree(ctx, packages, j.result, func(e tree.Entry, f *os.File) error {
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
	return j.refused(err)
}

var errSecretFound = errors.New("an access secret is in the installed packages")

// refused turns what the draft or the walk says about an entry into a refusal.
func (j *packageJob) refused(err error) error {
	var file *os.PathError
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, errSecretFound):
		return &installer.Refusal{Code: j.failed, Reason: err.Error()}
	case errors.As(err, &file), errors.As(err, new(syscall.Errno)):
		return err
	}
	return &installer.Refusal{Code: installer.ArchiveRefused, Reason: err.Error()}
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
	return errors.Join(&installer.Refusal{Code: installer.DiskFull, What: "disk", Limit: int64(need + c.Reserve()), Measured: int64(c.Available)}, err)
}

func (l layout) removeSecrets() error {
	return os.RemoveAll(filepath.Join(l.packageMemory(), "secrets"))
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
