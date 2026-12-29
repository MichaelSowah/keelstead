// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
)

// Caddy writes the access logs and the error logs and removes a full file when
// it is too old. It does nothing for a file that never gets full, for a log that
// was turned off and for a site that is gone. That is done here. Both have the
// addresses of visitors, so nothing may stay longer than the site says.

// accessLogs is the folder of Caddy's package. Caddy itself writes there as
// the user caddy, so no name and no file in it can be trusted.
func (l layout) accessLogs() string {
	if l == production {
		return filepath.Dir(routing.AccessLog(""))
	}
	return filepath.Join(l.logs, "caddy")
}

// The first part says that it is an error log, and the last one is the time that
// Caddy adds to a full file.
var accessLogName = regexp.MustCompile(`^keelstead-(errors-)?([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})(-[0-9A-Za-z.:-]+)?\.log(?:\.gz)?$`)

// logCleaner works in one open folder. It never follows a link out of it.
type logCleaner struct {
	dir   *os.File
	owner uint32
	now   time.Time
}

func openAccessLogs(path string, owner uint32, now time.Time) (*logCleaner, error) {
	dir, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // No site ever had a log.
	}
	if err != nil {
		return nil, err
	}
	return &logCleaner{dir, owner, now}, nil
}

func (c *logCleaner) names() ([]string, error) {
	if _, err := c.dir.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	names, err := c.dir.Readdirnames(-1)
	return slices.DeleteFunc(names, func(n string) bool { return !accessLogName.MatchString(n) }), err
}

func (c *logCleaner) remove(name string) error {
	err := unix.Unlinkat(int(c.dir.Fd()), name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// removeOld deletes whole files: those of sites that are gone, those of a log
// that is off, and full ones, each when its newest line is too old. The file
// that Caddy writes to stays, because Caddy would go on writing to a deleted
// one. The caller holds the host lock, so no log is turned on meanwhile.
func (c *logCleaner) removeOld(sites []inventory.SiteLogs) error {
	names, err := c.names()
	for _, name := range names {
		part := accessLogName.FindStringSubmatch(name)
		at := slices.IndexFunc(sites, func(s inventory.SiteLogs) bool { return s.SiteID == part[2] && s.Errors == (part[1] != "") })
		if at >= 0 {
			if sites[at].Writing && part[3] == "" {
				continue
			}
			var st unix.Stat_t
			if e := unix.Fstatat(int(c.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); e != nil {
				if !errors.Is(e, unix.ENOENT) {
					err = errors.Join(err, e)
				}
				continue
			}
			if !time.Unix(st.Mtim.Unix()).Before(c.cutoff(sites[at])) {
				continue
			}
		}
		err = errors.Join(err, c.remove(name))
	}
	return err
}

func (c *logCleaner) cutoff(s inventory.SiteLogs) time.Time { return c.now.AddDate(0, 0, -s.Days) }

// removeSite deletes every log of a site that is removed for good.
func (c *logCleaner) removeSite(id string) error {
	names, err := c.names()
	for _, name := range names {
		if accessLogName.FindStringSubmatch(name)[2] == id {
			err = errors.Join(err, c.remove(name))
		}
	}
	return err
}

func siteLog(id string, errors bool) string {
	if errors {
		return routing.ErrorLog(id)
	}
	return routing.AccessLog(id)
}

// blankOld overwrites the old lines at the start of the file in use with
// spaces. Caddy has the file open and may write at any moment, so it can
// neither be replaced nor cut without losing a line. New lines only come at
// its end. The size stays, at most 10 MiB.
func (c *logCleaner) blankOld(s inventory.SiteLogs) error {
	name := filepath.Base(siteLog(s.SiteID, s.Errors))
	fd, err := unix.Openat(int(c.dir.Fd()), name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != c.owner {
		return errors.New("unexpected access log file")
	}
	start, end, err := oldLines(f, c.cutoff(s))
	if err != nil || start == end {
		return err
	}
	if err = blank(f, start, end); err != nil || s.Writing {
		return err
	}
	// The time of the last line says when the whole file goes.
	at := unix.NsecToTimeval(st.Mtim.Nano())
	return unix.Futimes(fd, []unix.Timeval{at, at})
}

// blank goes backwards. When the agent ends halfway, the start of the old
// lines is still there with its times, and the next run finds them again.
func blank(f *os.File, start, end int64) error {
	spaces := bytes.Repeat([]byte{' '}, 64<<10)
	if _, err := f.WriteAt([]byte{'\n'}, end-1); err != nil {
		return err
	}
	for end--; end > start; {
		n := min(end-start, int64(len(spaces)))
		if _, err := f.WriteAt(spaces[:n], end-n); err != nil {
			return err
		}
		end -= n
	}
	return f.Sync()
}

// Caddy writes the time first in both formats, in UTC. What a visitor sends
// comes after it.
var (
	jsonTime    = regexp.MustCompile(`^\{"level":"[a-z]+","ts":([0-9]{1,12})[.,]`)
	consoleTime = regexp.MustCompile(`^([0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2})[.\t]`)
)

func lineTime(head []byte) (time.Time, bool) {
	if m := jsonTime.FindSubmatch(head); m != nil {
		n, err := strconv.ParseInt(string(m[1]), 10, 64)
		return time.Unix(n, 0), err == nil
	}
	if m := consoleTime.FindSubmatch(head); m != nil {
		at, err := time.Parse("2006/01/02 15:04:05", string(m[1]))
		return at, err == nil
	}
	return time.Time{}, false
}

// oldLines finds the old lines before the first newer one. What an earlier run
// made blank is not part of it. A line without a time goes with an old one
// after it. Both numbers are the same when there is nothing to do.
func oldLines(f io.ReaderAt, cutoff time.Time) (start, end int64, err error) {
	const headSize = 64
	buf := make([]byte, 256<<10)
	var at int64
	found := false
	var head []byte
	for {
		n, e := f.ReadAt(buf, at)
		for rest := buf[:n]; len(rest) > 0; {
			line, more, whole := bytes.Cut(rest, []byte{'\n'})
			if left := headSize - len(head); left > 0 {
				head = append(head, line[:min(left, len(line))]...)
			}
			if !found && len(bytes.TrimLeft(line, " ")) > 0 {
				start, found = at, true
			}
			at += int64(len(line))
			if !whole {
				break // The next read has the rest of this line, or it is not yet written.
			}
			at++
			if when, ok := lineTime(head); ok {
				if !when.Before(cutoff) {
					return start, max(start, end), nil
				}
				end = at
			}
			head, rest = head[:0], more
		}
		if e == io.EOF {
			return start, max(start, end), nil
		}
		if e != nil {
			return 0, 0, e
		}
	}
}

func caddyUser() (uint32, error) {
	u, err := user.Lookup("caddy")
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseUint(u.Uid, 10, 32)
	return uint32(id), err
}

// cleanAccessLogs runs once. A change that is not finished has a log that no
// record names yet, so nothing is deleted beside one.
func (m SiteManager) cleanAccessLogs(ctx context.Context, owner uint32, now time.Time) error {
	c, err := openAccessLogs(m.host.accessLogs(), owner, now)
	if c == nil || err != nil {
		return err
	}
	defer c.dir.Close()
	if names, err := c.names(); err != nil || len(names) == 0 {
		return err
	}
	// A busy server comes first. The next hour is early enough.
	short, cancel := context.WithTimeout(asCaller(ctx, agentWriter), 5*time.Second)
	defer cancel()
	var sites []inventory.SiteLogs
	err = m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error {
		if ready, err := db.RoutingReady(); err != nil || !ready {
			return err
		}
		if err := requireSettled(db); err != nil {
			return err
		}
		var err error
		if sites, err = db.SiteLogs(); err != nil {
			return err
		}
		return c.removeOld(sites)
	})
	// This needs no lock, and must not hold up a deployment.
	for _, s := range sites {
		if ctx.Err() == nil {
			err = errors.Join(err, c.blankOld(s))
		}
	}
	return err
}

func (m SiteManager) keepAccessLogsShort(ctx context.Context, tick <-chan time.Time) {
	for now := time.Now(); ; {
		if owner, err := caddyUser(); err == nil {
			_ = m.cleanAccessLogs(ctx, owner, now)
		}
		select {
		case <-ctx.Done():
			return
		case now = <-tick:
		}
	}
}

// forgetAccessLogs removes the logs of a site that is removed for good.
func (l layout) forgetAccessLogs(site string) error {
	c, err := openAccessLogs(l.accessLogs(), 0, time.Time{})
	if c == nil || err != nil {
		return err
	}
	defer c.dir.Close()
	return c.removeSite(site)
}
