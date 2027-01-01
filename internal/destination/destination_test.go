// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/destination/standin"
	"golang.org/x/crypto/ssh"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func trust(t testing.TB, certificate *x509.Certificate) {
	Roots = x509.NewCertPool()
	Roots.AddCert(certificate)
	before, parts, from := retryWait, partSize, partsFrom
	retryWait = time.Millisecond
	t.Cleanup(func() { Roots, retryWait, partSize, partsFrom = nil, before, parts, from })
}

func noise(n int) []byte {
	b, r := make([]byte, n), rand.NewChaCha8([32]byte{7})
	_, _ = r.Read(b)
	return b
}

func sample(data []byte) Backup {
	sum := sha256.Sum256(data)
	return Backup{ID: uuid.NewString(), Archive: bytes.NewReader(data), Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Receipt: []byte(`{"id":"x"}`)}
}

func bucketSettings(b *standin.Bucket) (Settings, Secret) {
	return Settings{Kind: S3, Provider: "Amazon", Endpoint: b.Host(), Region: b.Region, Bucket: b.Name, Folder: "/my server/ä+/"}, Secret{AccessKey: b.AccessKey, SecretKey: b.SecretKey}
}

func openBucket(t testing.TB) (*standin.Bucket, Store) {
	b := standin.NewBucket(t)
	trust(t, b.Certificate())
	settings, secret := bucketSettings(b)
	s, err := Open(t.Context(), settings, secret)
	must(t, err)
	t.Cleanup(s.Close)
	return b, s
}

func boxSettings(b *standin.Box) (Settings, Secret) {
	server, port := b.Address()
	return Settings{Kind: SFTP, Server: server, Port: port, User: b.User, Folder: b.Folder, HostKey: string(ssh.MarshalAuthorizedKey(b.Host.PublicKey()))}, Secret{Password: b.Password}
}

func openBox(t testing.TB) (*standin.Box, Store) {
	b := standin.NewBox(t)
	settings, secret := boxSettings(b)
	s, err := Open(t.Context(), settings, secret)
	must(t, err)
	t.Cleanup(s.Close)
	return b, s
}

func openCollection(t testing.TB) (*standin.Collection, Store) {
	c := standin.NewCollection(t)
	trust(t, c.Certificate())
	s, err := Open(t.Context(), Settings{Kind: WebDAV, Address: c.Address(), User: c.User}, Secret{Password: c.Password})
	must(t, err)
	t.Cleanup(s.Close)
	return c, s
}

// These are the examples of the AWS documentation "Signature Calculations for
// the Authorization Header: Transferring Payload in a Single Chunk".
func TestSignatureExamples(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct{ method, address, sum, want string }{
		{"GET", "/test.txt", emptySum, "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		{"PUT", "/test%24file.text", "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072", "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"},
		{"GET", "/?lifecycle=", emptySum, "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		{"GET", "/?max-keys=2&prefix=J", emptySum, "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	} {
		req, err := http.NewRequest(c.method, "https://examplebucket.s3.amazonaws.com"+c.address, nil)
		must(t, err)
		switch {
		case c.address == "/test.txt":
			req.Header.Set("Range", "bytes=0-9")
		case c.method == "PUT":
			req.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
			req.Header.Set("X-Amz-Storage-Class", "REDUCED_REDUNDANCY")
		}
		sign(req, "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1", c.sum, at)
		if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, ",Signature="+c.want) {
			t.Error(c.method, c.address, got)
		}
	}
	if got := escape("a b/ä+~", true); got != "a%20b/%C3%A4%2B~" {
		t.Error(got)
	}
}

func TestS3Push(t *testing.T) {
	b, s := openBucket(t)
	data := noise(300_000)
	one := sample(data)
	must(t, Push(t.Context(), s, one))
	prefix := "my server/ä+/" + one.ID
	if keys := b.Keys(); !slices.Equal(keys, []string{prefix + ".json", prefix + ".tar.age"}) || !bytes.Equal(b.Files[prefix+".tar.age"], data) {
		t.Fatal(keys)
	}
	if len(b.Bad) > 0 {
		t.Fatal(b.Bad)
	}
	// The receipt goes after the archive was read back.
	want := []string{"GET .tar.age", "PUT .tar.age", "GET .tar.age", "GET .json", "PUT .json", "GET .json"}
	for i, seen := range b.Seen {
		if got := strings.Replace(seen, "/"+b.Name+"/"+prefix, "", 1); got != want[i] {
			t.Fatal(b.Seen)
		}
	}
	// The same backup again changes nothing and is no failure.
	must(t, Push(t.Context(), s, one))
	// A name that is taken by something else is never overwritten.
	b.Files[prefix+".tar.age"] = []byte("other")
	if err := Push(t.Context(), s, one); ReasonOf(err) != Changed || string(b.Files[prefix+".tar.age"]) != "other" {
		t.Fatal(err)
	}
	// Except for what an unfinished transfer of this backup left.
	one.Retry = true
	must(t, Push(t.Context(), s, one))
	must(t, Remove(t.Context(), s, one.ID, ""))
	must(t, Remove(t.Context(), s, one.ID, ""))
	if len(b.Files) != 0 {
		t.Fatal(b.Keys())
	}
}

func TestS3Variants(t *testing.T) {
	for name, set := range map[string]func(*standin.Bucket){
		"no conditions":  func(b *standin.Bucket) { b.NoConditions = true },
		"hides missing":  func(b *standin.Bucket) { b.HidesMissing = true },
		"nothing of two": func(b *standin.Bucket) { b.NoConditions, b.HidesMissing = true, true },
	} {
		for _, parts := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				b, s := openBucket(t)
				set(b)
				if parts {
					partsFrom, partSize = 1000, 1000
				}
				must(t, Push(t.Context(), s, sample(noise(4500))))
				if len(b.Files) != 2 || len(b.Uploads) != 0 {
					t.Fatal(b.Keys(), b.Uploads)
				}
			})
		}
	}
}

func TestS3Parts(t *testing.T) {
	b, s := openBucket(t)
	partsFrom, partSize = 1000, 1000
	data, begun := noise(10_500), []string(nil)
	one := sample(data)
	one.Started = func(id string) error { begun = append(begun, id); return nil }
	must(t, Push(t.Context(), s, one))
	if !bytes.Equal(b.Files["my server/ä+/"+one.ID+".tar.age"], data) || len(b.Uploads) != 0 || len(b.Bad) != 0 || !slices.Equal(begun, []string{"upload/1+="}) {
		t.Fatal(b.Keys(), b.Uploads, b.Bad, begun)
	}

	// Cut off in the middle of part 4, each time it is tried. The upload does not
	// stay at the provider, where its parts would cost money.
	b.CutPart, b.Seen = 4, nil
	two := sample(noise(9_000))
	err := Push(t.Context(), s, two)
	if r := ReasonOf(err); r != Interrupted && r != Unreachable {
		t.Fatal(err)
	}
	if n := len(slices.DeleteFunc(b.Seen, func(s string) bool { return s != "CUT" })); n != 3 {
		t.Fatal(n, "tries")
	}
	if len(b.Uploads) != 0 || len(b.Files) != 2 {
		t.Fatal(b.Uploads, b.Keys())
	}

	// After a crash nobody could end it. Its saved number does.
	b.CutPart = 0
	b.Uploads["upload/9"] = map[int][]byte{1: []byte("x")}
	must(t, Remove(t.Context(), s, two.ID, "upload/9"))
	must(t, Remove(t.Context(), s, two.ID, "upload/9"))
	if len(b.Uploads) != 0 {
		t.Fatal(b.Uploads)
	}

	// Cancelled by the operator: also ended.
	ctx, stop := context.WithCancel(t.Context())
	two.Started = func(string) error { stop(); return nil }
	if err = Push(ctx, s, two); ReasonOf(err) != Interrupted || len(b.Uploads) != 0 {
		t.Fatal(err, b.Uploads)
	}
	if got := sizeOfParts(1 << 40); (1<<40)/got > mostParts {
		t.Fatal(got)
	}
}

// Every refusal has its own reason, and none tells what the provider or the
// form said.
func TestReasons(t *testing.T) {
	s3 := func(set func(*standin.Bucket)) func(*testing.T) error {
		return func(t *testing.T) error {
			b, s := openBucket(t)
			set(b)
			return Push(t.Context(), s, sample(noise(5000)))
		}
	}
	dav := func(set func(*standin.Collection)) func(*testing.T) error {
		return func(t *testing.T) error {
			c, s := openCollection(t)
			set(c)
			return Push(t.Context(), s, sample(noise(5000)))
		}
	}
	box := func(set func(*standin.Box)) func(*testing.T) error {
		return func(t *testing.T) error {
			b, s := openBox(t)
			set(b)
			return Push(t.Context(), s, sample(noise(200_000)))
		}
	}
	for _, c := range []struct {
		name string
		want Reason
		run  func(*testing.T) error
	}{
		{"s3 secret", Denied, s3(func(b *standin.Bucket) { b.SecretKey = "changed" })},
		{"s3 write", Denied, s3(func(b *standin.Bucket) { b.Forbidden["PUT"] = true })},
		{"s3 full", Full, s3(func(b *standin.Bucket) { b.Room = 100 })},
		{"s3 other bytes", Changed, s3(func(b *standin.Bucket) { b.Spoil = true })},
		{"s3 bucket", NoFolder, s3(func(b *standin.Bucket) { b.Name = "renamed" })},
		{"s3 redirect", Region, s3(func(b *standin.Bucket) { b.Redirect = "https://192.0.2.1/" })},
		{"s3 gone", Unreachable, s3(func(b *standin.Bucket) { b.Server.Close() })},
		{"s3 certificate", Certificate, func(t *testing.T) error {
			b := standin.NewBucket(t)
			trust(t, b.Certificate())
			Roots = x509.NewCertPool()
			settings, secret := bucketSettings(b)
			s, err := Open(t.Context(), settings, secret)
			must(t, err)
			return Push(t.Context(), s, sample(noise(10)))
		}},
		{"dav password", Denied, dav(func(c *standin.Collection) { c.Password = "changed" })},
		{"dav full", Full, dav(func(c *standin.Collection) { c.Status["PUT"] = 507 })},
		{"dav folder", NoFolder, dav(func(c *standin.Collection) { c.Status["PUT"] = 409 })},
		{"dav other bytes", Changed, dav(func(c *standin.Collection) { c.Spoil = true })},
		{"dav broken", Failing, dav(func(c *standin.Collection) { c.Status["GET"] = 500 })},
		{"dav redirect", Region, dav(func(c *standin.Collection) { c.Redirect = "https://192.0.2.1/" })},
		{"sftp write", Denied, box(func(b *standin.Box) { b.Denied[3] = true })},
		{"sftp full", Full, box(func(b *standin.Box) { b.Room = 100_000 })},
		{"sftp folder", NoFolder, box(func(b *standin.Box) { b.Folder = "other" })},
		{"sftp cut", Interrupted, box(func(b *standin.Box) { b.CutAfter = 100_000 })},
		{"sftp other bytes", Changed, box(func(b *standin.Box) { b.Spoil = true })},
		{"sftp failure", Refused, box(func(b *standin.Box) { b.Denied[200], b.Files["backups/x"] = true, nil; b.Room = 1 })},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.run(t)
			if ReasonOf(err) != c.want {
				t.Fatal(err)
			}
			for _, secret := range []string{"SECRET", "secret detail", "127.0.0.1", "192.0.2.1", "https:", "robot"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal(err)
				}
			}
		})
	}
}

// A redirect may not take the credentials elsewhere.
func TestRedirectKeepsCredentials(t *testing.T) {
	other := standin.NewCollection(t)
	c, s := openCollection(t)
	Roots.AddCert(other.Certificate())
	c.Redirect = other.Address() + "/x"
	if err := Push(t.Context(), s, sample(noise(10))); ReasonOf(err) != Region || len(other.Seen) != 0 {
		t.Fatal(err, other.Seen)
	}
}

func TestWebDAV(t *testing.T) {
	c, s := openCollection(t)
	one := sample(noise(70_000))
	must(t, Push(t.Context(), s, one))
	must(t, Push(t.Context(), s, one))
	if !slices.Equal(c.Keys(), []string{one.ID + ".json", one.ID + ".tar.age"}) {
		t.Fatal(c.Keys())
	}
	must(t, Remove(t.Context(), s, one.ID, ""))
	must(t, Remove(t.Context(), s, one.ID, ""))
	if len(c.Files) != 0 {
		t.Fatal(c.Keys())
	}
}

func TestSFTP(t *testing.T) {
	b, s := openBox(t)
	// More pieces than one window, and not a whole number of them.
	data := noise(5<<20 + 17)
	one := sample(data)
	must(t, Push(t.Context(), s, one))
	name := "backups/" + one.ID
	if !slices.Equal(b.Renamed, []string{name + ".tar.age", name + ".json"}) || len(b.Files) != 2 || !bytes.Equal(b.Files[name+".tar.age"], data) {
		t.Fatal(b.Renamed, b.Keys())
	}
	b.Short = 20_000
	must(t, Push(t.Context(), s, one))
	// A leftover of a broken transfer is no backup and goes with it.
	b.Files[name+".tar.age.part"] = []byte("x")
	must(t, Remove(t.Context(), s, one.ID, ""))
	must(t, Remove(t.Context(), s, one.ID, ""))
	if len(b.Files) != 0 {
		t.Fatal(b.Keys())
	}
}

func TestSFTPOwnKey(t *testing.T) {
	b := standin.NewBox(t)
	signer, public, err := OwnKey([]byte("the key of this host"))
	must(t, err)
	_, same, err := OwnKey([]byte("the key of this host"))
	must(t, err)
	_, other, err := OwnKey([]byte("the key of another host"))
	must(t, err)
	if public != same || public == other || !strings.HasPrefix(public, "ssh-ed25519 ") {
		t.Fatal(public, same, other)
	}
	settings, _ := boxSettings(b)
	settings.OwnKey, b.Password = true, ""
	if _, err = Open(t.Context(), settings, Secret{Signer: signer}); ReasonOf(err) != Denied {
		t.Fatal(err)
	}
	b.Key = public
	s, err := Open(t.Context(), settings, Secret{Signer: signer})
	must(t, err)
	defer s.Close()
	must(t, Push(t.Context(), s, sample(noise(100))))
}

// Neither looking up a host key nor a wrong one lets anybody see a name or a
// password.
func TestSFTPHostKey(t *testing.T) {
	b := standin.NewBox(t)
	server, port := b.Address()
	fingerprint, line, err := LookUpHostKey(t.Context(), server, port)
	must(t, err)
	if fingerprint != ssh.FingerprintSHA256(b.Host.PublicKey()) || len(b.Logins) != 0 {
		t.Fatal(fingerprint, b.Logins)
	}
	settings, secret := boxSettings(b)
	settings.HostKey = line
	s, err := Open(t.Context(), settings, secret)
	must(t, err)
	s.Close()
	b.Lock()
	b.Host, b.Logins = standin.NewHostKey(t), nil
	b.Unlock()
	if _, err = Open(t.Context(), settings, secret); ReasonOf(err) != HostKey || len(b.Logins) != 0 {
		t.Fatal(err, b.Logins)
	}
	settings.HostKey = ""
	if _, err = Open(t.Context(), settings, secret); ReasonOf(err) != HostKey || len(b.Logins) != 0 {
		t.Fatal(err, b.Logins)
	}
	b.Stop()
	if _, _, err = LookUpHostKey(t.Context(), server, port); ReasonOf(err) != Unreachable {
		t.Fatal(err)
	}
}

func TestTest(t *testing.T) {
	type world struct {
		store  Store
		forbid func(string)
		files  func() []string
		spoil  func()
	}
	worlds := map[string]func(*testing.T) world{
		"s3": func(t *testing.T) world {
			b, s := openBucket(t)
			return world{s, func(r string) { b.Forbidden[r] = true }, b.Keys, func() { b.Spoil = true }}
		},
		"webdav": func(t *testing.T) world {
			c, s := openCollection(t)
			return world{s, func(r string) { c.Status[r] = 403 }, c.Keys, func() { c.Spoil = true }}
		},
		"sftp": func(t *testing.T) world {
			b, s := openBox(t)
			kinds := map[string]byte{"PUT": 6, "GET": 5, "DELETE": 13}
			return world{s, func(r string) { b.Denied[kinds[r]] = true }, b.Keys, func() { b.Spoil = true }}
		},
	}
	for _, kind := range slices.Sorted(maps.Keys(worlds)) {
		for _, c := range []struct {
			name, forbid, last string
			period, left       bool
			want               Reason
		}{
			{"good", "", StepCompare, true, false, ""},
			{"write", "PUT", StepWrite, false, false, Denied},
			{"read", "GET", StepRead, false, false, Denied},
			{"delete always", "DELETE", StepCompare, false, true, ""},
			{"delete period", "DELETE", StepDelete, true, true, Denied},
			{"other bytes", "spoil", StepCompare, false, false, Changed},
		} {
			t.Run(kind+" "+c.name, func(t *testing.T) {
				w := worlds[kind](t)
				if c.forbid == "spoil" {
					w.spoil()
				} else if c.forbid != "" {
					w.forbid(c.forbid)
				}
				last := ""
				left, err := Test(t.Context(), w.store, c.period, func(s string) { last = s })
				if c.want == "" && err != nil || c.want != "" && ReasonOf(err) != c.want || last != c.last || left != c.left {
					t.Fatal(left, last, err)
				}
				if kind == "sftp" && c.name == "write" {
					return
				}
				if n := len(w.files()); n > 0 != c.left {
					t.Fatal(w.files())
				}
			})
		}
	}
}

// Somebody who takes the permission back stops even a transfer that runs.
func TestGuard(t *testing.T) {
	for name, open := range map[string]func(testing.TB) Store{
		"s3":     func(t testing.TB) Store { _, s := openBucket(t); return s },
		"webdav": func(t testing.TB) Store { _, s := openCollection(t); return s },
		"sftp":   func(t testing.TB) Store { _, s := openBox(t); return s },
	} {
		s := open(t)
		asked := 0
		ctx := backup.WithSendGuard(t.Context(), func() bool { asked++; return asked < 3 })
		if err := Push(ctx, s, sample(noise(5000))); ReasonOf(err) != Stopped {
			t.Error(name, err)
		}
	}
}

// A connection may wait longer than an answer may take, as while the list of
// copies waits for another change.
func TestSFTPRests(t *testing.T) {
	_, s := openBox(t)
	before := stall
	stall = 200 * time.Millisecond
	t.Cleanup(func() { stall = before })
	for range 2 {
		time.Sleep(500 * time.Millisecond)
		_, err := Test(t.Context(), s, true, func(string) {})
		must(t, err)
	}
}

func TestSFTPStall(t *testing.T) {
	b, s := openBox(t)
	before := stall
	stall = 200 * time.Millisecond
	t.Cleanup(func() { stall = before })
	b.Lock()
	err := func() error {
		defer b.Unlock()
		_, err := Test(t.Context(), s, true, func(string) {})
		return err
	}()
	if ReasonOf(err) != Interrupted {
		t.Fatal(err)
	}
}

func TestComplete(t *testing.T) {
	for name, open := range map[string]func(testing.TB) Store{
		"s3":     func(t testing.TB) Store { _, s := openBucket(t); return s },
		"webdav": func(t testing.TB) Store { _, s := openCollection(t); return s },
		"sftp":   func(t testing.TB) Store { _, s := openBox(t); return s },
	} {
		t.Run(name, func(t *testing.T) {
			s, b := open(t), sample(noise(5000))
			want := func(want bool) {
				t.Helper()
				if got, err := Complete(t.Context(), s, b.ID); err != nil || got != want {
					t.Fatal(got, err)
				}
			}
			want(false)
			must(t, Push(t.Context(), s, b))
			want(true)
			must(t, s.remove(t.Context(), receiptName(b.ID)))
			want(false)
		})
	}
}

func TestStall(t *testing.T) {
	b, s := openBucket(t)
	before := stall
	stall = 50 * time.Millisecond
	t.Cleanup(func() { stall = before })
	b.Lock()
	err := func() error {
		defer b.Unlock()
		return compare(t.Context(), s, object{name: "x", size: 1, sum: emptySum})
	}()
	if ReasonOf(err) != Interrupted {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	s3 := Settings{Kind: S3, Endpoint: "s3.example.com", Region: "eu-west-1", Bucket: "backups"}
	box := Settings{Kind: SFTP, Server: "files.example.com", Port: 22, User: "robot"}
	dav := Settings{Kind: WebDAV, Address: "https://files.example.com/dav", User: "robot"}
	with := func(s Settings, set func(*Settings)) Settings { set(&s); return s }
	for _, good := range []Settings{s3, box, dav,
		with(s3, func(s *Settings) { s.Endpoint = "https://10.0.0.5:9000" }), with(s3, func(s *Settings) { s.Endpoint = "[fd00::5]:9000" }), with(s3, func(s *Settings) { s.Folder = "/a/b c/" }),
		with(box, func(s *Settings) { s.Server = "fd00::5" })} {
		if err := good.Validate(); err != nil {
			t.Error(good, err)
		}
	}
	for field, bad := range map[string][]Settings{
		"Type":     {{}},
		"Endpoint": {with(s3, func(s *Settings) { s.Endpoint = "http://10.0.0.5" }), with(s3, func(s *Settings) { s.Endpoint = "a.example.com/x" }), with(s3, func(s *Settings) { s.Endpoint = "u:p@a.example.com" }), with(s3, func(s *Settings) { s.Endpoint = "a.example.com:0" }), with(s3, func(s *Settings) { s.Endpoint = "" })},
		"Region":   {with(s3, func(s *Settings) { s.Region = "" }), with(s3, func(s *Settings) { s.Region = "a/b" })},
		"Bucket":   {with(s3, func(s *Settings) { s.Bucket = "a/b" }), with(s3, func(s *Settings) { s.Bucket = ".." })},
		"Folder":   {with(s3, func(s *Settings) { s.Folder = "a/../b" }), with(box, func(s *Settings) { s.Folder = "../b" }), with(box, func(s *Settings) { s.Folder = "a\nb" })},
		"Server":   {with(box, func(s *Settings) { s.Server = "a b" }), with(box, func(s *Settings) { s.Server = "-a" })},
		"Port":     {with(box, func(s *Settings) { s.Port = 65536 })},
		"User":     {with(box, func(s *Settings) { s.User = "" }), with(dav, func(s *Settings) { s.User = "a:b" })},
		"Address":  {with(dav, func(s *Settings) { s.Address = "http://files.example.com/dav" }), with(dav, func(s *Settings) { s.Address = "https://u:p@files.example.com/dav" }), with(dav, func(s *Settings) { s.Address += "?x" })},
	} {
		for _, s := range bad {
			var got Invalid
			if err := s.Validate(); !errors.As(err, &got) || string(got) != field {
				t.Error(field, s, err)
			}
		}
	}
	// Saved credentials go only to the place they were saved for.
	for _, c := range []struct {
		a, b        Settings
		same, place bool
	}{
		{s3, with(s3, func(s *Settings) { s.Region = "us-east-1" }), true, true},
		{s3, with(s3, func(s *Settings) { s.Bucket = "other" }), true, false},
		{s3, with(s3, func(s *Settings) { s.Endpoint = "evil.example.com" }), false, false},
		{s3, box, false, false},
		{box, with(box, func(s *Settings) { s.Port = 23 }), false, false},
		{box, with(box, func(s *Settings) { s.User = "other" }), false, false},
		{box, with(box, func(s *Settings) { s.OwnKey = true }), false, true},
		{box, with(box, func(s *Settings) { s.Folder = "/" }), true, false},
		{dav, with(dav, func(s *Settings) { s.Address += "2" }), false, false},
		{dav, with(dav, func(s *Settings) { s.User = "other" }), false, true},
	} {
		if c.a.SameAccess(c.b) != c.same || c.a.SamePlace(c.b) != c.place {
			t.Error(c.a, c.b)
		}
	}
}
