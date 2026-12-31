// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed workflows/node.yml
var node string

// Node is what the workflow for a build of Node.js says about its site. Version
// is the exact one that the site runs, and Processor that of the server.
type Node struct {
	Domain, Version, Processor, Branch string
	// Pack are the files and folders to send, see PackPath.
	Pack         []string
	InRepository bool // As in Name.
}

// NodeImages are the complete official images, on the Debian 12 that
// packaging/node/bases.txt names for the images of sites. These have what
// compiled packages need while they are installed.
var NodeImages = map[string]string{
	"24.24.0/amd64": "sha256:6d0f2491e51b4048eed896495be5b492622e469ccfd8f232ca01304ad639c40c",
	"24.24.0/arm64": "sha256:e4f49ad0dd127a272ed5999706cfe7ce502759c27bae6eb4d9e18e748368ea21",
	"26.15.1/amd64": "sha256:a5ad957cf0f92452b28bf3bdc9ef1094070a18408402d3cdd6f5afd38ceb6413",
	"26.15.1/arm64": "sha256:4fb79dae6c435df14cbcac32fa4eeeb7493406698548a9929a38977378624767",
}

var (
	runners   = map[string]string{"amd64": "ubuntu-24.04", "arm64": "ubuntu-24.04-arm"}
	packNames = regexp.MustCompile(`^[A-Za-z0-9._@#\[\]()+~=][A-Za-z0-9._@#\[\]()+~=, :-]*$`)
)

// PackPath reports a path that can stand in a line of the workflow: inside the
// project, and without a character that YAML or GitHub reads. A slash at its end
// means the contents of the folder.
func PackPath(name string) bool {
	for part := range strings.SplitSeq(strings.TrimSuffix(name, "/"), "/") {
		if part == "." || part == ".." || !packNames.MatchString(part) || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

// Workflow fills in the values. The job that deploys is the one for PHP files.
func (v Node) Workflow() (string, bool) {
	digest := NodeImages[v.Version+"/"+v.Processor]
	if !domains.MatchString(v.Domain) || digest == "" || len(v.Pack) == 0 || v.Branch != "" && !SafeBranch(v.Branch) {
		return "", false
	}
	for _, name := range v.Pack {
		if !PackPath(name) {
			return "", false
		}
	}
	_, deploy, _ := strings.Cut(files, "\n  deploy:")
	branch, ref := branchOf(v.Branch)
	return strings.NewReplacer("@DOMAIN@", v.Domain, "@BRANCH@", branch, "@REF@", ref, "@PACK@", "    "+strings.Join(v.Pack, "\n    "),
		"@RUNNER@", runners[v.Processor], "@VERSION@", v.Version, "@DIGEST@", "@"+digest).Replace(place(node+"\n  deploy:"+deploy, v.Domain, v.InRepository)), true
}

// branchOf is the branch that deploys in an expression of GitHub, and as a value.
func branchOf(name string) (expression, value string) {
	if name != "" {
		name = "'refs/heads/" + name + "'"
		return name, name
	}
	name = "format('refs/heads/{0}', github.event.repository.default_branch)"
	return name, "${{ " + name + " }}"
}
