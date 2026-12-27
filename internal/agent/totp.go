// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

// Codes follow RFC 6238 with the values every authenticator app supports:
// SHA-1, six digits and steps of 30 seconds.
const (
	codeDigits = 6
	codePeriod = 30
	// RFC 4226 recommends 160 bits, the size of the hash.
	factorSecret = 20
	// clockReach is how far, in steps, a wrong clock is recognised when
	// two-factor login is turned on. It covers 12 hours each way.
	clockReach = 12 * 60 * 60 / codePeriod
)

func codeStep(now time.Time) int64 { return now.Unix() / codePeriod }

// codeAt is HOTP from RFC 4226 for one time step.
func codeAt(secret []byte, step int64) []byte {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	h.Write(counter[:])
	sum := h.Sum(nil)
	at := sum[len(sum)-1] & 15
	n := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Appendf(nil, "%0*d", codeDigits, n%1_000_000)
}

func validCode(code []byte) bool {
	if len(code) != codeDigits {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

type codeVerdict int

const (
	codeWrong codeVerdict = iota
	codeFresh
	// codeSpent is right, but its step or a later one was accepted before.
	codeSpent
	// codeAhead is right too, but the last accepted step is in the future. The
	// server's clock was set back since.
	codeAhead
)

// judgeCode accepts the step of now, the one before and the one after. A code
// is only good for a step later than the last accepted one. It always
// computes all three codes, so the time says nothing about which one matched.
func judgeCode(secret, code []byte, last int64, now time.Time) (codeVerdict, int64) {
	verdict, accepted := codeWrong, int64(0)
	current := codeStep(now)
	for step := current - 1; step <= current+1; step++ {
		if subtle.ConstantTimeCompare(codeAt(secret, step), code) != 1 {
			continue
		}
		switch {
		case step > last:
			// The earliest fresh step leaves the later codes usable.
			if verdict != codeFresh {
				verdict, accepted = codeFresh, step
			}
		case verdict == codeFresh:
		case last > current+1:
			verdict = codeAhead
		default:
			verdict = codeSpent
		}
	}
	return verdict, accepted
}

// codeWait is the time in seconds until a code for a later step than last.
func codeWait(last int64, now time.Time) int {
	return int(max(1, (last+1)*codePeriod-now.Unix()))
}

// clockOff finds a code that is right for another time of the day. It serves
// only the message at enrollment, where the person holds the key anyway.
func clockOff(secret, code []byte, now time.Time) bool {
	current := codeStep(now)
	for step := current - clockReach; step <= current+clockReach; step++ {
		if subtle.ConstantTimeCompare(codeAt(secret, step), code) == 1 {
			return true
		}
	}
	return false
}

func factorKey(secret []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
}

// factorAddress is what the QR code holds. Its form is the Key URI format of
// the authenticator apps.
func factorAddress(secret []byte, server string) string {
	q := url.Values{"secret": {factorKey(secret)}, "issuer": {"Keelstead"}, "algorithm": {"SHA1"}, "digits": {fmt.Sprint(codeDigits)}, "period": {fmt.Sprint(codePeriod)}}
	return "otpauth://totp/" + url.PathEscape("Keelstead:"+server) + "?" + q.Encode()
}
