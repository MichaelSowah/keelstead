// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var shop = Image{Domain: "shop.example", Runtime: "php84", Health: "/up", Port: 8080}

func TestImageWorkflow(t *testing.T) {
	text, ok := shop.Workflow()
	if !ok || regexp.MustCompile(`@[A-Z]+@`).MatchString(text) {
		t.Fatal(ok, text)
	}
	for _, want := range []string{"keelstead-shop.example-", "|| 'php84' }}", "|| '/up' }}", "|| '8080' }}", "vars.DEPLOY_PORT || '22'"} {
		if !strings.Contains(text, want) {
			t.Error("missing", want)
		}
	}
	if strings.Contains(text, "PRIVATE KEY") || strings.Contains(text, "ssh-ed25519") {
		t.Fatal("a key in the workflow")
	}
	for _, bad := range []Image{
		{"shop.example\n", "php84", "/up", 80}, {"a b", "php84", "/up", 80}, {"${{ secrets.X }}", "php84", "/up", 80},
		{"shop.example", "ruby", "/up", 80}, {"shop.example", "", "/up", 80},
		{"shop.example", "php84", "/up'}}", 80}, {"shop.example", "php84", "/$(id)", 80}, {"shop.example", "php84", "", 80},
		{"shop.example", "php84", "/up", 0}, {"shop.example", "php84", "/up", 65536},
	} {
		if text, ok := bad.Workflow(); ok || text != "" {
			t.Error("accepted", bad)
		}
	}
}

// The dashboard offers exactly the files that the guide says to copy.
func TestBuildFiles(t *testing.T) {
	files, err := BuildFiles()
	if err != nil || len(files) != 5 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		name, ok := strings.CutPrefix(f.Path, ".keelstead/")
		data, err := os.ReadFile(name)
		if !ok || err != nil || string(data) != f.Text || f.Text == "" {
			t.Error(f.Path, err)
		}
	}
}

// step returns the shell text of the last step of a workflow.
func step(t *testing.T, text string) string {
	t.Helper()
	_, script, ok := strings.Cut(text[strings.LastIndex(text, "\n  deploy:"):], "run: |\n")
	if !ok {
		t.Fatal("no deployment step")
	}
	return strings.ReplaceAll("\n"+script, "\n"+strings.Repeat(" ", 10), "\n")
}

// The deployment steps run here as GitHub runs them, with an ssh that plays the
// server.
func TestDeploymentStep(t *testing.T) {
	for _, name := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
	manual, err := os.ReadFile("ci/deploy.yml")
	if err != nil {
		t.Fatal(err)
	}
	site, _ := shop.Workflow()
	image := "ghcr.io/team/shop@sha256:" + strings.Repeat("a", 64)
	before := `{"revision":7,"image":"ghcr.io/team/shop@sha256:` + strings.Repeat("b", 64) + `","job":"x","state":"public-active"}`
	after := `{"revision":8,"image":"` + image + `","job":"y","state":"public-active"}`
	for _, c := range []struct {
		name, script, server string
		env                  []string
		ok                   bool
		says, asked          string
	}{
		{"new version", site, `status) echo '` + before + `';; deploy*) echo '` + after + `';;`, nil, true, `"revision":8`, "status\ndeploy 7 " + image + "\n"},
		{"already online", site, `status) echo '` + after + `';;`, nil, true, "already online", "status\n"},
		{"stopped key", site, `*) echo 'stopped_key: This key was stopped' >&2; exit 1;;`, nil, false, "::error::This key was stopped in Keelstead. Allow it again", "status\n"},
		{"stopped before the deployment", site, `status) echo '` + before + `';; *) echo 'stopped_key: x' >&2; exit 1;;`, nil, false, "::error::This key was stopped", "status\ndeploy 7 " + image + "\n"},
		{"no answer", site, `*) exit 255;;`, nil, false, "::error::Keelstead did not answer", "status\n"},
		{"lost answer", site, `status) if [ -f sent ]; then echo '` + after + `'; else echo '` + before + `'; fi;; deploy*) touch sent; exit 255;;`, nil, true, `"revision":8`, "status\ndeploy 7 " + image + "\nstatus\n"},
		{"refused version", site, `status) echo '` + before + `';; *) exit 1;;`, nil, false, "::error::The version did not go online", "status\ndeploy 7 " + image + "\nstatus\n"},
		{"wrong port", site, `*) exit 9;;`, []string{"PORT=22 -o ProxyCommand=id"}, false, "::error::Check the variables", ""},
		{"wrong host", site, `*) exit 9;;`, []string{"HOST=-oProxyCommand=id"}, false, "::error::Check the variables", ""},
		{"no secret", site, `*) exit 9;;`, []string{"KEY="}, false, "::error::Set the secrets", ""},
		{"by hand", string(manual), `deploy*) echo '` + after + `';;`, []string{"REVISION=7"}, true, "true", "deploy 7 " + image + "\n"},
		{"by hand, wrong port", string(manual), `*) exit 9;;`, []string{"REVISION=7", "PORT=0"}, false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := "#!/bin/bash\ncd " + dir + "\nprintf '%s\\n' \"$*\" >> args\nlast=${!#}\nprintf '%s\\n' \"$last\" >> asked\ncase \"$last\" in " + c.server + " esac\n"
			if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-e", "-c", step(t, c.script))
			cmd.Dir = dir
			cmd.Env = append([]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "TMPDIR=" + dir, "IMAGE=" + image, "HOST=203.0.113.5", "PORT=2222", "KEY=test", "KNOWN_HOSTS=test"}, c.env...)
			out, err := cmd.CombinedOutput()
			asked, _ := os.ReadFile(filepath.Join(dir, "asked"))
			if (err == nil) != c.ok || !strings.Contains(string(out), c.says) || string(asked) != c.asked {
				t.Fatalf("%v\n%s\nasked: %s", err, out, asked)
			}
			args, _ := os.ReadFile(filepath.Join(dir, "args"))
			if c.asked != "" && (!strings.Contains(string(args), "-p 2222 ") || !strings.Contains(string(args), "StrictHostKeyChecking=yes") || !strings.Contains(string(args), " root@203.0.113.5 ")) {
				t.Fatal(string(args))
			}
		})
	}
}
