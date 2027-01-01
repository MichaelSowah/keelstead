// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"maps"
	"net/netip"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

// waitTable holds who has to wait at the public address after wrong passwords: a
// network, a browser, or an account as strangers try it. The keys are digests.
const waitTable = `CREATE TABLE sign_in_waits(
 key BLOB PRIMARY KEY CHECK(length(key)=32), failures INTEGER NOT NULL,
 last INTEGER NOT NULL, retry INTEGER NOT NULL
) STRICT`

// Nobody at the public address can make the owner wait.
//
// The tunnel keeps the count of the account that it always had, and strangers
// never touch it. A browser that signed in before has a count of its own. Everyone
// else counts by address, and a fresh address never waits for the mistakes of
// others. While many addresses try one account, each of them waits longer.
const (
	// waitLife is how long wrong passwords at the public address are remembered.
	waitLife = time.Hour
	// waitMost is the longest wait, and waitRows how many counts are kept.
	waitMost = 900
	waitRows = 4096
	// besieged is how many wrong passwords of strangers in an hour make them wait
	// longer for this account.
	besieged = 20
	// A provider can give one customer 65536 networks of IPv6. From wideFree wrong
	// passwords on, they count together too.
	wideFree = 16
	// browserLife is how long a browser is known after a sign-in.
	browserLife = 90 * 24 * time.Hour
)

// pause is the wait after so many wrong passwords in a row.
type pause func(failures int64) int64

func doubling(failures, most int64) int64 {
	return min(most, int64(1)<<min(20, max(0, failures-1)))
}

func wrongHere(n int64) int64    { return doubling(n, waitMost) }
func wrongLonger(n int64) int64  { return doubling(n+5, waitMost) }
func wrongKnown(n int64) int64   { return doubling(n, 30) }
func wrongCounted(n int64) int64 { return 0 }
func wrongWide(n int64) int64 {
	if n <= wideFree {
		return 0
	}
	return doubling(n-wideFree, waitMost)
}

// waitKey hides which address or account a count belongs to.
func (a *authenticator) waitKey(kind string, of string) []byte {
	return a.s.mac("wait/"+kind+"/v1", []byte(of))
}

// neighbours is the smallest network that one customer surely has for himself.
func neighbours(address netip.Addr) string {
	bits := 32
	if address.Is6() {
		bits = 64
	}
	return netip.PrefixFrom(address, bits).Masked().String()
}

// waiting returns how many seconds this count still has to wait.
func (a *authenticator) waiting(ctx context.Context, db countReader, key []byte) (int64, error) {
	var retry int64
	err := db.QueryRowContext(ctx, "SELECT retry FROM sign_in_waits WHERE key=?", key).Scan(&retry)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// A clock that was set back cannot make the wait longer than the longest.
	return min(waitMost, max(0, (retry-a.now().UnixMilli()+999)/1000)), nil
}

type countReader interface {
	executor
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (a *authenticator) failures(ctx context.Context, tx countReader, key []byte) (n int64, err error) {
	err = tx.QueryRowContext(ctx, "SELECT failures FROM sign_in_waits WHERE key=? AND last>?", key, a.now().Add(-waitLife).UnixMilli()).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return n, err
}

// missed counts one wrong password and makes room for it.
func (a *authenticator) missed(ctx context.Context, tx countReader, key []byte, wait pause) error {
	now := a.now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sign_in_waits WHERE last<=? OR key IN (
 SELECT key FROM sign_in_waits WHERE key<>? ORDER BY last DESC LIMIT -1 OFFSET ?)`, now-waitLife.Milliseconds(), key, waitRows-1); err != nil {
		return err
	}
	n, err := a.failures(ctx, tx, key)
	if err != nil {
		return err
	}
	n++
	_, err = tx.ExecContext(ctx, `INSERT INTO sign_in_waits VALUES(?,?,?,?)
 ON CONFLICT(key) DO UPDATE SET failures=excluded.failures,last=excluded.last,retry=excluded.retry`, key, n, now, now+wait(n)*1000)
	return err
}

// counted is one count that a wrong password at the public address goes to.
type counted struct {
	key  []byte
	wait pause
}

// outsider has the counts of a sign-in at the public address.
type outsider struct {
	a      *authenticator
	counts []counted
}

// outside fills in which counts a sign-in at the public address belongs to, and
// returns how long it has to wait. The counts of the account itself stay out of it.
func (a *authenticator) outside(ctx context.Context, r management.Request, p *signer) (wait int64, err error) {
	if r.Action != "login" || a.panelOf(r.Host) == "" {
		return 0, nil
	}
	p.failures, p.last, p.retry = 0, 0, 0
	p.outside = &outsider{a: a}
	if browser := a.knownBrowser(r.Known, *p); browser != "" {
		p.outside.counts = []counted{{a.waitKey("browser", browser), wrongKnown}}
	} else {
		address, err := netip.ParseAddr(r.Address)
		if err != nil {
			return 0, errors.New("the address of the visitor is missing")
		}
		account := counted{a.waitKey("account", p.id+"\x00"+string(p.unknown)), wrongCounted}
		n, err := a.failures(ctx, a.s.db, account.key)
		if err != nil {
			return 0, err
		}
		here := counted{a.waitKey("address", neighbours(address)), wrongHere}
		if n >= besieged {
			here.wait = wrongLonger
		}
		p.outside.counts = []counted{here, account}
		if address.Is6() {
			p.outside.counts = append(p.outside.counts, counted{a.waitKey("address", netip.PrefixFrom(address, 48).Masked().String()), wrongWide})
		}
	}
	return p.outside.left(ctx, a.s.db)
}

// left is how many seconds this visitor still has to wait.
func (o *outsider) left(ctx context.Context, db countReader) (wait int64, err error) {
	for _, c := range o.counts {
		one, err := o.a.waiting(ctx, db, c.key)
		if err != nil {
			return 0, err
		}
		wait = max(wait, one)
	}
	return wait, nil
}

// The page sends the password first and asks for a code after the refusal. That
// refusal counts like a wrong password, so that nobody learns that it was right.
// Once the code came too, it is taken back. Otherwise a few colleagues behind one
// address would lock each other out. Nothing else is taken back, so somebody with an
// account cannot clear the count of other attempts.
type expectedCode struct {
	refusals int64
	last     time.Time
}

const expectedMost = 1024

func (o *outsider) expected(p signer) string { return p.id + string(o.counts[0].key) }

func (a *authenticator) expectCode(p signer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now, key := a.now(), p.outside.expected(p)
	maps.DeleteFunc(a.expected, func(_ string, e expectedCode) bool { return now.Sub(e.last).Abs() >= waitLife })
	if a.expected == nil || len(a.expected) >= expectedMost {
		a.expected = map[string]expectedCode{}
	}
	a.expected[key] = expectedCode{a.expected[key].refusals + 1, now}
}

func (a *authenticator) takeBack(ctx context.Context, tx countReader, p signer) error {
	a.mu.Lock()
	e := a.expected[p.outside.expected(p)]
	a.mu.Unlock()
	if e.refusals == 0 || a.now().Sub(e.last).Abs() >= waitLife {
		return nil
	}
	for _, c := range p.outside.counts {
		if _, err := tx.ExecContext(ctx, "UPDATE sign_in_waits SET failures=max(0,failures-?) WHERE key=?", e.refusals, c.key); err != nil {
			return err
		}
	}
	return nil
}

func (a *authenticator) codeCame(p signer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.expected, p.outside.expected(p))
}

// delay does for the public address what signer.delay does for the tunnel.
func (o *outsider) delay(ctx context.Context, tx countReader, p signer, wrong bool) error {
	if !wrong {
		// Only the lock for writing, and the account as it was.
		if p.unknown != nil {
			_, err := tx.ExecContext(ctx, "UPDATE access SET enabled=enabled")
			return err
		}
		ok, err := changed(tx.ExecContext(ctx, "UPDATE accounts SET failures=failures WHERE id=? AND generation=? AND verifier=?", p.id, p.generation, p.verifier))
		if err == nil && !ok {
			err = errors.New("credentials changed")
		}
		return err
	}
	for _, c := range o.counts {
		if err := o.a.missed(ctx, tx, c.key, c.wait); err != nil {
			return err
		}
	}
	return nil
}

// newBrowser is a value for the browser that just signed in. It opens nothing. It
// only gives this browser a count of its own for this one account, until the
// password changes.
func (a *authenticator) newBrowser(p signer) string {
	b := make([]byte, 24, 24+32)
	rand.Read(b[:16])
	binary.BigEndian.PutUint64(b[16:], uint64(a.now().Add(browserLife).Unix()))
	return base64.RawURLEncoding.EncodeToString(append(b, a.browserSeal(b, p)...))
}

func (a *authenticator) browserSeal(b []byte, p signer) []byte {
	return a.s.mac("browser/"+p.id+"/v1", append(append([]byte{}, p.verifier...), b...))
}

func (a *authenticator) knownBrowser(value string, p signer) string {
	b, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(b) != 56 || p.id == "" || int64(binary.BigEndian.Uint64(b[16:24])) <= a.now().Unix() || !hmac.Equal(b[24:], a.browserSeal(b[:24], p)) {
		return ""
	}
	return string(b[:16])
}

func sameText(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

// The password helper works on one password at a time. In this order they get it:
const (
	first     = iota // the tunnel, and whoever is signed in
	returning        // a known browser at the public address
	stranger
)

// turnWait is how long somebody waits for the helper.
const turnWait = 2 * time.Second

// places is how many can wait in each group. Whoever finds no place hears it at once.
var places = [...]int{first: 8, returning: 4, stranger: 2}

// turns is a lock that is handed over by group.
type turns struct {
	mu      sync.Mutex
	held    bool
	waiting [len(places)][]chan struct{}
}

func (t *turns) TryLock() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held {
		return false
	}
	t.held = true
	return true
}

func (t *turns) Lock() { t.take(context.Background(), first, 1<<20) }

// take waits for the lock, if there is a place to wait.
func (t *turns) take(ctx context.Context, group, room int) bool {
	t.mu.Lock()
	if !t.held {
		t.held = true
		t.mu.Unlock()
		return true
	}
	if len(t.waiting[group]) >= room {
		t.mu.Unlock()
		return false
	}
	mine := make(chan struct{})
	t.waiting[group] = append(t.waiting[group], mine)
	t.mu.Unlock()
	select {
	case <-mine:
		return true
	case <-ctx.Done():
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, c := range t.waiting[group] {
		if c == mine {
			t.waiting[group] = append(t.waiting[group][:i], t.waiting[group][i+1:]...)
			return false
		}
	}
	return true // It came at the same moment.
}

func (t *turns) Unlock() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for group, list := range t.waiting {
		if len(list) > 0 {
			t.waiting[group] = list[1:]
			close(list[0])
			return
		}
	}
	t.held = false
}

// queueUp gets the password helper for a request. Somebody who has to wait anyway
// does not take a place. An empty answer means that the caller has the lock.
func (a *authenticator) queueUp(ctx context.Context, r management.Request) (management.Response, error) {
	group := first
	if r.Action == "login" && a.panelOf(r.Host) != "" {
		group = stranger
		who, refused, err := a.signer(ctx, r)
		if err != nil {
			return management.Response{}, err
		}
		if refused != "" {
			return a.deny(ctx, refused), nil
		}
		wait, err := a.outside(ctx, r, &who)
		if err != nil || wait > 0 {
			return a.throttled(ctx, wait), err
		}
		if a.knownBrowser(r.Known, who) != "" {
			group = returning
		}
	}
	ctx, cancel := context.WithTimeout(ctx, turnWait)
	defer cancel()
	if !a.hashing.take(ctx, group, places[group]) {
		res := a.deny(ctx, "busy")
		res.Retry = 1
		return res, nil
	}
	return management.Response{}, nil
}

func (a *authenticator) throttled(ctx context.Context, wait int64) management.Response {
	res := a.deny(ctx, "throttled")
	res.Retry = int(wait)
	return res
}
