// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Caddy has one log for the whole server, in the journal. A page shows only the
// lines that name this site and no other one. The terminal has all of them.

// openJournal reads the lines of Caddy between two times. Only tests change it.
var openJournal = func(ctx context.Context, since, until time.Time, newestFirst bool) (io.ReadCloser, error) {
	args := []string{"--unit=caddy.service", "--output=json", "--output-fields=MESSAGE", "--no-pager", "--quiet",
		// The option counts in seconds. The reader looks at the exact time.
		"--until=@" + strconv.FormatInt(until.Unix()+1, 10)}
	if !since.IsZero() {
		args = append(args, "--since=@"+strconv.FormatInt(since.Unix(), 10))
	}
	if newestFirst {
		args = append(args, "--reverse")
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/", "LANG=C"}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return &journal{out, cmd, cancel, false}, nil
}

type journal struct {
	out    io.Reader
	cmd    *exec.Cmd
	cancel context.CancelFunc
	waited bool
}

// Read fails at the end when the program did, because lines are missing then.
func (j *journal) Read(b []byte) (int, error) {
	n, err := j.out.Read(b)
	if err == io.EOF && !j.waited {
		j.waited = true
		if e := j.cmd.Wait(); e != nil {
			return n, fmt.Errorf("cannot read the journal: %w", e)
		}
	}
	return n, err
}

func (j *journal) Close() error {
	j.cancel()
	if !j.waited {
		j.waited = true
		_ = j.cmd.Wait()
	}
	return nil
}

// siteNames finds the sites that a line names.
type siteNames struct {
	id  string
	own [][]byte // To pass over most lines quickly.
	of  map[string]string
}

func namesOf(id string, sites []site.Site) siteNames {
	n := siteNames{id: id, own: [][]byte{[]byte(id)}, of: map[string]string{}}
	for _, s := range sites {
		for _, name := range ownNames(s) {
			name = strings.ToLower(name)
			n.of[name] = s.ID
			if s.ID == id {
				n.own = append(n.own, []byte(name))
			}
		}
	}
	return n
}

var (
	hostToken = regexp.MustCompile(`[a-z0-9_-]+(?:\.[a-z0-9_-]+)+`)
	idToken   = regexp.MustCompile(`[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
)

// only reports that a text names this site and no other one. A name counts for
// this site only where it stands alone. For another site it is enough that a
// longer word begins with its name, such as a file name.
func (n siteNames) only(text string) bool {
	text = strings.ToLower(text)
	found := false
	for _, id := range idToken.FindAllString(text, -1) {
		if id != n.id {
			return false
		}
		found = true
	}
	for _, at := range hostToken.FindAllStringIndex(text, -1) {
		word := strings.TrimPrefix(text[at[0]:at[1]], "_acme-challenge.")
		if at[0] > 1 && text[at[0]-2:at[0]] == "*." {
			continue // A name for many hosts is none of a site.
		}
		if owner, ok := n.of[word]; ok {
			if owner != n.id {
				return false
			}
			found = true
			continue
		}
		for end := strings.LastIndexByte(word, '.'); end > 0; end = strings.LastIndexByte(word[:end], '.') {
			if owner, ok := n.of[word[:end]]; ok {
				if owner != n.id {
					return false
				}
				break
			}
		}
	}
	return found
}

func (r *siteReader) caddy(ctx context.Context, w logWindow, emit func(logRow) error) error {
	in, err := openJournal(ctx, w.since, w.until, w.done != nil)
	if err != nil {
		return err
	}
	defer in.Close()
	from := w.since
	if made := r.made(); made.After(from) {
		from = made
	}
	seen := 0
	return readLines(in, func(line []byte, whole bool) error {
		seen++
		lower := bytes.ToLower(line)
		named := slices.ContainsFunc(r.names.own, func(name []byte) bool { return bytes.Contains(lower, name) })
		if !whole || !named && (w.done == nil || seen%512 != 0) {
			return nil
		}
		record, at, err := journalRecord(line)
		if err != nil {
			return err
		}
		if w.done != nil && (w.done(at) || w.late(at)) {
			return errFileEnd
		}
		if !named {
			return nil
		}
		var e caddyEntry
		if at.Before(from) || !at.Before(w.until) || !r.names.only(record) || json.Unmarshal([]byte(record), &e) != nil {
			return nil
		}
		return emit(logRow{at, management.CaddyLogs, strings.ToUpper(plain(e.Level)), r.caddyText(e)})
	})
}

// journalRecord has no message when it is no text. The journal then has it as
// numbers.
func journalRecord(line []byte) (message string, at time.Time, err error) {
	var record struct {
		At      string          `json:"__REALTIME_TIMESTAMP"`
		Message json.RawMessage `json:"MESSAGE"`
	}
	if err = json.Unmarshal(line, &record); err != nil {
		return "", at, errors.New("the journal has a line that cannot be read")
	}
	micros, err := strconv.ParseInt(record.At, 10, 64)
	if err != nil {
		return "", at, errors.New("the journal has a line without a time")
	}
	_ = json.Unmarshal(record.Message, &message)
	return message, time.UnixMicro(micros).UTC(), nil
}

// caddyStart is the time of the oldest line of Caddy that this site could have.
// Looking for one that names it could mean to read the whole journal.
func (r *siteReader) caddyStart(ctx context.Context, now time.Time) (time.Time, error) {
	in, err := openJournal(ctx, time.Time{}, now, false)
	if err != nil {
		return now, err
	}
	defer in.Close()
	first := now
	err = readLines(in, func(line []byte, _ bool) error {
		if _, first, err = journalRecord(line); err != nil {
			return err
		}
		return errFileEnd
	})
	if made := r.made(); made.After(first) {
		first = made
	}
	return first, err
}

// made is when the site was made. A name may have belonged to another one
// before.
func (r *siteReader) made() time.Time {
	at, _ := time.Parse(time.DateTime, r.site.CreatedAt)
	return at
}

// caddyText leaves out every other field of the line. The headers and the
// address of a request are among them. The name says which certificate is meant.
func (r *siteReader) caddyText(e caddyEntry) string {
	parts := slices.DeleteFunc([]string{e.Logger, e.Msg, e.Name, e.Error}, func(s string) bool { return s == "" })
	return r.hide(addressQuery.ReplaceAllString(strings.Join(parts, " · "), "?"))
}
