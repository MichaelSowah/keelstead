// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestCIRequest(t *testing.T) {
	image := "ghcr.io/demo/api@sha256:" + strings.Repeat("a", 64)
	n, ref, err := ciRequest("deploy 7 " + image)
	if err != nil || n != 7 || ref != image {
		t.Fatal(n, ref, err)
	}
	for _, v := range []string{"", "site run", "deploy 0 ghcr.io/demo/api:tag", "deploy -1 " + image, "deploy 00 " + image, "deploy 0 " + image + " extra", "deploy 0 " + image + "\n", "deploy  0 " + image, "deploy 0 other.test " + image} {
		if _, _, err := ciRequest(v); err == nil {
			t.Fatal(v)
		}
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	got, actor, err := ciKey(strings.NewReader(line + " runner\n"))
	if err != nil || got != line || len(actor) != 64 {
		t.Fatal(err)
	}
	for _, v := range []string{"invalid", line + "\n" + line, "restrict " + line, strings.Repeat("x", 4097)} {
		if _, _, err = ciKey(strings.NewReader(v)); err == nil {
			t.Fatal("unexpected key")
		}
	}
}
