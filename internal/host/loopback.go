// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type portInspector interface {
	EphemeralRange() (string, error)
	ManagedPort(context.Context, uint16) (bool, error)
}

func checkPortRange(raw string, port uint16) error {
	switch port {
	case 2019, 5432, 8080, 8443, 9443:
		return agent.Refusal("port_reserved")
	}
	if port < 10000 || port > 19999 {
		return agent.Refusal("invalid")
	}
	ends := strings.Fields(raw)
	if len(ends) != 2 {
		return agent.Refusal("unavailable")
	}
	lo, e := strconv.ParseUint(ends[0], 10, 16)
	hi, f := strconv.ParseUint(ends[1], 10, 16)
	if e != nil || f != nil || lo == 0 || lo > hi {
		return agent.Refusal("unavailable")
	}
	if lo <= 19999 && hi >= 10000 {
		return agent.Refusal("port_range_overlap")
	}
	return nil
}
func (m SiteManager) checkLocalOrigin(ctx context.Context, db *inventory.Store, o site.Origin) error {
	if !strings.HasPrefix(o.URL, "http://") {
		return nil
	}
	u, e := site.OriginURL(o.URL)
	if e != nil || u.Host != o.Address {
		return agent.Refusal("invalid")
	}
	n, _ := strconv.ParseUint(u.Port(), 10, 16)
	port := uint16(n)
	const unavailable = agent.Refusal("unavailable")
	if m.connect == nil {
		return unavailable
	}
	d, e := m.connect()
	if e != nil {
		return unavailable
	}
	defer d.Close()
	reader, ok := d.(portInspector)
	if !ok {
		return unavailable
	}
	raw, e := reader.EphemeralRange()
	if e != nil {
		return unavailable
	}
	if e = checkPortRange(raw, port); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	held, e := db.AssignedPort(ctx, port)
	if e != nil {
		return unavailable
	}
	if !held {
		held, e = reader.ManagedPort(ctx, port)
		if e != nil {
			return unavailable
		}
	}
	if held {
		return agent.Refusal("port_reserved")
	}
	return nil
}

type publicationKey struct{}

func (m SiteManager) checkPublication(ctx context.Context, db *inventory.Store, s site.Site, mode string) error {
	r, ok := ctx.Value(publicationKey{}).(agent.Request)
	if !ok || s.Type != "proxy" {
		return nil
	}
	o := s.Candidate.Origin
	approved, e := db.Approved(s, o.URL)
	if e != nil || approved != o || r.Publish != (mode == "public" && strings.HasPrefix(o.URL, "http://")) {
		return agent.Refusal("stale_plan")
	}
	return m.checkLocalOrigin(ctx, db, o)
}
