// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// MySQL keeps $A$, the rounds in thousands as three hexadecimal digits, $, a
// salt of 20 characters and 43 characters made from the password. Written as
// one hexadecimal number, no character of the salt can end a statement.
const (
	kept      = "$A$005$"
	rounds    = 5000
	saltBytes = 20
	hashBytes = 43
)

const letters = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var stored = regexp.MustCompile("^0x[0-9A-F]+$")

// Verifier is what MySQL stores in place of a password.
func Verifier(password string) (string, error) {
	if password == "" {
		return "", errors.New("database password required")
	}
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	for i := range salt {
		salt[i] = letters[salt[i]%64]
	}
	return verifierOf(password, string(salt)), nil
}

func verifierOf(password, salt string) string {
	return "0x" + strings.ToUpper(hex.EncodeToString([]byte(kept+salt+crypt(password, salt, rounds))))
}

func saltOf(v string) (string, bool) {
	if !stored.MatchString(v) {
		return "", false
	}
	raw, err := hex.DecodeString(v[2:])
	if err != nil || len(raw) != len(kept)+saltBytes+hashBytes || !strings.HasPrefix(string(raw), kept) {
		return "", false
	}
	return string(raw[len(kept) : len(kept)+saltBytes]), true
}

// IsVerifier reports whether somebody can log in with a password that the
// server keeps as v. An account without a password has none.
func IsVerifier(v string) bool {
	_, ok := saltOf(v)
	return ok
}

// Matches reports whether v stands for this password.
func Matches(v, password string) bool {
	salt, ok := saltOf(v)
	return ok && hmac.Equal([]byte(verifierOf(password, salt)), []byte(v))
}

// crypt is the SHA-256 method of crypt(3) without its prefix. MySQL uses it
// with a longer salt.
func crypt(password, salt string, rounds int) string {
	p, s := []byte(password), []byte(salt)
	fill := func(sum []byte, n int) (out []byte) {
		for len(out) < n {
			out = append(out, sum[:min(len(sum), n-len(out))]...)
		}
		return out
	}
	b := sha256.New()
	b.Write(p)
	b.Write(s)
	b.Write(p)
	mixed := b.Sum(nil)

	a := sha256.New()
	a.Write(p)
	a.Write(s)
	a.Write(fill(mixed, len(p)))
	for n := len(p); n > 0; n >>= 1 {
		if n&1 == 1 {
			a.Write(mixed)
		} else {
			a.Write(p)
		}
	}
	sum := a.Sum(nil)

	dp := sha256.New()
	for range p {
		dp.Write(p)
	}
	ds := sha256.New()
	for range 16 + int(sum[0]) {
		ds.Write(s)
	}
	pass, salted := fill(dp.Sum(nil), len(p)), fill(ds.Sum(nil), len(s))
	for i := range rounds {
		c := sha256.New()
		if i%2 == 1 {
			c.Write(pass)
		} else {
			c.Write(sum)
		}
		if i%3 != 0 {
			c.Write(salted)
		}
		if i%7 != 0 {
			c.Write(pass)
		}
		if i%2 == 1 {
			c.Write(sum)
		} else {
			c.Write(pass)
		}
		sum = c.Sum(nil)
	}

	var out []byte
	put := func(v, n int) {
		for range n {
			out = append(out, letters[v&63])
			v >>= 6
		}
	}
	for n := range 10 {
		i := n * 21 % 30
		put(int(sum[i])<<16|int(sum[(i+10)%30])<<8|int(sum[(i+20)%30]), 4)
	}
	put(int(sum[31])<<8|int(sum[30]), 3)
	return string(out)
}
