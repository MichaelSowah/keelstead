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

//go:embed workflows/files.yml
var files string

// Image is what the workflow for finished images says about its site.
type Image struct {
	Domain, Runtime, Health string
	Port                    int
	InRepository            bool // As in Name.
}

// Name is what a variable or secret of a site is called at GitHub. An
// environment has its own names. In the repository, all sites share them, so each
// contains the site: only capital letters, digits and underscores, and never the
// same for two sites. No label of a name begins or ends with a hyphen.
func Name(name, domain string, inRepository bool) string {
	if !inRepository {
		return name
	}
	return name + "_" + strings.ToUpper(strings.NewReplacer("-", "__", ".", "_").Replace(domain))
}

// place fills in where GitHub keeps the values, the same way for each workflow.
func place(text, path, domain, environment string, inRepository bool) string {
	line, where := "environment: '"+environment+"'", "the environment "+environment
	if inRepository {
		line, where = "# Everybody who can push a branch can read these secrets.", "the repository"
	}
	return strings.NewReplacer("@PATH@", path, "@SITE@", Name("", domain, inRepository), "@PLACE@", line, "@WHERE@", where).Replace(text)
}

func pathOf(domain string) string { return ".github/workflows/keelstead-" + domain + ".yml" }

// Path is where GitHub looks for the workflow.
func (v Image) Path() string {
	if v.InRepository {
		return pathOf(v.Domain)
	}
	return ".github/workflows/keelstead.yml"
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
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@RUNTIME@", v.Runtime, "@HEALTH@", v.Health, "@PORT@", strconv.Itoa(v.Port)).Replace(place(image, v.Path(), v.Domain, "production", v.InRepository)), true
}

// Files is what the workflow for PHP files says about its site. Folder is the
// project folder in the repository, PHP the image that the site runs, and Branch
// the one that deploys. Without a safe one it is the default branch.
type Files struct {
	Domain, Folder, PHP, Branch string
	InRepository                bool // As in Name.
}

var (
	folders   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)
	branches  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]*$`)
	phpImages = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}$`)
)

// SafeBranch reports a name that can stand in an expression of GitHub.
func SafeBranch(name string) bool { return branches.MatchString(name) }

// Path is where GitHub looks for the workflow. Several sites can come from one
// repository, so each has its own file.
func (v Files) Path() string { return pathOf(v.Domain) }

// Workflow fills in the values, as for images.
func (v Files) Workflow() (string, bool) {
	if v.Folder == "" {
		v.Folder = "."
	}
	if !domains.MatchString(v.Domain) || v.Folder != "." && !folders.MatchString(v.Folder) || !phpImages.MatchString(v.PHP) {
		return "", false
	}
	branch := "format('refs/heads/{0}', github.event.repository.default_branch)"
	ref := "${{ " + branch + " }}"
	if SafeBranch(v.Branch) {
		branch = "'refs/heads/" + v.Branch + "'"
		ref = branch
	}
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@BRANCH@", branch, "@REF@", ref, "@FOLDER@", v.Folder, "@PHP@", v.PHP).Replace(place(files, v.Path(), v.Domain, v.Domain, v.InRepository)), true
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
