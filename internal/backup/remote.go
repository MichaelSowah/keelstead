// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Remote targets a pre-existing HTTPS collection supporting conditional PUT
// and immediate GET. No credentials, URLs or response bodies go into errors.
type Remote struct {
	base, token, username string
	client                *http.Client
}

func NewRemote(data []byte) (*Remote, error) {
	var config struct{ URL, Token, Username string }
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	invalid := errors.New("invalid offsite.json: expected an HTTPS collection URL, token and optional username")
	if d.Decode(&config) != nil || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	u, err := url.Parse(config.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, invalid
	}
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(config.URL, "#") || u.RawPath != "" {
		return nil, invalid
	}
	if u.Path != "" && u.Path != "/" && path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") {
		return nil, invalid
	}
	if config.Token == "" || strings.ContainsAny(config.Username, ":\r\n") || strings.IndexFunc(config.Token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil, invalid
	}
	transport := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: time.Minute,
		DisableCompression:    true,
		DisableKeepAlives:     true,
	}
	client := &http.Client{
		Transport:     transport,
		Timeout:       2 * time.Hour,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Remote{base: strings.TrimSuffix(u.String(), "/"), token: config.Token, username: config.Username, client: client}, nil
}

type sendGuardKey struct{}

// WithSendGuard rechecks authority before each network request, including
// publication of the receipt after a potentially long object read-back.
func WithSendGuard(ctx context.Context, allow func() bool) context.Context {
	return context.WithValue(ctx, sendGuardKey{}, allow)
}

// MaySend asks the guard of WithSendGuard. Without one everything may go.
func MaySend(ctx context.Context) bool {
	allow, guarded := ctx.Value(sendGuardKey{}).(func() bool)
	return !guarded || allow()
}

func (r *Remote) request(ctx context.Context, method, name string, src io.Reader, size int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.base+"/"+name, src)
	if err != nil {
		return nil, errors.New("cannot construct off-site request")
	}
	if r.username == "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	} else {
		req.SetBasicAuth(r.username, r.token)
	}
	if method == http.MethodPut {
		req.Header.Set("If-None-Match", "*")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = size
	} else {
		req.Header.Set("Cache-Control", "no-cache")
	}
	if !MaySend(ctx) {
		return nil, errors.New("transfer authorization changed")
	}
	res, err := r.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("off-site %s failed; check endpoint, network and TLS", method)
	}
	return res, nil
}

func (r *Remote) check(ctx context.Context, name string, size int64, sum string) (bool, error) {
	res, err := r.request(ctx, http.MethodGet, name, nil, 0)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return false, nil
	}
	if res.StatusCode != 200 {
		return false, fmt.Errorf("off-site GET returned HTTP %d", res.StatusCode)
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(res.Body, size+1))
	if err != nil || n != size || fmt.Sprintf("%x", h.Sum(nil)) != sum {
		return false, errors.New("off-site read-back size or SHA-256 mismatch")
	}
	return true, nil
}

func (r *Remote) put(ctx context.Context, name string, src io.Reader, size int64, sum string) error {
	// A retry after a lost response can finish the same backup. An existing
	// object is reusable only after checking every byte.
	if found, err := r.check(ctx, name, size, sum); found || err != nil {
		return err
	}
	res, err := r.request(ctx, http.MethodPut, name, src, size)
	if err != nil {
		return err
	}
	res.Body.Close()
	switch res.StatusCode {
	case 200, 201, 204, 412:
	default:
		return fmt.Errorf("off-site PUT returned HTTP %d", res.StatusCode)
	}
	found, err := r.check(ctx, name, size, sum)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("off-site object missing after upload")
	}
	return nil
}

// Push publishes the completion receipt only after verifying the ciphertext.
func (r *Remote) Push(ctx context.Context, id string, src io.Reader, size int64, sum string, receipt []byte) error {
	if !ValidID(id) || size <= 0 || len(sum) != 64 || len(receipt) == 0 {
		return errors.New("invalid backup metadata")
	}
	if err := r.put(ctx, id+".tar.age", src, size, sum); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	if err := r.put(ctx, id+".json", bytes.NewReader(receipt), int64(len(receipt)), fmt.Sprintf("%x", sha256.Sum256(receipt))); err != nil {
		return fmt.Errorf("receipt: %w", err)
	}
	return nil
}
