// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ReadyTime is how long a version may take until its health page answers well.
// Some Docker sites get more, see StartTime.
var ReadyTime = 30 * time.Second

// NotReady is a health page that did not answer HTTP 200. Status is what it
// answered last, or 0 without any answer.
type NotReady struct {
	Status int
	Err    error
}

func (e *NotReady) Error() string {
	last := "no answer"
	if e.Status != 0 {
		last = "HTTP " + strconv.Itoa(e.Status)
	}
	if e.Err == nil {
		return last
	}
	return fmt.Sprintf("candidate readiness (%s): %v", last, e.Err)
}
func (e *NotReady) Unwrap() error { return e.Err }

// WaitReady probes the candidate's allocated loopback port before a route
// switch. The public Host header supports applications that check their domain.
func (s Site) WaitReady(ctx context.Context, backendPort uint16) error {
	return s.probe(ctx, backendPort, true, false)
}

// WaitAnswer is the check before the commands of a first version. Until they
// ran, an application without its tables may only be able to report an error.
// A page that does not exist or sends visitors elsewhere is wrong already.
func (s Site) WaitAnswer(ctx context.Context, backendPort uint16) error {
	return s.probe(ctx, backendPort, true, true)
}

func (s Site) CheckHTTP(ctx context.Context, port uint16) error {
	return s.probe(ctx, port, false, false)
}

func (s Site) probe(ctx context.Context, backendPort uint16, retry, failing bool) error {
	// A waiting version answers where it was told to, not where the one that
	// is online does.
	s = s.As(s.Candidate)
	if err := s.Validate(); err != nil {
		return err
	}
	if backendPort == 0 {
		return errors.New("missing candidate port")
	}
	ctx, cancel := context.WithTimeout(ctx, s.StartTime())
	defer cancel()
	target := url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(int(backendPort)), Path: s.Health}
	client := asking(2 * time.Second)
	defer client.CloseIdleConnections()
	last := 0
	for {
		if err := ctx.Err(); err != nil {
			return &NotReady{last, err}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return err
		}
		req.Host = s.Domain
		if s.Managed || s.Candidate.Listed() {
			// As Caddy tells it for every visitor. An application that knows its
			// https address sends everybody else on, and would never be ready.
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		s.markPreview(req)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK || failing && resp.StatusCode >= 500 {
				return nil
			}
			last = resp.StatusCode
		} else if ctx.Err() == nil {
			last = 0
		}
		if !retry {
			return &NotReady{last, nil}
		}
		select {
		case <-ctx.Done():
			return &NotReady{last, ctx.Err()}
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (s Site) markPreview(req *http.Request) {
	if s.Isolated() {
		req.Header.Set("X-Keelstead-Environment", "staging")
		req.Header.Set("X-Keelstead-Integrations", "disabled")
	}
}

func asking(limit time.Duration) http.Client {
	return http.Client{
		Timeout:       limit,
		Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Ask returns the status of one page of a version at its own port.
func (s Site) Ask(ctx context.Context, port uint16, page string) (int, error) {
	client := asking(20 * time.Second)
	defer client.CloseIdleConnections()
	target := url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(int(port)), Path: page}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, err
	}
	req.Host = s.Domain
	s.markPreview(req)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
