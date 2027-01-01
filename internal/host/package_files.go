// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

const (
	workBytes = 1 << 30
	// workFiles is above the limit of a project, so that this one is met first.
	workFiles      = 2 * tree.MaxFiles
	keptBytes      = 500 << 20
	keptDownloads  = "packages"
	programMaximum = 16 << 20
)

func (l layout) packageLock() string   { return filepath.Join(l.data, "packages.lock") }
func (l layout) packageMemory() string { return filepath.Join(l.run, "packages") }
func (l layout) packageHome() string   { return filepath.Join(filepath.Dir(l.sites), "packages") }
func (l layout) packageWork() string   { return filepath.Join(l.packageHome(), "work") }

// packageProgram holds a program that the kernel has to start. It does not do so
// from the folder in memory.
func (l layout) packageProgram() string { return filepath.Join(l.packageHome(), "program") }
func (l layout) packageImage() string   { return filepath.Join(l.packageHome(), "work.img") }

func closedFolder(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return private(dir, true)
}

// mountWork makes a file system in a file. The kernel ends a write at its end,
// which neither a quota nor a watcher does on every server. Memory would count
// against the limit of the container.
func mountWork(ctx context.Context, file, dir string) error {
	run := func(name string, args ...string) (string, error) {
		cmd := helper.Command(ctx, name, args...)
		cmd.Env = environment
		out, err := cmd.CombinedOutput()
		if err != nil {
			err = errors.Join(fmt.Errorf("cannot make the work folder for Composer: %s", composer.Last(string(out), 3)), ctx.Err())
		}
		return strings.TrimSpace(string(out)), err
	}
	if _, err := run("/usr/sbin/mkfs.ext4", "-q", "-F", "-m", "0", "-N", fmt.Sprint(workFiles), "-O", "^has_journal", file); err != nil {
		return err
	}
	if _, err := run("/usr/bin/mount", "-t", "ext4", "-o", "loop,nodev,nosuid,noexec", file, dir); err != nil {
		return err
	}
	// Otherwise the kernel keeps what is written twice, both times on the
	// account of the container, and ends a large installation for its memory.
	// A disk that cannot do this only loses that.
	if device, err := run("/usr/sbin/losetup", "--noheadings", "--output", "NAME", "--associated", file); err == nil && strings.HasPrefix(device, "/dev/loop") {
		_, _ = run("/usr/sbin/losetup", "--direct-io=on", device)
	}
	return ctx.Err()
}

func mounted(dir string) (bool, error) {
	var st, above unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return false, err
	}
	err := unix.Lstat(filepath.Dir(dir), &above)
	return st.Dev != above.Dev, err
}

func (l layout) unmountWork(ctx context.Context) error {
	for try := 0; ; try++ {
		on, err := mounted(l.packageWork())
		if err != nil || !on {
			return err
		}
		if try == 20 {
			return errors.New("cannot unmount the work folder of Composer; run keelstead site reconcile")
		}
		cmd := helper.Command(ctx, "/usr/bin/umount", l.packageWork())
		cmd.Env = environment
		if cmd.Run() != nil {
			// Docker can need a moment to let go of it.
			if err = sleep(ctx, 250*time.Millisecond); err != nil {
				return err
			}
		}
	}
}

func (l layout) makeWork(ctx context.Context, t packageTools) error {
	return l.makeWorkFor(ctx, t, "vendor")
}

// makeWorkFor makes the work folder with an empty folder for the packages.
func (l layout) makeWorkFor(ctx context.Context, t packageTools, result string) error {
	if err := closedFolder(l.packageHome()); err != nil {
		return err
	}
	if err := l.packageSpace(ctx, l.packageHome(), workBytes); err != nil {
		return err
	}
	f, err := os.OpenFile(l.packageImage(), os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	work := l.packageWork()
	if err = errors.Join(f.Truncate(workBytes), f.Close(), os.Mkdir(work, 0700)); err != nil {
		return err
	}
	if err = t.mount(ctx, l.packageImage(), work); err != nil {
		return err
	}
	// Only the folder for the packages belongs to the container.
	app, cache := filepath.Join(work, "app"), filepath.Join(work, "cache")
	if err = errors.Join(os.Mkdir(app, 0755), os.Chmod(app, 0755), os.Mkdir(cache, 0700)); err != nil {
		return err
	}
	return errors.Join(os.Lchown(cache, siteUser, siteGroup), l.emptyResult(result))
}

// vendorKeeper makes sure that vendor is never empty. After a failure Composer
// removes empty folders, cannot remove this one, and would hide the cause.
const vendorKeeper = ".keelstead"

func (l layout) emptyResult(name string) error {
	dir := filepath.Join(l.packageWork(), "app", name)
	return errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0755), os.Chmod(dir, 0755), os.Lchown(dir, siteUser, siteGroup), os.WriteFile(filepath.Join(dir, vendorKeeper), nil, 0600))
}

// clearPackages removes everything of a run. The file of the work folder goes
// last, and only if all else is gone: it tells sweepPackages that there is work.
func (l layout) clearPackages(ctx context.Context, t packageTools, docker packageEngine, server string) error {
	err := errors.Join(docker.SweepPackages(ctx, server), os.RemoveAll(l.packageMemory()), os.RemoveAll(l.packageProgram()))
	if e := closePackages(ctx, t.nft); e != nil && t.ready(ctx, t.nft) == nil {
		err = errors.Join(err, e)
	}
	if e := l.unmountWork(ctx); e != nil {
		return errors.Join(err, e)
	}
	if err = errors.Join(err, os.RemoveAll(l.packageWork())); err != nil {
		return err
	}
	if err = os.Remove(l.packageImage()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// sweepPackages removes what a stopped agent left of a run of Composer.
func (m SiteManager) sweepPackages(ctx context.Context, h inventory.Server) error {
	if _, err := os.Lstat(m.host.packageImage()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	lock, err := lockFile(ctx, m.host.packageLock(), false)
	if err != nil || lock == nil {
		// Without the lock, another process is at work.
		return err
	}
	defer lock.Close()
	connected, err := m.connect()
	if err != nil {
		return err
	}
	defer connected.Close()
	docker, ok := connected.(packageEngine)
	if !ok {
		return errors.New("this server cannot run Composer")
	}
	return m.host.clearPackages(ctx, m.tools.packages.real(), docker, h.ID)
}

// sweepPackagesAtStart does so when the agent starts, and again until it succeeds:
// Docker may not answer yet. A new run clears up for itself.
func (m SiteManager) sweepPackagesAtStart(ctx context.Context) {
	for {
		if _, err := os.Lstat(m.host.packageImage()); errors.Is(err, os.ErrNotExist) {
			return
		}
		var h inventory.Server
		err := m.inventoryContext(ctx, false, func(_ *inventory.Store, server inventory.Server) error {
			h = server
			return nil
		})
		if err == nil {
			err = m.sweepPackages(ctx, h)
		}
		if err == nil || sleep(ctx, m.tools.packages.real().again) != nil {
			return
		}
	}
}

// composerProgram reads the Composer of this server, if it is the one that
// belongs to this release and only root can change it.
func composerProgram(file string) ([]byte, error) {
	return bundledProgram(file, programMaximum, composer.Program.SHA256, "Composer "+composer.Program.Version)
}

func bundledProgram(file string, limit int64, sum, name string) ([]byte, error) {
	f, err := inspect.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !i.Mode().IsRegular() || i.Mode().Perm()&0022 != 0 || int(i.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, fmt.Errorf("unexpected owner, type or permissions at %s", file)
	}
	data, err := inspect.ReadFile(f, limit)
	if err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) != sum {
		err = fmt.Errorf("%s is not %s", file, name)
	}
	return data, err
}

const programMissing = "the Composer program of this server is missing or was changed; install composer.phar of this Keelstead release again"

// uvHealth looks at the program alone. Its network rules are those of Composer,
// see composerHealth.
func uvHealth(file string) Check {
	_, err := pythonProgram(file)
	if err != nil {
		err = fmt.Errorf("%w; %s: %v", ErrPackageWarning, pythonMissing, err)
	}
	return Check{"uv for Python projects", err}
}

const (
	wordpressProgramPath = "/usr/local/lib/keelstead/wp-cli.phar"
	wordpressMissing     = "the program that manages WordPress is missing or was changed; install wp-cli.phar of this Keelstead release again"
)

// wordpressProgram returns WP-CLI if the installed file is the one of this release.
func wordpressProgram(file string) ([]byte, error) {
	return bundledProgram(file, programMaximum, wordpress.Program.SHA256, "WP-CLI "+wordpress.Program.Version)
}

func wordpressHealth(file string) Check {
	_, err := wordpressProgram(file)
	if err != nil {
		err = fmt.Errorf("%w; %s: %v", ErrPackageWarning, wordpressMissing, err)
	}
	return Check{"WP-CLI for WordPress sites", err}
}

func composerHealth() Check {
	_, err := composerProgram(programPath)
	if err != nil {
		err = fmt.Errorf("%w; %s: %v", ErrPackageWarning, programMissing, err)
	} else {
		err = productionNetwork.packagesReady(context.Background(), nft)
	}
	return Check{"Composer for PHP projects", err}
}

// verifiedProgram copies Composer into memory after it was checked. Containers
// get this copy, so nobody can change the program between check and use.
func (l layout) verifiedProgram(file string) error {
	data, err := composerProgram(file)
	if err != nil {
		return errors.Join(&composer.Refusal{Code: composer.Failed, Reason: programMissing}, err)
	}
	if err = errors.Join(closedFolder(l.run), closedFolder(l.packageMemory())); err != nil {
		return err
	}
	dir := filepath.Join(l.packageMemory(), "program")
	copied := filepath.Join(dir, "composer.phar")
	return errors.Join(os.Mkdir(dir, 0755), os.Chmod(dir, 0755), os.WriteFile(copied, data, 0444), os.Chmod(copied, 0444))
}

// walkTree reads a folder that somebody else has written. It follows no link and
// opens no special file. Each file is open while each looks at it.
func walkTree(ctx context.Context, dir *os.File, at string, each func(tree.Entry, *os.File) error) error {
	return walkWith(ctx, inspect.Child, dir, at, each)
}

func walkWith(ctx context.Context, open func(*os.File, string) (*os.File, error), dir *os.File, at string, each func(tree.Entry, *os.File) error) error {
	// It may have been read before.
	if _, err := dir.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		e := tree.Entry{Path: path.Join(at, entry.Name())}
		if err = tree.ValidName(e.Path); err != nil {
			return err
		}
		if err = walkEntry(ctx, open, dir, entry.Name(), e, each); err != nil {
			return err
		}
	}
	return nil
}

func walkEntry(ctx context.Context, open func(*os.File, string) (*os.File, error), dir *os.File, name string, e tree.Entry, each func(tree.Entry, *os.File) error) error {
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		target := make([]byte, 1025)
		n, err := unix.Readlinkat(int(dir.Fd()), name, target)
		if err != nil {
			return err
		}
		e.Kind, e.Target = tree.Link, string(target[:n])
		return each(e, nil)
	}
	f, err := open(dir, name)
	if err != nil {
		return fmt.Errorf("%q: %w", e.Path, err)
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return err
	}
	if i.IsDir() {
		e.Kind = tree.Folder
		if err = each(e, nil); err != nil {
			return err
		}
		return walkWith(ctx, open, f, e.Path, each)
	}
	e.Bytes, e.Executable = i.Size(), i.Mode()&0111 != 0
	return each(e, f)
}

// packageCopy copies parts of the project into the work folder, for root to own
// and for the container to read.
type packageCopy struct {
	ctx  context.Context
	to   string
	seen map[string]string // What was copied, with a digest of each.
}

// notForComposer stays outside: it is large, or can hold a secret.
var notForComposer = []string{"vendor", "node_modules", ".git", "auth.json"}

// path copies one file or folder and the folders above it.
func (c *packageCopy) path(source *os.File, name string) error {
	dir, at := source, ""
	for {
		first, rest, more := strings.Cut(name, "/")
		at = path.Join(at, first)
		if !more {
			err := walkEntry(c.ctx, inspect.Child, dir, first, tree.Entry{Path: at}, c.put)
			if errors.Is(err, os.ErrNotExist) {
				err = &composer.Refusal{Code: composer.Failed, Reason: at + " is not in the project, but composer.lock needs it"}
			}
			return err
		}
		next, err := inspect.Child(dir, first)
		if err != nil {
			return &composer.Refusal{Code: composer.Failed, Reason: "composer.lock needs the folder " + at + ", which is not in the project or is a link"}
		}
		defer next.Close()
		if err = c.put(tree.Entry{Path: at, Kind: tree.Folder}, nil); err != nil {
			return err
		}
		dir, name = next, rest
	}
}

func (c *packageCopy) rest(source *os.File) error {
	entries, err := source.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if slices.Contains(notForComposer, e.Name()) {
			continue
		}
		if err = walkEntry(c.ctx, inspect.Child, source, e.Name(), tree.Entry{Path: e.Name()}, c.put); err != nil {
			return err
		}
	}
	return nil
}

func (c *packageCopy) put(e tree.Entry, f *os.File) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if _, ok := c.seen[e.Path]; ok {
		return nil
	}
	if c.seen == nil {
		c.seen = map[string]string{}
	}
	to := filepath.Join(c.to, filepath.FromSlash(e.Path))
	c.seen[e.Path] = fmt.Sprintf("%v %v %q", e.Kind, e.Executable, e.Target)
	switch e.Kind {
	case tree.Folder:
		return errors.Join(os.Mkdir(to, 0755), os.Chmod(to, 0755))
	case tree.Link:
		return os.Symlink(e.Target, to)
	}
	perm := os.FileMode(0644)
	if e.Executable {
		perm = 0755
	}
	sum := sha256.New()
	if _, err := copyNew(to, perm, f, sum); err != nil {
		return err
	}
	c.seen[e.Path] += hex.EncodeToString(sum.Sum(nil))
	return nil
}

// digest names exactly what was copied until now, and more.
func (c *packageCopy) digest(more ...string) string {
	data, _ := json.Marshal([]any{c.seen, more})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func copyNew(name string, perm os.FileMode, src io.Reader, also ...io.Writer) (int64, error) {
	out, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(io.MultiWriter(append([]io.Writer{out}, also...)...), src)
	return n, errors.Join(err, out.Chmod(perm), out.Close())
}

// finder looks for secrets in what is written to it.
type finder struct {
	secrets []string
	rest    []byte
	found   bool
}

func (f *finder) Write(p []byte) (int, error) {
	if f.found || len(f.secrets) == 0 {
		return len(p), nil
	}
	longest := 0
	f.rest = append(f.rest, p...)
	for _, s := range f.secrets {
		longest = max(longest, len(s))
		if len(s) >= composer.MinSecret && bytes.Contains(f.rest, []byte(s)) {
			f.found = true
		}
	}
	// The end can be the start of one.
	f.rest = append(f.rest[:0], f.rest[max(0, len(f.rest)-longest+1):]...)
	return len(p), nil
}

// keptList says where the kept downloads of a site come from. Composer checks a
// download only against composer.lock, and for packages from GitHub there is no
// checksum in it. So a kept file is used again only
//
//   - if everything that the run sees is the same as when it was saved: then
//     the same packages are trusted as before, or
//   - if the new composer.lock has its checksum.
//
// So what a bad package did to the downloads ends when it leaves the project.
type keptList struct {
	Inputs string     `json:"inputs"`
	Files  []keptFile `json:"files"`
}

type keptFile struct {
	// Path is that in Composer's folder: vendor/name/sha1-of-the-address.zip.
	Path   string `json:"path"`
	SHA1   string `json:"sha1"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

var (
	keptPath = regexp.MustCompile(`^([a-z0-9_.-]+/[a-z0-9_.-]+)/[0-9a-f]{40}\.[a-z0-9]{1,8}$`)
	keptName = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (k keptFile) valid() bool {
	return keptPath.MatchString(k.Path) && tree.ValidName(k.Path) == nil && keptName.MatchString(k.SHA256) && k.Bytes >= 0 && k.Bytes <= keptBytes
}

func readKept(dir string) (l keptList) {
	data, err := inspect.Read(filepath.Join(dir, "list.json"), 16<<20)
	if err != nil || json.Unmarshal(data, &l) != nil {
		return keptList{}
	}
	return l
}

// useKept gives the run copies of the kept downloads that it may use. Each is
// checked while it is copied. Without them Composer only takes longer.
func (j *composerJob) useKept(ctx context.Context, inputs string) error {
	files := filepath.Join(j.host.packageWork(), "cache", "files")
	made := func(dir string) error {
		if err := os.Mkdir(dir, 0700); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil
			}
			return err
		}
		return os.Lchown(dir, siteUser, siteGroup)
	}
	if err := made(files); err != nil {
		return err
	}
	store, err := j.host.siteStore(j.in.Site, keptDownloads)
	if err != nil {
		return nil
	}
	l := readKept(store)
	for _, k := range l.Files {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !k.valid() {
			continue
		}
		name := keptPath.FindStringSubmatch(k.Path)[1]
		known := slices.Contains(j.project.Checksums[name], k.SHA1)
		if l.Inputs != inputs && !known {
			continue
		}
		src, err := inspect.Open(filepath.Join(store, k.SHA256))
		if err != nil {
			continue
		}
		to := filepath.Join(files, filepath.FromSlash(k.Path))
		if err = errors.Join(made(filepath.Dir(filepath.Dir(to))), made(filepath.Dir(to))); err != nil {
			src.Close()
			return err
		}
		all, one := sha256.New(), sha1.New()
		_, err = copyNew(to, 0600, src, all, one)
		src.Close()
		if err != nil {
			return err
		}
		if !sums(k, all, one) {
			if err = os.Remove(to); err != nil {
				return err
			}
			continue
		}
		if err = os.Lchown(to, siteUser, siteGroup); err != nil {
			return err
		}
	}
	return nil
}

func sums(k keptFile, all, one hash.Hash) bool {
	return hex.EncodeToString(all.Sum(nil)) == k.SHA256 && hex.EncodeToString(one.Sum(nil)) == k.SHA1
}

// keep saves the downloads of a run that was good to the end, for this site
// alone. They replace those before.
func (j *composerJob) keep(ctx context.Context, inputs string) error {
	files, err := inspect.Open(filepath.Join(j.host.packageWork(), "cache", "files"))
	if err != nil {
		return err
	}
	defer files.Close()
	store, err := j.host.siteStore(j.in.Site, keptDownloads)
	if err != nil {
		return err
	}
	if err = j.host.packageSpace(ctx, store, keptBytes); err != nil {
		return err
	}
	secrets, total := j.secrets(), int64(0)
	next := keptList{Inputs: inputs}
	err = walkTree(ctx, files, "", func(e tree.Entry, f *os.File) error {
		if f == nil || !keptPath.MatchString(e.Path) || e.Bytes > keptBytes-total || holds(e.Path, secrets) {
			return nil
		}
		tmp := filepath.Join(store, "new")
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		all, one, find := sha256.New(), sha1.New(), &finder{secrets: secrets}
		n, err := copyNew(tmp, 0600, io.LimitReader(f, e.Bytes), all, one, find)
		if err != nil {
			return err
		}
		if find.found {
			return os.Remove(tmp)
		}
		k := keptFile{e.Path, hex.EncodeToString(one.Sum(nil)), hex.EncodeToString(all.Sum(nil)), n}
		total += n
		next.Files = append(next.Files, k)
		return os.Rename(tmp, filepath.Join(store, k.SHA256))
	})
	if err != nil {
		return err
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	tmp := filepath.Join(store, "list.new")
	if err = errors.Join(os.RemoveAll(tmp), os.WriteFile(tmp, data, 0600)); err != nil {
		return err
	}
	if err = os.Rename(tmp, filepath.Join(store, "list.json")); err != nil {
		return err
	}
	entries, err := os.ReadDir(store)
	for _, e := range entries {
		if e.Name() != "list.json" && !slices.ContainsFunc(next.Files, func(k keptFile) bool { return k.SHA256 == e.Name() }) {
			err = errors.Join(err, os.RemoveAll(filepath.Join(store, e.Name())))
		}
	}
	return err
}
