// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package sftp runs the second SSH service of this server. It only moves files,
// has its own settings and identity, and knows nobody but the SFTP accounts of
// the sites. It never reads or changes a setting of the normal SSH service.
//
//	/etc/keelstead-sftp/             settings, identity, and keys/<account>
//	/run/keelstead-sftp/<account>/   all that this account sees
//
// Each account is a user of the system with a locked password, no shell and an
// empty home of root. The folders of the site are shown to it with its own
// number, so nothing else on the server belongs to it.
package sftp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	Port = 2222
	Unit = "keelstead-sftp.service"
	// Names of accounts, as in the inventory.
	longest = 32
)

// Refusal is a reason that the page can explain.
type Refusal string

func (r Refusal) Error() string { return texts[r] }

const (
	// NameTaken is a user or group of the server that is not this account.
	NameTaken Refusal = "username_taken"
	// PortTaken is another program at port 2222.
	PortTaken Refusal = "sftp_port_taken"
	// Missing is a server without OpenSSH, or without the unit of the service.
	Missing Refusal = "sftp_missing"
	// Failed is a service that does not start.
	Failed Refusal = "sftp_failed"
)

var texts = map[Refusal]string{
	NameTaken: "this username already exists on the server",
	PortTaken: "another program uses port 2222",
	Missing:   "the SSH server program or the unit " + Unit + " is not installed",
	Failed:    "the SFTP service does not start. See journalctl -u " + Unit,
}

// Share is a folder of the site and where the account sees it, as /uploads.
type Share struct {
	Path string
	Dir  *os.File
	// Owner is the number that the files have on the disk.
	Owner int
}

// Account is what the system must have for one account. Without a number it has
// no user yet. An account that is off keeps its user and nothing else.
type Account struct {
	Name, Site string
	UID        int
	Key, Home  string
	On         bool
	Shares     []Share
}

func (a Account) mark() string { return marked + a.Site }

// marked starts the comment of every user that belongs to this program. A user
// without it is never changed or deleted.
const marked = "Keelstead SFTP of site "

// The settings are the same whatever the accounts are, so the service never
// starts again for one of them, and a change interrupts nobody else. Who has no
// file in keys/ cannot sign in. .home leads to the folder where an account starts.
func settings(etc, run string) string {
	return fmt.Sprintf(`# Keelstead writes this file. Changes are lost.
Port %d
HostKey %s/host_key
PidFile none
AuthorizedKeysFile %s/keys/%%u
AuthenticationMethods publickey
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
PermitRootLogin no
PermitEmptyPasswords no
RequiredRSASize 2048
ChrootDirectory %s/%%u
ForceCommand internal-sftp -d /.home -u 0027 -P symlink,hardlink
Subsystem sftp internal-sftp
DisableForwarding yes
PermitTTY no
PermitUserRC no
PermitUserEnvironment no
PrintMotd no
PrintLastLog no
VersionAddendum none
DebianBanner no
LogLevel INFO
LoginGraceTime 20
MaxAuthTries 6
MaxStartups 20:30:60
PerSourceMaxStartups 10
MaxSessions 4
ClientAliveInterval 60
ClientAliveCountMax 3
ChannelTimeout session:*=30m
UnusedConnectionTimeout 2m
`, Port, etc, etc, run)
}

var accepted = regexp.MustCompile(`^([0-9]{1,12})(?:\.[0-9]+)? [^ ]+ sshd\[[0-9]+\]: Accepted publickey for ([a-z][a-z0-9_-]{0,31}) from `)

// logins reads the journal of the service in the form short-unix.
func logins(text string) map[string]time.Time {
	out := map[string]time.Time{}
	lines := bufio.NewScanner(strings.NewReader(text))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if m := accepted.FindStringSubmatch(lines.Text()); m != nil {
			if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && time.Unix(n, 0).After(out[m[2]]) {
				out[m[2]] = time.Unix(n, 0).UTC()
			}
		}
	}
	return out
}

// person is a line of the list of users.
type person struct {
	name, comment, home, shell string
	uid, gid                   int
}

func people(text string) (out []person) {
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), ":")
		if len(f) != 7 {
			continue
		}
		uid, e1 := strconv.Atoi(f[2])
		gid, e2 := strconv.Atoi(f[3])
		if e1 == nil && e2 == nil {
			out = append(out, person{f[0], f[4], f[5], f[6], uid, gid})
		}
	}
	return
}

// The numbers of the accounts. No program of Ubuntu gives them away: normal
// users end at 60000, those of systemd at 65519, and the ranges for containers
// begin at 100000.
const (
	firstNumber = 70000
	lastNumber  = 79999
)

// inRanges reports a number that /etc/subuid or /etc/subgid gives to somebody.
func inRanges(text string, n int) bool {
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 3 {
			continue
		}
		from, e1 := strconv.Atoi(f[1])
		count, e2 := strconv.Atoi(f[2])
		if e1 == nil && e2 == nil && n >= from && n-from < count {
			return true
		}
	}
	return false
}

// titled reports a process of the service that serves this account: the one of
// root that watches the connection, and the one that has the rights of the
// account. Before the login the title already has the name.
func titled(cmdline []byte, name string) bool {
	title := strings.TrimRight(string(cmdline), "\x00 ")
	// OpenSSH 9.8 and later have the second name.
	rest, ok := strings.CutPrefix(title, "sshd: "+name)
	if !ok {
		rest, ok = strings.CutPrefix(title, "sshd-session: "+name)
	}
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == '@')
}

// Problem returns the reason of an error for the page, or empty.
func Problem(err error) string {
	var r Refusal
	if errors.As(err, &r) {
		return string(r)
	}
	if err != nil {
		return string(Failed)
	}
	return ""
}

// Service is what the agent needs of this package. Only tests have another one.
type Service interface {
	// Lock lets one program at a time change what follows.
	Lock(context.Context) (func(), error)
	// Exists says whether this server ever had an account.
	Exists() bool
	// Free refuses a name that a user or a group of the server has.
	Free(ctx context.Context, name, site string) error
	// Number finds a number that nobody has.
	Number(ctx context.Context, used []int) (int, error)
	// Identity is the public key of the service, or empty before the first account.
	Identity() (string, error)
	// Apply makes the system what the list says. It returns the accounts that do
	// not work with their reasons, and apart from them what went wrong for all.
	Apply(context.Context, []Account) (map[string]error, error)
	// EndSite ends the connections of a site and takes its folders away.
	EndSite(ctx context.Context, site string) error
	// End ends the connections of an account and takes its folders away.
	End(ctx context.Context, name string) error
	// Forget ends an account and deletes its user.
	Forget(ctx context.Context, name, site string) error
	// Users are the users of a site by name.
	Users(site string) (map[string]int, error)
	// Logins says when each account came last since then.
	Logins(ctx context.Context, since time.Time) (map[string]time.Time, error)
	// Active says whether the service runs.
	Active(context.Context) bool
}

// openFolders makes the folders of path in dir. The account must get into each
// of them, and the umask of the agent would forbid that. A folder that is there
// keeps its mode.
func openFolders(dir, path string) error {
	at := dir
	for _, name := range strings.Split(strings.Trim(path, "/"), "/") {
		at = filepath.Join(at, name)
		if err := os.Mkdir(at, 0755); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Chmod(at, 0755); err != nil {
			return err
		}
	}
	return nil
}
