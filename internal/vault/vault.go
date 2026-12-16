// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package vault seals individual records and exports the host key to an age recipient.
package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strings"

	"filippo.io/age"
	"golang.org/x/crypto/chacha20poly1305"
)

const Version = 2

type Scope struct{ Site, Environment, Name string }

type Record struct {
	Version           int
	Nonce, Ciphertext []byte
}

// Length prefixes keep all three fields unambiguous, including embedded separators.
func (s Scope) associatedData(version int) ([]byte, error) {
	b := binary.BigEndian.AppendUint64([]byte("keelstead/secret/"), uint64(version))
	for _, v := range []string{s.Site, s.Environment, s.Name} {
		if v == "" {
			return nil, errors.New("incomplete secret scope")
		}
		b = binary.BigEndian.AppendUint64(b, uint64(len(v)))
		b = append(b, v...)
	}
	return b, nil
}

func Generate() []byte {
	key := make([]byte, chacha20poly1305.KeySize)
	rand.Read(key)
	return key
}

func Seal(key []byte, s Scope, value []byte) (Record, error) {
	return SealVersion(key, s, value, Version)
}

// SealVersion keeps an existing installation on its original key generation.
func SealVersion(key []byte, s Scope, value []byte, version int) (Record, error) {
	if version < 1 || version > Version {
		return Record{}, errors.New("unsupported key version")
	}
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return Record{}, err
	}
	aad, err := s.associatedData(version)
	if err != nil {
		return Record{}, err
	}
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return Record{version, nonce, a.Seal(nil, nonce, value, aad)}, nil
}

func Open(key []byte, s Scope, r Record) ([]byte, error) {
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if r.Version < 1 || r.Version > Version || len(r.Nonce) != a.NonceSize() {
		return nil, errors.New("invalid secret version or nonce")
	}
	aad, err := s.associatedData(r.Version)
	if err != nil {
		return nil, err
	}
	return a.Open(nil, r.Nonce, r.Ciphertext, aad)
}

// Recipient accepts one native age public key. Never include the input in errors.
func Recipient(public string) (age.Recipient, error) {
	recipients, err := age.ParseRecipients(strings.NewReader(public))
	if err != nil || len(recipients) != 1 || strings.ContainsAny(public, "\r\n#") {
		return nil, errors.New("provide one valid age public key with --recipient")
	}
	return recipients[0], nil
}

func Export(key []byte, recipient age.Recipient) ([]byte, error) {
	var out bytes.Buffer
	w, err := age.Encrypt(&out, recipient)
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(key); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
