// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import "slices"

// Listed returns the names that use an automatic certificate although an
// imported one of the same site lists them. Caddy would serve them the imported
// one, whatever their block says, so no route may have such a name.
func (r *Route) Listed(main string) (names []string) {
	if r == nil {
		return nil
	}
	for _, name := range append(r.Serving(main), r.Redirecting()...) {
		if _, ok := r.Certificate(name); !ok && slices.ContainsFunc(r.Certificates, func(c Certificate) bool { return c.Lists(name) }) {
			names = append(names, name)
		}
	}
	return names
}
