// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
)

// webDAV is a collection that exists already, as with offsite.json.
type webDAV struct {
	base, user, password string
	client               *http.Client
}

func newWebDAV(s Settings, c Secret) *webDAV {
	return &webDAV{strings.TrimSuffix(s.Address, "/"), s.User, c.Password, newClient()}
}

func (w *webDAV) Close() { w.client.CloseIdleConnections() }

func (w *webDAV) request(ctx context.Context, method, name string, body io.Reader, size int64) (*http.Response, error) {
	req, err := http.NewRequest(method, w.base+"/"+name, body)
	if err != nil {
		return nil, Refused
	}
	req.SetBasicAuth(w.user, w.password)
	if method == http.MethodPut {
		req.Header.Set("If-None-Match", "*")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = size
	} else {
		req.Header.Set("Cache-Control", "no-cache")
	}
	return do(ctx, w.client, req)
}

func (w *webDAV) put(ctx context.Context, o object) error {
	res, err := w.request(ctx, http.MethodPut, o.name, io.NewSectionReader(o.src, 0, o.size), o.size)
	if err != nil {
		return err
	}
	res.Body.Close()
	switch res.StatusCode {
	case 200, 201, 204:
		return nil
	case 404, 409:
		return NoFolder
	}
	return plainStatus(res.StatusCode)
}

func (w *webDAV) open(ctx context.Context, name string) (io.ReadCloser, error) {
	res, err := w.request(ctx, http.MethodGet, name, nil, 0)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, plainStatus(res.StatusCode)
	}
	return res.Body, nil
}

func (w *webDAV) remove(ctx context.Context, name string) error {
	res, err := w.request(ctx, http.MethodDelete, name, nil, 0)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode == 200 || res.StatusCode == 202 || res.StatusCode == 204 {
		return nil
	}
	if err = plainStatus(res.StatusCode); errors.Is(err, errMissing) {
		return nil
	}
	return err
}

// Only S3 has uploads in parts.
func (w *webDAV) abandon(context.Context, string, string) error { return nil }
