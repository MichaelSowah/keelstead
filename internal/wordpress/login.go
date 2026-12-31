// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PassLife is how long a pass can be used.
const PassLife = time.Minute

// LoginOption is how the names of the options begin that hold a login.
const LoginOption = "keelstead_login_"

// Login is what the database of a site keeps of one login. Name has only the
// fingerprint of the pass, so nobody can log in with a copy of the database. Value
// begins with the ten digits of the time when it ends.
type Login struct{ Name, Value string }

// NewLogin makes a random pass for one browser that can log in once as an
// administrator, at this address. Browser is the digest of a secret that this
// browser keeps in a cookie. No key of the site is part of it: whoever finds out
// that key must not be able to make a pass.
func NewLogin(address, administrator, browser string, now time.Time) (pass string, l Login, err error) {
	if address == "" || administrator == "" {
		return "", l, errors.New("this WordPress has no address or administrator")
	}
	data, err := json.Marshal(struct {
		Address string `json:"address"`
		User    string `json:"user"`
		Browser string `json:"browser"`
	}{strings.TrimRight(address, "/"), administrator, browser})
	if err != nil {
		return "", l, err
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return "", l, err
	}
	pass = base64.RawURLEncoding.EncodeToString(secret)
	mark := sha256.Sum256([]byte(pass))
	return pass, Login{LoginOption + hex.EncodeToString(mark[:]), LoginEnd(now.Add(PassLife)) + string(data)}, nil
}

// LoginEnd is the time in front of a value, always as long.
func LoginEnd(at time.Time) string { return fmt.Sprintf("%010d", at.Unix()) }
