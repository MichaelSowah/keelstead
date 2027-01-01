// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package standin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Box is an SFTP server with files in memory. Change its fields only under Lock.
type Box struct {
	sync.Mutex
	User, Password string
	// Key is a line of authorized_keys that may sign in.
	Key string
	// Host is the key that the server shows.
	Host ssh.Signer
	// Folder is the only one that exists.
	Folder string
	Files  map[string][]byte
	// Denied are kinds of requests without a right.
	Denied map[byte]bool
	// Room is how many bytes fit, or 0 without an end.
	Room int
	// CutAfter breaks the connection after so many bytes.
	CutAfter int
	Spoil    bool
	// Short answers each request for data with at most so many bytes.
	Short int
	// Logins are the names that tried to sign in.
	Logins  []string
	Renamed []string
	listen  net.Listener
	written int
}

// NewHostKey makes a key for a server.
func NewHostKey(t testing.TB) ssh.Signer {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func NewBox(t testing.TB) *Box {
	b := &Box{User: "robot", Password: "sftp-SECRET", Folder: "backups", Host: NewHostKey(t), Files: map[string][]byte{}, Denied: map[byte]bool{}}
	var err error
	if b.listen, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.listen.Close() })
	go func() {
		for {
			c, err := b.listen.Accept()
			if err != nil {
				return
			}
			go b.talk(c)
		}
	}()
	return b
}

func (b *Box) Address() (string, int) {
	host, port, _ := net.SplitHostPort(b.listen.Addr().String())
	n, _ := strconv.Atoi(port)
	return host, n
}

// Stop closes the port.
func (b *Box) Stop() { b.listen.Close() }

func (b *Box) Keys() []string {
	b.Lock()
	defer b.Unlock()
	return slices.Sorted(maps.Keys(b.Files))
}

func (b *Box) talk(c net.Conn) {
	defer c.Close()
	b.Lock()
	host := b.Host
	b.Unlock()
	note := func(user string) {
		b.Lock()
		defer b.Unlock()
		b.Logins = append(b.Logins, user)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(m ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			note(m.User())
			if b.Password == "" || m.User() != b.User || string(password) != b.Password {
				return nil, io.EOF
			}
			return nil, nil
		},
		PublicKeyCallback: func(m ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			note(m.User())
			want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(b.Key))
			if err != nil || m.User() != b.User || !bytes.Equal(want.Marshal(), key.Marshal()) {
				return nil, io.EOF
			}
			return nil, nil
		},
	}
	config.AddHostKey(host)
	_, channels, requests, err := ssh.NewServerConn(c, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for next := range channels {
		channel, asked, err := next.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range asked {
				ok := r.Type == "subsystem" && string(r.Payload[4:]) == "sftp"
				_ = r.Reply(ok, nil)
				if ok {
					go func() { b.files(c, channel); channel.Close() }()
				}
			}
		}()
	}
}

func lengthened(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
}

func (b *Box) files(conn net.Conn, rw io.ReadWriter) {
	handles := map[string]string{}
	for {
		var head [4]byte
		if _, err := io.ReadFull(rw, head[:]); err != nil {
			return
		}
		packet := make([]byte, binary.BigEndian.Uint32(head[:]))
		if _, err := io.ReadFull(rw, packet); err != nil {
			return
		}
		reply := b.answer(packet, handles)
		if reply == nil {
			conn.Close()
			return
		}
		if _, err := rw.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(reply))), reply...)); err != nil {
			return
		}
	}
}

func (b *Box) answer(packet []byte, handles map[string]string) []byte {
	b.Lock()
	defer b.Unlock()
	if packet[0] == 1 {
		return lengthened(lengthened([]byte{2, 0, 0, 0, 3}, "statvfs@openssh.com"), "2")
	}
	kind, id, rest := packet[0], packet[1:5], packet[5:]
	number := func() uint32 { n := binary.BigEndian.Uint32(rest); rest = rest[4:]; return n }
	word := func() string { n := number(); s := string(rest[:n]); rest = rest[n:]; return s }
	state := func(code uint32) []byte {
		out := binary.BigEndian.AppendUint32(append([]byte{101}, id...), code)
		return lengthened(lengthened(out, "secret detail"), "en")
	}
	first := word()
	if b.Denied[kind] {
		return state(3)
	}
	here := b.Folder == "" || strings.HasPrefix(first, b.Folder+"/")
	file, found := b.Files[first]
	switch kind {
	case 3: // open
		flags := number()
		switch {
		case !here, flags == 1 && !found:
			return state(2)
		case flags != 1:
			b.Files[first] = nil
		}
		handle := strconv.Itoa(len(handles) + 1)
		handles[handle] = first
		return lengthened(append([]byte{102}, id...), handle)
	case 4: // close
		return state(0)
	case 5: // read
		at, size := int(binary.BigEndian.Uint64(rest)), int(binary.BigEndian.Uint32(rest[8:]))
		data := slices.Clone(b.Files[handles[first]])
		if b.Spoil {
			data[len(data)-1]++
		}
		if at >= len(data) {
			return state(1)
		}
		if b.Short > 0 {
			size = min(size, b.Short)
		}
		return lengthened(append([]byte{103}, id...), string(data[at:min(len(data), at+size)]))
	case 6: // write
		at := int(binary.BigEndian.Uint64(rest))
		rest = rest[8:]
		data, name := word(), handles[first]
		used := len(data)
		for _, f := range b.Files {
			used += len(f)
		}
		if b.Room > 0 && used > b.Room {
			return state(4)
		}
		if b.written += len(data); b.CutAfter > 0 && b.written > b.CutAfter {
			return nil
		}
		if at != len(b.Files[name]) {
			return state(4)
		}
		b.Files[name] = append(b.Files[name], data...)
		return state(0)
	case 13: // remove
		if !found {
			return state(2)
		}
		delete(b.Files, first)
		return state(0)
	case 17: // stat
		if !found {
			return state(2)
		}
		return append(append([]byte{105}, id...), 0, 0, 0, 0)
	case 18: // rename, which refuses an existing name
		to := word()
		if _, taken := b.Files[to]; taken || !found {
			return state(4)
		}
		delete(b.Files, first)
		b.Files[to] = file
		b.Renamed = append(b.Renamed, to)
		return state(0)
	case 200: // free space
		free := uint64(1 << 20)
		if b.Room > 0 {
			free = 0
		}
		out := append([]byte{201}, id...)
		for _, n := range []uint64{4096, 4096, 1 << 20, free, free, 0, 0, 0, 0, 0, 255} {
			out = binary.BigEndian.AppendUint64(out, n)
		}
		return out
	}
	return state(8)
}
