// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
	"github.com/keelstead/keelstead/templates"
)

func sshProblem(err error) string {
	var code sshkeys.Refusal
	switch {
	case err == nil:
		return ""
	case errors.As(err, &code):
		return string(code)
	}
	return string(sshkeys.Unavailable)
}

// ciKeys joins the list with the lines in root's file. A removed key is not
// shown, even if its line came back, because it can never deploy again. The same
// is true for a line without an entry once a restore ended them.
func ciKeys(s site.Site, rows []inventory.CIKey, look sshkeys.View, ended bool) []management.CIKey {
	works, dead := map[string]bool{}, map[string]bool{}
	var unknown []string
	for _, e := range look.Entries {
		if !e.Old() || e.SiteID != s.ID {
			continue
		}
		if e.Domain == s.Domain && (s.Mode == "" || s.Mode == e.Mode) {
			works[e.Fingerprint] = true
		} else {
			dead[e.Fingerprint] = true
		}
		if !ended && !slices.Contains(unknown, e.Fingerprint) && !slices.ContainsFunc(rows, func(k inventory.CIKey) bool { return k.Fingerprint == e.Fingerprint }) {
			unknown = append(unknown, e.Fingerprint)
		}
	}
	for _, f := range unknown {
		rows = append(rows, inventory.CIKey{SiteID: s.ID, Domain: s.Domain, Fingerprint: f, State: inventory.KeyActive, Old: true})
	}
	out := []management.CIKey{}
	for _, k := range rows {
		if k.State == inventory.KeyRemoved {
			continue
		}
		v := management.CIKey{ID: k.Fingerprint, Name: k.Name, Fingerprint: sshkeys.Display(k.Fingerprint), State: k.State, Reason: k.Reason, EndsAt: utc(k.Ends), LastUse: utc(k.LastUse)}
		if k.Old && k.State == inventory.KeyActive {
			v.State = "old"
		}
		// An old line names the address and the visibility itself. Only a new key
		// can follow the site.
		if k.Old && dead[k.Fingerprint] && !works[k.Fingerprint] {
			v.State, v.Reason = inventory.KeyStopped, management.CIAddressChanged
		}
		if v.State == "old" && !works[k.Fingerprint] && !look.Partial {
			v.Reason = management.CINoLine
		}
		if k.State == inventory.KeyWaiting {
			v.Install = "keelstead ci install " + s.Domain + " --key='" + k.PublicKey + "'"
		} else {
			v.Remove = "keelstead ci remove " + s.Domain + " --key='" + v.Fingerprint + "'"
		}
		out = append(out, v)
	}
	return out
}

// ciReason says why CI cannot deploy to a site now.
func ciReason(s site.Site) string {
	switch {
	case !s.TakesCI():
		return s.Type
	case s.Stopped:
		return management.CISiteStopped
	case s.Mode == "":
		// A key never decides who sees a site, so the first version is yours.
		return management.CINotOnline
	}
	return ""
}

// ManagementCIAccess reads the page Set up CI of one site.
func (m SiteManager) ManagementCIAccess(ctx context.Context, id string) (management.CIAccess, error) {
	out := management.CIAccess{Kind: "image", Keys: []management.CIKey{}, Values: []management.CIValue{}}
	var s site.Site
	var rows []inventory.CIKey
	var ended bool
	var source site.Source
	var groups []string
	err := m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		if s = found; !s.TakesCI() {
			out.Reason = s.Type
			return nil
		}
		ready, err := ciReady(db, s)
		if err != nil {
			return err
		}
		if !ready {
			out.Reason = management.CIUpgradeNeeded
			out.UpgradeCommand, err = db.NextStep()
			return err
		}
		if onlyFiles(s) || s.Type == "php" && s.Active.ID == "" && s.Repository == "" {
			out.Kind = "files"
			if source, err = db.FileSource(s.ID); err != nil {
				return err
			}
		}
		if s.Type == "static" {
			if out.OutputFolder, err = db.OutputFolder(ctx, s.ID); err != nil {
				return err
			}
		}
		if groups, err = packageGroups(db, s); err != nil {
			return err
		}
		if rows, err = db.CIKeys(s.ID); err != nil {
			return err
		}
		if ended, err = db.CILinesEnded(s.ID); err != nil {
			return err
		}
		if out.RunCommands, err = db.CICommands(s.ID); err != nil {
			return err
		}
		if isCopy(s) {
			out.NoBackup = management.CINoBackup
		}
		sent, err := db.NewestCIFiles(s.ID)
		if err != nil {
			return err
		}
		if out.Last, err = pushView(ctx, db, s, sent); err != nil {
			return err
		}
		out.Host, out.Port, err = db.CIAddress()
		out.Reason = ciReason(s)
		return err
	})
	if err != nil || out.UpgradeCommand != "" || !s.TakesCI() {
		return out, err
	}
	look := m.ssh().Look(ctx)
	out.SSH = sshProblem(look.Problem)
	out.Keys = ciKeys(s, rows, look, ended)
	for _, k := range rows {
		out.LastUse = max(out.LastUse, utc(k.LastUse))
	}
	if out.Port == 0 {
		if out.Port = look.Port; out.Port == 0 {
			out.Port = 22
		}
		out.Host = m.ownAddress()
	}
	known := ""
	if out.Host != "" && look.HostKey != "" {
		known = sshkeys.KnownHosts(out.Host, out.Port, look.HostKey)
	}
	files := out.Kind == "files"
	values := func(inRepository bool) (list []management.CIValue) {
		add := func(name, kind, value string) {
			// The build reads this one, and only the deployment has an environment.
			build := name == "IMAGE_REPOSITORY"
			list = append(list, management.CIValue{Name: templates.Name(name, s.Domain, inRepository || build), Kind: kind, Value: value})
		}
		add("DEPLOY_HOST", "variable", out.Host)
		add("DEPLOY_PORT", "variable", strconv.Itoa(out.Port))
		if !files {
			add("IMAGE_REPOSITORY", "variable", s.Repository)
		}
		add("DEPLOY_KEY", "secret", "")
		add("DEPLOY_KNOWN_HOSTS", "secret", known)
		return list
	}
	out.Values, out.Repository = values(false), &management.CIForm{Values: values(true)}
	out.Environment = s.Domain
	if files {
		out.Branch = source.Branch
		switch s.Type {
		case "node":
			err := m.nodeWorkflow(s, &out)
			return out, err
		case "python":
			err := m.pythonWorkflow(s, source, groups, &out)
			return out, err
		case "go":
			err := m.goWorkflow(ctx, s, &out)
			return out, err
		case "static":
			staticWorkflow(s, source, &out)
			return out, nil
		}
		v := templates.Files{Domain: s.Domain, Folder: source.Folder, PHP: s.Active.Image, Branch: source.Branch}
		if text, ok := v.Workflow(); ok {
			out.Workflow, out.WorkflowPath = text, templates.Path(s.Domain)
			v.InRepository = true
			out.Repository.Workflow, _ = v.Workflow()
			out.Repository.WorkflowPath = templates.Path(s.Domain)
		} else if source.Branch != "" && !templates.SafeBranch(source.Branch) {
			out.WorkflowReason = management.CIBranchName
		} else if s.Active.ID != "" {
			out.WorkflowReason = management.CIProjectFolder
		}
		return out, nil
	}
	if s.Type == "python" {
		out.WorkflowReason = management.CIOwnBuild
		return out, nil
	}
	v := templates.Image{Domain: s.Domain, Runtime: ciRuntime(s), Health: s.Health, Port: s.Port}
	if text, ok := v.Workflow(); ok {
		out.Workflow, out.WorkflowPath = text, templates.Path(s.Domain)
		v.InRepository = true
		out.Repository.Workflow, _ = v.Workflow()
		out.Repository.WorkflowPath = templates.Path(s.Domain)
	}
	build, err := templates.BuildFiles()
	for _, f := range build {
		out.Files = append(out.Files, management.CIFile{Path: f.Path, Text: f.Text})
	}
	return out, err
}

// nodeWorkflow adds the workflow for a build like the one that is online. A new
// site has none yet.
func (m SiteManager) nodeWorkflow(s site.Site, out *management.CIAccess) error {
	if !s.Active.FromFiles() {
		return nil
	}
	image, err := m.image("node", m.release(s))
	if err != nil || templates.NodeImages[image.Version+"/"+runtime.GOARCH] == "" {
		out.WorkflowReason = management.CINodeVersion // The keys on this page still work.
		return nil
	}
	b, _, done, err := m.openBuild(s.Active.Tree.Files)
	if err != nil {
		return err
	}
	pack := b.Pack()
	if err = done(); err != nil {
		return err
	}
	if len(pack) == 0 || len(pack) > maxPack || slices.ContainsFunc(pack, func(name string) bool { return !templates.PackPath(name) }) {
		out.WorkflowReason = management.CIPackNames
		return nil
	}
	v := templates.Node{Domain: s.Domain, Version: image.Version, Processor: runtime.GOARCH, Branch: out.Branch, Pack: pack}
	text, ok := v.Workflow()
	if !ok {
		out.WorkflowReason = management.CIBranchName
		return nil
	}
	out.Pack, out.Workflow, out.WorkflowPath = pack, text, templates.Path(s.Domain)
	v.InRepository = true
	out.Repository.Workflow, _ = v.Workflow()
	out.Repository.WorkflowPath = out.WorkflowPath
	return nil
}

// staticWorkflow adds the workflow that sends the finished site.
func staticWorkflow(s site.Site, source site.Source, out *management.CIAccess) {
	v := templates.Static{Domain: s.Domain, Folder: source.Folder, Output: out.OutputFolder, Branch: source.Branch}
	text, ok := v.Workflow()
	if !ok {
		out.WorkflowReason = management.CIProjectFolder
		if source.Branch != "" && !templates.SafeBranch(source.Branch) {
			out.WorkflowReason = management.CIBranchName
		}
		return
	}
	out.Workflow, out.WorkflowPath = text, templates.Path(s.Domain)
	v.InRepository = true
	out.Repository.Workflow, _ = v.Workflow()
	out.Repository.WorkflowPath = out.WorkflowPath
}

// maxPack is far more than a finished build has at its top.
const maxPack = 200

// ciRuntime is what the build script calls the program of a site. A site from
// an image of any kind can set RUNTIME at GitHub.
func ciRuntime(s site.Site) string {
	switch s.Type {
	case "go":
		return "go"
	case "php":
		if strings.Contains(s.Active.Runtime, "PHP 8.5.") {
			return "php85"
		}
		return "php84"
	}
	if strings.HasPrefix(s.Active.Runtime, "Node.js v24.") {
		return "node24"
	}
	return "node26"
}

// ownAddress suggests the first public IPv4 address of this server. Behind
// address translation there is none, and a person enters it.
func (m SiteManager) ownAddress() string {
	if m.tools.address != nil {
		return m.tools.address()
	}
	list, _ := net.InterfaceAddrs()
	for _, a := range list {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && publicIPv4(ip.Unmap()) {
				return ip.Unmap().String()
			}
		}
	}
	return ""
}

func publicIPv4(ip netip.Addr) bool {
	shared := netip.MustParsePrefix("100.64.0.0/10")
	return ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !shared.Contains(ip)
}

// ManagementCIKeys lists the keys of every site.
func (m SiteManager) ManagementCIKeys(ctx context.Context) (management.CIKeyList, error) {
	out := management.CIKeyList{Items: []management.SiteCIKey{}}
	var sites []site.Site
	var rows []inventory.CIKey
	ended := map[string]bool{}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		ready, err := db.CIReady()
		if err != nil {
			return err
		}
		if !ready {
			out.UpgradeCommand, err = db.NextStep()
			return err
		}
		if rows, err = db.CIKeys(""); err != nil {
			return err
		}
		sites, err = db.Sites()
		sites = slices.DeleteFunc(sites, func(s site.Site) bool { return s.ServerID != h.ID || !s.TakesCI() })
		for _, s := range sites {
			if err == nil {
				ended[s.ID], err = db.CILinesEnded(s.ID)
			}
		}
		return err
	})
	if err != nil || out.UpgradeCommand != "" {
		return out, err
	}
	look := m.ssh().Look(ctx)
	out.SSH = sshProblem(look.Problem)
	for _, s := range sites {
		mine := slices.DeleteFunc(slices.Clone(rows), func(k inventory.CIKey) bool { return k.SiteID != s.ID })
		for _, k := range ciKeys(s, mine, look, ended[s.ID]) {
			out.Items = append(out.Items, management.SiteCIKey{EnvironmentID: s.ID, Domain: s.Domain, CIKey: k})
		}
	}
	return out, nil
}

// ManagementCIChange makes one change at once. Its answer is what is saved, so it
// reads nothing after it.
func (m SiteManager) ManagementCIChange(ctx context.Context, id, action string, in management.CIInput) error {
	var s site.Site
	const invalid = agent.Refusal("invalid")
	if err := m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		if s = found; !s.TakesCI() || action == management.CICommandsOff && !s.Container() {
			return invalid
		}
		if ready, err := ciReady(db, s); err != nil {
			return err
		} else if !ready {
			return inventory.CIUpgrade
		}
		return nil
	}); err != nil {
		return ciRefusal(err)
	}
	var change func(*inventory.Store) error
	switch action {
	case management.CIAddKey:
		if reason := ciReason(s); reason != "" {
			return agent.Refusal(reason)
		}
		if !site.CIKeyName(in.Name) {
			return site.InField(management.FieldCIName, invalid)
		}
		key, err := sshkeys.Parse([]byte(in.PublicKey))
		if err != nil {
			return site.InField(management.FieldCIKey, invalid)
		}
		change = func(db *inventory.Store) error {
			// The answer to the same request may have been lost.
			if k, err := db.CIKey(s.ID, key.Fingerprint); err == nil && k.State == inventory.KeyWaiting && k.Name == in.Name {
				return nil
			}
			return db.AddCIKey(s, in.Name, key.Line, key.Fingerprint)
		}
	case management.CIDiscardKey:
		change = func(db *inventory.Store) error { return db.DiscardCIKey(s.ID, in.ID) }
	case management.CIStopKey:
		change = func(db *inventory.Store) error { return db.StopCIKey(s.ID, in.ID, false) }
	case management.CISetAddress:
		host, err := site.CIAddress(in.Host, in.Port)
		if err != nil {
			return site.InField(management.FieldCIServer, invalid)
		}
		change = func(db *inventory.Store) error { return db.SetCIAddress(host, in.Port) }
	case management.CICommandsOff:
		change = func(db *inventory.Store) error { return db.SetCICommands(s.ID, false) }
	default:
		return invalid
	}
	err := m.atOnce(ctx, change)
	if action == management.CIStopKey && errors.Is(err, inventory.CIKeyMissing) {
		// A key from before the list can have its line and nothing else. Only
		// this one has to wait for the SSH service. A file that cannot be read
		// may have it too.
		entries, unread := m.ssh().List(ctx)
		if unread != nil || slices.ContainsFunc(entries, func(e sshkeys.Entry) bool { return e.Old() && e.SiteID == s.ID && e.Fingerprint == in.ID }) {
			err = m.atOnce(ctx, func(db *inventory.Store) error { return db.StopCIKey(s.ID, in.ID, true) })
		}
	}
	return ciRefusal(err)
}

// ciRefusal turns a refusal of the list into one for the dashboard.
func ciRefusal(err error) error {
	var code inventory.CIRefusal
	if errors.As(err, &code) {
		return errors.Join(agent.Refusal(code), err)
	}
	return err
}

// ciPlan shows the right that a password gives: to a stopped key, or to every
// key of the site for its saved commands.
func (m SiteManager) ciPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.TakesCI() || p.Action != management.AllowCI && !s.Container() {
		return p, agent.Refusal("invalid")
	}
	if ready, err := ciReady(db, s); err != nil {
		return p, err
	} else if !ready {
		return p, ciRefusal(inventory.CIUpgrade)
	}
	p.Scope = s.EnvironmentName
	if p.Action == management.CICommandsOn && isCopy(s) {
		p.NoBackup = management.CINoBackup
	}
	var k inventory.CIKey
	if p.Action == management.AllowCI {
		rows, err := db.CIKeys(s.ID)
		if err != nil {
			return p, err
		}
		ended, err := db.CILinesEnded(s.ID)
		if err != nil {
			return p, err
		}
		keys := ciKeys(s, rows, m.ssh().Look(ctx), ended)
		i := slices.IndexFunc(keys, func(v management.CIKey) bool { return v.ID == in.CIKey })
		if i < 0 || keys[i].State != inventory.KeyStopped {
			return p, ciRefusal(inventory.CIKeyMissing)
		}
		// Only a new key can follow the site to another address.
		if keys[i].Reason == management.CIAddressChanged {
			return p, agent.Refusal(management.CIAddressChanged)
		}
		if k, err = db.CIKey(s.ID, in.CIKey); err != nil {
			return p, ciRefusal(err)
		}
		p.CIKey = &management.CIReview{ID: k.Fingerprint, Name: k.Name, Fingerprint: keys[i].Fingerprint, Reason: k.Reason, Waits: !k.Installed}
	}
	p.Plan = planHash("ci/v1", b.Server, b.Inventory, p.Action, s.ID, s.Revision, s.Mode, k.Fingerprint, k.State, k.Reason)
	return p, nil
}

func (m SiteManager) changeCI(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		if r.Operation == management.CICommandsOn {
			return ciRefusal(db.SetCICommands(s.ID, true))
		}
		return ciRefusal(db.AllowCIKey(s.ID, r.Selection.CIKey))
	})
}
