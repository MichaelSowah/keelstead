// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
)

// stall is how long a connection may stand still. A large copy itself may take
// hours.
var stall = 3 * time.Minute

// Roots are the authorities of the server if nil. Only a test sets others.
var Roots *x509.CertPool

// newClient never follows a redirect and knows no proxy, so credentials go only
// to the address somebody saved.
func newClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: Roots},
			TLSHandshakeTimeout: 15 * time.Second,
			IdleConnTimeout:     time.Minute,
			DisableCompression:  true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// moving starts the time anew with every piece that goes through.
type moving struct {
	io.Reader
	timer *time.Timer
	stop  context.CancelFunc
	close func() error
}

func (m *moving) Read(p []byte) (int, error) {
	m.timer.Reset(stall)
	return m.Reader.Read(p)
}

func (m *moving) Close() error {
	m.timer.Stop()
	m.stop()
	if m.close == nil {
		return nil
	}
	return m.close()
}

// do sends one request. The body of the answer has to be closed.
func do(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	if !backup.MaySend(ctx) {
		return nil, Stopped
	}
	inner, stop := context.WithCancel(ctx)
	timer := time.AfterFunc(stall, stop)
	if req.Body != nil {
		// The transport closes the body early, so the time goes on without it.
		req.Body = &moving{Reader: req.Body, timer: timer, stop: func() {}, close: func() error { timer.Reset(stall); return nil }}
	}
	res, err := client.Do(req.WithContext(inner))
	if err != nil {
		timer.Stop()
		stop()
		return nil, broken(ctx, err)
	}
	res.Body = &moving{Reader: res.Body, timer: timer, stop: stop, close: res.Body.Close}
	return res, nil
}

// broken keeps only the kind of a network error. Its text has the address.
func broken(ctx context.Context, err error) error {
	var invalid *tls.CertificateVerificationError
	switch {
	case ctx.Err() != nil:
		return Interrupted
	case errors.As(err, &invalid):
		return Certificate
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF), errors.Is(err, context.Canceled):
		return Interrupted
	}
	return Unreachable
}

// plainStatus is what a status says without looking at the body.
func plainStatus(status int) error {
	switch {
	case status >= 300 && status < 400:
		return Region
	case status == 401, status == 403:
		return Denied
	case status == 404:
		return errMissing
	case status == 412:
		return errExists
	case status == 413, status == 507:
		return Full
	case status >= 500:
		return Failing
	}
	return Refused
}
