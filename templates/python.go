// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed workflows/python.yml
var python string

//go:embed workflows/go.yml
var golang string

// Python is what the workflow for a Python project says about its site. Folder
// is the project folder in the repository, Version the exact one that the site
// runs, and Groups the extras and groups of its packages.
type Python struct {
	Domain, Folder, Version, Processor, Branch string
	Groups                                     []string
	InRepository                               bool // As in Name.
}

// PythonImages are the complete official images, on the Debian 13 that
// packaging/python/bases.txt names for the images of sites. These have a
// compiler and the client libraries of PostgreSQL and MySQL.
var PythonImages = map[string]string{
	"3.13.18/amd64": "sha256:4ca8423dfe2f83e052f303093f7276642b5a493bec8dbb9bf57df3630ef4e115",
	"3.13.18/arm64": "sha256:ff193a07a7f08027463353cfe9a00e8decf42ce0cac54bc4b6f51d51f70c5a1f",
	"3.14.11/amd64": "sha256:c0ef10014e82b8cc9e884916596d49b8ba5ee94fe56a6e8d1f5178aa0ce7ebf1",
	"3.14.11/arm64": "sha256:a4b897be156fe1c92fdbf8eeb209f2ca93c2bde13f4a0a7828b1990f8b8a1e0b",
	"3.15.3/amd64":  "sha256:0f36e2be713cc9740668084fb1313a5bf7020eb9d5af26006026c5234b4fe5b6",
	"3.15.3/arm64":  "sha256:2eecb7bbfdea4746f061e70dd41c1bedf2375e8a546fefe993a4e81a5d22aaa8",
}

// UV is the official image with the uv that internal/wheel/program.json names.
const UV = "sha256:63f073253f2826c7776cfd6072c08003422c4ada0ed87c7edc734ad2358f2c7f"

var groupNames = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Workflow fills in the values. The job that deploys is the one for PHP files.
func (v Python) Workflow() (string, bool) {
	if v.Folder == "" {
		v.Folder = "."
	}
	digest := PythonImages[v.Version+"/"+v.Processor]
	if !domains.MatchString(v.Domain) || digest == "" || v.Folder != "." && !folders.MatchString(v.Folder) || v.Branch != "" && !SafeBranch(v.Branch) {
		return "", false
	}
	for _, name := range v.Groups {
		if !groupNames.MatchString(name) {
			return "", false
		}
	}
	branch, ref := branchOf(v.Branch)
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@BRANCH@", branch, "@REF@", ref, "@FOLDER@", v.Folder, "@GROUPS@", strings.Join(v.Groups, " "),
		"@RUNNER@", runners[v.Processor], "@VERSION@", v.Version, "@DIGEST@", "@"+digest, "@UV@", "@"+UV).Replace(withDeploy(python, v.Domain, v.InRepository)), true
}

// Go is what the workflow for a finished program says about its site. Main is
// the package that becomes Program, the file that the site starts.
type Go struct {
	Domain, Main, Program, Processor, Branch string
	// Pack are other files and folders to send, see PackPath.
	Pack         []string
	InRepository bool // As in Name.
}

// MainPackage reports a package that can stand in a line of the workflow, such
// as ./cmd/api, or a dot for the project folder itself.
func MainPackage(name string) bool {
	return name == "." || PackPath(strings.TrimPrefix(name, "./")) && !strings.HasSuffix(name, "/")
}

// Workflow fills in the values, as for Node.js.
func (v Go) Workflow() (string, bool) {
	if !domains.MatchString(v.Domain) || runners[v.Processor] == "" || !MainPackage(v.Main) || !PackPath(v.Program) || strings.HasSuffix(v.Program, "/") || v.Branch != "" && !SafeBranch(v.Branch) {
		return "", false
	}
	pack := "    "
	for i, name := range v.Pack {
		if !PackPath(name) {
			return "", false
		}
		if i > 0 {
			pack += "\n    "
		}
		pack += name
	}
	branch, ref := branchOf(v.Branch)
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@BRANCH@", branch, "@REF@", ref, "@PACK@", pack, "@MAIN@", v.Main, "@PROGRAM@", v.Program,
		"@PROCESSOR@", v.Processor).Replace(withDeploy(golang, v.Domain, v.InRepository)), true
}

// withDeploy adds the job that deploys, which every kind of files shares.
func withDeploy(text, domain string, inRepository bool) string {
	_, deploy, _ := strings.Cut(files, "\n  deploy:")
	return place(text+"\n  deploy:"+deploy, domain, inRepository)
}
