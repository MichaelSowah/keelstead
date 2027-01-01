// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"unicode/utf8"
)

// FactorKey is the key as text and the address the page draws as a QR code.
type FactorKey struct {
	Key     string `json:"key"`
	Address string `json:"address"`
}

// CodeWarning tells the operator that someone knew the password.
type CodeWarning struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
	Last  string `json:"lastAt"`
}

// SixDigits is a code as an authenticator app shows it, without spaces.
var SixDigits = regexp.MustCompile(`^[0-9]{6}$`)

// proofBody reads an object with a password, a code, an email or several of them,
// and nothing else. Like every form with a password it refuses duplicate keys and trailing
// JSON. A field that is missing comes back empty.
func proofBody(r *http.Request) (email string, password, code []byte) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		return "", nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 8193))
	defer clear(data)
	if err != nil || len(data) > 8192 || !utf8.Valid(data) {
		return "", nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return "", nil, nil
	}
	var pw, digits string
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return "", nil, nil
		}
		switch {
		case name == "password" && pw == "":
			if d.Decode(&pw) != nil || pw == "" || len(pw) > 1024 {
				return "", nil, nil
			}
		case name == "code" && digits == "":
			if d.Decode(&digits) != nil || !SixDigits.MatchString(digits) {
				return "", nil, nil
			}
		case name == "email" && email == "":
			if d.Decode(&email) != nil || email == "" || len(email) > 254 {
				return "", nil, nil
			}
		default:
			return "", nil, nil
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return "", nil, nil
	}
	return email, []byte(pw), []byte(digits)
}

// parseTwoFactor accepts exactly the fields each step needs.
func parseTwoFactor(r *http.Request, q *Request) {
	email, password, code := proofBody(r)
	action := ""
	switch r.URL.Path {
	case "/api/v1/two-factor/enroll":
		if len(password) > 0 && len(code) == 0 {
			action = "two_factor_enroll"
		}
	case "/api/v1/two-factor/confirm":
		if len(password) == 0 && len(code) > 0 {
			action = "two_factor_confirm"
		}
	case "/api/v1/two-factor/off":
		if len(password) > 0 && len(code) > 0 {
			action = "two_factor_off"
		}
	}
	if action == "" || email != "" {
		clear(password)
		return
	}
	q.Action, q.Password, q.Code = action, password, code
}
