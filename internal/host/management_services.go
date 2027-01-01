// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sftp"
	"github.com/keelstead/keelstead/internal/site"
)

// The services Keelstead installs, in display order, with the systemd unit
// that runs each and how to read its version. MySQL is there once it is
// installed.
type watchedUnit struct {
	name, unit string
	version    []string
	pattern    *regexp.Regexp
}

var mysqlService = watchedUnit{"mysql", "mysql.service", []string{"/usr/sbin/mysqld", "--version"}, regexp.MustCompile(`Ver ([0-9]+\.[0-9]+\.[0-9]+)\b`)}

var serviceUnits = []watchedUnit{
	{"caddy", "caddy.service", []string{"/usr/bin/caddy", "version"}, regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)\b`)},
	{"postgresql", "postgresql@16-main.service", []string{"/usr/lib/postgresql/16/bin/postgres", "--version"}, regexp.MustCompile(`\(PostgreSQL\) ([0-9]+\.[0-9]+)\b`)},
	{"docker", "docker.service", []string{"/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "version", "--format", "{{.Server.Version}}"}, regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)\b`)},
	{"agent", "keelstead-agent.service", nil, nil},
	{"api", "keelstead-api.service", []string{"/usr/local/bin/keelstead-api", "version"}, regexp.MustCompile(`^keelstead-api v([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?) `)},
	{"network", "keelstead-network.service", nil, nil},
}

// The second SSH service is there once somebody uses file transfer.
var transferService = watchedUnit{"sftp", sftp.Unit, nil, nil}

var shownVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,2}(-[0-9A-Za-z.]{1,20})?$`)

// Test seams: a fixed command runner and the network policy check.
var (
	runCommand = func(ctx context.Context, path string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/", "LANG=C"}
		out, err := cmd.Output()
		if len(out) > 64<<10 {
			out = out[:64<<10]
		}
		return out, err
	}
	networkCheck = networkReady
)

// Template runtimes: versions the CI templates build. Go uses the project's
// own toolchain, so it has no fixed version here.
var templateRuntimes = [][2]string{{"php", "8.4"}, {"php", "8.5"}, {"node", "24"}, {"node", "26"}, {"python", "3.13"}, {"python", "3.14"}, {"python", "3.15"}}

var (
	phpRuntime    = regexp.MustCompile(`^FrankenPHP v[0-9.]+ PHP (8\.[0-9]+)\.[0-9]+ `)
	goRuntime     = regexp.MustCompile(`^go([0-9]+\.[0-9]+)(\.[0-9]+)?`)
	nodeRuntime   = regexp.MustCompile(`^Node[.]js v([0-9]+)\.`)
	pythonRuntime = regexp.MustCompile(`^Python (3\.[0-9]+)\.`)
)

// ManagementServices reads each service's state, memory and version, and the
// runtimes in the sites' live releases. Only codes and numbers leave here:
// no unit files, command output or extension lists.
func (m SiteManager) ManagementServices(ctx context.Context) (out management.ServiceList, err error) {
	serviceUnits := serviceUnits
	if mysqlInstalled() {
		serviceUnits = slices.Insert(slices.Clone(serviceUnits), 2, mysqlService)
	}
	if m.transferUsed(ctx) {
		serviceUnits = slices.Insert(slices.Clone(serviceUnits), len(serviceUnits)-1, transferService)
	}
	out.Services = make([]management.Service, len(serviceUnits))
	units := make([]string, len(serviceUnits))
	for i, s := range serviceUnits {
		out.Services[i] = management.Service{Name: s.name, State: "unknown"}
		units[i] = s.unit
	}
	var wg sync.WaitGroup
	for i, s := range serviceUnits {
		if s.version == nil {
			continue
		}
		wg.Go(func() {
			if b, e := runCommand(ctx, s.version[0], s.version[1:]...); e == nil {
				if match := s.pattern.FindSubmatch(b); match != nil && shownVersion.Match(match[1]) {
					out.Services[i].Version = string(match[1])
				}
			}
		})
	}
	var show []byte
	wg.Go(func() {
		show, _ = runCommand(ctx, "/usr/bin/systemctl", append([]string{"show", "--property=Id,ActiveState,MemoryCurrent", "--"}, units...)...)
	})
	wg.Wait()
	if err = ctx.Err(); err != nil {
		return
	}
	states := unitStates(show)
	for i, s := range serviceUnits {
		u, ok := states[s.unit]
		if v := strings.TrimPrefix(agent.Version, "v"); s.name == "agent" && shownVersion.MatchString(v) {
			out.Services[i].Version = v
		}
		if s.name == "network" {
			out.Services[i].State = "missing"
			if ok && u.active == "active" && networkCheck() == nil {
				out.Services[i].State = "active"
			}
			continue
		}
		if !ok {
			continue
		}
		out.Services[i].State = map[string]string{"active": "running", "inactive": "stopped", "failed": "failed"}[u.active]
		if out.Services[i].State == "" {
			out.Services[i].State = "unknown"
		}
		if out.Services[i].State == "running" {
			out.Services[i].MemoryBytes = u.memory
		}
	}
	out.DatabaseEngines = databaseEngines(out.Services)
	if out.Runtimes, err = m.runtimesInUse(ctx); err == nil {
		out.PHPVersions, err = m.Images(ctx, "php")
	}
	if err == nil {
		out.NodeVersions, err = m.Images(ctx, "node")
	}
	if err == nil {
		out.PythonVersions, err = m.Images(ctx, "python")
	}
	return
}

// databaseEngines says which servers a new database can be on.
func databaseEngines(services []management.Service) []management.DatabaseEngine {
	list := []management.DatabaseEngine{{Name: site.PostgreSQL, Engine: "postgresql-16"}, {Name: site.MySQL, Engine: "mysql-8.0"}}
	for i := range list {
		e := &list[i]
		at := slices.IndexFunc(services, func(s management.Service) bool { return s.Name == e.Name })
		switch {
		case at < 0:
			e.Reason, e.Command = "not_installed", installMySQL
		case services[at].State == "running":
			e.Available, e.Version = true, services[at].Version
		default:
			e.Reason, e.Version = "stopped", services[at].Version
		}
	}
	return list
}

type unitState struct {
	active string
	memory *int64
}

// unitStates parses systemctl show: key=value lines, one blank-line
// separated block per unit.
func unitStates(b []byte) map[string]unitState {
	out := map[string]unitState{}
	for block := range bytes.SplitSeq(b, []byte("\n\n")) {
		fields := map[string]string{}
		for s := bufio.NewScanner(bytes.NewReader(block)); s.Scan(); {
			if k, v, ok := strings.Cut(s.Text(), "="); ok {
				fields[k] = v
			}
		}
		if fields["Id"] == "" {
			continue
		}
		u := unitState{active: fields["ActiveState"]}
		if n, err := strconv.ParseInt(fields["MemoryCurrent"], 10, 64); err == nil && n >= 0 && n < math.MaxInt64 {
			u.memory = &n
		}
		out[fields["Id"]] = u
	}
	return out
}

// runtimesInUse counts sites by the runtime of their live release, then adds
// template versions no site uses yet.
func (m SiteManager) runtimesInUse(ctx context.Context) ([]management.RuntimeUse, error) {
	count := map[[2]string]int{}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		sites, e := db.Sites()
		if e != nil {
			return e
		}
		for _, s := range sites {
			if s.ServerID != h.ID || s.Active.ID == "" {
				continue
			}
			if key, ok := runtimeKey(s.Type, s.Active.Runtime); ok {
				count[key]++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := []management.RuntimeUse{}
	for key, n := range count {
		out = append(out, management.RuntimeUse{Runtime: key[0], Version: key[1], Sites: n, Template: slices.Contains(templateRuntimes, key)})
	}
	for _, key := range templateRuntimes {
		if count[key] == 0 {
			out = append(out, management.RuntimeUse{Runtime: key[0], Version: key[1], Template: true})
		}
	}
	order := map[string]int{"php": 0, "go": 1, "node": 2, "python": 3}
	slices.SortFunc(out, func(a, b management.RuntimeUse) int {
		if order[a.Runtime] != order[b.Runtime] {
			return order[a.Runtime] - order[b.Runtime]
		}
		return compareVersions(b.Version, a.Version)
	})
	return out, nil
}

func runtimeKey(kind, runtime string) ([2]string, bool) {
	var match []string
	switch kind {
	case "php":
		match = phpRuntime.FindStringSubmatch(runtime)
	case "go":
		match = goRuntime.FindStringSubmatch(runtime)
	case "node":
		match = nodeRuntime.FindStringSubmatch(runtime)
	case "python":
		match = pythonRuntime.FindStringSubmatch(runtime)
	}
	if match == nil {
		return [2]string{}, false
	}
	return [2]string{kind, match[1]}, true
}

// compareVersions orders dotted numbers numerically: 1.10 after 1.9.
func compareVersions(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return p - q
		}
	}
	return 0
}
