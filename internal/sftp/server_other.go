// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package sftp

import (
	"context"
	"time"
)

type server struct{}

// Server is the service of this server. Only Linux has one.
func Server() Service { return server{} }

func (server) Lock(context.Context) (func(), error)       { return func() {}, nil }
func (server) Exists() bool                               { return false }
func (server) Free(context.Context, string, string) error { return nil }
func (server) Number(context.Context, []int) (int, error) { return 0, Missing }
func (server) Identity() (string, error)                  { return "", nil }
func (server) Apply(_ context.Context, list []Account) (map[string]error, error) {
	for _, a := range list {
		if a.On {
			return nil, Missing
		}
	}
	return nil, nil
}
func (server) EndSite(context.Context, string) error                           { return nil }
func (server) End(context.Context, string) error                               { return nil }
func (server) Forget(context.Context, string, string) error                    { return nil }
func (server) Users(string) (map[string]int, error)                            { return nil, nil }
func (server) Logins(context.Context, time.Time) (map[string]time.Time, error) { return nil, nil }
func (server) Active(context.Context) bool                                     { return false }
