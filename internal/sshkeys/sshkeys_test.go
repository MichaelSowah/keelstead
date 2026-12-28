// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sshkeys

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

const (
	siteID  = "11111111-1111-4111-8111-111111111111"
	otherID = "22222222-2222-4222-8222-222222222222"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newKey(t *testing.T) Key {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	k, err := Parse(ssh.MarshalAuthorizedKey(key))
	must(t, err)
	return k
}

const ubuntu = `port 22
permitrootlogin without-password
pubkeyauthentication yes
authorizedkeyscommand none
authorizedkeyscommanduser none
forcecommand none
chrootdirectory none
authenticationmethods any
pubkeyacceptedalgorithms ssh-ed25519-cert-v01@openssh.com,ssh-ed25519,rsa-sha2-512
authorizedkeysfile .ssh/authorized_keys .ssh/authorized_keys2
hostkey /nowhere/ssh_host_rsa_key
`

// lab is a service with a home of its own. No test touches a real SSH file.
func lab(t *testing.T, config string) (Service, string) {
	t.Helper()
	home := t.TempDir()
	must(t, os.Mkdir(home+"/.ssh", 0700))
	return Service{Home: home, UID: os.Geteuid(), Groups: []string{"root"}, Ask: func(context.Context, ...string) ([]byte, error) { return []byte(config), nil }}, home + "/.ssh/authorized_keys"
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func TestParse(t *testing.T) {
	k := newKey(t)
	got, err := Parse([]byte(k.Line + " me@laptop\n"))
	if err != nil || got != k || len(k.Fingerprint) != 64 {
		t.Fatal(got, err)
	}
	if back, ok := Undisplay(Display(k.Fingerprint)); !ok || back != k.Fingerprint {
		t.Fatal(Display(k.Fingerprint))
	}
	for _, bad := range []string{"", "x", "SHA256:", "SHA256:AAAA", k.Fingerprint, Display(k.Fingerprint) + "="} {
		if _, ok := Undisplay(bad); ok {
			t.Error("accepted", bad)
		}
	}
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7"
	for _, bad := range []string{"", "invalid", k.Line + "\n" + k.Line, "restrict " + k.Line, `command="sh" ` + k.Line, rsa, "#" + k.Line, strings.Repeat("x", 4097), "ssh-ed25519 " + strings.Fields(k.Line)[1][:40]} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestInstallKeepsEveryOtherByte(t *testing.T) {
	person, k := newKey(t), newKey(t)
	comments := "# my keys\n\n  # indented\n" + person.Line + " me@laptop\r\nfrom=\"10.0.0.0/8\",no-pty " + newKey(t).Line + "\n\x00broken line\n"
	for name, before := range map[string]string{"empty": "", "comments": comments, "no last newline": comments + newKey(t).Line + " last"} {
		t.Run(name, func(t *testing.T) {
			s, path := lab(t, ubuntu)
			must(t, os.WriteFile(path, []byte(before), 0600))
			must(t, os.Chmod(path, 0640))
			must(t, s.Install(t.Context(), siteID, k))
			want := before
			if want != "" && !strings.HasSuffix(want, "\n") {
				want += "\n"
			}
			want += `restrict,command="/usr/local/bin/keelstead ci receive ` + siteID + " " + k.Fingerprint + `" ` + k.Line + "\n"
			if got := read(t, path); got != want {
				t.Fatalf("%q", got)
			}
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0640 {
				t.Fatal(st.Mode(), err)
			}
			// An interrupted run is repeated, and changes nothing more.
			must(t, s.Install(t.Context(), siteID, k))
			if read(t, path) != want {
				t.Fatal("written twice")
			}
			entries, err := s.List(t.Context())
			if err != nil || !slices.Equal(entries, []Entry{{SiteID: siteID, Fingerprint: k.Fingerprint}}) {
				t.Fatal(entries, err)
			}
			left, err := s.Remove(t.Context(), siteID, k.Fingerprint)
			if err != nil || left {
				t.Fatal(left, err)
			}
			if got := read(t, path); got != strings.TrimSuffix(want, Restricted(siteID, k)+"\n") {
				t.Fatalf("%q", got)
			}
			if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
				t.Fatal("left a file behind", files)
			}
		})
	}
}

func TestInstallCreatesTheFile(t *testing.T) {
	s, path := lab(t, ubuntu)
	must(t, os.Remove(filepath.Dir(path)))
	k := newKey(t)
	must(t, s.Install(t.Context(), siteID, k))
	for name, want := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		if st, err := os.Stat(name); err != nil || st.Mode().Perm() != want {
			t.Fatal(name, st, err)
		}
	}
	// The second file is used when only that one exists.
	s, path = lab(t, ubuntu)
	must(t, os.WriteFile(path+"2", []byte("# here\n"), 0600))
	must(t, s.Install(t.Context(), siteID, k))
	if !strings.HasPrefix(read(t, path+"2"), "# here\nrestrict,") {
		t.Fatal(read(t, path+"2"))
	}
}

// SSH uses the first line that fits. So a key may be there once, in one form.
func TestInstallRefusesAKnownKey(t *testing.T) {
	k := newKey(t)
	blob := strings.Fields(k.Line)[1]
	for name, line := range map[string]string{
		"plain":           k.Line + " me",
		"with options":    `restrict,command="echo hello world" ` + k.Line,
		"tabs":            "\tssh-ed25519\t" + blob + "\tme",
		"another site":    Restricted(otherID, k),
		"old line":        `restrict,command="/usr/local/bin/keelstead ci receive shop.test ` + siteID + ` local ` + k.Fingerprint + `" ` + k.Line,
		"an authority":    "cert-authority " + k.Line,
		"unreadable type": "ssh-other " + blob,
		"a feed":          "ssh-ed25519 " + blob + "\f",
		"a tab in it":     "ssh-ed25519 " + blob[:30] + "\v" + blob[30:] + " me",
		"a return in it":  "ssh-ed25519 " + blob[:30] + "\r" + blob[30:] + "\r",
		"a zero after it": "ssh-ed25519 " + blob + "\x00me",
		"twice":           Restricted(siteID, k) + "\n" + k.Line,
		"changed line":    Restricted(siteID, k) + " comment",
	} {
		for _, second := range []string{"", "2"} {
			t.Run(name+second, func(t *testing.T) {
				s, path := lab(t, ubuntu)
				must(t, os.WriteFile(path+second, []byte(line+"\n"), 0600))
				if err := s.Install(t.Context(), siteID, k); !errors.Is(err, KeyPresent) {
					t.Fatal(err)
				}
				if read(t, path+second) != line+"\n" {
					t.Fatal("changed the file")
				}
			})
		}
	}
	// A line that is switched off does not count.
	s, path := lab(t, ubuntu)
	must(t, os.WriteFile(path, []byte("# "+k.Line+"\n"), 0600))
	must(t, s.Install(t.Context(), siteID, k))
}

func TestInstallRefusesAnUnsafeFile(t *testing.T) {
	k := newKey(t)
	for name, prepare := range map[string]func(path string){
		"a link": func(path string) {
			must(t, os.WriteFile(path+".real", []byte("x\n"), 0600))
			must(t, os.Symlink(path+".real", path))
		},
		"a second name": func(path string) {
			must(t, os.WriteFile(path, []byte("x\n"), 0600))
			must(t, os.Link(path, path+".real"))
		},
		"a folder":         func(path string) { must(t, os.Mkdir(path, 0700)) },
		"writable by all":  func(path string) { must(t, os.WriteFile(path, nil, 0600)); must(t, os.Chmod(path, 0666)) },
		"writable group":   func(path string) { must(t, os.WriteFile(path, nil, 0600)); must(t, os.Chmod(path, 0660)) },
		"a writable place": func(path string) { must(t, os.Chmod(filepath.Dir(path), 0777)) },
		"too large":        func(path string) { must(t, os.WriteFile(path, make([]byte, maxFile+1), 0600)) },
		"a linked place": func(path string) {
			dir := filepath.Dir(path)
			must(t, os.Rename(dir, dir+".real"))
			must(t, os.Symlink(dir+".real", dir))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := lab(t, ubuntu)
			prepare(path)
			before, _ := os.ReadFile(path)
			if err := s.Install(t.Context(), siteID, k); !errors.Is(err, KeysFile) {
				t.Fatal(err)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Fatal("changed the file")
			}
		})
	}
	s, path := lab(t, ubuntu)
	s.UID++
	must(t, os.WriteFile(path, nil, 0600))
	if err := s.Install(t.Context(), siteID, k); !errors.Is(err, KeysFile) {
		t.Fatal("a file of another account", err)
	}
}

// Another program writes at each moment of the change. Nothing is lost.
func TestSecondWriter(t *testing.T) {
	defer func() { between = func(string) {} }()
	for _, moment := range []string{"written", "checked", "moved"} {
		for name, write := range map[string]func(path string, open *os.File, line string) error{
			"appends": func(_ string, open *os.File, line string) error {
				_, err := open.WriteString(line)
				return err
			},
			"replaces": func(path string, _ *os.File, line string) error {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if err = os.WriteFile(path+".new", append(data, line...), 0600); err != nil {
					return err
				}
				return os.Rename(path+".new", path)
			},
		} {
			if name == "replaces" && moment == "checked" && !canExchange(t) {
				continue // Two moves at the same instant: the last one wins, as between any two editors.
			}
			t.Run(name+" when "+moment, func(t *testing.T) {
				s, path := lab(t, ubuntu)
				first, second, k := newKey(t), newKey(t), newKey(t)
				must(t, os.WriteFile(path, []byte(first.Line+"\n"), 0600))
				open, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				must(t, err)
				defer open.Close()
				done := false
				between = func(now string) {
					if now == moment && !done {
						done = true
						must(t, write(path, open, second.Line+"\n"))
					}
				}
				must(t, s.Install(t.Context(), siteID, k))
				got := read(t, path)
				for _, line := range []string{first.Line, second.Line, Restricted(siteID, k)} {
					if strings.Count(got, line+"\n") != 1 {
						t.Fatalf("lost or repeated %s in\n%s", line, got)
					}
				}
			})
		}
	}
	t.Run("without the exchange", func(t *testing.T) {
		between = func(string) {}
		defer func(was func(string, string) error) { exchange = was }(exchange)
		exchange = func(string, string) error { return errors.ErrUnsupported }
		s, path := lab(t, ubuntu)
		first, k := newKey(t), newKey(t)
		must(t, os.WriteFile(path, []byte(first.Line+"\n"), 0600))
		must(t, s.Install(t.Context(), siteID, k))
		if got := read(t, path); got != first.Line+"\n"+Restricted(siteID, k)+"\n" {
			t.Fatal(got)
		}
	})
	// Another program put its file here at the last moment, and then it cannot go
	// back. It is the only copy.
	t.Run("the way back fails", func(t *testing.T) {
		defer func(was func(string, string) error) { exchange = was }(exchange)
		s, path := lab(t, ubuntu)
		first, second, k := newKey(t), newKey(t), newKey(t)
		must(t, os.WriteFile(path, []byte(first.Line+"\n"), 0600))
		between = func(string) {}
		swaps := 0
		exchange = func(a, b string) error {
			if swaps++; swaps > 1 {
				return errors.New("no way back")
			}
			must(t, os.Rename(a, a+".x"))
			must(t, os.WriteFile(a, []byte(second.Line+"\n"), 0600))
			return os.Rename(a+".x", b)
		}
		err := s.Install(t.Context(), siteID, k)
		if err == nil || !strings.Contains(err.Error(), "no way back") {
			t.Fatal(err)
		}
		kept := filepath.Join(filepath.Dir(path), "keelstead-saved-")
		names, _ := filepath.Glob(kept + "*")
		if len(names) != 1 || !strings.Contains(err.Error(), names[0]) || read(t, names[0]) != second.Line+"\n" {
			t.Fatal(names, err)
		}
		// A later run cleans up after itself, never this one.
		exchange = func(string, string) error { return errors.ErrUnsupported }
		must(t, s.Install(t.Context(), siteID, newKey(t)))
		if read(t, names[0]) != second.Line+"\n" {
			t.Fatal("lost")
		}
	})
	t.Run("a file appears", func(t *testing.T) {
		s, path := lab(t, ubuntu)
		first, k := newKey(t), newKey(t)
		between = func(now string) {
			if now == "checked" {
				if _, err := os.Stat(path); err != nil {
					must(t, os.WriteFile(path, []byte(first.Line+"\n"), 0600))
				}
			}
		}
		must(t, s.Install(t.Context(), siteID, k))
		if got := read(t, path); got != first.Line+"\n"+Restricted(siteID, k)+"\n" {
			t.Fatal(got)
		}
	})
	t.Run("ten installations", func(t *testing.T) {
		between = func(string) {}
		s, path := lab(t, ubuntu)
		errs := make(chan error)
		for range 10 {
			go func(k Key) { errs <- s.Install(context.Background(), siteID, k) }(newKey(t))
		}
		for range 10 {
			must(t, <-errs)
		}
		if n := len(Entries([]byte(read(t, path)))); n != 10 {
			t.Fatal(n)
		}
	})
}

func TestKilledRunLeavesNothing(t *testing.T) {
	s, path := lab(t, ubuntu)
	must(t, os.WriteFile(filepath.Dir(path)+"/"+temporary+"1", []byte("half"), 0600))
	must(t, s.Install(t.Context(), siteID, newKey(t)))
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Fatal(files)
	}
}

func TestRemoveTakesOnlyItsLines(t *testing.T) {
	s, path := lab(t, ubuntu)
	k, person := newKey(t), newKey(t)
	old := func(id string) string {
		return `restrict,command="/usr/local/bin/keelstead ci receive shop.test ` + id + ` local ` + k.Fingerprint + `" ` + k.Line + " runner\n"
	}
	keep := "# a\n" + person.Line + "\n" + old(otherID)
	must(t, os.WriteFile(path, []byte("# a\n"+person.Line+"\n"+old(siteID)+old(otherID)), 0600))
	must(t, os.WriteFile(path+"2", []byte(Restricted(siteID, k)+"\n"), 0600))
	left, err := s.Remove(t.Context(), siteID, k.Fingerprint)
	if err != nil || !left {
		t.Fatal(left, err)
	}
	if read(t, path) != keep || read(t, path+"2") != "" {
		t.Fatal(read(t, path), read(t, path+"2"))
	}
	left, err = s.Remove(t.Context(), siteID, person.Fingerprint)
	if err != nil || !left || read(t, path) != keep {
		t.Fatal("took the key of a person", left, err)
	}
}

func TestEntries(t *testing.T) {
	k := newKey(t)
	command := func(c string) string { return `restrict,command="` + c + `" ` + k.Line + " comment\n" }
	data := command(program+"shop.test "+siteID+" public "+k.Fingerprint) + Restricted(siteID, k) + "\n" +
		// Not ours: another program, another key, no key, more words, switched off.
		command("/bin/sh") + command("/bin/sh -c '"+program+siteID+" "+k.Fingerprint+"'") + command(program+siteID+" "+strings.Repeat("a", 64)) +
		command(program+"shop.test "+k.Fingerprint) + command(program+siteID+" "+k.Fingerprint+" more") + "#" + Restricted(siteID, k) + "\n" + k.Line + "\n"
	want := []Entry{{"shop.test", siteID, "public", k.Fingerprint}, {SiteID: siteID, Fingerprint: k.Fingerprint}}
	got := Entries([]byte(data))
	if !slices.Equal(got, want) || !got[0].Old() || got[1].Old() {
		t.Fatalf("%+v", got)
	}
}

func TestServiceSettings(t *testing.T) {
	with := func(name, value string) string {
		var out []string
		for line := range strings.Lines(ubuntu) {
			if !strings.HasPrefix(line, name+" ") {
				out = append(out, line)
			}
		}
		if value != "" {
			for _, v := range strings.Split(value, "|") {
				out = append(out, name+" "+v+"\n")
			}
		}
		return strings.Join(out, "")
	}
	for _, c := range []struct {
		name, value string
		want        Refusal
	}{
		{"permitrootlogin", "yes", ""}, {"permitrootlogin", "forced-commands-only", ""}, {"permitrootlogin", "prohibit-password", ""},
		{"permitrootlogin", "no", RootLogin}, {"permitrootlogin", "", RootLogin},
		{"pubkeyauthentication", "no", RootLogin},
		{"authorizedkeyscommand", "/usr/bin/sss_ssh_authorizedkeys", KeysProgram}, {"authorizedkeyscommand", "", ""},
		{"forcecommand", "/bin/sh", RootLogin}, {"chrootdirectory", "/srv", RootLogin},
		{"authorizedkeysfile", "none", RootLogin}, {"authorizedkeysfile", "%x/keys", KeysFile},
		{"authenticationmethods", "publickey,password", RootLogin}, {"authenticationmethods", "password publickey", ""},
		{"pubkeyacceptedalgorithms", "rsa-sha2-512", RootLogin}, {"pubkeyacceptedalgorithms", "ssh-*", ""},
		{"allowusers", "admin", RootLogin}, {"allowusers", "admin|root", ""}, {"allowusers", "r*", ""}, {"allowusers", "root@10.0.0.*", RootLogin}, {"allowusers", "root@*", ""},
		{"denyusers", "root", RootLogin}, {"denyusers", "roo?", RootLogin}, {"denyusers", "root@10.0.0.*", ""}, {"denyusers", "admin", ""},
		{"acceptenv", "LANG|LC_*|COLORTERM|NO_COLOR", ""}, {"acceptenv", "LC_ALL LANG", ""}, {"acceptenv", "LANG|GODEBUG", AcceptsVariables}, {"acceptenv", "*", AcceptsVariables},
		{"acceptenv", "L*", AcceptsVariables}, {"acceptenv", "LANG*", AcceptsVariables}, {"acceptenv", "lang", AcceptsVariables},
		{"allowgroups", "ssh", RootLogin}, {"allowgroups", "ssh|root", ""}, {"denygroups", "root", RootLogin},
	} {
		s, _ := lab(t, with(c.name, c.value))
		_, err := s.Files(t.Context())
		if c.want == "" && err != nil || c.want != "" && !errors.Is(err, c.want) {
			t.Errorf("%s %s: %v", c.name, c.value, err)
		}
		if err != nil {
			if e := s.Install(t.Context(), siteID, newKey(t)); !errors.Is(e, c.want) {
				t.Error("installed anyway", c, e)
			}
			if files, _ := os.ReadDir(s.Home + "/.ssh"); len(files) != 0 {
				t.Error("wrote a file", c)
			}
		}
	}
	s, _ := lab(t, with("authorizedkeysfile", "/etc/keys/%u %h/k%%.%U a a"))
	paths, err := s.Files(t.Context())
	if err != nil || !slices.Equal(paths, []string{"/etc/keys/root", s.Home + "/k%.0", s.Home + "/a"}) {
		t.Fatal(paths, err)
	}
	s.Ask = func(context.Context, ...string) ([]byte, error) { return nil, Unavailable }
	if _, err = s.Files(t.Context()); !errors.Is(err, Unavailable) {
		t.Fatal(err)
	}
}

// The service is asked for a connection of root to its real port.
func TestServiceQuestion(t *testing.T) {
	s, _ := lab(t, "")
	var asked []string
	s.Ask = func(_ context.Context, args ...string) ([]byte, error) {
		asked = append(asked, strings.Join(args, " "))
		return []byte(strings.Replace(ubuntu, "port 22", "port 2222\nport 22", 1)), nil
	}
	_, err := s.Files(t.Context())
	must(t, err)
	if want := []string{"-T", "-T -C user=root,host=192.0.2.1,addr=192.0.2.1,laddr=192.0.2.2,lport=2222"}; !slices.Equal(asked, want) {
		t.Fatal(asked)
	}
}

func TestHostKey(t *testing.T) {
	dir := t.TempDir()
	k := newKey(t)
	must(t, os.WriteFile(dir+"/ed.pub", []byte(k.Line+" root@server\n"), 0644))
	must(t, os.WriteFile(dir+"/rsa.pub", []byte("ssh-rsa AAAA root@server\n"), 0644))
	s, file := lab(t, ubuntu+"hostkey "+dir+"/rsa\nhostkey "+dir+"/ed\n")
	ci := newKey(t)
	must(t, s.Install(t.Context(), siteID, ci))
	v := s.Look(t.Context())
	if v.Problem != nil || v.HostKey != k.Line || v.Port != 22 || !slices.Equal(v.Entries, []Entry{{SiteID: siteID, Fingerprint: ci.Fingerprint}}) {
		t.Fatal(v)
	}
	for _, c := range []struct {
		host string
		port int
		want string
	}{{"a.example", 22, "a.example "}, {"a.example", 2222, "[a.example]:2222 "}, {"203.0.113.4", 22, "203.0.113.4 "}, {"203.0.113.4", 2222, "[203.0.113.4]:2222 "}} {
		if got := KnownHosts(c.host, c.port, v.HostKey); got != c.want+k.Line {
			t.Error(got)
		}
	}
	must(t, os.Remove(file))
	must(t, os.Mkdir(file, 0700))
	if v = s.Look(t.Context()); !errors.Is(v.Problem, KeysFile) || v.HostKey != k.Line {
		t.Fatal(v)
	}
	// A server without a readable key still shows the keys of its sites.
	s, _ = lab(t, ubuntu+"hostkey "+dir+"/rsa\n")
	must(t, s.Install(t.Context(), siteID, ci))
	if v = s.Look(t.Context()); !errors.Is(v.Problem, Unavailable) || v.HostKey != "" || len(v.Entries) != 1 {
		t.Fatal(v)
	}
	s, _ = lab(t, strings.Replace(ubuntu, "without-password", "no", 1)+"hostkey "+dir+"/ed\n")
	if v = s.Look(t.Context()); !errors.Is(v.Problem, RootLogin) || v.HostKey != k.Line || v.Port != 22 {
		t.Fatal(v)
	}
}

func canExchange(t *testing.T) bool {
	t.Helper()
	a, b := t.TempDir()+"/a", t.TempDir()+"/b"
	must(t, os.WriteFile(a, nil, 0600))
	must(t, os.WriteFile(b, nil, 0600))
	err := exchange(a, b)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
	return err == nil
}

// Settings under which no new key may be installed hide no line. Whoever wants
// to stop or remove one must see it.
func TestLinesUnderRefusedSettings(t *testing.T) {
	k, other := newKey(t), newKey(t)
	want := []Entry{{SiteID: siteID, Fingerprint: k.Fingerprint}}
	for name, c := range map[string]struct {
		config string
		ask    error
		want   Refusal
	}{
		"another program": {config: strings.Replace(ubuntu, "authorizedkeyscommand none", "authorizedkeyscommand /usr/bin/x", 1), want: KeysProgram},
		"no login":        {config: strings.Replace(ubuntu, "without-password", "no", 1), want: RootLogin},
		"variables":       {config: ubuntu + "acceptenv *\n", want: AcceptsVariables},
		"an unknown name": {config: strings.Replace(ubuntu, "authorizedkeysfile ", "authorizedkeysfile %x/keys ", 1), want: KeysFile},
		"no file":         {config: strings.Replace(ubuntu, ".ssh/authorized_keys .ssh/authorized_keys2", "none", 1), want: RootLogin},
		"no answer":       {ask: Unavailable, want: Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := lab(t, c.config)
			if c.ask != nil {
				s.Ask = func(context.Context, ...string) ([]byte, error) { return nil, c.ask }
			}
			must(t, os.WriteFile(path, []byte("# mine\n"+Restricted(siteID, k)+"\n"), 0600))
			if v := s.Look(t.Context()); !errors.Is(v.Problem, c.want) || !slices.Equal(v.Entries, want) {
				t.Fatalf("%+v", v)
			}
			if entries, _ := s.List(t.Context()); !slices.Equal(entries, want) {
				t.Fatal(entries)
			}
			if err := s.Install(t.Context(), siteID, other); !errors.Is(err, c.want) {
				t.Fatal("installed", err)
			}
			if left, _ := s.Remove(t.Context(), siteID, k.Fingerprint); left || read(t, path) != "# mine\n" {
				t.Fatal(read(t, path))
			}
		})
	}
	// One file that cannot be read does not hide the other one.
	s, path := lab(t, ubuntu)
	must(t, os.Mkdir(path, 0700))
	must(t, os.WriteFile(path+"2", []byte(Restricted(siteID, k)+"\n"), 0600))
	if v := s.Look(t.Context()); !errors.Is(v.Problem, KeysFile) || !slices.Equal(v.Entries, want) || !v.Partial {
		t.Fatalf("%+v", v)
	}
	if _, err := s.Remove(t.Context(), siteID, k.Fingerprint); !errors.Is(err, KeysFile) || read(t, path+"2") != "" {
		t.Fatal(err, read(t, path+"2"))
	}
}

// What the SSH service reads as one of our lines is one, however it is spaced.
func TestEntryWithOddSpaces(t *testing.T) {
	k := newKey(t)
	line := Restricted(siteID, k)
	for _, odd := range []string{line + "\v\n", line[:len(line)-20] + "\r" + line[len(line)-20:] + "\r\n", "\t" + strings.Replace(line, " ssh-", "\tssh-", 1) + "\x00x\n"} {
		if got := Entries([]byte(odd)); len(got) != 1 || got[0].Fingerprint != k.Fingerprint {
			t.Errorf("%q: %v", odd, got)
		}
	}
}
