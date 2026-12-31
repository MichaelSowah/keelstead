// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wheel

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

var clause = regexp.MustCompile(`^(~=|===?|!=|<=|>=|<|>)?\s*v?(\d{1,6})(?:\.(\d{1,6}|\*))?(?:\.(\d{1,6}|\*))?$`)

// Fits says whether a version such as 3.14.11 is in a range such as
// ">=3.13,<4". A part that it cannot read decides nothing: uv looks at all of
// them again.
func Fits(wanted, version string) bool {
	have := parts(version)
	for one := range strings.SplitSeq(wanted, ",") {
		m := clause.FindStringSubmatch(strings.TrimSpace(one))
		if m == nil {
			continue
		}
		n := 1
		for _, p := range m[3:] {
			if p == "" || p == "*" {
				break
			}
			n++
		}
		low := parts(strings.Join(m[2:2+n], "."))
		next := low
		next[n-1]++
		for i := n; i < 3; i++ {
			next[i] = 0
		}
		open := strings.Contains(one, "*")
		ok := true
		switch m[1] {
		case ">=":
			ok = compare(have, low) >= 0
		case ">":
			ok = compare(have, low) > 0
		case "<":
			ok = compare(have, low) < 0
		case "<=":
			ok = compare(have, low) <= 0
		case "!=":
			ok = !(have == low || open && compare(have, low) >= 0 && compare(have, next) < 0)
		case "~=":
			above := low
			if n > 1 {
				above = [3]int{}
				copy(above[:], low[:n-1])
				above[n-2]++
			}
			ok = compare(have, low) >= 0 && compare(have, above) < 0
		default: // One version, or all that begin with it.
			ok = compare(have, low) >= 0 && compare(have, next) < 0
		}
		if !ok {
			return false
		}
	}
	return true
}

func parts(version string) (v [3]int) {
	for i, p := range strings.SplitN(version, ".", 3) {
		v[i], _ = strconv.Atoi(p)
	}
	return v
}

func compare(a, b [3]int) int {
	return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]), cmp.Compare(a[2], b[2]))
}
