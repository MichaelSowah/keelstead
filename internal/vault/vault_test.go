// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package vault

import (
	"bytes"
	"strings"
	"testing"
)

func TestRecordBinding(t *testing.T) {
	key := Generate()
	scope := Scope{Site: "a:b", Environment: "c", Name: "password"}
	value := []byte("highly distinctive demo value")
	first, err := Seal(key, scope, value)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Seal(key, scope, value)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first.Nonce, next.Nonce) || bytes.Equal(first.Ciphertext, next.Ciphertext) {
		t.Fatal("repeated encryption")
	}
	for _, changed := range []Scope{
		{"a", "b:c", "password"}, {"other", "c", "password"}, {"a:b", "other", "password"}, {"a:b", "c", "token"}, {},
	} {
		if _, err = Open(key, changed, first); err == nil {
			t.Fatal("accepted moved record")
		}
	}
	if _, err = Open(Generate(), scope, first); err == nil {
		t.Fatal("accepted wrong key")
	}
	for _, bad := range []Record{{1, first.Nonce, first.Ciphertext}, {1, nil, first.Ciphertext}, {1, first.Nonce, first.Ciphertext[1:]}} {
		if _, err = Open(key, scope, bad); err == nil {
			t.Fatal("accepted modified record")
		}
	}
}

func TestRecipientRedaction(t *testing.T) {
	const input = "AGE-SECRET-KEY-PRIVATE-INPUT"
	if _, err := Recipient(input); err == nil || strings.Contains(err.Error(), input) {
		t.Fatal("unsafe recipient handling")
	}
}
