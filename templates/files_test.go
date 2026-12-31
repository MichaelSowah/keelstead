// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package templates

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var phpShop = Files{Domain: "shop.example", Folder: "apps/shop", PHP: "ghcr.io/keelstead/php@sha256:" + strings.Repeat("5", 64)}

func TestFilesWorkflow(t *testing.T) {
	text, ok := phpShop.Workflow()
	if !ok || regexp.MustCompile(`@[A-Z]+@`).MatchString(text) || strings.Contains(text, "PRIVATE KEY") {
		t.Fatal(ok, text)
	}
	if Path(phpShop.Domain) != ".github/workflows/keelstead-shop.example.yml" || !strings.Contains(text, Path(phpShop.Domain)[len(".github/workflows/"):]) {
		t.Fatal(Path(phpShop.Domain))
	}
	top := phpShop
	top.Folder = ""
	if text, ok = top.Workflow(); !ok || !strings.Contains(text, "APP_DIR: '.'\n") {
		t.Fatal(ok)
	}
	for _, change := range []func(*Files){
		func(f *Files) { f.Domain = "shop.example'" }, func(f *Files) { f.Domain = "" }, func(f *Files) { f.Domain = "${{ secrets.X }}" },
		func(f *Files) { f.Folder = "../shop" }, func(f *Files) { f.Folder = "/shop" }, func(f *Files) { f.Folder = "a b" }, func(f *Files) { f.Folder = "a'b" },
		func(f *Files) { f.Folder = "a\nb" }, func(f *Files) { f.Folder = "$(id)" }, func(f *Files) { f.Folder = "-rf" }, func(f *Files) { f.Folder = "a//b" },
		func(f *Files) { f.PHP = "ghcr.io/keelstead/php:8.5" }, func(f *Files) { f.PHP = "" }, func(f *Files) { f.PHP += "'" },
	} {
		bad := phpShop
		change(&bad)
		if text, ok := bad.Workflow(); ok || text != "" {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// The workflow deploys the branch that is saved for the site.
func TestFilesBranch(t *testing.T) {
	condition := func(f Files) string {
		t.Helper()
		text, ok := f.Workflow()
		var w workflow
		if err := yaml.Unmarshal([]byte(text), &w); !ok || err != nil {
			t.Fatal(ok, err)
		}
		return w.Jobs["build"].If
	}
	const standard = "github.ref == format('refs/heads/{0}', github.event.repository.default_branch)"
	if got := condition(phpShop); got != standard {
		t.Fatal(got)
	}
	// Each name comes back from a real YAML parser exactly as it was, inside the
	// quotes of an expression that only a quote could end, and in the shell only
	// the same name passes.
	for _, branch := range []string{"main", "release/2.x", "feature_1-a", "1.x", "release+hotfix", "a#1", "#1", "a@b", "@DOMAIN@", "@PHP@", "@x", "a=b", "=", "+", "a+@=#b/#c", "null", "yes", "0x1"} {
		for _, inRepository := range []bool{false, true} {
			f := phpShop
			f.Branch, f.InRepository = branch, inRepository
			if got := condition(f); !SafeBranch(branch) || got != "github.ref == 'refs/heads/"+branch+"'" {
				t.Error(branch, got)
			}
			text, _ := f.Workflow()
			var w workflow
			if err := yaml.Unmarshal([]byte(text), &w); err != nil || w.Env["BRANCH_REF"] != "refs/heads/"+branch {
				t.Error(branch, err, w.Env)
			}
			for _, job := range []string{"build", "deploy"} {
				for ref, ok := range map[string]bool{w.Env["BRANCH_REF"]: true, w.Env["BRANCH_REF"] + "x": false, "refs/heads/x" + branch: false} {
					cmd := exec.Command("bash", "-e", "-c", w.Jobs[job].Steps[0].Run)
					cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GITHUB_REF=" + ref, "BRANCH_REF=" + w.Env["BRANCH_REF"]}
					if out, err := cmd.CombinedOutput(); (err == nil) != ok {
						t.Error(job, branch, ref, string(out))
					}
				}
			}
		}
	}
	// Another branch than the saved one must never deploy, so there is none here.
	for _, branch := range []string{"it's", `a"b`, "a b", "a\tb", "a\nb", "a\r", "a\x00b", `a\b`, "$x", "a}}", "{0}", "${{x}}", "-x", "f*", "a?", "a[b]", "a!b", "a%0Ab", "a;b", "a&b", "a|b", "a`b", "a<b", "größe"} {
		f := phpShop
		f.Branch = branch
		if text, ok := f.Workflow(); ok || text != "" || SafeBranch(branch) {
			t.Errorf("accepted %q", branch)
		}
	}
}

// An if: of GitHub does not see the difference between Main and main. So the shell
// compares the exact name before anything is built, and again in the job that has
// the key.
func TestWorkflowsCompareTheExactBranch(t *testing.T) {
	named := phpShop
	named.Branch = "main"
	const standard = "${{ format('refs/heads/{0}', github.event.repository.default_branch) }}"
	for _, inRepository := range []bool{false, true} {
		one, two, three := shop, phpShop, named
		one.InRepository, two.InRepository, three.InRepository = inRepository, inRepository, inRepository
		image, _ := one.Workflow()
		files, _ := two.Workflow()
		branch, _ := three.Workflow()
		for text, want := range map[string]string{image: standard, files: standard, branch: "refs/heads/main"} {
			var w workflow
			if err := yaml.Unmarshal([]byte(text), &w); err != nil || w.Env["BRANCH_REF"] != want {
				t.Fatal(err, w.Env)
			}
			for _, job := range []string{"build", "deploy"} {
				check := w.Jobs[job].Steps[0]
				if check.Name != "Check the branch" || check.Run == "" || check.If != "" || len(check.Env) != 0 {
					t.Error(job, "begins with", check)
					continue
				}
				for ref, ok := range map[string]bool{"refs/heads/main": true, "refs/heads/Main": false, "refs/heads/main2": false, "refs/tags/main": false, "": false} {
					cmd := exec.Command("bash", "-e", "-c", check.Run)
					cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GITHUB_REF=" + ref, "BRANCH_REF=refs/heads/main"}
					out, err := cmd.CombinedOutput()
					if (err == nil) != ok || !ok && !strings.HasPrefix(string(out), "::error::") {
						t.Error(job, ref, err, string(out))
					}
				}
			}
		}
	}
}

// No checkout can hold a file name over 255 bytes. Only an address that needs
// more gets a shorter one.
func TestPathOfALongAddress(t *testing.T) {
	address := func(n int, end string) string {
		return strings.Repeat(strings.Repeat("a", 49)+".", 5)[:n-len(end)] + end
	}
	seen := map[string]string{}
	for _, domain := range []string{address(241, "b.example"), address(242, "b.example"), address(242, "c.example"), address(253, "b.example"), address(253, "c.example"), address(252, "b.example")} {
		path := Path(domain)
		name, ok := strings.CutPrefix(path, ".github/workflows/")
		if !ok || len(name) > 255 || !strings.HasPrefix(name, "keelstead-"+domain[:150]) || !strings.HasSuffix(name, ".yml") || path != Path(domain) {
			t.Error(len(domain), len(name), name)
		}
		if whole := name == "keelstead-"+domain+".yml"; whole != (len(domain) == 241) {
			t.Error(len(domain), name)
		}
		// No address has an underscore, so a short one never looks like another
		// site's whole name.
		if len(domain) > 241 && !regexp.MustCompile(`_[0-9a-f]{32}\.yml$`).MatchString(name) {
			t.Error(name)
		}
		if seen[path] != "" {
			t.Error("shared by", domain, seen[path])
		}
		seen[path] = domain
		if err := os.WriteFile(filepath.Join(t.TempDir(), name), nil, 0600); err != nil {
			t.Error(err)
		}
		for _, inRepository := range []bool{false, true} {
			one, two := shop, phpShop
			one.Domain, two.Domain, one.InRepository, two.InRepository = domain, domain, inRepository, inRepository
			image, ok := one.Workflow()
			files, ok2 := two.Workflow()
			if !ok || !ok2 || !strings.Contains(image, name) || !strings.Contains(files, name) {
				t.Error("the workflow names another file for", domain)
			}
		}
	}
}

// GitHub has environments for private repositories only on some plans. The other
// form comes from the same template: only the names and the place differ.
func TestRepositoryWorkflow(t *testing.T) {
	used := regexp.MustCompile(`(?:vars|secrets)\.(\w+)`)
	names := func(text string) (list []string) {
		for _, m := range used.FindAllStringSubmatch(text, -1) {
			list = append(list, m[1])
		}
		return list
	}
	both := func(domain string) map[string][2]string {
		one, two := shop, phpShop
		one.Domain, two.Domain = domain, domain
		out := map[string][2]string{}
		text, ok := one.Workflow()
		one.InRepository = true
		other, ok2 := one.Workflow()
		if out["image"] = [2]string{text, other}; !ok || !ok2 || Path(domain) != ".github/workflows/keelstead-"+domain+".yml" || !strings.Contains(text, Path(domain)) || !strings.Contains(other, Path(domain)) {
			t.Fatal(Path(domain))
		}
		text, ok = two.Workflow()
		two.InRepository = true
		other, ok2 = two.Workflow()
		if out["files"] = [2]string{text, other}; !ok || !ok2 || !strings.Contains(text, Path(domain)) || !strings.Contains(other, Path(domain)) {
			t.Fatal(Path(domain))
		}
		return out
	}
	forms := both("shop.example")
	for kind, f := range forms {
		var w workflow
		if err := yaml.Unmarshal([]byte(f[0]), &w); err != nil || w.Jobs["deploy"].Environment != "shop.example" {
			t.Error(kind, err, w.Jobs["deploy"].Environment)
		}
		w = workflow{}
		if err := yaml.Unmarshal([]byte(f[1]), &w); err != nil || w.Jobs["deploy"].Environment != "" {
			t.Error(kind, err, w.Jobs["deploy"].Environment)
		}
		list := names(f[1])
		if len(list) < 4 || len(list) != len(names(f[0])) {
			t.Error(kind, list)
		}
		// Only the job that deploys reads the environment. What the others read
		// belongs to the repository in both forms.
		build, _, _ := strings.Cut(f[0], "\n  deploy:")
		for i, name := range names(f[0]) {
			own := i < len(names(build))
			if list[i] != Name(strings.TrimSuffix(name, "_SHOP_EXAMPLE"), "shop.example", true) || strings.HasSuffix(name, "_SHOP_EXAMPLE") != own {
				t.Error(kind, name, list[i])
			}
		}
		// Without the names and the place, both are the same text.
		same := func(text string) string {
			text = strings.ReplaceAll(text, "_SHOP_EXAMPLE", "")
			text = regexp.MustCompile(`(?m)^    (# Everybody .*|environment: .*)\n`).ReplaceAllString(text, "")
			return strings.NewReplacer(" in the environment shop.example.", ".", " in the repository.", ".").Replace(text)
		}
		if same(f[0]) != same(f[1]) {
			t.Errorf("%s: the two forms differ\n%s\n%s", kind, same(f[0]), same(f[1]))
		}
	}
	// Every name in a message is one that the page tells to make.
	for _, name := range regexp.MustCompile(`DEPLOY_[A-Z_]*[A-Z]`).FindAllString(forms["image"][1]+forms["files"][1], -1) {
		if !strings.HasSuffix(name, "_SHOP_EXAMPLE") {
			t.Error("a message says", name)
		}
	}
	// Two sites in one repository share no name.
	for kind, other := range both("other.example") {
		for _, name := range names(other[1]) {
			if slices.Contains(names(forms[kind][1]), name) {
				t.Error(kind, "shares", name)
			}
		}
	}
	// In environments they share none of what the build reads, and each has its
	// own file and environment.
	one, two := shop, shop
	two.Domain = "other.example"
	first, _ := one.Workflow()
	second, _ := two.Workflow()
	build, _, _ := strings.Cut(first, "\n  deploy:")
	other, _, _ := strings.Cut(second, "\n  deploy:")
	for _, name := range names(other) {
		if slices.Contains(names(build), name) {
			t.Error("two builds share", name)
		}
	}
	if Path(one.Domain) == Path(two.Domain) || !strings.Contains(second, "environment: 'other.example'") || !strings.Contains(first, "name: Deploy to shop.example\n") {
		t.Error("two sites with images share a file, an environment or a name")
	}
	valid, seen := regexp.MustCompile(`^DEPLOY_KEY_[A-Z0-9_]+$`), map[string]string{}
	for _, domain := range []string{"a-b.example", "a.b.example", "a--b.example", "ab.example", "1.a.example", "xn--a-b.example", "xn-a--b.example"} {
		name := Name("DEPLOY_KEY", domain, true)
		if seen[name] != "" || !valid.MatchString(name) {
			t.Error(domain, name, seen[name])
		}
		seen[name] = domain
	}
	// GitHub refuses a name that begins with a digit or GITHUB_. It documents no
	// longest one, so a very long address is not refused here.
	long := strings.Repeat("9a-", 20) + "b." + strings.Repeat("github-", 8) + "c." + strings.Repeat("x", 63) + ".example"
	allowed := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	for _, domain := range []string{"1.github.example", "github.com", long} {
		for kind, f := range both(domain) {
			for _, name := range append(names(f[0]), names(f[1])...) {
				if !allowed.MatchString(name) || strings.HasPrefix(name, "GITHUB_") {
					t.Error(kind, name)
				}
			}
		}
	}
	if Name("DEPLOY_KEY", "shop.example", false) != "DEPLOY_KEY" {
		t.Error("another name in an environment")
	}
}

type workflow struct {
	On          map[string]any
	Permissions map[string]string
	Concurrency map[string]any
	Env         map[string]string
	Jobs        map[string]struct {
		Needs       string
		If          string
		RunsOn      string `yaml:"runs-on"`
		Timeout     int    `yaml:"timeout-minutes"`
		Environment string
		Permissions map[string]string
		Outputs     map[string]string
		Steps       []struct {
			ID, Name, Uses, If, Run string
			With, Env               map[string]string
		}
	}
}

// Without actionlint here, this checks what it would say about these files:
// they are YAML with only known keys, every action is pinned, no expression
// stands in a shell, and the shell parses.
func TestWorkflowsAreSound(t *testing.T) {
	one, _ := shop.Workflow()
	two, _ := phpShop.Workflow()
	image, php := shop, phpShop
	image.InRepository, php.InRepository = true, true
	three, _ := image.Workflow()
	four, _ := php.Workflow()
	five, _ := nodeShop.Workflow()
	build := nodeShop
	build.InRepository, build.Processor = true, "amd64"
	six, _ := build.Workflow()
	pinned := regexp.MustCompile(`^actions/[a-z-]+@[0-9a-f]{40}$`)
	var known []string
	for name, text := range map[string]string{"image": one, "files": two, "image in the repository": three, "files in the repository": four, "node": five, "node in the repository": six} {
		var w workflow
		d := yaml.NewDecoder(strings.NewReader(strings.Replace(text, "\nname:", "\nx-name:", 1)))
		if err := d.Decode(&w); err != nil {
			t.Fatal(name, err)
		}
		if w.Permissions == nil || len(w.Permissions) != 0 || w.On["push"] != nil || len(w.On) != 2 || w.Concurrency["cancel-in-progress"] != false {
			t.Error(name, w.On, w.Permissions, w.Concurrency)
		}
		for job, j := range w.Jobs {
			if j.RunsOn != "ubuntu-24.04" && (name != "node" || job != "build") || j.Permissions == nil || j.Needs != "" && w.Jobs[j.Needs].RunsOn == "" {
				t.Error(name, job)
			}
			for _, s := range j.Steps {
				if (s.Uses == "") == (s.Run == "") {
					t.Error(name, job, s.Name)
				}
				if s.Uses != "" {
					if !pinned.MatchString(s.Uses) {
						t.Error(s.Uses)
					}
					if name == "image" {
						known = append(known, s.Uses)
					}
				}
				if strings.Contains(s.Run, "${{") || strings.Contains(s.Run, "@DOMAIN") {
					t.Error("an expression in the shell of", name, job, s.Name)
				}
				for key, value := range s.Env {
					if strings.Contains(value, "secrets.") && job != "deploy" {
						t.Error("a secret outside the deployment:", name, job, key)
					}
				}
				if s.Run != "" {
					cmd := exec.Command("bash", "-n")
					cmd.Stdin = strings.NewReader(s.Run)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Error(name, job, string(out))
					}
				}
			}
		}
	}
	// Both files use the same versions, and so do the build files.
	for _, use := range regexp.MustCompile(`uses: (\S+)`).FindAllStringSubmatch(two+five, -1) {
		if !slices.Contains(known, use[1]) {
			t.Error("another version than in the workflow for images:", use[1])
		}
	}
	built, _ := BuildFiles()
	for _, image := range regexp.MustCompile(`(?:composer|node)@sha256:([0-9a-f]{64})`).FindAllStringSubmatch(two, -1) {
		if !slices.ContainsFunc(built, func(f File) bool { return strings.Contains(f.Text, image[1]) }) {
			t.Error("another image than in the build files:", image[0])
		}
	}
}

// script is the shell text of the last step of a job, as GitHub runs it.
func script(t *testing.T, text, job string) string {
	t.Helper()
	var w workflow
	if err := yaml.Unmarshal([]byte(text), &w); err != nil {
		t.Fatal(err)
	}
	for _, s := range slices.Backward(w.Jobs[job].Steps) {
		if s.Run != "" {
			return s.Run
		}
	}
	t.Fatal("no step")
	return ""
}

func tool(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+text), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestFilesDeploymentStep(t *testing.T) {
	for _, name := range []string{"bash", "jq", "openssl"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
	text, _ := phpShop.Workflow()
	run := script(t, text, "deploy")
	const data = "a project"
	digest := sha256.Sum256([]byte(data))
	sum := hex.EncodeToString(digest[:])
	commit := strings.Repeat("c", 40)
	send := fmt.Sprintf("deploy-files 7 %s %d %s", commit, len(data), sum)
	state := func(revision int, sha, last string) string {
		if last != "" {
			last = `,"last":{` + last + `}`
		}
		return fmt.Sprintf(`echo '{"revision":%d,"domain":"shop.example","sha256":"%s"%s}'`, revision, sha, last)
	}
	before, after := state(7, "old", `"id":"a","state":"done"`), state(8, sum, "")
	now := func(last string) string { return state(7, "old", last) }
	// lost: the connection ends, and then status gives the first answer n times.
	lost := func(first string, n int, then string) string {
		return `status) if [ ! -f sent ]; then ` + before + `; else echo x >> polls; if [ $(wc -l < polls) -le ` + fmt.Sprint(n) + ` ]; then ` + first + `; else ` + then + `; fi; fi;; deploy*) touch sent; exit 255;;`
	}
	refuse := func(text string) string { return "printf '" + text + "\\n' >&2; exit 1" }
	for _, c := range []struct {
		name, server string
		env          []string
		ok           bool
		says         string
		sent, polls  int
	}{
		{"new version", `status) ` + before + `;; deploy*) cat > got; ` + after + `;;`, nil, true, "This version is online.", 1, 1},
		{"already online", `status) ` + after + `;;`, nil, true, "This version is online.", 0, 1},
		{"the key of another site", `status) echo '{"revision":7,"domain":"other.example"}';;`, nil, false, "does not belong to shop.example", 0, 1},
		{"a server before this version", `status) echo '{"revision":7,"image":"x"}';;`, nil, false, "does not belong to shop.example", 0, 1},
		{"stopped", `status) ` + refuse("stopped_key: This key was stopped in Keelstead.") + `;;`, nil, false, "::error::stopped_key: This key was stopped", 0, 1},
		{"no answer", `status) exit 255;;`, nil, false, "::error::Keelstead did not answer", 0, 1},
		{"refused", `status) ` + before + `;; deploy*) ` + refuse("vendor_missing: Run composer install.") + `;;`, nil, false, "::error::vendor_missing: Run composer install.", 1, 1},
		{"changed meanwhile", `status) ` + before + `;; deploy*) ` + refuse("old_revision: The site changed.") + `;;`, nil, false, "::error::old_revision", 1, 1},
		// Another run would put the code online without its commands.
		{"switched off before the commands", `status) ` + before + `;; deploy*) ` + refuse("Keelstead: The exact reason is commands_off.\\nold_revision: commands_off. Off.") + `;;`, nil, false, "::error::old_revision: commands_off. Off.", 1, 1},
		{"switched off without the connection", lost(now(`"id":"b","state":"running"`), 1, now(`"id":"b","state":"failed","reason":"old_revision","message":"commands_off. Off."`)), nil, false, "::error::old_revision: commands_off. Off.", 1, 3},
		{"unknown error", `status) ` + before + `;; deploy*) ` + refuse("Something else") + `;;`, nil, false, "::error::The version did not go online.", 1, 1},
		{"busy at first", `status) ` + before + `;; deploy*) echo x >> tries; if [ $(wc -l < tries) -lt 3 ]; then ` + refuse("busy: Later.") + `; fi; ` + after + `;;`, nil, true, "This version is online.", 3, 1},
		{"steps", `status) ` + before + `;; deploy*) echo "Keelstead: Makes a backup." >&2; ` + refuse("Keelstead: The exact reason is command_failed.\ncommand_failed: Look at it.") + `;;`, nil, false, "::error::command_failed: Look at it.", 1, 1},
		{"after an hour", `status) ` + before + `;; deploy*) ` + refuse("still_running: Goes on.") + `;;`, nil, false, "::error::still_running: Goes on.", 1, 1},
		{"always busy", `status) ` + before + `;; deploy*) ` + refuse("busy: Later.") + `;;`, nil, false, "::error::busy: Later.", 20, 1},
		{"lost, then online", lost(now(`"id":"b","state":"running"`), 5, after), nil, true, "This version is online.", 1, 7},
		{"lost, and refused", lost(now(`"id":"b","state":"running"`), 1, now(`"id":"b","state":"failed","reason":"check_failed","message":"The check failed."`)), nil, false, "::error::check_failed: The check failed.", 1, 3},
		{"lost, online and replaced", lost("exit 255", 2, now(`"id":"b","state":"done"`)), nil, true, "This version went online.", 1, 4},
		{"lost for good", lost("exit 255", 1000, "exit 9"), nil, false, "::error::Not known yet", 1, 281},
		{"stopped at work", lost(now(`"id":"b","state":"running"`), 1, refuse("stopped_key: Stopped.")), nil, false, "::error::stopped_key: Stopped.", 1, 3},
		{"still at work", lost(now(`"id":"b","state":"running"`), 1000, "exit 9"), nil, false, "::error::Not known yet", 1, 281},
		// The last files are still the earlier ones: they are sent again.
		{"lost in the middle", `status) ` + before + `;; deploy*) echo x >> tries; if [ $(wc -l < tries) -lt 2 ]; then exit 255; fi; ` + after + `;;`, nil, true, "This version is online.", 2, 5},
		{"lost while busy", `status) if [ -f tries ]; then ` + now(`"id":"b","state":"failed","reason":"busy"`) + `; else ` + before + `; fi;; deploy*) echo x >> tries; if [ $(wc -l < tries) -lt 2 ]; then exit 255; fi; ` + after + `;;`, nil, true, "This version is online.", 2, 2},
		{"no address", ``, []string{"HOST="}, false, "::error::Check the variables DEPLOY_HOST", 0, 0},
		{"an option as address", ``, []string{"HOST=-oProxyCommand=id"}, false, "::error::Check the variables DEPLOY_HOST", 0, 0},
		{"no key", ``, []string{"KEY="}, false, "::error::Set the secrets", 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			tool(t, dir, "sleep", "")
			tool(t, dir, "ssh", `echo "${@: -1}" >> asked; case "${@: -1}" in `+c.server+` esac`)
			if err := os.WriteFile(filepath.Join(dir, "release.zip"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-e", "-c", run)
			cmd.Dir = dir
			cmd.Env = append(append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "HOST=203.0.113.5", "PORT=22", "KEY=private", "KNOWN_HOSTS=known", "GITHUB_SHA="+commit), c.env...)
			out, err := cmd.CombinedOutput()
			asked, _ := os.ReadFile(filepath.Join(dir, "asked"))
			if (err == nil) != c.ok || !strings.Contains(string(out), c.says) || strings.Contains(string(out), "private") {
				t.Fatalf("%v\n%s", err, out)
			}
			if sent, polls := strings.Count(string(asked), send+"\n"), strings.Count(string(asked), "status\n"); sent != c.sent || polls != c.polls {
				t.Fatalf("sent %d times, asked %d times\n%s", sent, polls, out)
			}
			if got, err := os.ReadFile(filepath.Join(dir, "got")); err == nil && string(got) != data {
				t.Fatalf("sent %q", got)
			}
		})
	}
}

// The build step runs here with a docker that only notes what it should run and
// writes what Composer and npm would.
func TestFilesBuildStep(t *testing.T) {
	for _, name := range []string{"bash", "jq", "git", "zip"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("needs", name)
		}
	}
	text, _ := phpShop.Workflow()
	run := script(t, text, "build")
	project := map[string]string{
		"apps/shop/composer.json": `{"scripts":{"test":"x"}}`, "apps/shop/composer.lock": "{}", "apps/shop/index.php": "<?php",
		"apps/shop/package.json": `{"scripts":{"build":"x"}}`, "apps/shop/package-lock.json": "{}", "apps/shop/artisan": "x", "apps/shop/.env.example": "A=1",
		"apps/other/secret.php": "other", "README.md": "x",
	}
	without := func(names ...string) map[string]string {
		m := map[string]string{}
		for name, text := range project {
			if !slices.Contains(names, name) {
				m[name] = text
			}
		}
		return m
	}
	with := func(m map[string]string, name, text string) map[string]string { m[name] = text; return m }
	const install = "php -d memory_limit=-1 /composer --no-interaction install "
	all := []string{
		"release " + install + "--no-dev --prefer-dist --no-progress --optimize-autoloader", "release php -d memory_limit=-1 /composer --no-interaction check-platform-reqs --no-dev",
		"release npm ci --no-audit --no-fund", "release npm run build", "tests " + install + "--prefer-dist --no-progress", "tests php artisan key:generate",
		"tests php -d memory_limit=-1 /composer --no-interaction run-script test",
	}
	build := func(t *testing.T, files map[string]string, fail string) (names []string, ran []string, sum string, said string, err error) {
		t.Helper()
		dir, bin := t.TempDir(), t.TempDir()
		for name, text := range files {
			path := filepath.Join(dir, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0755), os.WriteFile(path, []byte(text), 0644)); err != nil {
				t.Fatal(err)
			}
		}
		tool(t, bin, "docker", `case $1 in create|rm) exit 0;; cp) echo phar > "$3"; exit 0;; esac
shift
while [[ $1 == -* ]]; do case $1 in --rm) shift;; -v) [[ $2 != *:/app ]] || at=${2%:/app}; shift 2;; -w) in=${2#/app/}; shift 2;; --entrypoint) program=$2; shift 2;; *) shift 2;; esac; done
shift
echo "$(basename "$at") $program $*" >> "$RAN"
if [[ "$program $*" == *"$FAIL"* ]]; then exit 1; fi
cd "$at/$in"
case "$program $*" in
  *" install --no-dev"*) mkdir -p vendor/composer; echo x > vendor/autoload.php; ln -s ../index.php vendor/link;;
  *" install "*) echo dev > vendor/dev.php;;
  "npm ci"*) mkdir node_modules; echo x > node_modules/x;;
  "npm run"*) mkdir -p public/build; echo x > public/build/app.js;;
  *run-script*) test -f public/build/app.js && test -f vendor/dev.php && test -f .env && echo x > written-by-a-test;;
esac`)
		if exec.Command("touch", "-d", "@0", filepath.Join(bin, "x")).Run() != nil {
			// The touch of macOS has no @. The runner of GitHub has GNU's.
			tool(t, bin, "touch", `/usr/bin/touch -h -t 198001010000 "${@:4}"`)
		}
		git := exec.Command("bash", "-c", `git init -q && git add -A && git -c user.name=x -c user.email=x@example.com -c commit.gpgsign=false commit -qm x && mkdir -p apps/shop && echo local > apps/shop/not-committed.php`)
		git.Dir = dir
		git.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		if fail == "" {
			fail = "never"
		}
		cmd := exec.Command("bash", "-e", "-c", run)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "RAN="+bin+"/ran", "FAIL="+fail, "APP_DIR=apps/shop", "PHP_IMAGE=php", "COMPOSER_IMAGE=composer", "NODE_IMAGE=node", "GITHUB_WORKSPACE="+dir, "TMPDIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if raw, e := os.ReadFile(bin + "/ran"); e == nil {
			ran = strings.Split(strings.TrimSpace(string(raw)), "\n")
		}
		if err != nil {
			return nil, ran, "", string(out), err
		}
		raw, e := os.ReadFile(dir + "/release.zip")
		if e != nil {
			t.Fatal(e, string(out))
		}
		digest := sha256.Sum256(raw)
		z, e := zip.OpenReader(dir + "/release.zip")
		if e != nil {
			t.Fatal(e)
		}
		defer z.Close()
		for _, f := range z.File {
			if !f.FileInfo().IsDir() {
				names = append(names, strings.TrimPrefix(f.Name, "apps/shop/"))
			}
		}
		return names, ran, hex.EncodeToString(digest[:]), string(out), nil
	}
	want := []string{".env.example", "artisan", "composer.json", "composer.lock", "index.php", "package-lock.json", "package.json", "public/build/app.js", "vendor/autoload.php", "vendor/link"}
	names, ran, sum, said, err := build(t, project, "")
	if err != nil || !slices.Equal(names, want) || !slices.Equal(ran, all) {
		t.Fatalf("%v\n%q\n%q\n%s", err, names, ran, said)
	}
	if _, _, again, _, err := build(t, project, ""); err != nil || again != sum {
		t.Fatal("the same project gave another archive", err)
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		fail  string
		says  string
		ran   int
	}{
		{"no such folder", map[string]string{"apps/shop.txt": "x", "apps/shops/index.php": "x"}, "", "::error::The project folder apps/shop is not in this repository.", 0},
		{"no PHP", map[string]string{"apps/shop/readme": "x"}, "", "::error::The project folder apps/shop has no PHP project.", 0},
		{"no composer.lock", without("apps/shop/composer.lock"), "", "::error::composer.lock is missing.", 0},
		{"no package-lock.json", without("apps/shop/package-lock.json"), "", "::error::package-lock.json is missing.", 2},
		{"packages fail", project, "--no-dev --prefer", "", 1},
		{"another PHP version", project, "check-platform-reqs", "", 2},
		{"the build fails", project, "npm run build", "", 4},
		{"a test fails", project, "run-script test", "", 7},
	} {
		if _, ran, _, said, err := build(t, c.files, c.fail); err == nil || !strings.Contains(said, c.says) || len(ran) != c.ran {
			t.Errorf("%s: %v %q\n%s", c.name, err, ran, said)
		}
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		ran   int
	}{
		{"no tests", with(without(), "apps/shop/composer.json", "{}"), 4},
		{"no build script", with(without(), "apps/shop/package.json", "{}"), 5},
		{"only PHP", map[string]string{"apps/shop/index.php": "x"}, 0},
	} {
		_, ran, _, said, err := build(t, c.files, "")
		if c.name == "no build script" {
			// The tool above expects built files in the tests.
			if len(ran) != c.ran {
				t.Errorf("%s: %q\n%s", c.name, ran, said)
			}
			continue
		}
		if err != nil || len(ran) != c.ran || !strings.Contains(said, "nothing was tested") {
			t.Errorf("%s: %v %q\n%s", c.name, err, ran, said)
		}
	}
}
