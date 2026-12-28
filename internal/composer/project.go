// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package composer reads what a PHP project says about its Composer packages,
// and what Composer answers. It runs nothing and opens no connection.
package composer

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Program is the one Composer program of this release. The package build
// verifies it, and the agent does so again before each use.
var Program = func() (p struct{ Version, Address, SHA256 string }) {
	if err := json.Unmarshal(program, &p); err != nil {
		panic(err)
	}
	return p
}()

//go:embed program.json
var program []byte

const maxHosts = 100

// essential are plugins without which a site cannot start: they write files
// that the framework loads at once, or put its core outside vendor. Every other
// plugin is only skipped, and named.
var essential = map[string]string{
	"symfony/runtime":                     "it writes vendor/autoload_runtime.php, which Symfony starts with",
	"typo3/cms-composer-installers":       "it writes the list of packages that TYPO3 starts with",
	"johnpbloch/wordpress-core-installer": "it puts WordPress into a folder of its own",
	"roots/wordpress-core-installer":      "it puts WordPress into a folder of its own",
}

// Many Drupal projects have the files of this plugin in their repository.
const scaffolder = "drupal/core-composer-scaffold"

func missing(plugin, why string) *Refusal {
	return &Refusal{Code: Failed, Package: plugin, Reason: "the site cannot start without the plugin " + plugin + ", because " + why + ". Plugins do not run here. Run composer install --no-dev on your computer and send the project with its vendor folder"}
}

// NoFront is the refusal of a project without one of its files Front.
func (p Project) NoFront() *Refusal {
	return missing(scaffolder, "it writes index.php and autoload.php into the web folder, and the project does not have both")
}

// Project is what Keelstead has to know before Composer runs.
type Project struct {
	// Packages is how many are installed, without those for development.
	Packages int
	// Plugins and Scripts do not run here. Scripts are the events of an
	// installation, not the project's own commands such as test.
	Plugins, Scripts []string
	// Needed are the hosts that the files come from.
	Needed []string
	// Named are other hosts: of sources and repositories. Composer can do
	// without them, because it installs from composer.lock.
	Named []string
	// Local are files and folders of the project that packages come from.
	Local []string
	// Checksums are the SHA-1 sums that composer.lock has for some packages.
	Checksums map[string][]string
	// Packagist has the version of every package that comes from there, if the
	// project uses it. Their names are in lower case, as Composer writes them.
	Packagist map[string]string
	// Unknown is whether the project uses Packagist and has a package that
	// neither comes from there nor from a repository in composer.json.
	Unknown bool
	// Front are files that have to be in the project, because the plugin that
	// writes them does not run. NoFront is the refusal without one of them.
	Front []string
}

var (
	packageName = regexp.MustCompile(`^[a-z0-9]([_.-]?[a-z0-9]+)*/[a-z0-9](([_.]|-{1,2})?[a-z0-9]+)*$`)
	address     = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://(?:[^/@?#\s]*@)?(\[[0-9A-Fa-f:.]*\]|[^/:?#\s\[\]]*)(?::([0-9]*))?(?:[/?#]|$)`)
	hostName    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	sha1Sum     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// events are all that Composer 2.11.4 dispatches when it checks or installs.
	// Those of plugins count too: a project can put scripts on them.
	events = []string{
		"command", "init", "post-autoload-dump", "post-file-download", "post-install-cmd", "post-package-install", "pre-autoload-dump", "pre-command-run",
		"pre-file-download", "pre-install-cmd", "pre-operations-exec", "pre-package-install", "pre-pool-create",
	}
)

// ValidHost accepts a full name such as repo.example.com, and no address.
func ValidHost(name string) bool { return len(name) <= 253 && hostName.MatchString(name) }

type object map[string]json.RawMessage

// fields reads an object with its exact keys. PHP writes an empty one as [].
func fields(raw json.RawMessage) object {
	var o object
	if json.Unmarshal(raw, &o) != nil {
		return nil
	}
	return o
}

func (o object) text(key string) (s string) {
	_ = json.Unmarshal(o[key], &s)
	return s
}

func (o object) list(key string) (l []json.RawMessage) {
	_ = json.Unmarshal(o[key], &l)
	return l
}

type set map[string]bool

func (s set) sorted() []string {
	if len(s) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(s))
}

// host returns the host of an address, and whether Composer can use it here:
// HTTPS on port 443, by name.
func host(link string) (string, bool) {
	m := address.FindStringSubmatch(link)
	if m == nil {
		return "", false
	}
	name := strings.ToLower(m[2])
	if m[3] != "" && m[3] != "443" {
		return name + ":" + m[3], false
	}
	return name, strings.EqualFold(m[1], "https") && ValidHost(name)
}

// Read checks composer.json and composer.lock. Every error is a Refusal.
func Read(project, lock []byte) (p Project, err error) {
	root, locked := fields(project), fields(lock)
	if root == nil {
		return p, &Refusal{Code: Failed, Reason: "composer.json is not valid JSON"}
	}
	if locked == nil || locked["packages"] == nil {
		return p, &Refusal{Code: Failed, Reason: "composer.lock is not valid; run composer update on your computer"}
	}
	if dir := fields(root["config"]).text("vendor-dir"); dir != "" && path.Clean(dir) != "vendor" {
		return p, &Refusal{Code: Failed, Reason: "composer.json puts the packages into another folder than vendor; send them with the project"}
	}
	if v := string(fields(root["config"])["disable-tls"]); v != "" && v != "false" {
		return p, &Refusal{Code: Failed, Reason: "composer.json switches off the protection of downloads with config.disable-tls; remove that setting"}
	}
	for _, name := range []string{"cafile", "capath"} {
		if v := string(fields(root["config"])[name]); v != "" && v != "null" && v != `""` {
			return p, &Refusal{Code: Failed, Reason: "composer.json trusts certificates of its own with config." + name + "; remove that setting"}
		}
	}
	scripts := fields(root["scripts"])
	for _, name := range events {
		if v := string(scripts[name]); v != "" && v != "[]" && v != `""` && v != "null" {
			p.Scripts = append(p.Scripts, name)
		}
	}
	needed, named, local, plugins := set{}, set{}, set{}, set{}
	name := func(link string) {
		if h, ok := host(link); ok {
			named[h] = true
		}
	}
	var repositories []json.RawMessage
	if json.Unmarshal(root["repositories"], &repositories) != nil {
		repositories = slices.Collect(maps.Values(fields(root["repositories"])))
	}
	from := origins{links: set{}, names: set{}}
	for _, r := range repositories {
		o := fields(r)
		from.add(o)
		name(o.text("url"))
		inline := o.list("package")
		if inline == nil {
			inline = []json.RawMessage{o["package"]}
		}
		for _, one := range inline {
			name(fields(fields(one)["dist"]).text("url"))
			name(fields(fields(one)["source"]).text("url"))
		}
	}
	p.Checksums = map[string][]string{}
	public := usesPackagist(root["repositories"])
	for _, raw := range locked.list("packages") {
		o := fields(raw)
		pkg := o.text("name")
		if !packageName.MatchString(strings.ToLower(pkg)) || len(pkg) > 200 {
			return p, &Refusal{Code: Failed, Reason: "composer.lock has a package without a valid name"}
		}
		p.Packages++
		if why := essential[strings.ToLower(pkg)]; why != "" {
			return p, missing(pkg, why)
		}
		if strings.EqualFold(pkg, scaffolder) {
			at := path.Clean(fields(fields(fields(root["extra"])["drupal-scaffold"])["locations"]).text("web-root"))
			if path.IsAbs(at) || at == ".." || strings.HasPrefix(at, "../") {
				return p, p.NoFront()
			}
			p.Front = []string{path.Join(at, "index.php"), path.Join(at, "autoload.php")}
		}
		kind := o.text("type")
		if kind == "composer-plugin" || kind == "composer-installer" {
			plugins[pkg] = true
		}
		if public && fromPackagist(o) {
			if p.Packagist == nil {
				p.Packagist = map[string]string{}
			}
			p.Packagist[strings.ToLower(pkg)] = o.text("version")
		}
		name(fields(o["source"]).text("url"))
		dist := fields(o["dist"])
		link := dist.text("url")
		switch {
		case kind == "metapackage":
			continue
		case link == "":
			return p, &Refusal{Code: NeedsGit, Package: pkg}
		case dist.text("type") == "path" || !strings.Contains(link, "://"):
			at := path.Clean(link)
			if path.IsAbs(link) || strings.Contains(link, "://") || at == "." || at == ".." || strings.HasPrefix(at, "../") || at == "vendor" || strings.HasPrefix(at, "vendor/") {
				return p, &Refusal{Code: Failed, Package: pkg, Reason: "the package " + pkg + " does not come from a folder in the project"}
			}
			local[at] = true
		case strings.HasPrefix(strings.ToLower(link), "file:"):
			return p, &Refusal{Code: Failed, Package: pkg, Reason: "the package " + pkg + " comes from a folder outside the project"}
		default:
			h, ok := host(link)
			if !ok {
				return p, &Refusal{Code: HostBlocked, Host: h, Package: pkg, Reason: "packages can only come over HTTPS, on port 443, from a host with a full name"}
			}
			needed[h] = true
			// They change how a download is checked or what is sent with it. A
			// package from a folder has harmless ones.
			if len(fields(o["transport-options"])) > 0 {
				return p, &Refusal{Code: Failed, Package: pkg, Reason: "composer.lock has transport-options for the package " + pkg + ", which change how it is downloaded; remove the options of its repository in composer.json and run composer update"}
			}
			p.Unknown = p.Unknown || public && !fromPackagist(o) && !from.has(o)
		}
		for _, m := range dist.list("mirrors") {
			if h, ok := host(fields(m).text("url")); ok {
				needed[h] = true
			}
		}
		if sum := dist.text("shasum"); sha1Sum.MatchString(sum) {
			p.Checksums[strings.ToLower(pkg)] = append(p.Checksums[strings.ToLower(pkg)], sum)
		}
	}
	if len(needed)+len(named) > maxHosts {
		return p, &Refusal{Code: Failed, Reason: fmt.Sprintf("the project names more than %d hosts", maxHosts)}
	}
	for h := range needed {
		delete(named, h)
	}
	p.Plugins, p.Needed, p.Named, p.Local = plugins.sorted(), needed.sorted(), named.sorted(), local.sorted()
	return p, nil
}
