// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Writes what Keelstead gives the containers of a version for some settings of
// PHP, and what PHP must answer for them. Used by lab.sh.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// full has another value than PHP itself for every setting. What PHP answers is
// written by hand in full.txt.
var full = site.PHPSettings{Threads: 4, ScriptMemory: 96, ExecutionTime: 45, InputTime: 50, InputVars: 2345, UploadLimit: 20, PostLimit: 22,
	Directives: []site.Directive{
		{Name: "display_errors", Value: true}, {Name: "log_errors", Value: false}, {Name: "short_open_tag", Value: false},
		{Name: "opcache.validate_timestamps", Value: false}, {Name: "session.cookie_secure", Value: true}, {Name: "session.cookie_httponly", Value: true},
		{Name: "error_reporting", Value: 8191}, {Name: "date.timezone", Value: "America/Port-au-Prince"}, {Name: "default_charset", Value: "ISO-8859-1"},
		{Name: "max_file_uploads", Value: 7}, {Name: "output_buffering", Value: 4096}, {Name: "precision", Value: -1}, {Name: "serialize_precision", Value: 16},
		{Name: "realpath_cache_size", Value: 512}, {Name: "realpath_cache_ttl", Value: 77}, {Name: "session.name", Value: "None"},
		{Name: "session.gc_maxlifetime", Value: 7200}, {Name: "session.cookie_lifetime", Value: 3600}, {Name: "session.cookie_samesite", Value: "None"},
		{Name: "opcache.memory_consumption", Value: 64}, {Name: "opcache.max_accelerated_files", Value: 5000}, {Name: "opcache.interned_strings_buffer", Value: 12},
	}}

// edge takes the lowest or the highest value of every number that has a limit.
func edge(highest bool) (v site.PHPSettings) {
	pick := func(r site.PHPRow) int {
		if highest {
			return *r.Max
		}
		return *r.Min
	}
	n := map[string]int{}
	for _, r := range site.PHPRows() {
		n[r.Name] = pick(r)
	}
	v = site.PHPSettings{Threads: n["threads"], ScriptMemory: n["scriptMemory"], ExecutionTime: n["executionTime"], InputTime: n["inputTime"],
		InputVars: n["inputVars"], UploadLimit: n["uploadLimit"], PostLimit: n["postLimit"], OPcache: true}
	for _, r := range site.AllowedDirectives() {
		if r.Kind == "number" {
			v.Directives = append(v.Directives, site.Directive{Name: r.Name, Value: pick(r)})
		}
	}
	return v
}

func sets(name string) (site.PHPSettings, bool) {
	v := site.DefaultPHP()
	switch name {
	case "full":
		return full, true
	case "lowest", "highest":
		return edge(name == "highest"), true
	case "defaults":
		return v, true
	case "stops":
		// Both values are allowed. Together the cache has no room to start.
		v.Directives = []site.Directive{{Name: "opcache.memory_consumption", Value: 16}, {Name: "opcache.interned_strings_buffer", Value: 64}}
		return v, true
	}
	return v, false
}

// answers are the lines that PHP must give for numbers.
func answers(v site.PHPSettings) []string {
	out := []string{fmt.Sprintf("memory_limit=%dM", v.ScriptMemory), fmt.Sprintf("max_execution_time=%d", v.ExecutionTime), fmt.Sprintf("max_input_time=%d", v.InputTime),
		fmt.Sprintf("max_input_vars=%d", v.InputVars), fmt.Sprintf("upload_max_filesize=%dM", v.UploadLimit), fmt.Sprintf("post_max_size=%dM", v.PostLimit), "opcache.enable=1"}
	for _, d := range v.Directives {
		unit := ""
		if d.Name == "realpath_cache_size" {
			unit = "K"
		}
		out = append(out, fmt.Sprintf("%s=%v%s", d.Name, d.Value, unit))
	}
	return out
}

func run(name, dir string) error {
	switch name {
	case "zones":
		for _, r := range site.AllowedDirectives() {
			if r.Name == "date.timezone" {
				fmt.Println(strings.Join(r.Options, "\n"))
			}
		}
		return nil
	case "directives":
		for _, r := range site.AllowedDirectives() {
			fmt.Println(r.Name)
		}
		return nil
	}
	v, ok := sets(name)
	if !ok {
		return fmt.Errorf("unknown settings %q", name)
	}
	a, err := v.Addition()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, a.Name), a.Text, 0444); err != nil {
		return err
	}
	if name != "full" {
		if err = os.WriteFile(filepath.Join(dir, "../answers"), []byte(strings.Join(answers(v), "\n")+"\n"), 0644); err != nil {
			return err
		}
	}
	// One line for each argument of the engine.
	fmt.Println(strings.Join([]string{"-v", dir + ":" + a.Folder + ":ro"}, "\n"))
	for _, value := range a.Values {
		fmt.Println("-e\n" + value)
	}
	fmt.Println(a.Temporary)
	return nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: php-settings defaults|full|lowest|highest|stops|zones|directives FOLDER")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
