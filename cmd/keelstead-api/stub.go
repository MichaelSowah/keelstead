//go:build !dashboard

// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

func loadDashboard() (dashboard, error) {
	return dashboard{version: "dashboard=unbuilt"}, nil
}
