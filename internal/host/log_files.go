// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inventory"
)

// The access log and the error log of a site are files that Caddy writes. Caddy
// renames a full one, compresses it a moment later and then removes the
// original. A reader first opens all of them and then reads, so it has every
// line once whatever happens meanwhile.

const (
	// maxLogLine is longer than any address that Caddy accepts.
	maxLogLine = 2 << 20
	// maxLogFile is how much a compressed file may hold. A full one has 10 MiB.
	maxLogFile = 64 << 20
)

type logFile struct {
	*os.File
	name   string
	part   string // The time in the name of a full file. The one in use has none.
	size   int64
	newest time.Time // No line is newer.
	inode  uint64
}

type logFiles []logFile

func (l logFiles) close() {
	for _, f := range l {
		f.Close()
	}
}

// logOwner is the user that Caddy runs as. Only tests change it.
var logOwner = caddyUser

// openLog opens the files of one log, oldest first.
func (r *siteReader) openLog(l inventory.SiteLogs) (logFiles, error) {
	owner, err := logOwner()
	if err != nil {
		return nil, err
	}
	c, err := openAccessLogs(r.m.host.accessLogs(), owner, time.Time{})
	if c == nil || err != nil {
		return nil, err
	}
	defer c.dir.Close()
	return c.openLog(l)
}

func (c *logCleaner) openLog(l inventory.SiteLogs) (logFiles, error) {
	for range 10 {
		names, err := c.logNames(l)
		if err != nil {
			return nil, err
		}
		files, err := c.openNames(names)
		if err != nil {
			return nil, err
		}
		if files != nil || len(names) == 0 {
			if same, err := c.unchanged(l, files); same || err != nil {
				if err != nil {
					files.close()
				}
				return files, err
			}
			files.close()
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, errors.New("the files of this log change all the time")
}

// logNames lists the files of a log, oldest first. While Caddy compresses a
// file both forms are there, and only the original is complete.
func (c *logCleaner) logNames(l inventory.SiteLogs) ([]string, error) {
	all, err := c.names()
	if err != nil {
		return nil, err
	}
	part := func(name string) string { return accessLogName.FindStringSubmatch(name)[3] }
	names := slices.DeleteFunc(slices.Clone(all), func(name string) bool {
		p := accessLogName.FindStringSubmatch(name)
		original, packed := strings.CutSuffix(name, ".gz")
		return p[2] != l.SiteID || (p[1] != "") != l.Errors || packed && slices.Contains(all, original)
	})
	slices.SortFunc(names, func(a, b string) int {
		if a, b := part(a) == "", part(b) == ""; a != b {
			if a {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	return names, nil
}

// openNames returns nothing when a file has gone since it was listed.
func (c *logCleaner) openNames(names []string) (files logFiles, err error) {
	defer func() {
		if err != nil {
			files.close()
			files = nil
		}
	}()
	for _, name := range names {
		fd, e := unix.Openat(int(c.dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if errors.Is(e, unix.ENOENT) {
			files.close()
			return nil, nil
		}
		if e != nil {
			return files, e
		}
		f := logFile{File: os.NewFile(uintptr(fd), name), name: name, part: accessLogName.FindStringSubmatch(name)[3]}
		files = append(files, f)
		var st unix.Stat_t
		if e = unix.Fstat(fd, &st); e != nil {
			return files, e
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink > 1 || st.Uid != c.owner {
			return files, errors.New("unexpected access log file")
		}
		last := &files[len(files)-1]
		last.size, last.newest, last.inode = st.Size, time.Unix(st.Mtim.Unix()), uint64(st.Ino)
	}
	return files, nil
}

// unchanged reports that the folder still has exactly the files that are open.
func (c *logCleaner) unchanged(l inventory.SiteLogs, files logFiles) (bool, error) {
	names, err := c.logNames(l)
	if err != nil || len(names) != len(files) {
		return false, err
	}
	for i, name := range names {
		var st unix.Stat_t
		if err = unix.Fstatat(int(c.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		if err != nil || name != files[i].name || uint64(st.Ino) != files[i].inode {
			return false, err
		}
	}
	return true, nil
}

// left reports files of a log that is off.
func (r *siteReader) left(l inventory.SiteLogs) bool {
	dir, err := os.Open(r.m.host.accessLogs())
	if err != nil {
		return false
	}
	defer dir.Close()
	names, err := (&logCleaner{dir: dir}).logNames(l)
	return err == nil && len(names) > 0
}

// read gives each complete line. The end of the file in use may be half a line,
// which belongs to a later read.
func (f logFile) read(each func(line []byte, whole bool) error) error {
	var src io.Reader = io.NewSectionReader(f.File, 0, f.size)
	if strings.HasSuffix(f.name, ".gz") {
		z, err := gzip.NewReader(src)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", f.name, err)
		}
		defer z.Close()
		src = &limitedFile{z, maxLogFile}
	} else if f.part == "" {
		size, err := endOfLines(f.File, f.size)
		if err != nil {
			return err
		}
		src = io.NewSectionReader(f.File, 0, size)
	}
	return readLines(src, each)
}

// limitedFile fails where a compressed file holds more than it should. The end
// of a limit alone would look like the end of the file.
type limitedFile struct {
	src  io.Reader
	left int64
}

func (l *limitedFile) Read(b []byte) (int, error) {
	n, err := l.src.Read(b)
	if l.left -= int64(n); l.left < 0 {
		return 0, errors.New("a log file holds too much")
	}
	return n, err
}

// endOfLines is the size without half a line at the end.
func endOfLines(f io.ReaderAt, size int64) (int64, error) {
	buf := make([]byte, 64<<10)
	for size > 0 {
		n := min(size, int64(len(buf)))
		if _, err := f.ReadAt(buf[:n], size-n); err != nil && err != io.EOF {
			return 0, err
		}
		if at := bytes.LastIndexByte(buf[:n], '\n'); at >= 0 {
			return size - n + int64(at) + 1, nil
		}
		size -= n
	}
	return 0, nil
}

// readLines gives a line that is too long without its end. It is not whole.
func readLines(src io.Reader, each func(line []byte, whole bool) error) error {
	in := bufio.NewReaderSize(src, 256<<10)
	var buf []byte
	whole := true
	for {
		piece, err := in.ReadSlice('\n')
		line := piece
		if len(buf) > 0 || err == bufio.ErrBufferFull {
			if len(buf)+len(piece) > maxLogLine {
				whole = false
			} else {
				buf = append(buf, piece...)
			}
			line = buf
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && err != io.EOF {
			return fmt.Errorf("cannot read a log: %w", err)
		}
		if err == nil || len(line) > 0 {
			if e := each(bytes.TrimSuffix(line, []byte("\n")), whole); errors.Is(e, errFileEnd) {
				return nil
			} else if e != nil {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		buf, whole = buf[:0], true
	}
}

// caddyEntry is a line of Caddy, in what a page shows of it.
type caddyEntry struct {
	Level   string  `json:"level"`
	TS      float64 `json:"ts"`
	Logger  string  `json:"logger"`
	Msg     string  `json:"msg"`
	Error   string  `json:"error"`
	Name    string  `json:"identifier"`
	Request struct {
		RemoteIP string `json:"remote_ip"`
		ClientIP string `json:"client_ip"`
		Method   string `json:"method"`
		URI      string `json:"uri"`
	} `json:"request"`
	Duration float64 `json:"duration"`
	Size     int64   `json:"size"`
	Status   int     `json:"status"`
}

// entryOf reads a line in one of the two formats of an access log.
func entryOf(line []byte) (e caddyEntry, at time.Time, ok bool) {
	if m := consoleTime.Find(line); m != nil {
		stamp, _, _ := bytes.Cut(line, []byte{'\t'})
		at, err := time.Parse("2006/01/02 15:04:05.999999999", string(stamp))
		if err != nil {
			return e, at, false
		}
		_, fields, found := bytes.Cut(line, []byte("\t{"))
		return e, at, found && json.Unmarshal(append([]byte{'{'}, fields...), &e) == nil
	}
	if m := jsonTime.FindSubmatch(line); m != nil {
		err := json.Unmarshal(line, &e)
		if err != nil {
			seconds, _ := strconv.ParseInt(string(m[1]), 10, 64)
			return e, time.Unix(seconds, 0).UTC(), false
		}
		return e, caddyTime(e.TS), true
	}
	return e, at, false
}

func caddyTime(seconds float64) time.Time { return time.UnixMicro(int64(seconds * 1e6)).UTC() }

const unreadable = "[unreadable line]"

// errFileEnd says that the rest of a file is not wanted.
var errFileEnd = errors.New("no more lines wanted here")

var addressQuery = regexp.MustCompile(`\?[^\s"']*`)

// requests reads the access log or the error log of the site.
func (r *siteReader) requests(l inventory.SiteLogs) logSource {
	return func(ctx context.Context, w logWindow, emit func(logRow) error) error {
		files, err := r.openLog(l)
		if err != nil {
			return err
		}
		defer files.close()
		if w.done != nil {
			slices.Reverse(files)
		}
		for i, f := range files {
			if f.newest.Add(time.Second).Before(w.since) {
				continue
			}
			if newest := f.newest.Add(time.Second); w.done != nil && (w.done(newest) || i > 0 && w.late(newest)) {
				return nil
			}
			if err = r.requestLines(ctx, f, l.Errors, w, emit); err != nil {
				return err
			}
		}
		return nil
	}
}

func (r *siteReader) requestLines(ctx context.Context, f logFile, isErrors bool, w logWindow, emit func(logRow) error) error {
	source, last := requestSource(isErrors), time.Time{}
	return f.read(func(line []byte, whole bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The cleaner leaves spaces where old lines were.
		if len(bytes.TrimLeft(line, " ")) == 0 {
			return nil
		}
		// The time is enough to pass over the lines of other days.
		if when, ok := lineTime(line[:min(len(line), 64)]); ok {
			if when.Add(time.Second).Before(w.since) {
				return nil
			}
			if when.After(w.until.Add(time.Minute)) {
				return errFileEnd
			}
		}
		e, at, ok := entryOf(line)
		if at.IsZero() {
			at = last // It stays beside the line before it.
		}
		if last = at; at.Before(w.since) || !at.Before(w.until) {
			return nil
		}
		row := logRow{at: at, source: source, text: unreadable}
		if ok && whole {
			row.status, row.text = strconv.Itoa(e.Status), r.requestText(e, isErrors)
		}
		return emit(row)
	})
}

// requestText never has the query of an address. Caddy leaves it out already.
func (r *siteReader) requestText(e caddyEntry, isErrors bool) string {
	what := plain(e.Request.Method) + " " + r.hidePath(e.Request.URI)
	took := time.Duration(e.Duration * float64(time.Second)).Round(100 * time.Microsecond)
	if isErrors {
		return fmt.Sprintf("%s · %s · %s", what, r.hide(addressQuery.ReplaceAllString(e.Msg, "?")), took)
	}
	from := e.Request.ClientIP
	if from == "" {
		from = e.Request.RemoteIP
	}
	return fmt.Sprintf("%s %s · %d B · %s", plain(from), what, e.Size, took)
}
