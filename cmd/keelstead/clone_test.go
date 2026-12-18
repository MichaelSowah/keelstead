// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const baselineID = "ef1c6832-9307-4bfc-9d1d-8058f9ac65af"

func (s *testSites) CloneBaseline(source, target string, expected int64, check string) (site.CloneBaseline, error) {
	if source != s.item.Domain || target != "stage.test" || !(expected == 3 && check == "" || expected == 0 && check == baselineID) {
		return site.CloneBaseline{}, site.ErrConflict
	}
	return site.CloneBaseline{ID: baselineID, Target: target, Revision: 3, Config: 2, Digest: strings.Repeat("a", 64)}, nil
}

func (s *testSites) AllocateStaging(_ context.Context, source, target, id string) (site.Site, error) {
	if source != s.item.Domain || id != baselineID {
		return site.Site{}, site.ErrConflict
	}
	return site.Site{Spec: site.Spec{Domain: target, Type: "go"}, BaselineID: id, ID: "stage-id"}, nil
}

func (s *testSites) LaunchStaging(_ context.Context, source, target, id string) (site.Candidate, error) {
	if source != s.item.Domain || target != "stage.test" || id != baselineID {
		return site.Candidate{}, site.ErrConflict
	}
	return site.Candidate{ID: "private"}, nil
}

func TestCloneCLI(t *testing.T) {
	m := &testSites{item: site.Site{Spec: site.Spec{Domain: "app.test"}}}
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"--prepare --expected-revision=3", 0, "No staging site"},
		{"--check=" + baselineID, 0, "Production matches"},
		{"--prepare --expected-revision=2", 1, ""},
		{"--prepare", 2, ""},
		{"--expected-revision=3", 2, ""},
		{"--expected-revision=0 --prepare", 2, ""},
		{"--check=bad", 2, ""},
		{"--allocate=" + baselineID, 0, "Database: -\nUploads: false\nOutbound policy: blocked"},
		{"--launch=" + baselineID, 0, "Candidate: private"},
		{"--launch=bad", 2, ""},
		{"--launch=" + baselineID + " --allocate=" + baselineID, 2, ""},
		{"--launch=" + baselineID + " --expected-revision=3", 2, ""},
		{"--allocate=bad", 2, ""},
		{"--allocate=" + baselineID + " --prepare", 2, ""},
		{"--allocate=" + baselineID + " --check=" + baselineID, 2, ""},
		{"--check=" + baselineID + " --prepare", 2, ""},
		{"--check=" + baselineID + " --expected-revision=3", 2, ""},
		{"--prepare --expected-revision=3 trailing", 2, ""},
		{"", 2, ""},
	} {
		var out, errs bytes.Buffer
		got := siteCommand(strings.Fields("clone APP.test StAge.test. "+tc.args), &out, &errs, m)
		if got != tc.code || !strings.Contains(out.String(), tc.want) || (got == 0 && !strings.Contains(out.String(), baselineID)) {
			t.Errorf("%s: got %d, %s %s", tc.args, got, out.String(), errs.String())
		}
	}
}
