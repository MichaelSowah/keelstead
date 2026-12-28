// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package templates holds the files that a project copies for its CI, so that
// the dashboard can offer them with the values of one site.
package templates

import (
	"embed"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
)

//go:embed ci/build.sh ci/publish.sh ci/*.Dockerfile
var ci embed.FS

//go:embed workflows/image.yml
var image string

// WorkflowPath is where GitHub looks for the workflow in a project.
const WorkflowPath = ".github/workflows/keelstead.yml"

// Image is what the workflow for finished images says about its site.
type Image struct {
	Domain, Runtime, Health string
	Port                    int
}

var (
	runtimes = regexp.MustCompile(`^(node24|node26|go|php84|php85)$`)
	domains  = regexp.MustCompile(`^[a-z0-9.-]+$`)
	health   = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
)

// Workflow fills in the values. Each stands in a shell or an expression of
// GitHub, so one with any other character makes no workflow.
func (v Image) Workflow() (string, bool) {
	if !domains.MatchString(v.Domain) || !runtimes.MatchString(v.Runtime) || !health.MatchString(v.Health) || v.Port < 1 || v.Port > 65535 {
		return "", false
	}
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@RUNTIME@", v.Runtime, "@HEALTH@", v.Health, "@PORT@", strconv.Itoa(v.Port)).Replace(image), true
}

// File is one file of a project, by its path there.
type File struct{ Path, Text string }

// BuildFiles are the files that the workflow for images starts.
func BuildFiles() (out []File, err error) {
	err = fs.WalkDir(ci, "ci", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := ci.ReadFile(path)
		out = append(out, File{".keelstead/" + path, string(data)})
		return err
	})
	return
}
