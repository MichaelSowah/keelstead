// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"encoding/base32"
	"net/url"
	"testing"
	"time"
)

// The published vectors: RFC 4226 appendix D has the six-digit codes of the
// first ten counters, RFC 6238 appendix B the SHA-1 codes for six times. The
// latter have eight digits, and a shorter code is their last six.
func TestPublishedCodes(t *testing.T) {
	secret := []byte("12345678901234567890")
	for i, want := range []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"} {
		if got := string(codeAt(secret, int64(i))); got != want {
			t.Errorf("counter %d: %s, want %s", i, got, want)
		}
	}
	for at, want := range map[int64]string{
		59: "94287082", 1111111109: "07081804", 1111111111: "14050471", 1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130",
	} {
		if got := string(codeAt(secret, codeStep(time.Unix(at, 0)))); got != want[2:] {
			t.Errorf("time %d: %s, want %s", at, got, want[2:])
		}
	}
}

func TestJudgeCode(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1_800_000_010, 0)
	s := codeStep(now)
	for _, tc := range []struct {
		name     string
		step     int64
		last     int64
		verdict  codeVerdict
		accepted int64
	}{
		{"this step", s, s - 5, codeFresh, s},
		{"one step late", s - 1, s - 5, codeFresh, s - 1},
		{"one step early", s + 1, s - 5, codeFresh, s + 1},
		{"two steps late", s - 2, s - 5, codeWrong, 0},
		{"two steps early", s + 2, s - 5, codeWrong, 0},
		{"used", s, s, codeSpent, 0},
		{"older than the used one", s - 1, s, codeSpent, 0},
		{"used early", s + 1, s + 1, codeSpent, 0},
		{"next after the used one", s + 1, s, codeFresh, s + 1},
		{"clock set back", s, s + 100, codeAhead, 0},
	} {
		if v, at := judgeCode(secret, codeAt(secret, tc.step), tc.last, now); v != tc.verdict || at != tc.accepted {
			t.Errorf("%s: %d %d", tc.name, v, at)
		}
	}
	for _, bad := range []string{"", "12345", "1234567", "12345a", " 12345", "１２"} {
		if validCode([]byte(bad)) {
			t.Error("accepted", bad)
		}
		if v, _ := judgeCode(secret, []byte(bad), 0, now); v != codeWrong {
			t.Error("matched", bad)
		}
	}
	if codeWait(s, now) != 20 || codeWait(s+1, now) != 50 || codeWait(s-1, now) != 1 {
		t.Error(codeWait(s, now), codeWait(s+1, now), codeWait(s-1, now))
	}
	if !clockOff(secret, codeAt(secret, s+240), now) || !clockOff(secret, codeAt(secret, s-1440), now) || clockOff(secret, codeAt(secret, s+1500), now) {
		t.Error("wrong clock")
	}
}

func TestFactorAddress(t *testing.T) {
	secret := bytes.Repeat([]byte{0xa5}, factorSecret)
	u, err := url.Parse(factorAddress(secret, "web 1"))
	must(t, err)
	q := u.Query()
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Keelstead:web 1" || q.Get("issuer") != "Keelstead" || q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" || q.Get("period") != "30" {
		t.Fatal(u)
	}
	raw, err := base32.StdEncoding.DecodeString(q.Get("secret"))
	if err != nil || !bytes.Equal(raw, secret) || q.Get("secret") != factorKey(secret) {
		t.Fatal(err)
	}
}
