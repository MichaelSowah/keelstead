// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package nodebuild

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// version chooses one of the images' versions. A file that names a version for
// this project counts more than the range in package.json.
func (b *Build) version(project manifest, versions []string) string {
	for _, name := range []string{".nvmrc", ".node-version"} {
		wanted, _, _ := strings.Cut(strings.TrimSpace(string(b.text(name))), "\n")
		if m := exact.FindStringSubmatch(strings.TrimSpace(wanted)); m != nil {
			for _, v := range versions {
				if major, _, _ := strings.Cut(v, "."); major == m[1] {
					return v
				}
			}
		}
	}
	if project.Engines.Node != "" {
		for _, v := range versions {
			if Allows(project.Engines.Node, v) {
				return v
			}
		}
	}
	return ""
}

var (
	exact   = regexp.MustCompile(`^v?(\d{1,4})(\.\d+){0,2}$`)
	between = regexp.MustCompile(`(\S+)\s+-\s+(\S+)`)
	spaced  = regexp.MustCompile(`([<>=^~]+)\s+`)
	part    = regexp.MustCompile(`^(>=|<=|>|<|=|\^|~>?)?v?(\d{1,6}|[xX*])(?:\.(\d{1,6}|[xX*]))?(?:\.(\d{1,6}|[xX*]))?$`)
)

// Allows says whether a version fits a range such as ">=22 <27" or "^24.1 || 26".
// It is false for a range that it cannot read.
func Allows(wanted, version string) bool {
	have, n := numbers(version)
	if n != 3 || len(wanted) > 1000 {
		return false
	}
	for one := range strings.SplitSeq(wanted, "||") {
		one = between.ReplaceAllString(one, ">=$1 <=$2")
		one = spaced.ReplaceAllString(one, "$1")
		words := strings.Fields(one)
		fits := len(words) > 0
		for _, w := range words {
			fits = fits && allows(w, have)
		}
		if fits {
			return true
		}
	}
	return false
}

func allows(word string, have [3]int) bool {
	m := part.FindStringSubmatch(word)
	if m == nil {
		return false
	}
	low, n := numbers(strings.Join(m[2:], "."))
	if n == 0 {
		return !strings.ContainsAny(m[1], "<>") || strings.Contains(m[1], "=")
	}
	// next is the first version after all those that the word names.
	next := func(at int) (v [3]int) {
		copy(v[:], low[:at])
		v[at-1]++
		return v
	}
	from, to := low, next(n)
	switch m[1] {
	case ">=":
		return compare(have, from) >= 0
	case ">":
		return compare(have, to) >= 0
	case "<":
		return compare(have, from) < 0
	case "<=":
		return compare(have, to) < 0
	case "^":
		to = next(1) // Node.js has no version 0 that matters here.
	case "~", "~>":
		to = next(min(n, 2))
	}
	return compare(have, from) >= 0 && compare(have, to) < 0
}

// numbers reads the parts up to the first one that is open.
func numbers(version string) (v [3]int, n int) {
	for i, p := range strings.Split(strings.TrimPrefix(version, "v"), ".") {
		x, err := strconv.Atoi(p)
		if err != nil || i > 2 {
			break
		}
		v[i], n = x, i+1
	}
	return v, n
}

func compare(a, b [3]int) int {
	return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]), cmp.Compare(a[2], b[2]))
}
