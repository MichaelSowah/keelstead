// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import "github.com/keelstead/keelstead/internal/site"

// ValidRevision restricts a published revision to an exact JavaScript integer.
func ValidRevision(n int64) bool { return n > 0 && n <= 1<<53-1 }

// Artifact deliberately has no image name, address or raw probe result.
type Artifact struct {
	Kind    string `json:"kind"`
	Runtime string `json:"runtime"`
	Digest  string `json:"digest"`
	// Files is null unless a proxy answers these files itself.
	Folder string  `json:"folder"`
	Files  *Served `json:"files"`
	// Where this version answers, and the limits its container was given. The
	// memory of a version from before inventory 31 is unknown.
	Port    int    `json:"port,omitempty"`
	Health  string `json:"healthPath,omitempty"`
	RanWith Limits `json:"ranWith,omitzero"`
	// PHP is there for a version from files, also if the image decides.
	PHP *site.PHPSettings `json:"phpSettings,omitempty"`
	// Kept are the kept folders of a version of a Docker site, and Start is its
	// own start command. Without one the image decides.
	Kept  []string `json:"keptFolders,omitempty"`
	Start string   `json:"startCommand,omitempty"`
}

type ReleaseDetail struct {
	EnvironmentID string `json:"environmentId"`
	// Both embedded types have a folder. JSON would then send neither.
	Folder string `json:"folder"`
	Release
	Artifact
}

type PrivateCandidate struct {
	ID   string `json:"id"`
	Step string `json:"step"`
	Artifact
}

type CandidateStatus struct {
	EnvironmentID string            `json:"environmentId"`
	Candidate     *PrivateCandidate `json:"candidate"`
}

type CIRequest struct {
	StartedAt         string `json:"startedAt"`
	Visibility        string `json:"visibility"`
	ExpectedRevision  int64  `json:"expectedRevision"`
	CommittedRevision int64  `json:"committedRevision"`
	CandidateStep     string `json:"candidateStep"`
	RouteStep         string `json:"routeStep"`
	Digest            string `json:"digest"`
	// Code is CISkipped if the site had saved commands.
	Code string `json:"code,omitempty"`
}

type CIHistory struct {
	EnvironmentID string      `json:"environmentId"`
	Items         []CIRequest `json:"items"`
}

// ApprovedSources is returned solely by a site-scoped sources request.
// It is never embedded in a deployment, site summary, job or audit entry.
type ApprovedSources struct {
	Active        *ApprovedOrigin  `json:"active,omitempty"`
	EnvironmentID string           `json:"environmentId"`
	Repository    string           `json:"repository"`
	Origins       []ApprovedOrigin `json:"origins"`
	Truncated     bool             `json:"truncated"`
}
type ApprovedOrigin struct {
	URL     string `json:"url"`
	Address string `json:"address"`
}
