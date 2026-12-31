// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/templates"
)

// The page shows the workflow for the version that is online, and what that one
// sends goes online like any other files.
func TestNodeCI(t *testing.T) {
	defer func(was time.Duration) { t.Cleanup(func() { ciLook = was }) }(ciLook)
	ciLook = 20 * time.Millisecond
	x := newNodeDeployLab(t)
	c := withSSH(t, x.SiteManager, nil)
	x.SiteManager = c.SiteManager
	withAgent(t, &x.SiteManager)
	c.SiteManager = x.SiteManager
	s := x.now()
	p := c.page(t, s)
	want, ok := templates.Node{Domain: x.domain, Version: "26.15.1", Processor: runtime.GOARCH, Pack: []string{".next", "server.js", "worker.js"}}.Workflow()
	if !ok || p.Kind != "files" || p.Reason != "" || p.WorkflowReason != "" || p.Workflow != want || p.WorkflowPath != templates.Path(x.domain) || !slices.Equal(p.Pack, []string{".next", "server.js", "worker.js"}) ||
		len(p.Files) != 0 || len(p.Values) != 4 || p.Repository.Workflow == "" || p.Repository.Workflow == p.Workflow {
		t.Fatalf("%+v", p)
	}
	for _, images := range [][]engine.OwnImage{nil, {{Node: "26", Version: "26.99.0", Image: labNodeImages()[0].Image}}} {
		x.tools.nodeImages = func() []engine.OwnImage { return images }
		c.SiteManager = x.SiteManager
		if p = c.page(t, s); p.WorkflowReason != management.CINodeVersion || p.Workflow != "" || p.WorkflowPath != "" || len(p.Values) != 4 {
			t.Fatalf("%+v", p)
		}
	}
	x.tools.nodeImages = labNodeImages
	c.SiteManager = x.SiteManager
	push := &pushLab{x.sourceLab, c, c.grant(t, s)}
	for _, step := range []struct {
		files map[string]string
		fails bool
	}{{build("two", nil), false}, {map[string]string{"worker.js": "three"}, true}} {
		data := zipFiles(t, step.files)
		r, err := x.ReceiveCI(t.Context(), push.g, push.request(data), bytes.NewReader(data))
		if err == nil {
			_, err = r.Deploy(t.Context())
		}
		if (err != nil) != step.fails {
			t.Fatal(err)
		}
		if n := x.now(); n.Revision != 2 || n.Active.Tree.Origin != "ci" || n.Active.Tree.StartLine() != "node server.js" {
			t.Fatalf("%+v", n)
		}
	}
	// A version with a name that no workflow can hold.
	z := x.nodeZip(t, build("four", map[string]string{"${{x}}.js": ""}), management.CheckInput{})
	v, err := x.LaunchPrepared(t.Context(), x.domain, z.ID, nil, 2)
	must(t, err)
	must(t, x.Activate(t.Context(), x.domain, v.ID, "local", 2))
	if p = c.page(t, x.now()); p.WorkflowReason != management.CIPackNames || p.Workflow != "" || p.Repository.Workflow != "" || len(p.Pack) != 0 || strings.Contains(p.WorkflowPath, "yml") {
		t.Fatalf("%+v", p)
	}
}
