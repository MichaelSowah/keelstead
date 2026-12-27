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

// WaitReady probes the candidate's allocated loopback port before a route
// switch. The public Host header supports applications that check their domain.
func (s Site) WaitReady(ctx context.Context, backendPort uint16) error {
	return s.probe(ctx, backendPort, true)
}

func (s Site) CheckHTTP(ctx context.Context, port uint16) error {
	return s.probe(ctx, port, false)
}

func (s Site) probe(ctx context.Context, backendPort uint16, retry bool) error {
	// A waiting version answers where it was told to, not where the one that
	// is online does.
	s = s.As(s.Candidate)
	if err := s.Validate(); err != nil {
		return err
	}
	if backendPort == 0 {
		return errors.New("missing candidate port")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target := url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(int(backendPort)), Path: s.Health}
	client := http.Client{
		Timeout:       2 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	last := "no response"
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("candidate readiness (%s): %w", last, err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return err
		}
		req.Host = s.Domain
		s.markPreview(req)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			last = "request failed"
		}
		if !retry {
			return errors.New(last)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("candidate readiness (%s): %w", last, ctx.Err())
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
