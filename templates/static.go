// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	_ "embed"
	"strings"
)

//go:embed workflows/static.yml
var static string

// Static is what the workflow for a static site says about it. Folder is the
// project folder in the repository, and Output the folder in it that has the
// finished site after the build. A dot is the project folder itself.
type Static struct {
	Domain, Folder, Output, Branch string
	InRepository                   bool // As in Name.
}

// staticNode builds. The files that come out do not depend on it as those of a
// Node.js site do, so it is only the newest one, and a project can name another.
const staticNode = "26.15.1"

// Workflow fills in the values. A project is installed, built and tested as one
// for Node.js, and the job that deploys is the one for PHP files.
func (v Static) Workflow() (string, bool) {
	if v.Folder == "" {
		v.Folder = "."
	}
	safe := func(name string) bool { return name == "." || folders.MatchString(name) }
	if !domains.MatchString(v.Domain) || !safe(v.Folder) || !safe(v.Output) || v.Branch != "" && !SafeBranch(v.Branch) {
		return "", false
	}
	_, build, _ := strings.Cut(node, "\n\n          # The lock file")
	build, _, _ = strings.Cut("          # The lock file"+build, "\n\n          pack=()")
	build = strings.ReplaceAll("\n"+build, "\n          ", "\n            ")[1:]
	_, deploy, _ := strings.Cut(files, "\n  deploy:")
	branch, ref := branchOf(v.Branch)
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@BRANCH@", branch, "@REF@", ref, "@FOLDER@", v.Folder, "@OUTPUT@", v.Output, "@VERSION@", staticNode, "@DIGEST@", "@"+NodeImages[staticNode+"/amd64"]).
		Replace(place(strings.Replace(static, "@BUILD@", build, 1)+"\n  deploy:"+deploy, v.Domain, v.InRepository)), true
}
