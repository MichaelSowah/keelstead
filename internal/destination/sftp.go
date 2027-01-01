// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"golang.org/x/crypto/ssh"
)

// OwnKey is the SSH key of this server for destinations. It is made from the key
// of the host, so nothing has to be saved. A replacement server gets a new one.
func OwnKey(hostKey []byte) (signer ssh.Signer, public string, err error) {
	seed, err := hkdf.Key(sha256.New, hostKey, nil, "keelstead backup destination ssh key", ed25519.SeedSize)
	if err != nil {
		return nil, "", err
	}
	defer clear(seed)
	signer, err = ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
	if err != nil {
		return nil, "", err
	}
	return signer, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " keelstead", nil
}

var errSeen = errors.New("host key seen")

// LookUpHostKey asks a server for its key and ends the connection before any
// name or credential is sent.
func LookUpHostKey(ctx context.Context, server string, port int) (fingerprint, line string, err error) {
	s := Settings{Kind: SFTP, Server: server, Port: port, User: "nobody"}
	if err = s.Validate(); err != nil {
		return "", "", err
	}
	var seen ssh.PublicKey
	_, _, err = connect(ctx, s, &ssh.ClientConfig{User: "nobody", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		seen = key
		return errSeen
	}})
	if seen == nil {
		if err == nil {
			err = Refused
		}
		return "", "", err
	}
	return ssh.FingerprintSHA256(seen), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(seen))), nil
}

// patient gives up when a connection stands still while somebody waits for it.
// Between two requests it may rest.
type patient struct {
	net.Conn
	mu      sync.Mutex
	waiting int
}

func (p *patient) limit(more int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.waiting += more; p.waiting > 0 {
		_ = p.SetReadDeadline(time.Now().Add(stall))
	} else {
		_ = p.SetReadDeadline(time.Time{})
	}
}

// wait begins a time in which something has to arrive, and returns its end.
func (p *patient) wait() func() {
	p.limit(1)
	return func() { p.limit(-1) }
}

func (p *patient) Read(b []byte) (int, error) {
	p.limit(0)
	return p.Conn.Read(b)
}

func (p *patient) Write(b []byte) (int, error) {
	_ = p.SetWriteDeadline(time.Now().Add(stall))
	return p.Conn.Write(b)
}

func connect(ctx context.Context, s Settings, config *ssh.ClientConfig) (*ssh.Client, *patient, error) {
	if !backup.MaySend(ctx) {
		return nil, nil, Stopped
	}
	address := net.JoinHostPort(s.Server, strconv.Itoa(s.Port))
	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, nil, Unreachable
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	accepted := false
	check := config.HostKeyCallback
	config.HostKeyCallback = func(name string, a net.Addr, key ssh.PublicKey) error {
		err := check(name, a, key)
		accepted = err == nil
		return err
	}
	shake := time.AfterFunc(30*time.Second, func() { conn.Close() })
	line := &patient{Conn: conn}
	defer line.wait()()
	c, channels, requests, err := ssh.NewClientConn(line, address, config)
	if !shake.Stop() && err == nil {
		err = Unreachable
	}
	if err != nil {
		stop()
		conn.Close()
		switch {
		case errors.Is(err, HostKey):
			return nil, nil, HostKey
		case accepted && strings.Contains(err.Error(), "unable to authenticate"):
			return nil, nil, Denied
		// The server has no key of the confirmed kind any more.
		case config.HostKeyAlgorithms != nil && strings.Contains(err.Error(), "no common algorithm for host key"):
			return nil, nil, HostKey
		}
		return nil, nil, Unreachable
	}
	return ssh.NewClient(c, channels, requests), line, nil
}

// algorithms limits the server to the kind of key that was confirmed.
func algorithms(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{key.Type()}
}

func dialSFTP(ctx context.Context, s Settings, c Secret) (Store, error) {
	pinned, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.HostKey))
	if err != nil {
		return nil, HostKey
	}
	auth := []ssh.AuthMethod{ssh.Password(c.Password), ssh.KeyboardInteractive(func(_, _ string, questions []string, echo []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			if echo[i] {
				return nil, Denied
			}
			answers[i] = c.Password
		}
		return answers, nil
	})}
	if s.OwnKey {
		auth = []ssh.AuthMethod{ssh.PublicKeys(c.Signer)}
	}
	client, line, err := connect(ctx, s, &ssh.ClientConfig{User: s.User, Auth: auth, HostKeyAlgorithms: algorithms(pinned), HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if !bytes.Equal(key.Marshal(), pinned.Marshal()) {
			return HostKey
		}
		return nil
	}})
	if err != nil {
		return nil, err
	}
	f := &folder{client: client, line: line}
	if f.base = strings.TrimSuffix(s.Folder, "/"); f.base != "" || strings.HasPrefix(s.Folder, "/") {
		f.base += "/"
	}
	if err = f.start(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// folder speaks version 3 of the SFTP protocol, as far as backups need it.
type folder struct {
	client *ssh.Client
	line   *patient
	in     io.WriteCloser
	out    io.Reader
	base   string
	next   uint32
	// space says that the server can tell how much is free.
	space bool
}

const (
	sftpInit     = 1
	sftpVersion  = 2
	sftpOpen     = 3
	sftpClose    = 4
	sftpRead     = 5
	sftpWrite    = 6
	sftpRemove   = 13
	sftpStat     = 17
	sftpRename   = 18
	sftpStatus   = 101
	sftpHandle   = 102
	sftpData     = 103
	sftpAttrs    = 105
	sftpExtended = 200
	sftpReply    = 201

	// Every server takes pieces of this size.
	piece = 32 << 10
	// window is how many pieces are on their way at once.
	window    = 64
	maxPacket = 256<<10 + 1024
)

func (f *folder) Close() {
	if f.in != nil {
		f.in.Close()
	}
	f.client.Close()
}

func (f *folder) start() error {
	defer f.line.wait()()
	session, err := f.client.NewSession()
	if err != nil {
		return Refused
	}
	if f.in, err = session.StdinPipe(); err != nil {
		return Refused
	}
	if f.out, err = session.StdoutPipe(); err != nil {
		return Refused
	}
	if err = session.RequestSubsystem("sftp"); err != nil {
		return Refused
	}
	if _, err = f.in.Write([]byte{0, 0, 0, 5, sftpInit, 0, 0, 0, 3}); err != nil {
		return Interrupted
	}
	kind, body, err := f.receive()
	if err != nil {
		return err
	}
	if kind != sftpVersion || len(body) < 4 {
		return Refused
	}
	for body = body[4:]; len(body) > 0; {
		var name string
		if name, body, err = text(body); err != nil {
			return err
		}
		if _, body, err = text(body); err != nil {
			return err
		}
		f.space = f.space || name == "statvfs@openssh.com"
	}
	return nil
}

func text(b []byte) (string, []byte, error) {
	if len(b) < 4 || uint64(len(b)-4) < uint64(binary.BigEndian.Uint32(b)) {
		return "", nil, Refused
	}
	n := binary.BigEndian.Uint32(b)
	return string(b[4 : 4+n]), b[4+n:], nil
}

func putText(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
}

func (f *folder) receive() (kind byte, body []byte, err error) {
	defer f.line.wait()()
	var head [5]byte
	if _, err = io.ReadFull(f.out, head[:]); err != nil {
		return 0, nil, Interrupted
	}
	n := binary.BigEndian.Uint32(head[:])
	if n < 1 || n > maxPacket {
		return 0, nil, Refused
	}
	body = make([]byte, n-1)
	if _, err = io.ReadFull(f.out, body); err != nil {
		return 0, nil, Interrupted
	}
	return head[4], body, nil
}

func (f *folder) send(kind byte, body []byte) (id uint32, err error) {
	defer f.line.wait()()
	f.next++
	packet := binary.BigEndian.AppendUint32(make([]byte, 0, len(body)+9), uint32(len(body)+5))
	packet = binary.BigEndian.AppendUint32(append(packet, kind), f.next)
	if _, err = f.in.Write(append(packet, body...)); err != nil {
		return 0, Interrupted
	}
	return f.next, nil
}

// answer reads one reply of any request.
func (f *folder) answer() (id uint32, kind byte, body []byte, err error) {
	if kind, body, err = f.receive(); err != nil {
		return
	}
	if len(body) < 4 {
		return 0, 0, nil, Refused
	}
	return binary.BigEndian.Uint32(body), kind, body[4:], nil
}

// ask sends one request and waits for its reply. A status that is not good comes
// back as an error.
func (f *folder) ask(ctx context.Context, kind byte, body []byte) (byte, []byte, error) {
	if !backup.MaySend(ctx) {
		return 0, nil, Stopped
	}
	id, err := f.send(kind, body)
	if err != nil {
		return 0, nil, err
	}
	got, reply, data, err := f.answer()
	if err != nil {
		return 0, nil, err
	}
	if got != id {
		return 0, nil, Refused
	}
	return reply, data, status(reply, data)
}

var errFailure = errors.New("the server could not do it and gave no reason")
var errEnd = errors.New("end of file")

func status(kind byte, body []byte) error {
	if kind != sftpStatus {
		return nil
	}
	if len(body) < 4 {
		return Refused
	}
	switch binary.BigEndian.Uint32(body) {
	case 0:
		return nil
	case 1:
		return errEnd
	case 2:
		return errMissing
	case 3:
		return Denied
	case 4:
		return errFailure
	case 6, 7:
		return Interrupted
	}
	return Refused
}

func (f *folder) openHandle(ctx context.Context, name string, flags uint32) (string, error) {
	body := binary.BigEndian.AppendUint32(putText(nil, f.base+name), flags)
	if flags == 1 {
		body = binary.BigEndian.AppendUint32(body, 0)
	} else {
		body = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(body, 4), 0600)
	}
	kind, data, err := f.ask(ctx, sftpOpen, body)
	if err != nil {
		return "", err
	}
	if kind != sftpHandle {
		return "", Refused
	}
	handle, _, err := text(data)
	if len(handle) > 256 {
		return "", Refused
	}
	return handle, err
}

func (f *folder) closeHandle(ctx context.Context, handle string) error {
	_, _, err := f.ask(ctx, sftpClose, putText(nil, handle))
	return err
}

// stat tells whether a name exists.
func (f *folder) stat(ctx context.Context, name string) error {
	_, _, err := f.ask(ctx, sftpStat, putText(nil, f.base+name))
	return f.reason(ctx, err)
}

// put writes NAME.part and then gives the file its name, so a transfer that was
// cut off never looks like a whole file. Renaming refuses an existing name in
// version 3, and for a server that does not, the name is looked up before.
func (f *folder) put(ctx context.Context, o object) error {
	if err := f.stat(ctx, o.name); err == nil {
		return errExists
	} else if !errors.Is(err, errMissing) {
		return err
	}
	// Write, create and empty.
	handle, err := f.openHandle(ctx, o.name+".part", 2|8|16)
	if errors.Is(err, errMissing) {
		return NoFolder
	}
	if err != nil {
		return f.reason(ctx, err)
	}
	if err = f.write(ctx, handle, o); err == nil {
		err = f.closeHandle(ctx, handle)
	} else if !lost(err) {
		_ = f.closeHandle(ctx, handle)
	}
	if err == nil {
		_, _, err = f.ask(ctx, sftpRename, putText(putText(nil, f.base+o.name+".part"), f.base+o.name))
	}
	if err != nil {
		err = f.reason(ctx, err)
		if !lost(err) {
			_ = f.removeOne(ctx, o.name+".part")
		}
	}
	return err
}

// lost says that the connection is no longer good for another request.
func lost(err error) bool { return errors.Is(err, Interrupted) || errors.Is(err, Stopped) }

func (f *folder) write(ctx context.Context, handle string, o object) (err error) {
	buffer, waiting := make([]byte, piece), 0
	wait := func() error {
		_, kind, body, err := f.answer()
		if err != nil {
			return err
		}
		waiting--
		if kind != sftpStatus {
			return Refused
		}
		return status(kind, body)
	}
	for at := int64(0); at < o.size && err == nil; {
		if at%(partSize) == 0 && !backup.MaySend(ctx) {
			return Stopped
		}
		n := min(piece, o.size-at)
		if _, e := o.src.ReadAt(buffer[:n], at); e != nil && (e != io.EOF || at+n != o.size) {
			err = errors.New("cannot read the backup")
			break
		}
		body := binary.BigEndian.AppendUint64(putText(nil, handle), uint64(at))
		if _, err = f.send(sftpWrite, putText(body, string(buffer[:n]))); err != nil {
			return err
		}
		at += n
		if waiting++; waiting == window {
			err = wait()
		}
	}
	for waiting > 0 {
		if e := wait(); err == nil || lost(e) {
			if err = e; lost(e) {
				return e
			}
		}
	}
	return err
}

// reason finds out whether a failure without a reason is a full disk.
func (f *folder) reason(ctx context.Context, err error) error {
	if !errors.Is(err, errFailure) {
		return err
	}
	if !f.space {
		return Refused
	}
	kind, data, e := f.ask(ctx, sftpExtended, putText(putText(nil, "statvfs@openssh.com"), f.base+"."))
	// Block size, size of a fragment, blocks, free blocks and those free for us.
	if e == nil && kind == sftpReply && len(data) >= 40 && binary.BigEndian.Uint64(data[32:]) < 64 {
		return Full
	}
	return Refused
}

func (f *folder) remove(ctx context.Context, name string) error {
	if err := f.removeOne(ctx, name+".part"); err != nil {
		return err
	}
	return f.removeOne(ctx, name)
}

func (f *folder) removeOne(ctx context.Context, name string) error {
	_, _, err := f.ask(ctx, sftpRemove, putText(nil, f.base+name))
	if errors.Is(err, errMissing) {
		return nil
	}
	return f.reason(ctx, err)
}

// Only S3 has uploads in parts.
func (f *folder) abandon(context.Context, string, string) error { return nil }

func (f *folder) open(ctx context.Context, name string) (io.ReadCloser, error) {
	handle, err := f.openHandle(ctx, name, 1)
	if err != nil {
		return nil, f.reason(ctx, err)
	}
	return &remoteFile{f: f, ctx: ctx, handle: handle}, nil
}

// remoteFile asks for several pieces at once and gives them out in order.
type remoteFile struct {
	f      *folder
	ctx    context.Context
	handle string
	// asked are the requests on their way, in the order of the file.
	asked []wanted
	ready map[uint32]reply
	at    uint64
	left  []byte
	ended bool
	err   error
}

type wanted struct {
	id   uint32
	at   uint64
	size int
}

type reply struct {
	data []byte
	err  error
}

func (r *remoteFile) ask(at uint64, size int) (wanted, error) {
	body := binary.BigEndian.AppendUint64(putText(nil, r.handle), at)
	id, err := r.f.send(sftpRead, binary.BigEndian.AppendUint32(body, uint32(size)))
	return wanted{id, at, size}, err
}

func (r *remoteFile) wait(id uint32) (reply, error) {
	for {
		if got, found := r.ready[id]; found {
			delete(r.ready, id)
			return got, nil
		}
		from, kind, body, err := r.f.answer()
		if err != nil {
			return reply{}, err
		}
		var got reply
		if got.err = status(kind, body); got.err == nil {
			var data string
			if data, _, err = text(body); err != nil || kind != sftpData {
				return reply{}, Refused
			}
			got.data = []byte(data)
		}
		if r.ready == nil {
			r.ready = map[uint32]reply{}
		}
		r.ready[from] = got
	}
}

func (r *remoteFile) Read(p []byte) (int, error) {
	for len(r.left) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if r.err = r.more(); r.err != nil {
			return 0, r.err
		}
	}
	n := copy(p, r.left)
	r.left = r.left[n:]
	return n, nil
}

func (r *remoteFile) more() error {
	for !r.ended && len(r.asked) < window {
		w, err := r.ask(r.at, piece)
		if err != nil {
			return err
		}
		r.asked = append(r.asked, w)
		r.at += piece
	}
	if len(r.asked) == 0 {
		return io.EOF
	}
	w := r.asked[0]
	r.asked = r.asked[1:]
	got, err := r.wait(w.id)
	if err != nil {
		return err
	}
	if errors.Is(got.err, errEnd) {
		r.ended = true
		return nil
	}
	if errors.Is(got.err, errFailure) {
		return Refused
	}
	if got.err != nil {
		return got.err
	}
	if len(got.data) == 0 || len(got.data) > w.size {
		return Refused
	}
	r.left = got.data
	if len(got.data) == w.size {
		return nil
	}
	// A short piece: ask for the rest of it before going on.
	rest, err := r.ask(w.at+uint64(len(got.data)), w.size-len(got.data))
	r.asked = append([]wanted{rest}, r.asked...)
	return err
}

// Close takes the answers that are still on their way, so that the next request
// finds its own.
func (r *remoteFile) Close() error {
	if lost(r.err) {
		return r.err
	}
	for _, w := range r.asked {
		if _, err := r.wait(w.id); err != nil {
			return err
		}
	}
	r.asked = nil
	return r.f.closeHandle(r.ctx, r.handle)
}
