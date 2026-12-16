// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

// CloneBaseline names one committed deployment. It contains no environment
// values, database credentials, Docker-local image identifiers or upstream URLs.
type CloneBaseline struct {
	ID, SourceID, Target, DeploymentID, ReleaseID, Digest string
	Revision, Config                                      int64
}
