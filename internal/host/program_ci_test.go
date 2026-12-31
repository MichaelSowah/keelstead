// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"maps"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/templates"
)

// ciFor has the page Set up CI of a site that its form made from files, and a
// key that deploys.
func ciFor(t *testing.T, x *sourceLab, form *management.Setup) (*ciTest, *pushLab, site.Site) {
	t.Helper()
	was := ciLook
	t.Cleanup(func() { ciLook = was })
	ciLook = 20 * time.Millisecond
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	c := withSSH(t, x.SiteManager, nil)
	x.SiteManager = c.SiteManager
	withAgent(t, &x.SiteManager)
	c.SiteManager = x.SiteManager
	s := x.made(t, id)
	x.domain = s.Domain
	return c, &pushLab{x, c, c.grant(t, s)}, s
}

func (p *pushLab) send(t *testing.T, files map[string]string) error {
	t.Helper()
	data := zipFiles(t, files)
	r, err := p.ReceiveCI(t.Context(), p.g, p.request(data), bytes.NewReader(data))
	if err == nil {
		_, err = r.Deploy(t.Context())
	}
	return err
}

func TestPythonCI(t *testing.T) {
	x := newPythonCheckLab(t)
	form := programForm("python", x.check(t, with(flask, map[string]string{".python-version": "gone"}), management.CheckInput{Groups: []string{"web"}}))
	c, push, s := ciFor(t, x.sourceLab, form)
	x.tools = x.sourceLab.tools
	p := c.page(t, s)
	want, _ := templates.Python{Domain: s.Domain, Version: "3.14.2", Processor: runtime.GOARCH, Groups: []string{"web"}}.Workflow()
	if want != "" || p.WorkflowReason != management.CIPythonVersion || p.Workflow != "" || len(p.Values) != 4 {
		t.Fatalf("a version without a build image: %+v", p)
	}
	images := labPythonImages()
	images[0].Version = "3.14.11"
	c.tools.pythonImages = func() []engine.OwnImage { return images }
	p = c.page(t, s)
	want, _ = templates.Python{Domain: s.Domain, Version: "3.14.11", Processor: runtime.GOARCH, Groups: []string{"web"}}.Workflow()
	if p.Kind != "files" || p.Reason != "" || p.WorkflowReason != "" || want == "" || p.Workflow != want || p.WorkflowPath != templates.Path(s.Domain) || p.Pack != nil || p.MainPackage != nil || p.Repository.Workflow == "" || p.Repository.Workflow == p.Workflow || p.Repository.WorkflowPath != p.WorkflowPath {
		t.Fatalf("%+v", p)
	}
	// What CI sends brings its packages. The server never installs them.
	asked := len(x.asked)
	bare := map[string]string{"app.py": "two", "requirements.txt": "flask"}
	if err := push.send(t, bare); !errors.Is(err, CIVendorMissing) || len(x.asked) != asked {
		t.Fatal(err, len(x.asked))
	}
	full := maps.Clone(bare)
	for name, text := range x.packages {
		full["python_packages/"+name] = text
	}
	if err := push.send(t, full); err != nil || len(x.asked) != asked {
		t.Fatal(err, len(x.asked))
	}
	if n := x.made(t, s.ID); n.Revision != 2 || n.Active.Tree.Origin != "ci" || n.Active.Tree.StartLine() != "gunicorn app:app --workers 2" {
		t.Fatalf("%+v", n)
	}
}

func TestGoCI(t *testing.T) {
	made, _ := programs(t, "linux/"+runtime.GOARCH)
	x := sourceLabAt(t, 38)
	x.tools.goImages = labGoImages
	files := map[string]string{"bin/api": made[0], "bin/run.txt": "", "static/a.css": "", "static-old/a": "", "static/b/c.css": "", "README": ""}
	check := x.checked(t, "", management.CheckInput{Type: "go", Source: "files", Upload: x.upload(t, zipFiles(t, files))})
	c, push, s := ciFor(t, x, programForm("go", check))
	p := c.page(t, s)
	pack := []string{"README", "bin/run.txt", "static", "static-old"}
	want, _ := templates.Go{Domain: s.Domain, Main: "./cmd/api", Program: "bin/api", Processor: runtime.GOARCH, Pack: pack}.Workflow()
	if p.Kind != "files" || p.WorkflowReason != "" || p.MainPackage == nil || *p.MainPackage != "./cmd/api" || !slices.Equal(p.Pack, pack) || want == "" || p.Workflow != want || p.Repository.Workflow == p.Workflow {
		t.Fatalf("%+v", p)
	}
	if err := push.send(t, map[string]string{"bin/api": "#!/bin/sh\n", "a": ""}); !errors.Is(err, CICheckFailed) {
		t.Fatal(err)
	}
	if err := push.send(t, map[string]string{"bin/api": made[0], "a": ""}); err != nil {
		t.Fatal(err)
	}
	if n := x.made(t, s.ID); n.Revision != 2 || n.Active.Tree.Origin != "ci" || n.Active.Tree.StartLine() != "./bin/api" {
		t.Fatalf("%+v", n)
	}
}
