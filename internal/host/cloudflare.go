// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// cloudflareLists are the two addresses under which Cloudflare publishes its
// networks. Nothing about this server is sent.
var cloudflareLists = []string{"https://www.cloudflare.com/ips-v4", "https://www.cloudflare.com/ips-v6"}

const cloudflareEvery = 24 * time.Hour

// publishedNetworks is what Cloudflare said last. It is only a note: whether it
// counts, the operator decides. So it need not survive a restart of the server.
type publishedNetworks struct {
	Checked  time.Time `json:"checked"`
	Networks []string  `json:"networks"`
}

func (l layout) published() string { return filepath.Join(l.run, "cloudflare.json") }

func (l layout) readPublished() (out publishedNetworks, list []netip.Prefix, err error) {
	data, err := os.ReadFile(l.published())
	if errors.Is(err, os.ErrNotExist) {
		return out, nil, nil
	}
	if err != nil {
		return out, nil, err
	}
	if err = json.Unmarshal(data, &out); err == nil {
		list, err = parseNetworks(strings.Join(out.Networks, "\n"))
	}
	return out, list, err
}

// parseNetworks reads one network for each line. A page in place of the list, or
// a network that is far too wide, is refused whole.
func parseNetworks(text string) (out []netip.Prefix, err error) {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		network, ok := site.ParseNetwork(line)
		if !ok || network.Bits() < 8 || network.Addr().Is6() && network.Bits() < 16 || slices.Contains(out, network) {
			return nil, errors.New("this is not a list of Cloudflare")
		}
		out = append(out, network)
	}
	if len(out) == 0 || len(out) > 256 {
		return nil, errors.New("a list of Cloudflare has 1 to 256 networks")
	}
	return out, nil
}

// fetchCloudflare reads both lists. One alone would look like many removed
// networks.
func (m SiteManager) fetchCloudflare(ctx context.Context) (out []netip.Prefix, err error) {
	client := http.Client{Timeout: 20 * time.Second, Transport: m.tools.cloudflare,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, address := range cloudflareLists {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Keelstead")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Cloudflare answered %d", resp.StatusCode)
		}
		list, err := parseNetworks(string(data))
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

func cloudflareSites(db *inventory.Store) (out []site.Site, err error) {
	items, err := db.Sites()
	for _, s := range items {
		if s.Route != nil && s.Route.Rules != nil && s.Route.Rules.CloudflareOnly {
			out = append(out, s)
		}
	}
	return out, err
}

// compareCloudflare asks once a day, and only while a site or the public address
// of the dashboard needs the answer.
func (m SiteManager) compareCloudflare(ctx context.Context) error {
	if seen, _, err := m.host.readPublished(); err == nil && time.Since(seen.Checked) < cloudflareEvery {
		return nil
	}
	needed := false
	if err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		sites, err := cloudflareSites(db)
		if err != nil {
			return err
		}
		panel, err := db.Panel(ctx)
		needed = len(sites) > 0 || panel.Domain != ""
		return err
	}); err != nil || !needed {
		return err
	}
	list, err := m.fetchCloudflare(ctx)
	if err != nil {
		return err // The next hour asks again.
	}
	return m.savePublished(publishedNetworks{time.Now().UTC(), networkTexts(list)})
}

func (m SiteManager) savePublished(p publishedNetworks) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return publishWith(m.host.published(), func(tmp string) error { return os.WriteFile(tmp, data, 0600) }, os.Rename)
}

func (m SiteManager) keepCloudflare(ctx context.Context, tick <-chan time.Time) {
	for {
		_ = m.compareCloudflare(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}

func networkTexts(list []netip.Prefix) []string {
	out := []string{}
	for _, network := range list {
		out = append(out, network.String())
	}
	slices.Sort(out)
	return out
}

// cloudflareState compares both lists. next is empty without a difference.
func (m SiteManager) cloudflareState(db *inventory.Store) (out management.CloudflareState, next []netip.Prefix, err error) {
	out = management.CloudflareState{Added: []string{}, Removed: []string{}, Sites: []string{}}
	now, err := cloudflareNetworks(db)
	if err != nil {
		return out, nil, err
	}
	sites, err := cloudflareSites(db)
	if err != nil {
		return out, nil, err
	}
	for _, s := range sites {
		out.Sites = append(out.Sites, s.Domain)
	}
	out.Networks = networkTexts(now)
	seen, list, err := m.host.readPublished()
	if err != nil || len(list) == 0 {
		return out, nil, nil // A damaged note is written again.
	}
	out.CheckedAt = seen.Checked.UTC().Format(time.RFC3339)
	texts := networkTexts(list)
	for _, network := range texts {
		if !slices.Contains(out.Networks, network) {
			out.Added = append(out.Added, network)
		}
	}
	for _, network := range out.Networks {
		if !slices.Contains(texts, network) {
			out.Removed = append(out.Removed, network)
		}
	}
	if out.Changed = len(out.Added)+len(out.Removed) > 0; out.Changed {
		next = list
	}
	return out, next, nil
}

// ManagementCloudflare reads the line of the Security page of the server.
func (m SiteManager) ManagementCloudflare(ctx context.Context) (out management.CloudflareState, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		out, _, e = m.cloudflareState(db)
		return e
	})
	return out, err
}

func (m SiteManager) cloudflareReview(db *inventory.Store, h inventory.Server, id string) (p management.DeploymentPlan, b agent.Binding, err error) {
	if id != "" && id != h.ID {
		return p, b, agent.Refusal("invalid")
	}
	b = agent.Binding{Server: h.ID, Environment: h.ID}
	if b.Inventory, err = db.InventoryID(); err != nil {
		return p, b, err
	}
	state, next, err := m.cloudflareState(db)
	if err != nil {
		return p, b, err
	}
	if len(next) == 0 {
		return p, b, agent.Refusal("cloudflare_current")
	}
	p = management.DeploymentPlan{Action: management.AcceptCloudflare, Domain: "SERVER", ServerID: h.ID, AddedNetworks: state.Added, RemovedNetworks: state.Removed, Sites: state.Sites, Reload: len(state.Sites) > 0}
	p.Plan = planHash("cloudflare/v1", b, state.Networks, networkTexts(next), state.Sites)
	return p, b, nil
}

// cloudflareRequest saves the new list together with the answer to its request,
// after Caddy has it. Until then the old one counts.
func (m SiteManager) cloudflareRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.acceptCloudflare(ctx, db)
	if err == nil {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	if state, info, e := db.RequestOutcome(r.ID); e != nil {
		return interrupted
	} else if state != "started" {
		return agent.Result{State: state, Info: info}
	}
	out := agent.Result{State: agent.Failed, Info: string(routeFailed)}
	if db.FinishRequest(out.State, out.Info) != nil {
		return interrupted
	}
	return out
}

func (m SiteManager) acceptCloudflare(ctx context.Context, db *inventory.Store) error {
	if err := requireSettled(db); err != nil {
		return err
	}
	_, next, err := m.cloudflareState(db)
	if err != nil {
		return err
	}
	sites, err := cloudflareSites(db)
	if err != nil {
		return err
	}
	if err = m.loadCloudflare(ctx, db, sites, next); err == nil {
		if err = db.AcceptCloudflareNetworks(next); err == nil {
			return nil
		}
	}
	if len(sites) == 0 {
		return err
	}
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	// After an uncertain commit this writes whatever the inventory has.
	_, broken := m.repairProtection(db)
	return errors.Join(err, broken, m.reloadProtection(back))
}

func (m SiteManager) loadCloudflare(ctx context.Context, db *inventory.Store, sites []site.Site, networks []netip.Prefix) error {
	if len(sites) == 0 {
		return nil
	}
	router, ok := m.router.(protectRouter)
	if !ok {
		return errNoProtection
	}
	// The networks are one file for all sites, so writing it once is enough.
	p, err := m.protectionOf(db, sites[0], inventory.VisitorChange{All: true})
	defer p.Clear()
	if err != nil {
		return err
	}
	p.Networks = networks
	if _, err = router.WriteProtection(p, false); err == nil {
		err = router.Reload(ctx)
	}
	for _, s := range sites {
		if err == nil && s.Revision > 0 {
			err = m.verify(ctx, s)
		}
	}
	return err
}

var _ protectRouter = routing.Caddy{}
