// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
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
		{Domain: "shop.example\n", Runtime: "php84", Health: "/up", Port: 80}, {Domain: "a b", Runtime: "php84", Health: "/up", Port: 80}, {Domain: "${{ secrets.X }}", Runtime: "php84", Health: "/up", Port: 80},
		{Domain: "shop.example", Runtime: "ruby", Health: "/up", Port: 80}, {Domain: "shop.example", Runtime: "", Health: "/up", Port: 80},
		{Domain: "shop.example", Runtime: "php84", Health: "/up'}}", Port: 80}, {Domain: "shop.example", Runtime: "php84", Health: "/$(id)", Port: 80}, {Domain: "shop.example", Runtime: "php84", Health: "", Port: 80},
		{Domain: "shop.example", Runtime: "php84", Health: "/up", Port: 0}, {Domain: "shop.example", Runtime: "php84", Health: "/up", Port: 65536},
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
	const run = "run: |\n"
	i := strings.LastIndex(text, run)
	if i < strings.LastIndex(text, "\n  deploy:") {
		t.Fatal("no deployment step")
	}
	script := text[i+len(run):]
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
	before := `{"domain":"shop.example","revision":7,"image":"ghcr.io/team/shop@sha256:` + strings.Repeat("b", 64) + `","job":"x","state":"public-active"}`
	after := `{"domain":"shop.example","revision":8,"image":"` + image + `","job":"y","state":"public-active"}`
	starting := strings.Replace(before, `"state"`, `"candidate":"y","state"`, 1)
	other := strings.Replace(before, `"revision":7`, `"revision":8`, 1)
	// A job of the server can take an hour.
	const polls = 280
	lost := "status\ndeploy 7 " + image + "\n"
	// after the lost connection, the server gives the first answer n times
	answers := func(first string, n int, then string) string {
		return `status) if [ ! -f sent ]; then echo '` + before + `'; else echo x >> polls; if [ $(wc -l < polls) -le ` + strconv.Itoa(n) + ` ]; then ` + first + `; else ` + then + `; fi; fi;; deploy*) touch sent; exit 255;;`
	}
	say := func(text string) string { return "echo '" + text + "'" }
	// job is what status says of a job that this deployment made.
	job := func(last string) string {
		return say(strings.Replace(before, `"state"`, `"last":{"id":"n",`+last+`},"state"`, 1))
	}
	refuse := func(text string) string { return "echo '" + text + "' >&2; exit 1" }
	for _, c := range []struct {
		name, script, server string
		env                  []string
		ok                   bool
		says, asked          string
	}{
		{"new version", site, `status) echo '` + before + `';; deploy*) echo '` + after + `';;`, nil, true, `"revision":8`, "status\ndeploy 7 " + image + "\n"},
		{"the key of another site", site, `status) echo '` + strings.Replace(before, "shop.example", "other.example", 1) + `';;`, nil, false, "::error::This key does not belong to shop.example", "status\n"},
		{"another site runs this image", site, `status) echo '` + strings.Replace(after, "shop.example", "other.example", 1) + `';;`, nil, false, "::error::This key does not belong to shop.example", "status\n"},
		{"already online", site, `status) echo '` + after + `';;`, nil, true, "already online", "status\n"},
		{"stopped key", site, `*) echo 'stopped_key: This key was stopped' >&2; exit 1;;`, nil, false, "::error::This key was stopped in Keelstead. Allow it again", "status\n"},
		{"stopped before the deployment", site, `status) echo '` + before + `';; *) echo 'stopped_key: x' >&2; exit 1;;`, nil, false, "::error::This key was stopped", "status\ndeploy 7 " + image + "\n"},
		{"no answer", site, `*) exit 255;;`, nil, false, "::error::Keelstead did not answer", "status\n"},
		{"lost answer", site, `status) if [ -f sent ]; then echo '` + after + `'; else echo '` + before + `'; fi;; deploy*) touch sent; exit 255;;`, nil, true, `"revision":8`, "status\ndeploy 7 " + image + "\nstatus\n"},
		{"refused version", site, `status) echo '` + before + `';; *) exit 1;;`, nil, false, "::error::The version did not go online", "status\ndeploy 7 " + image + "\nstatus\n"},
		{"refused beside a draft", site, `status) echo '` + starting + `';; *) exit 1;;`, nil, false, "::error::The version did not go online. The site still runs the earlier one.", lost + "status\n"},
		{"slow version", site, answers(say(starting), 70, say(after)), nil, true, `"revision":8`, lost + strings.Repeat("status\n", 71)},
		{"waits for its turn", site, answers(say(before), 50, say(after)), nil, true, `"revision":8`, lost + strings.Repeat("status\n", 51)},
		{"lost for a while", site, answers("exit 255", 3, say(after)), nil, true, `"revision":8`, lost + strings.Repeat("status\n", 4)},
		{"failed version", site, answers(say(starting), 2, say(before)), nil, false, "::error::The version did not go online. The site still runs the earlier one.", lost + strings.Repeat("status\n", 3)},
		{"never started", site, answers(say(before), 999, "exit 9"), nil, false, "::error::The version did not go online. The site still runs the earlier one.", lost + strings.Repeat("status\n", polls)},
		{"still starting", site, answers(say(starting), 999, "exit 9"), nil, false, "::error::Not known yet", lost + strings.Repeat("status\n", polls)},
		{"server away", site, answers("exit 255", 999, "exit 9"), nil, false, "::error::Not known yet", lost + strings.Repeat("status\n", polls)},
		{"away after the start", site, answers(say(before), 2, "exit 255"), nil, false, "::error::Not known yet", lost + strings.Repeat("status\n", polls)},
		{"another version", site, answers(say(other), 999, "exit 9"), nil, false, "::error::The version did not go online. Another change came first.", lost + "status\n"},
		{"steps", site, `status) echo '` + before + `';; deploy*) echo "Keelstead: Makes a backup." >&2; ` + refuse("command_failed: Look at it.") + `;;`, nil, false, "::error::command_failed: Look at it.", lost},
		{"steps are printed", site, `status) echo '` + before + `';; deploy*) echo "Keelstead: Makes a backup." >&2; echo '` + after + `';;`, nil, true, "Keelstead: Makes a backup.", lost},
		{"busy at first", site, `status) echo '` + before + `';; deploy*) echo x >> tries; if [ $(wc -l < tries) -lt 3 ]; then ` + refuse("busy: Later.") + `; fi; echo '` + after + `';;`, nil, true, `"revision":8`, lost + strings.Repeat("deploy 7 "+image+"\n", 2)},
		{"always busy", site, `status) echo '` + before + `';; deploy*) ` + refuse("busy: Later.") + `;;`, nil, false, "::error::busy: Later.", lost + strings.Repeat("deploy 7 "+image+"\n", 19)},
		{"a job without the connection", site, answers(job(`"state":"running"`), 200, say(after)), nil, true, `"revision":8`, lost + strings.Repeat("status\n", 201)},
		{"a job that failed", site, answers(job(`"state":"running"`), 2, job(`"state":"failed","reason":"not_switched","message":"Look."`)), nil, false, "::error::not_switched: Look.", lost + strings.Repeat("status\n", 3)},
		{"a job that goes on", site, answers(job(`"state":"running"`), 999, "exit 9"), nil, false, "::error::Not known yet", lost + strings.Repeat("status\n", polls)},
		// Another run would put the code online without its commands.
		{"switched off before the commands", site, `status) echo '` + before + `';; deploy*) echo "Keelstead: The exact reason is commands_off." >&2; ` + refuse("old_revision: commands_off. Off.") + `;;`, nil, false, "::error::old_revision: commands_off. Off.", lost},
		{"switched off without the connection", site, answers(job(`"state":"running"`), 2, job(`"state":"failed","reason":"old_revision","message":"commands_off. Off."`)), nil, false, "::error::old_revision: commands_off. Off.", lost + strings.Repeat("status\n", 3)},
		{"stopped while it starts", site, answers(say(starting), 1, "echo 'stopped_key: x' >&2; exit 1"), nil, false, "::error::This key was stopped", lost + strings.Repeat("status\n", 2)},
		{"wrong port", site, `*) exit 9;;`, []string{"PORT=22 -o ProxyCommand=id"}, false, "::error::Check the variables", ""},
		{"wrong host", site, `*) exit 9;;`, []string{"HOST=-oProxyCommand=id"}, false, "::error::Check the variables", ""},
		{"no secret", site, `*) exit 9;;`, []string{"KEY="}, false, "::error::Set the secrets", ""},
		{"by hand", string(manual), `deploy*) echo '` + after + `';;`, []string{"REVISION=7"}, true, "true", "deploy 7 " + image + "\n"},
		{"by hand, an earlier server", string(manual), `deploy*) echo '` + strings.Replace(after, `"domain":"shop.example",`, "", 1) + `';;`, []string{"REVISION=7"}, true, "true", "deploy 7 " + image + "\n"},
		{"by hand, wrong port", string(manual), `*) exit 9;;`, []string{"REVISION=7", "PORT=0"}, false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := "#!/bin/bash\ncd " + dir + "\nprintf '%s\\n' \"$*\" >> args\nlast=${!#}\nprintf '%s\\n' \"$last\" >> asked\ncase \"$last\" in " + c.server + " esac\n"
			if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "sleep"), []byte("#!/bin/bash\n[ \"$1\" = 15 ] || [ \"$1\" = 30 ]\n"), 0700); err != nil {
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
			if c.asked != "" && (!strings.Contains(string(args), "-p 2222 ") || !strings.Contains(string(args), "StrictHostKeyChecking=yes") || !strings.Contains(string(args), " root@203.0.113.5 ") || !strings.Contains(string(args), "ServerAliveInterval=30")) {
				t.Fatal(string(args))
			}
		})
	}
}
